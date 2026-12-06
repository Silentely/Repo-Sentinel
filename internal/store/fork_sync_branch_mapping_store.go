package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncbranchmapping"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncstate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
)

type ForkSyncBranchMapping struct {
	ID             string               `json:"id"`
	InstallationID int64                `json:"installation_id"`
	GitHubRepoID   int64                `json:"github_repo_id"`
	SourceBranch   string               `json:"source_branch"`
	TargetBranch   string               `json:"target_branch"`
	Enabled        bool                 `json:"enabled"`
	Strategy       string               `json:"strategy,omitempty"`
	PeriodMinutes  int                  `json:"period_minutes,omitempty"`
	ConfigVersion  string               `json:"config_version"`
	OpenPR         *ForkSyncPullRequest `json:"open_pr,omitempty"`
	LastResult     *ForkSyncRunItem     `json:"last_result,omitempty"`
	LastSyncedAt   *time.Time           `json:"last_synced_at,omitempty"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

type ForkSyncBranchMappingStore interface {
	List(context.Context, int64) ([]ForkSyncBranchMapping, error)
	MinimumPeriod(context.Context, []int64) (int, error)
	Replace(context.Context, int64, int64, []ForkSyncBranchMapping, ...string) error
	RebindDiscovered(context.Context, int64, int64, ForkSyncObservation) error
	Snapshot(context.Context, int64) (ForkSyncMappingSnapshot, error)
	SaveResult(context.Context, ForkSyncBranchMapping, ForkSyncRunItem) error
	PullRequests(context.Context, int64) (map[int]ForkSyncPullRequest, error)
	RebindTrackedPullRequest(context.Context, ForkSyncBranchMapping, int) (ForkSyncPullRequest, bool, error)
	SavePullRequest(context.Context, int64, ForkSyncPullRequest, bool) error
	SaveConfirmedPullRequest(context.Context, int64, ForkSyncPullRequest) error
}

type ForkSyncMappingSnapshot struct {
	Mappings []ForkSyncBranchMapping `json:"mappings"`
	Revision string                  `json:"revision"`
}

func mappingRevisionKey(repoID int64) string {
	return fmt.Sprintf("fork_sync.mapping_revision.%d", repoID)
}

func (s *forkSyncBranchMappingStore) revision(ctx context.Context, repoID int64) (string, error) {
	row, err := s.store.Settings().Get(ctx, mappingRevisionKey(repoID))
	if errors.Is(err, ErrNotFound) {
		return "initial", nil
	}
	if err != nil {
		return "", err
	}
	var revision string
	err = json.Unmarshal(row.ValueJSON, &revision)
	return revision, err
}

func (s *forkSyncBranchMappingStore) Snapshot(ctx context.Context, repoID int64) (ForkSyncMappingSnapshot, error) {
	var snapshot ForkSyncMappingSnapshot
	if !s.store.inTx {
		err := s.store.WithTx(ctx, func(tx Store) error {
			var err error
			snapshot, err = tx.ForkSyncBranchMappings().Snapshot(ctx, repoID)
			return err
		})
		return snapshot, err
	}
	if err := s.lockRepository(ctx, repoID); err != nil {
		return snapshot, err
	}
	var err error
	snapshot.Revision, err = s.revision(ctx, repoID)
	if err != nil {
		return snapshot, err
	}
	snapshot.Mappings, err = s.List(ctx, repoID)
	return snapshot, err
}

func (s *forkSyncBranchMappingStore) MinimumPeriod(ctx context.Context, installationIDs []int64) (int, error) {
	if len(installationIDs) == 0 {
		return 0, nil
	}
	row, err := s.store.client.ForkSyncBranchMapping.Query().
		Where(forksyncbranchmapping.EnabledEQ(true), forksyncbranchmapping.InstallationIDIn(installationIDs...),
			forksyncbranchmapping.PeriodMinutesGTE(5)).
		Order(forksyncbranchmapping.ByPeriodMinutes()).First(ctx)
	if entclient.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, mapStoreError(err)
	}
	return row.PeriodMinutes, nil
}

type forkSyncBranchMappingStore struct{ store *storeImpl }

func (s *storeImpl) ForkSyncBranchMappings() ForkSyncBranchMappingStore {
	return &forkSyncBranchMappingStore{store: s}
}

func (s *forkSyncBranchMappingStore) List(ctx context.Context, repoID int64) ([]ForkSyncBranchMapping, error) {
	rows, err := s.store.client.ForkSyncBranchMapping.Query().
		Where(forksyncbranchmapping.GithubRepoIDEQ(repoID)).
		Order(forksyncbranchmapping.ByID()).All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]ForkSyncBranchMapping, 0, len(rows))
	for _, row := range rows {
		item := ForkSyncBranchMapping{
			ID: row.ID, InstallationID: row.InstallationID, GitHubRepoID: row.GithubRepoID,
			SourceBranch: row.SourceBranch, TargetBranch: row.TargetBranch, Enabled: row.Enabled,
			Strategy: row.Strategy, PeriodMinutes: row.PeriodMinutes, ConfigVersion: row.ConfigVersion,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			LastSyncedAt: row.LastSyncedAt,
		}
		if len(row.LastResult) > 0 {
			if err := json.Unmarshal(row.LastResult, &item.LastResult); err != nil {
				return nil, err
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *forkSyncBranchMappingStore) Replace(ctx context.Context, repoID, installationID int64, mappings []ForkSyncBranchMapping, expectedRevision ...string) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().Replace(ctx, repoID, installationID, mappings, expectedRevision...)
		})
	}
	if repoID <= 0 || installationID <= 0 || len(mappings) > 100 {
		return fmt.Errorf("invalid Fork Sync mapping configuration")
	}
	if err := s.lockRepository(ctx, repoID); err != nil {
		return err
	}
	if len(expectedRevision) > 0 {
		revision, err := s.revision(ctx, repoID)
		if err != nil {
			return err
		}
		if expectedRevision[0] != revision {
			return ErrConflict
		}
	}
	client := s.store.client.ForkSyncBranchMapping
	existing, err := s.List(ctx, repoID)
	if err != nil {
		return err
	}
	type branches struct{ source, target string }
	previous := make(map[branches]ForkSyncBranchMapping, len(existing))
	byID := make(map[string]ForkSyncBranchMapping, len(existing))
	for _, item := range existing {
		previous[branches{item.SourceBranch, item.TargetBranch}] = item
		byID[item.ID] = item
	}
	// Preserve open PRs from legacy branch snapshots before deleting or resetting them.
	prs, err := s.PullRequests(ctx, repoID)
	if err != nil {
		return err
	}
	for _, old := range existing {
		if old.LastResult == nil || old.LastResult.PRNumber <= 0 ||
			(old.LastResult.Status != "pending_pr" && old.LastResult.Status != "conflict") {
			continue
		}
		if _, tracked := prs[old.LastResult.PRNumber]; !tracked {
			if err := s.recordMappingPullRequest(ctx, old, *old.LastResult); err != nil {
				return err
			}
		}
	}
	if _, err := client.Delete().Where(forksyncbranchmapping.GithubRepoIDEQ(repoID)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	now := time.Now().UTC()
	used := make(map[string]bool, len(mappings))
	for _, item := range mappings {
		old := previous[branches{item.SourceBranch, item.TargetBranch}]
		if item.ID != "" {
			var found bool
			old, found = byID[item.ID]
			if !found || used[item.ID] || (item.ConfigVersion != "" && item.ConfigVersion != old.ConfigVersion) {
				return ErrConflict
			}
		}
		if old.ID != "" && used[old.ID] {
			return ErrConflict
		}
		used[old.ID] = old.ID != ""
		id, created, version := newID(), now, newID()
		if old.ID != "" {
			id, created = old.ID, old.CreatedAt
			if old.SourceBranch == item.SourceBranch && old.TargetBranch == item.TargetBranch &&
				old.Enabled == item.Enabled && old.Strategy == item.Strategy && old.PeriodMinutes == item.PeriodMinutes && old.InstallationID == installationID {
				version = old.ConfigVersion
			}
		}
		create := client.Create().SetID(id).SetGithubRepoID(repoID).SetInstallationID(installationID).
			SetSourceBranch(item.SourceBranch).SetTargetBranch(item.TargetBranch).SetEnabled(item.Enabled).
			SetStrategy(item.Strategy).SetPeriodMinutes(item.PeriodMinutes).SetConfigVersion(version).
			SetCreatedAt(created).SetUpdatedAt(now)
		if old.SourceBranch == item.SourceBranch && old.TargetBranch == item.TargetBranch && old.InstallationID == installationID {
			create.SetNillableLastSyncedAt(old.LastSyncedAt)
			if old.LastResult != nil {
				encoded, err := json.Marshal(old.LastResult)
				if err != nil {
					return err
				}
				create.SetLastResult(encoded)
			}
		}
		if err := create.Exec(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	if (len(existing) == 0) != (len(mappings) == 0) {
		state := s.store.client.ForkSyncState.UpdateOneID(repoID).SetUpdatedAt(now.Truncate(time.Microsecond))
		if len(mappings) == 0 {
			// Older releases persisted custom summaries in the default snapshot.
			snapshot, err := s.store.ForkSyncStates().Get(ctx, repoID)
			if err != nil {
				return err
			}
			prs, err := s.PullRequests(ctx, repoID)
			if err != nil {
				return err
			}
			if _, tracked := prs[snapshot.PRNumber]; !tracked && snapshot.PRNumber > 0 &&
				(snapshot.Status == "pending_pr" || snapshot.Status == "conflict") {
				if err := s.SavePullRequest(ctx, repoID, ForkSyncPullRequest{Number: snapshot.PRNumber, URL: snapshot.PRURL,
					InstallationID: snapshot.InstallationID, SourceBranch: snapshot.ParentDefaultBranch,
					TargetBranch: snapshot.DefaultBranch, Open: true, ObservedAt: snapshot.UpdatedAt}, false); err != nil {
					return err
				}
			}
			state.SetStatus("unchecked").SetForkSha("").SetUpstreamSha("").SetAhead(0).SetBehind(0).
				SetPrNumber(0).SetPrURL("").SetErrorCode("").SetErrorMessage("").ClearLastCheckedAt().ClearLastSyncedAt()
		}
		if err := state.Exec(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	// Persist the revision even when the replacement leaves no mapping rows.
	return s.advanceRevision(ctx, repoID)
}

func (s *forkSyncBranchMappingStore) advanceRevision(ctx context.Context, repoID int64) error {
	revision, err := json.Marshal(newID())
	if err != nil {
		return err
	}
	_, err = s.store.Settings().Upsert(ctx, SystemSetting{Key: mappingRevisionKey(repoID), ValueJSON: revision, UpdatedBy: "fork_sync"})
	return err
}

// RebindDiscovered moves mappings and their tracked PRs after discovery verifies
// the repository is granted to this installation. Historical run items retain
// the original configuration version.
func (s *forkSyncBranchMappingStore) RebindDiscovered(ctx context.Context, repoID, installationID int64, observed ForkSyncObservation) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().RebindDiscovered(ctx, repoID, installationID, observed)
		})
	}
	client := s.store.client
	// Match the lock order used by installation revocation and state observations.
	query := client.GitHubInstallation.Query().Where(githubinstallation.InstallationIDEQ(installationID))
	if s.store.driver.Dialect() == dialect.Postgres {
		query.Where(func(selector *entsql.Selector) { selector.ForUpdate() })
	}
	active, err := query.Only(ctx)
	if entclient.IsNotFound(err) {
		return ErrConflict
	}
	if err != nil {
		return mapStoreError(err)
	}
	if !installationFromEntity(active).AllowsForkSync() || !active.UpdatedAt.Equal(observed.InstallationUpdatedAt) {
		return ErrConflict
	}
	if active.AccountID <= 0 {
		return nil
	}
	if err := s.lockRepository(ctx, repoID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrConflict
		}
		return err
	}
	state, err := s.store.ForkSyncStates().Get(ctx, repoID)
	if err != nil {
		return err
	}
	if !state.Authorized || state.InstallationID != installationID || !state.UpdatedAt.Equal(observed.StateUpdatedAt) {
		return ErrConflict
	}

	var prior []int64
	err = client.GitHubInstallation.Query().Where(
		githubinstallation.AccountIDEQ(active.AccountID),
		githubinstallation.InstallationIDNEQ(installationID),
		githubinstallation.RevokedEQ(true),
	).Select(githubinstallation.FieldInstallationID).Scan(ctx, &prior)
	if err != nil || len(prior) == 0 {
		return mapStoreError(err)
	}
	rows, err := client.ForkSyncBranchMapping.Query().Where(forksyncbranchmapping.GithubRepoIDEQ(repoID),
		forksyncbranchmapping.InstallationIDIn(prior...)).All(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	if len(rows) == 0 {
		return nil
	}
	now := time.Now().UTC()
	rebound := make(map[string]*entclient.ForkSyncBranchMapping, len(rows))
	for _, row := range rows {
		if err := row.Update().SetInstallationID(installationID).SetConfigVersion(newID()).SetUpdatedAt(now).Exec(ctx); err != nil {
			return mapStoreError(err)
		}
		rebound[row.ID] = row
	}
	prs, err := s.PullRequests(ctx, repoID)
	if err != nil {
		return err
	}
	changed := false
	for number, pr := range prs {
		if previous := rebound[pr.MappingID]; previous != nil && slices.Contains(prior, pr.InstallationID) &&
			previous.SourceBranch == pr.SourceBranch && previous.TargetBranch == pr.TargetBranch && !pr.Orphaned {
			pr.InstallationID = installationID
			prs[number] = pr
			changed = true
		}
	}
	if changed {
		if err := s.savePullRequests(ctx, repoID, prs); err != nil {
			return err
		}
	}
	return s.advanceRevision(ctx, repoID)
}

func (s *forkSyncBranchMappingStore) SaveResult(ctx context.Context, mapping ForkSyncBranchMapping, item ForkSyncRunItem) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().SaveResult(ctx, mapping, item)
		})
	}
	if err := s.lockRepository(ctx, mapping.GitHubRepoID); err != nil {
		return err
	}
	if item.MappingID != mapping.ID || item.GitHubRepoID != mapping.GitHubRepoID ||
		item.SourceBranch != mapping.SourceBranch || item.TargetBranch != mapping.TargetBranch {
		return fmt.Errorf("Fork Sync result does not match its branch mapping")
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	update := s.store.client.ForkSyncBranchMapping.UpdateOneID(mapping.ID).
		Where(forksyncbranchmapping.ConfigVersionEQ(mapping.ConfigVersion)).
		SetLastResult(encoded)
	if item.Status == "synced" && item.FinishedAt != nil {
		update.SetLastSyncedAt(*item.FinishedAt)
	}
	if err := update.Exec(ctx); err != nil {
		if mapped := mapStoreError(err); !errors.Is(mapped, ErrNotFound) || item.PRNumber <= 0 {
			return mapped
		}
		// A GitHub PR can outlive the configuration that produced it.
		return s.recordMappingPullRequest(ctx, mapping, item)
	}
	if mapping.LastResult != nil && mapping.LastResult.PRNumber > 0 {
		prs, err := s.PullRequests(ctx, mapping.GitHubRepoID)
		if err != nil {
			return err
		}
		if _, tracked := prs[mapping.LastResult.PRNumber]; !tracked {
			if err := s.recordMappingPullRequest(ctx, mapping, *mapping.LastResult); err != nil {
				return err
			}
		}
	}
	return s.recordMappingPullRequest(ctx, mapping, item)
}

// Serialize replacements and observations on a stable repository row, including
// transitions through an empty mapping set. Do not alter its observation version.
func (s *forkSyncBranchMappingStore) lockRepository(ctx context.Context, repoID int64) error {
	query := s.store.client.ForkSyncState.Query().Where(forksyncstate.IDEQ(repoID))
	if s.store.driver.Dialect() == dialect.Postgres {
		query.Where(func(selector *entsql.Selector) { selector.ForUpdate() })
	}
	_, err := query.Only(ctx)
	return mapStoreError(err)
}
