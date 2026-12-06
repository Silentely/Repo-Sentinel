package forksync

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

func (s *Service) branchCandidates(ctx context.Context, task candidate, scheduled bool) ([]candidate, error) {
	mappingStore := s.Store.ForkSyncBranchMappings()
	repoID := task.item.GitHubRepoID
	mappings, err := mappingStore.List(ctx, repoID)
	if err != nil {
		return nil, err
	}
	if len(mappings) == 0 {
		if scheduled && task.discoveryErr == nil && task.previous.LastCheckedAt != nil && task.previous.Authorized &&
			time.Since(*task.previous.LastCheckedAt) < time.Duration(task.policy.PeriodMinutes)*time.Minute {
			return nil, nil
		}
		return []candidate{task}, nil
	}
	if task.discoveryErr == nil && task.inventory.ID == repoID && task.install.AccountID > 0 && !task.observation.StateUpdatedAt.IsZero() {
		for _, mapping := range mappings {
			if mapping.InstallationID == task.install.InstallationID {
				continue
			}
			if err := mappingStore.RebindDiscovered(ctx, repoID, task.install.InstallationID, task.observation); err != nil {
				if !errors.Is(err, store.ErrConflict) {
					return nil, err
				}
				task.discoveryErr = errBranchRebindConflict
				break
			}
			mappings, err = mappingStore.List(ctx, repoID)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	rebindConflict := errors.Is(task.discoveryErr, errBranchRebindConflict)
	if !rebindConflict && !ValidBranchMappings(mappings) {
		// Never execute malformed persisted mappings, even if the database was
		// modified without using the configuration API.
		task.discoveryErr = errBranchPolicyChanged
	}
	work := make([]candidate, 0, len(mappings))
	for _, mapping := range mappings {
		if !mapping.Enabled || (!rebindConflict && mapping.InstallationID != task.install.InstallationID) {
			continue
		}
		mapped := task
		mapped.mapping = mapping
		mapped.item.ID = ulid.Make().String()
		mapped.item.MappingID, mapped.item.MappingVersion = mapping.ID, mapping.ConfigVersion
		mapped.item.SourceBranch, mapped.item.TargetBranch = mapping.SourceBranch, mapping.TargetBranch
		mapped.policy = mappingPolicy(task.policy, mapping)
		mapped.item.Strategy = string(mapped.policy.Strategy)
		if scheduled && task.discoveryErr == nil && mapping.LastResult != nil && mapping.LastResult.FinishedAt != nil &&
			time.Since(*mapping.LastResult.FinishedAt) < time.Duration(mapped.policy.PeriodMinutes)*time.Minute {
			continue
		}
		work = append(work, mapped)
	}
	if rebindConflict && len(work) == 0 {
		// A repository-level item records the conflict even when every mapping is paused.
		return []candidate{task}, nil
	}
	return work, nil
}

func mappingPolicy(policy RepositoryPolicy, mapping store.ForkSyncBranchMapping) RepositoryPolicy {
	if mapping.Strategy != "" {
		policy.Strategy = Strategy(mapping.Strategy)
	}
	if mapping.PeriodMinutes != 0 {
		policy.PeriodMinutes = mapping.PeriodMinutes
	}
	return policy
}

// Explicitly shorter mapping periods also shorten the batch cadence.
// Individual due checks still select the tasks in each scheduled batch.
func SchedulingPeriod(ctx context.Context, data store.Store, config Settings) (time.Duration, error) {
	installations, err := data.Installations().List(ctx)
	if err != nil {
		return 0, err
	}
	ids := make([]int64, 0, len(installations))
	for _, installation := range installations {
		if installation.AllowsForkSync() {
			ids = append(ids, installation.InstallationID)
		}
	}
	period, err := data.ForkSyncBranchMappings().MinimumPeriod(ctx, ids)
	if err != nil {
		return 0, err
	}
	if period == 0 {
		period = config.PeriodMinutes
	}
	return time.Duration(min(period, config.PeriodMinutes)) * time.Minute, nil
}

var errBranchRebindConflict = errors.New("Fork Sync branch mapping rebind conflicted with a change to authorization or repository state")
var errBranchPolicyChanged = errors.New("Fork Sync branch mapping changed")
var errBranchWriteBusy = errors.New("Fork Sync target branch is being written by another task")

type branchWriteLease struct {
	store        store.LeaseStore
	name, holder string
	fencing      int64
	ttl          time.Duration
}

func acquireBranchWriteLease(ctx context.Context, leases store.LeaseStore, repositoryID int64, target, holder string, ttl time.Duration) (*branchWriteLease, error) {
	name := fmt.Sprintf("fork_sync.target.%d.%x", repositoryID, sha256.Sum256([]byte(target)))
	fencing, ok, err := leases.Acquire(ctx, name, holder, ttl)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errBranchWriteBusy
	}
	return &branchWriteLease{store: leases, name: name, holder: holder, fencing: fencing, ttl: ttl}, nil
}

func (lease *branchWriteLease) check(ctx context.Context) error {
	ok, err := lease.store.Renew(ctx, lease.name, lease.holder, lease.fencing, lease.ttl)
	if err == nil && !ok {
		err = errBranchWriteBusy
	}
	return err
}

func (lease *branchWriteLease) release(ctx context.Context) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = lease.store.Release(cleanup, lease.name, lease.holder, lease.fencing)
}

func checkBranchPolicy(ctx context.Context, data store.Store, task candidate, policy RepositoryPolicy) error {
	if policy.UserDisabled() || policy.Strategy == Disabled {
		return errRepositorySyncDisabled
	}
	rows, err := data.ForkSyncBranchMappings().List(ctx, task.item.GitHubRepoID)
	if err != nil {
		return err
	}
	if task.mapping.ID == "" && len(rows) == 0 && policy.Strategy == task.policy.Strategy {
		return nil
	}
	targets := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.Enabled {
			if targets[row.TargetBranch] {
				return fmt.Errorf("%w: duplicate enabled target", errBranchPolicyChanged)
			}
			targets[row.TargetBranch] = true
		}
	}
	for _, row := range rows {
		if row.ID == task.mapping.ID && row.Enabled && row.ConfigVersion == task.mapping.ConfigVersion &&
			row.InstallationID == task.mapping.InstallationID &&
			mappingPolicy(policy, row).Strategy == task.policy.Strategy {
			return nil
		}
	}
	return errBranchPolicyChanged
}

func ValidBranchMappings(rows []store.ForkSyncBranchMapping) bool {
	if len(rows) > 100 {
		return false
	}
	targets := make(map[string]bool, len(rows))
	pairs := make(map[branchPair]bool, len(rows))
	for _, row := range rows {
		strategy := Strategy(row.Strategy)
		pair := branchPair{Source: row.SourceBranch, Target: row.TargetBranch}
		if !githubx.ValidForkBranch(pair.Source) || !githubx.ValidForkBranch(pair.Target) ||
			(strategy != "" && (!strategy.Valid() || strategy == Disabled)) ||
			(row.PeriodMinutes != 0 && (row.PeriodMinutes < 5 || row.PeriodMinutes > 10080)) ||
			pairs[pair] || (row.Enabled && targets[pair.Target]) {
			return false
		}
		pairs[pair] = true
		if row.Enabled {
			targets[pair.Target] = true
		}
	}
	return true
}

func AggregateBranchMappings(state store.ForkSyncState, mappings []store.ForkSyncBranchMapping) store.ForkSyncState {
	if len(mappings) == 0 {
		return state
	}
	state.Status, state.ErrorCode, state.ErrorMessage = "skipped", "", ""
	state.ForkSHA, state.UpstreamSHA, state.PRURL, state.PRNumber = "", "", "", 0
	state.Ahead, state.Behind, state.LastCheckedAt, state.LastSyncedAt = 0, 0, nil, nil
	priority := map[string]int{"already_current": 1, "synced": 1, "ahead": 1, "behind": 2, "diverged": 2, "pending_pr": 3, "conflict": 4, "failed": 5}
	for _, mapping := range mappings {
		item := mapping.LastResult
		if !mapping.Enabled || mapping.InstallationID != state.InstallationID || item == nil {
			continue
		}
		if priority[item.Status] > priority[state.Status] {
			state.Status, state.ErrorCode, state.ErrorMessage = item.Status, item.ErrorCode, item.ErrorMessage
			state.PRNumber, state.PRURL = item.PRNumber, item.PRURL
		}
		state.Ahead += item.Ahead
		if item.Status != "synced" {
			state.Behind += item.Behind
		}
		if mapping.LastSyncedAt != nil && (state.LastSyncedAt == nil || mapping.LastSyncedAt.After(*state.LastSyncedAt)) {
			state.LastSyncedAt = mapping.LastSyncedAt
		}
		if item.FinishedAt != nil {
			if state.LastCheckedAt == nil || item.FinishedAt.After(*state.LastCheckedAt) {
				state.LastCheckedAt = item.FinishedAt
			}
			if item.Status == "synced" && (state.LastSyncedAt == nil || item.FinishedAt.After(*state.LastSyncedAt)) {
				state.LastSyncedAt = item.FinishedAt
			}
		}
	}
	return state
}

// Persist once per repository after its mapping workers finish. Updating the
// repository observation in each worker would invalidate its sibling tasks.
func (s *Service) saveBranchMetadata(ctx context.Context, task candidate, details githubx.ForkDetails) error {
	err := s.Store.WithTx(ctx, func(tx store.Store) error {
		if err := checkRepositoryObservation(ctx, tx, task); err != nil {
			return err
		}
		mappings, err := tx.ForkSyncBranchMappings().List(ctx, task.item.GitHubRepoID)
		if err != nil || len(mappings) == 0 {
			return err
		}
		state := s.observedRepository(task, details)
		s.updatePermissions(&state, true)
		_, err = tx.ForkSyncStates().UpsertObserved(ctx, state, task.observation)
		return err
	})
	if errors.Is(err, store.ErrConflict) || errors.Is(err, errNoAuthorization) || errors.Is(err, errInstallationScopeDisabled) {
		return nil
	}
	return err
}
