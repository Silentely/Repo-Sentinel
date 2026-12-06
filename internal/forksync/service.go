package forksync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

type RunRequest struct {
	Mode          string      `json:"mode"`
	RepositoryIDs []int64     `json:"repository_ids,omitempty"`
	MappingID     string      `json:"mapping_id,omitempty"`
	Targets       []RunTarget `json:"targets,omitempty"`
}

type RunTarget struct {
	RepositoryID int64  `json:"repository_id"`
	MappingID    string `json:"mapping_id,omitempty"`
}

func (r RunRequest) Valid() bool {
	if (r.Mode != "check" && r.Mode != "sync" && r.Mode != "dry_run") || len(r.RepositoryIDs) > 1000 || len(r.Targets) > 1000 {
		return false
	}
	repos := make(map[int64]bool, len(r.RepositoryIDs))
	for _, id := range r.RepositoryIDs {
		if id <= 0 {
			return false
		}
		repos[id] = true
	}
	if r.MappingID != "" {
		_, err := ulid.ParseStrict(r.MappingID)
		return err == nil && len(r.RepositoryIDs) == 1 && len(r.Targets) == 0
	}
	seen := make(map[RunTarget]bool, len(r.Targets))
	for _, target := range r.Targets {
		if !repos[target.RepositoryID] || seen[target] {
			return false
		}
		if target.MappingID != "" {
			if _, err := ulid.ParseStrict(target.MappingID); err != nil {
				return false
			}
		}
		seen[target] = true
	}
	return true
}

func (r RunRequest) Selects(repositoryID int64, mappingID string) bool {
	if len(r.RepositoryIDs) > 0 && !slices.Contains(r.RepositoryIDs, repositoryID) {
		return false
	}
	if r.MappingID != "" {
		return mappingID == r.MappingID
	}
	if len(r.Targets) == 0 {
		return true
	}
	return slices.Contains(r.Targets, RunTarget{RepositoryID: repositoryID, MappingID: mappingID})
}

type Service struct {
	Store  store.Store
	GitHub *githubx.AppClient
	Logger *slog.Logger
}

type candidate struct {
	discoveryErr error
	observation  store.ForkSyncObservation
	inventory    githubx.InstallationRepo
	install      store.GitHubInstallation
	token        string
	policy       RepositoryPolicy
	previous     store.ForkSyncState
	item         store.ForkSyncRunItem
	mapping      store.ForkSyncBranchMapping
}

// Tick processes one queued run. The scheduler calls Tick under the fork_sync
// lease. A previously running job means its prior lease holder went away.
func (s *Service) Tick(ctx context.Context) error {
	config, err := LoadSettings(ctx, s.Store.Settings())
	if err != nil {
		return err
	}
	runs := s.Store.ForkSyncRuns()
	running, _, err := runs.List(ctx, store.ListFilter{Status: "running", Page: 1, PerPage: 1})
	if err != nil {
		return err
	}
	if len(running) > 0 {
		if err := s.finishRun(ctx, config, running[0], "interrupted"); err != nil {
			return err
		}
	}
	if _, err := runs.Prune(ctx, time.Now().Add(-time.Duration(config.RetentionDays)*24*time.Hour)); err != nil {
		return err
	}
	run, err := runs.ClaimNext(ctx)
	if errors.Is(err, store.ErrNotFound) && config.Enabled && s.GitHub.Configured() {
		recent, _, listErr := runs.List(ctx, store.ListFilter{Kind: "scheduled", Page: 1, PerPage: 1})
		if listErr != nil {
			return listErr
		}
		period, periodErr := SchedulingPeriod(ctx, s.Store, config)
		if periodErr != nil {
			return periodErr
		}
		if len(recent) == 0 || time.Since(recent[0].CreatedAt) >= period {
			if _, err := runs.Enqueue(ctx, store.ForkSyncRun{
				Trigger: "scheduled", Mode: "sync", Config: json.RawMessage("{}"),
			}); err != nil {
				return err
			}
			run, err = runs.ClaimNext(ctx)
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	started := time.Now()
	metrics.runs.Add(1)
	metrics.activeRuns.Add(1)
	defer metrics.activeRuns.Add(-1)
	defer func() { metrics.batch.observe(time.Since(started)) }()
	s.Logger.Info("fork sync run started", "run_id", run.ID, "trigger", run.Trigger, "mode", run.Mode)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(config.RunTimeoutSeconds)*time.Second)
	defer cancel()
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				current, err := runs.Get(runCtx, run.ID)
				if err == nil && (current.ClaimToken != run.ClaimToken || current.CancelRequestedAt != nil) {
					cancel()
					return
				}
			}
		}
	}()

	status, runErr := s.process(runCtx, run, config)
	runContextErr := runCtx.Err()
	cancel()
	<-watchDone
	finalCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if current, err := runs.Get(finalCtx, run.ID); err == nil && current.CancelRequestedAt != nil {
		status = "cancelled"
	} else if ctx.Err() != nil {
		status = "interrupted"
	} else if errors.Is(runContextErr, context.DeadlineExceeded) {
		status = "timed_out"
	} else if runErr != nil {
		status = "failed"
	}
	finishErr := s.finishRun(finalCtx, config, run, status)
	s.Logger.Info("fork sync run finished", "run_id", run.ID, "status", status,
		"duration_ms", time.Since(started).Milliseconds(), "error_code", errorCode(runErr))
	return errors.Join(runErr, finishErr)
}

func (s *Service) finishRun(ctx context.Context, config Settings, run store.ForkSyncRun, status string) error {
	return s.Store.WithTx(ctx, func(tx store.Store) error {
		runs := tx.ForkSyncRuns()
		if err := runs.Finish(ctx, run.ID, run.ClaimToken, status); err != nil {
			return err
		}
		finished, err := runs.Get(ctx, run.ID)
		if err != nil {
			return err
		}
		return (&Service{Store: tx}).notifySummary(ctx, config, run, finished.Status)
	})
}

func (s *Service) process(ctx context.Context, run store.ForkSyncRun, config Settings) (string, error) {
	request := RunRequest{Mode: run.Mode}
	if err := json.Unmarshal(run.Config, &request); err != nil || !request.Valid() || request.Mode != run.Mode {
		return "failed", errors.New("invalid Fork Sync run parameters")
	}
	installations, err := s.Store.Installations().List(ctx)
	if err != nil {
		return "failed", err
	}
	scheduled := run.Trigger == "scheduled"
	if scheduled && !config.Enabled && run.Mode == "sync" {
		run.Mode = "check"
	}
	candidates, failures, err := s.collect(ctx, installations, request.RepositoryIDs, config, scheduled, run.Mode)
	if err != nil {
		return "failed", err
	}
	candidates = slices.DeleteFunc(candidates, func(task candidate) bool {
		repoID := task.item.GitHubRepoID
		if task.item.MappingID == "" && errors.Is(task.discoveryErr, errBranchRebindConflict) {
			// A repository-level conflict also applies to its mapping-only targets.
			if len(request.Targets) > 0 {
				return !slices.ContainsFunc(request.Targets, func(target RunTarget) bool { return target.RepositoryID == repoID })
			}
			return len(request.RepositoryIDs) > 0 && !slices.Contains(request.RepositoryIDs, repoID)
		}
		return !request.Selects(repoID, task.item.MappingID)
	})
	s.Logger.Info("fork sync discovery finished", "run_id", run.ID, "repositories", len(candidates), "installation_failures", failures)
	if len(candidates) == 0 {
		reason := "no_eligible_forks"
		if failures > 0 {
			reason = "inventory_unavailable"
		}
		s.Logger.Info("fork sync run skipped", "run_id", run.ID, "reason", reason)
		return "skipped", nil
	}
	items := make([]store.ForkSyncRunItem, 0, len(candidates))
	for _, c := range candidates {
		items = append(items, c.item)
	}
	runs := s.Store.ForkSyncRuns()
	if len(items) > 0 {
		if err := runs.AddItems(ctx, run.ID, run.ClaimToken, items); err != nil {
			return "failed", err
		}
	}
	work := make(chan candidate)
	type observedFork struct {
		task    candidate
		details githubx.ForkDetails
	}
	observations := make(chan observedFork, len(candidates))
	writeSlot := make(chan struct{}, 1)
	var processed, failed, skipped, disabled atomic.Int64
	var wg sync.WaitGroup
	for range min(config.Workers, len(items)) {
		wg.Go(func() {
			for task := range work {
				started := time.Now()
				item, details := s.processItem(ctx, run, config, task, writeSlot)
				if task.mapping.ID != "" && details.ID > 0 && run.Mode != "dry_run" {
					observations <- observedFork{task: task, details: details}
				}
				elapsed := time.Since(started)
				metrics.repository.observe(elapsed)
				n := processed.Add(1)
				if IsUserDisabledItem(item) {
					disabled.Add(1)
				} else {
					switch item.Status {
					case "failed":
						failed.Add(1)
						metrics.failed.Add(1)
					case "skipped":
						skipped.Add(1)
					case "synced":
						metrics.synced.Add(1)
						observeLastSync(time.Now().Unix())
					case "pending_pr", "conflict":
						metrics.pendingPR.Add(1)
					}
				}
				s.Logger.Info("fork sync repository finished",
					"run_id", run.ID, "repository", item.Repository, "upstream", item.ParentFullName,
					"strategy", item.Strategy, "status", item.Status, "error_code", item.ErrorCode,
					"duration_ms", elapsed.Milliseconds(), "attempt", item.Attempts, "pr_number", item.PRNumber, "processed", n, "remaining", int64(len(items))-n)
			}
		})
	}
	for _, task := range candidates {
		select {
		case <-ctx.Done():
			close(work)
			wg.Wait()
			return "interrupted", ctx.Err()
		case work <- task:
		}
	}
	close(work)
	wg.Wait()
	close(observations)
	observed := make(map[int64]observedFork)
	for observation := range observations {
		observed[observation.task.item.GitHubRepoID] = observation
	}
	for _, observation := range observed {
		if err := s.saveBranchMetadata(ctx, observation.task, observation.details); err != nil {
			return "failed", err
		}
	}
	eligible := int64(len(items)) - disabled.Load()
	if failures > 0 || failed.Load() > 0 {
		if failed.Load() == eligible || (failures > 0 && failed.Load()+skipped.Load() == eligible) {
			return "failed", nil
		}
		return "partial_success", nil
	}
	if eligible == 0 {
		return "skipped", nil
	}
	return "completed", nil
}

func (s *Service) collect(ctx context.Context, installations []store.GitHubInstallation, ids []int64, config Settings, scheduled bool, mode string) ([]candidate, int, error) {
	selected := make(map[int64]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	states := s.Store.ForkSyncStates()
	existing := make(map[int64]store.ForkSyncState)
	for page := 1; ; page++ {
		rows, pagination, err := states.List(ctx, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return nil, 0, err
		}
		for _, row := range rows {
			existing[row.GitHubRepoID] = row
			if row.LastSyncedAt != nil {
				observeLastSync(row.LastSyncedAt.Unix())
			}
		}
		if page*pagination.PerPage >= pagination.Total || len(rows) == 0 {
			break
		}
	}
	discovered := make(map[int64]candidate)
	discoveryErrors := make(map[int64]error)
	disabledInstallations := make(map[int64]bool)
	installationVersions := make(map[int64]time.Time, len(installations))
	failures := 0
	sort.Slice(installations, func(i, j int) bool { return installations[i].InstallationID < installations[j].InstallationID })
	for _, install := range installations {
		if !install.ForkSyncEnabled {
			disabledInstallations[install.InstallationID] = true
			continue
		}
		installationVersions[install.InstallationID] = install.UpdatedAt
		if !install.AllowsForkSync() {
			continue
		}
		if err := checkForkSyncModuleScope(ctx, s.Store, install, 0, scheduled, mode); err != nil {
			if errors.Is(err, errInstallationScopeDisabled) {
				disabledInstallations[install.InstallationID] = true
				continue
			}
			return nil, failures, err
		}
		if err := waitCooldown(ctx); err != nil {
			return nil, failures, err
		}
		var token string
		var err error
		if mode == "sync" {
			token, err = s.GitHub.InstallationToken(ctx, install.InstallationID)
		} else {
			token, err = s.GitHub.ReadInstallationToken(ctx, install.InstallationID)
		}
		if err != nil || token == "" {
			err = errors.Join(errTokenUnavailable, err)
		}
		var rows map[int64]DiscoveryItem
		if err == nil {
			rows, err = discoverInventory(ctx, s.GitHub, token)
		}
		if err != nil {
			failures++
			discoveryErrors[install.InstallationID] = err
			s.Logger.Warn("fork sync installation discovery failed", "installation_id", install.InstallationID, "error_code", errorCode(err))
			continue
		}
		if len(rows) > 0 {
			err = checkInstallation(ctx, s.Store.Installations(), install)
			if errors.Is(err, errInstallationScopeDisabled) {
				disabledInstallations[install.InstallationID] = true
				continue
			}
			if err != nil && !errors.Is(err, errNoAuthorization) {
				return nil, failures, err
			}
		}
		for id, row := range rows {
			if previous, seen := discovered[id]; !seen || (previous.discoveryErr != nil && err == nil) {
				discovered[id] = candidate{
					inventory: row.Inventory, install: install, token: token, discoveryErr: err,
					observation: store.ForkSyncObservation{
						StateUpdatedAt: existing[id].UpdatedAt, InstallationUpdatedAt: install.UpdatedAt,
					},
				}
			}
		}
	}
	for id, row := range existing {
		task, listed := discovered[id]
		if !listed && disabledInstallations[row.InstallationID] {
			continue
		}
		found := listed && task.discoveryErr == nil
		updated := row
		if !found && (listed || discoveryErrors[row.InstallationID] == nil) {
			updated.Authorized, updated.Status = false, "unauthorized"
		}
		if found {
			updated.InstallationID = task.install.InstallationID
			updated.Authorized = true
			updated.FullName = task.inventory.FullName
			if task.inventory.DefaultBranch != "" {
				updated.DefaultBranch = task.inventory.DefaultBranch
			}
			updated.Archived = row.Archived || task.inventory.Archived
			updated.Disabled = row.Disabled || task.inventory.Disabled
		}
		s.updatePermissions(&updated, found)
		if updated != row {
			saved, err := states.UpsertObserved(ctx, updated, store.ForkSyncObservation{
				StateUpdatedAt: row.UpdatedAt, InstallationUpdatedAt: installationVersions[updated.InstallationID],
			})
			if err != nil && !errors.Is(err, store.ErrConflict) {
				return nil, failures, err
			}
			if found {
				if err != nil || !saved.Authorized {
					task.discoveryErr = errNoAuthorization
				} else {
					task.observation.StateUpdatedAt = saved.UpdatedAt
				}
				discovered[id] = task
			}
		}
	}

	work := make([]candidate, 0, len(discovered))
	for id, task := range discovered {
		if len(selected) > 0 && !selected[id] {
			continue
		}
		previous := existing[id]
		policy, err := LoadPolicy(ctx, s.Store.Settings(), config, id)
		if err != nil {
			return nil, failures, err
		}
		if policy.UserDisabled() || policy.Strategy == Disabled {
			continue
		}
		task.previous, task.policy = previous, policy
		task.item = store.ForkSyncRunItem{
			ID: ulid.Make().String(), GitHubRepoID: id, Repository: task.inventory.FullName,
			ParentFullName: previous.ParentFullName, Strategy: string(policy.Strategy), Status: "queued",
		}
		expanded, err := s.branchCandidates(ctx, task, scheduled)
		if err != nil {
			return nil, failures, err
		}
		work = append(work, expanded...)
	}
	for id, row := range existing {
		if len(ids) == 0 && row.Authorized &&
			(discoveryErrors[row.InstallationID] != nil || (len(installations) == 0 && !row.Archived && !row.Disabled)) {
			selected[id] = true
		}
	}
	for id := range selected {
		if _, found := discovered[id]; found {
			continue
		}
		previous := existing[id]
		if disabledInstallations[previous.InstallationID] {
			continue
		}
		err := discoveryErrors[previous.InstallationID]
		if err == nil {
			err = errNoAuthorization
			if previous.InstallationID == 0 && failures > 0 {
				err = errInventoryUnavailable
			}
		}
		policy, policyErr := LoadPolicy(ctx, s.Store.Settings(), config, id)
		if policyErr != nil {
			return nil, failures, policyErr
		}
		if policy.UserDisabled() || policy.Strategy == Disabled {
			continue
		}
		task := candidate{previous: previous, policy: policy, discoveryErr: err,
			install: store.GitHubInstallation{InstallationID: previous.InstallationID}, item: store.ForkSyncRunItem{
				ID: ulid.Make().String(), GitHubRepoID: id, Repository: previous.FullName,
				ParentFullName: previous.ParentFullName, Strategy: string(policy.Strategy), Status: "queued",
			}}
		expanded, err := s.branchCandidates(ctx, task, scheduled)
		if err != nil {
			return nil, failures, err
		}
		work = append(work, expanded...)
	}
	sort.Slice(work, func(i, j int) bool { return work[i].item.GitHubRepoID < work[j].item.GitHubRepoID })
	return work, failures, nil
}

func (s *Service) processItem(ctx context.Context, run store.ForkSyncRun, config Settings, task candidate, writeSlot chan struct{}) (store.ForkSyncRunItem, githubx.ForkDetails) {
	runs := s.Store.ForkSyncRuns()
	item := task.item
	var details githubx.ForkDetails
	if err := runs.StartItem(ctx, run.ID, run.ClaimToken, item.ID); err != nil {
		item.Status, item.ErrorCode = "failed", errorCode(err)
		return item, details
	}
	startedAt := time.Now().UTC()
	item.StartedAt, item.CreatedAt = &startedAt, run.CreatedAt

	repoCtx, cancel := context.WithTimeout(ctx, time.Duration(config.RepoTimeoutSeconds)*time.Second)
	defer cancel()
	acquired := false
	var branches branchPair
	var targetLease *branchWriteLease
	defer func() {
		if targetLease != nil {
			targetLease.release(ctx)
		}
		if acquired {
			<-writeSlot
		}
	}()
	beforeWrite := func(ctx context.Context) error {
		if targetLease != nil {
			if err := targetLease.check(ctx); err != nil {
				return err
			}
		}
		live, err := runs.Get(ctx, run.ID)
		if err != nil {
			return err
		}
		if live.ClaimToken != run.ClaimToken || live.CancelRequestedAt != nil || live.Status != "running" {
			return context.Canceled
		}
		if err := checkRepositoryObservation(ctx, s.Store, task); err != nil {
			return err
		}
		if err := checkForkSyncModuleScope(ctx, s.Store, task.install, item.GitHubRepoID, run.Trigger == "scheduled", "sync"); err != nil {
			return err
		}
		settings, err := LoadSettings(ctx, s.Store.Settings())
		if err != nil {
			return err
		}
		policy, err := LoadPolicy(ctx, s.Store.Settings(), settings, item.GitHubRepoID)
		if err != nil {
			return err
		}
		if policy.UserDisabled() || policy.Strategy == Disabled {
			return errRepositorySyncDisabled
		}
		if run.Trigger == "scheduled" && !settings.Enabled {
			return errors.New("Fork Sync write policy changed")
		}
		if err := checkBranchPolicy(ctx, s.Store, task, policy); err != nil {
			return err
		}
		return ctx.Err()
	}
	authorize := func(ctx context.Context, permission string) (string, error) {
		if !acquired {
			select {
			case writeSlot <- struct{}{}:
				acquired = true
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		if err := waitCooldown(ctx); err != nil {
			return "", err
		}
		if targetLease == nil {
			var err error
			targetLease, err = acquireBranchWriteLease(ctx, s.Store.Leases(), item.GitHubRepoID, branches.Target,
				item.ID, time.Duration(config.RepoTimeoutSeconds+30)*time.Second)
			if err != nil {
				return "", err
			}
		}
		if err := beforeWrite(ctx); err != nil {
			return "", err
		}
		token, err := s.GitHub.ForkWriteToken(ctx, task.install.InstallationID, item.GitHubRepoID, permission)
		var status *githubx.HTTPStatusError
		if errors.As(err, &status) && (status.StatusCode == 403 || status.StatusCode == 404 || status.StatusCode == 422) {
			return "", nil
		}
		return token, err
	}

	var outcome Outcome
	err := task.discoveryErr
	if err == nil {
		err = checkRepositoryObservation(repoCtx, s.Store, task)
	}
	if err == nil {
		err = checkForkSyncModuleScope(repoCtx, s.Store, task.install, item.GitHubRepoID, run.Trigger == "scheduled", run.Mode)
	}
	if err == nil {
		settings, settingsErr := LoadSettings(repoCtx, s.Store.Settings())
		if settingsErr != nil {
			err = settingsErr
		} else {
			policy, policyErr := LoadPolicy(repoCtx, s.Store.Settings(), settings, item.GitHubRepoID)
			if policyErr != nil {
				err = policyErr
			} else if policy.UserDisabled() || policy.Strategy == Disabled {
				err = errRepositorySyncDisabled
			} else {
				err = checkBranchPolicy(repoCtx, s.Store, task, policy)
			}
		}
	}
	if err == nil {
		for attempt := 1; ; attempt++ {
			item.Attempts = attempt
			started := time.Now().UTC()
			outcome = Outcome{}
			err = waitCooldown(repoCtx)
			if err == nil {
				err = checkRepositoryPolicy(repoCtx, s.Store.Settings(), item.GitHubRepoID)
			}
			if err == nil {
				details, err = detail(repoCtx, s.GitHub, task.token, task.inventory)
			}
			if err == nil {
				err = checkRepositoryPolicy(repoCtx, s.Store.Settings(), item.GitHubRepoID)
			}
			if err == nil {
				settings, settingsErr := LoadSettings(repoCtx, s.Store.Settings())
				err = settingsErr
				if err == nil {
					var livePolicy RepositoryPolicy
					livePolicy, err = LoadPolicy(repoCtx, s.Store.Settings(), settings, item.GitHubRepoID)
					if err == nil {
						err = checkBranchPolicy(repoCtx, s.Store, task, livePolicy)
					}
				}
			}
			if err == nil {
				branches = defaultBranches(details)
				if task.mapping.ID != "" {
					branches = branchPair{Source: task.mapping.SourceBranch, Target: task.mapping.TargetBranch}
				}
				item.SourceBranch, item.TargetBranch = branches.Source, branches.Target
				outcome, err = execute(repoCtx, s.GitHub, task.token, details, branches, task.policy.Strategy, run.Mode, authorize, beforeWrite,
					func(ctx context.Context, fork githubx.ForkDetails, inspection Inspection) (string, error) {
						return s.recordSyncPRIntent(ctx, task.install.InstallationID, fork, branches, inspection)
					},
					func(ctx context.Context, pr githubx.ForkSyncPullRequest, input githubx.ForkSyncPullRequestInput, inspection Inspection) error {
						return s.refreshSyncPR(ctx, task.install.InstallationID, task.token, details, inspection, pr, input, authorize, beforeWrite)
					})
			}
			if errorCode(err) == "github_rate_limited" {
				metrics.rateLimits.Add(1)
			}
			result, code := outcome.Result, outcome.Permission
			if err != nil {
				result, code = "failed", errorCode(err)
				if errors.Is(err, context.Canceled) {
					result = "cancelled"
				}
			}
			finished := time.Now().UTC()
			item.AttemptHistory = append(item.AttemptHistory, store.ForkSyncAttempt{
				Number: attempt, StartedAt: started, FinishedAt: finished,
				DurationMS: finished.Sub(started).Milliseconds(), Result: result, ErrorCode: code,
			})
			if err == nil || attempt > config.MaxRetries || !retryableRead(err) || acquired {
				break
			}
			if historyErr := runs.SaveAttempts(repoCtx, run.ID, run.ClaimToken, item); historyErr != nil {
				err = historyErr
				break
			}
			metrics.retries.Add(1)
			seconds := min(config.RetryBaseSeconds*(1<<(attempt-1)), config.RetryMaxSeconds)
			delay := time.Second*time.Duration(seconds) + time.Duration(rand.IntN(500))*time.Millisecond
			s.Logger.Warn("fork sync retrying read", "run_id", run.ID, "repository", item.Repository,
				"attempt", attempt, "error_code", errorCode(err), "delay_ms", delay.Milliseconds())
			if err = wait(repoCtx, delay); err != nil {
				break
			}
		}
	}

	item.Status, item.ForkSHA, item.UpstreamSHA, item.AfterSHA = outcome.Result, outcome.ForkSHA, outcome.ParentSHA, outcome.AfterSHA
	item.Ahead, item.Behind, item.PRNumber, item.PRURL = outcome.Ahead, outcome.Behind, outcome.PRNumber, outcome.PRURL
	if details.ID > 0 {
		item.Repository = details.FullName
		if details.Parent != nil {
			item.ParentFullName = details.Parent.FullName
		}
	}
	if err != nil {
		item.Status, item.ErrorCode, item.ErrorMessage = "failed", errorCode(err), errorMessage(err)
		if errors.Is(err, context.Canceled) {
			item.Status = "cancelled"
		} else if errors.Is(err, errRepositorySyncDisabled) {
			item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "user_disabled", ""
		} else if errors.Is(err, errInstallationScopeDisabled) {
			item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "installation_scope_disabled", ""
		} else if errors.Is(err, errBranchRebindConflict) {
			item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "branch_mapping_rebind_conflict", "安装授权或仓库状态已变更，本批跳过分支映射重绑。"
		} else if errors.Is(err, errBranchPolicyChanged) {
			item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "branch_mapping_changed", ""
		} else if errors.Is(err, errBranchWriteBusy) {
			item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "target_branch_busy", ""
		}
	} else if outcome.Permission != "" {
		item.ErrorCode, item.ErrorMessage = outcome.Permission, "在 GitHub 批准安装所需的写权限。"
		if outcome.Permission == pullRequestsReadRequired {
			item.ErrorMessage = "无法读取同步 PR，关联 PR 待确认。请检查 GitHub App 的 Pull requests 读权限及仓库访问范围。"
		}
	}
	if err == nil && run.Mode != "dry_run" && branches.Target != "" {
		if err := s.reconcileTrackedPullRequests(repoCtx, task, branches, item); err != nil {
			s.Logger.Debug("fork sync PR lifecycle read unavailable", "repository_id", item.GitHubRepoID, "error_code", errorCode(err))
		}
	}
	finalCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	finished := time.Now().UTC()
	item.RunID, item.FinishedAt = run.ID, &finished
	item.UpdatedAt = finished
	if outcome.PRCreated && item.PRNumber > 0 {
		observed := item.AttemptHistory[len(item.AttemptHistory)-1].StartedAt.Truncate(time.Second)
		if err := s.Store.ForkSyncBranchMappings().SaveConfirmedPullRequest(finalCtx, item.GitHubRepoID, store.ForkSyncPullRequest{
			Number: item.PRNumber, URL: item.PRURL, InstallationID: task.install.InstallationID, MappingID: task.mapping.ID,
			SourceBranch: item.SourceBranch, TargetBranch: item.TargetBranch, Open: true, ObservedAt: observed,
		}); err != nil {
			s.Logger.Error("persist confirmed Fork Sync PR failed", "repository_id", item.GitHubRepoID, "pr_number", item.PRNumber, "error", err)
			item.ErrorCode, item.ErrorMessage = "persist_pull_request_failed", "GitHub 已确认创建 PR，本地 PR 状态记录失败。"
		}
	}
	finishErr := s.Store.WithTx(finalCtx, func(tx store.Store) error {
		if errors.Is(task.discoveryErr, errBranchRebindConflict) {
			return tx.ForkSyncRuns().FinishItem(finalCtx, run.ID, run.ClaimToken, item)
		}
		if item.Status == "failed" && !acquired && errors.Is(checkRepositoryPolicy(finalCtx, tx.Settings(), item.GitHubRepoID), errRepositorySyncDisabled) {
			item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "user_disabled", ""
		}
		if item.Status != "synced" && !outcome.PRCreated {
			settings, err := LoadSettings(finalCtx, tx.Settings())
			if err != nil {
				return err
			}
			policy, err := LoadPolicy(finalCtx, tx.Settings(), settings, item.GitHubRepoID)
			if err != nil {
				return err
			}
			if err := checkBranchPolicy(finalCtx, tx, task, policy); errors.Is(err, errBranchPolicyChanged) {
				item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "branch_mapping_changed", ""
			} else if errors.Is(err, errRepositorySyncDisabled) {
				item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "user_disabled", ""
			} else if err != nil {
				return err
			}
		}
		if IsUserDisabledItem(item) || (item.Status == "skipped" && (item.ErrorCode == "branch_mapping_changed" || item.ErrorCode == "target_branch_busy")) {
			return tx.ForkSyncRuns().FinishItem(finalCtx, run.ID, run.ClaimToken, item)
		}
		if task.token != "" && item.Status != "cancelled" {
			authErr := checkRepositoryObservation(finalCtx, tx, task)
			if authErr == nil && run.Mode != "dry_run" && item.ErrorCode != "user_disabled" {
				if task.mapping.ID == "" {
					authErr = s.saveState(finalCtx, tx.ForkSyncStates(), task, details, item)
					if authErr == nil {
						authErr = recordDefaultPullRequests(finalCtx, tx, task, item)
					}
				} else {
					authErr = tx.ForkSyncBranchMappings().SaveResult(finalCtx, task.mapping, item)
					if errors.Is(authErr, store.ErrNotFound) {
						authErr = nil
					}
				}
			}
			if errors.Is(authErr, errInstallationChanged) {
				if err := downgradeRepositoryObservation(finalCtx, tx.ForkSyncStates(), task); err != nil {
					return err
				}
			}
			if outcome.PRCreated && authErr == errNoAuthorization {
				current, err := tx.ForkSyncStates().Get(finalCtx, item.GitHubRepoID)
				if err == nil && current.InstallationID == task.install.InstallationID && current.Authorized && !current.Archived && !current.Disabled {
					// A mode switch invalidates the snapshot, while the confirmed PR remains valid.
					return tx.ForkSyncRuns().FinishItem(finalCtx, run.ID, run.ClaimToken, item)
				}
			}
			if errors.Is(authErr, errNoAuthorization) {
				if item.Status == "synced" || outcome.PRCreated {
					item.ErrorCode, item.ErrorMessage = "authorization_changed_after_write", "GitHub 已确认写入，随后安装授权发生变更。"
				} else {
					item.Status, item.ErrorCode, item.ErrorMessage = "failed", errorCode(authErr), errorMessage(authErr)
				}
			} else if errors.Is(authErr, errInstallationScopeDisabled) {
				if item.Status != "synced" && item.PRNumber == 0 {
					item.Status, item.ErrorCode, item.ErrorMessage = "skipped", "installation_scope_disabled", ""
				}
			} else if authErr != nil {
				return authErr
			}
		}
		return tx.ForkSyncRuns().FinishItem(finalCtx, run.ID, run.ClaimToken, item)
	})
	if finishErr != nil {
		item.Status, item.ErrorCode = "failed", "persist_item_failed"
		return item, details
	}
	if item.Status != "skipped" {
		previous := task.previous
		if task.mapping.ID != "" {
			previous.Status = ""
			if task.mapping.LastResult != nil {
				previous.Status = task.mapping.LastResult.Status
			}
		}
		if err := s.notifyItem(finalCtx, config, run, previous, item, outcome.PRCreated); err != nil {
			s.Logger.Warn("fork sync notification enqueue failed", "run_id", run.ID, "repository", item.Repository)
		}
	}
	return item, details
}

var errRepositorySyncDisabled = errors.New("Fork Sync repository disabled by administrator")

func IsUserDisabledItem(item store.ForkSyncRunItem) bool {
	return item.Status == "skipped" && item.ErrorCode == "user_disabled"
}

func checkRepositoryPolicy(ctx context.Context, settings store.SettingsStore, id int64) error {
	config, err := LoadSettings(ctx, settings)
	if err != nil {
		return err
	}
	policy, err := LoadPolicy(ctx, settings, config, id)
	if err == nil && (policy.UserDisabled() || policy.Strategy == Disabled) {
		return errRepositorySyncDisabled
	}
	return err
}

func (s *Service) saveState(ctx context.Context, states store.ForkSyncStateStore, task candidate, details githubx.ForkDetails, item store.ForkSyncRunItem) error {
	state := s.observedRepository(task, details)
	now := time.Now().UTC()
	state.LastCheckedAt = &now
	state.Status, state.ErrorCode, state.ErrorMessage = item.Status, item.ErrorCode, item.ErrorMessage
	if item.ForkSHA != "" {
		state.ForkSHA, state.UpstreamSHA, state.Ahead, state.Behind = item.ForkSHA, item.UpstreamSHA, item.Ahead, item.Behind
	}
	if item.Status == "synced" {
		state.ForkSHA, state.Behind, state.LastSyncedAt = item.AfterSHA, 0, &now
	}
	if item.PRNumber > 0 || item.Status == "synced" || item.Status == "already_current" || item.Status == "ahead" || item.ErrorCode == pullRequestsReadRequired {
		state.PRNumber, state.PRURL = item.PRNumber, item.PRURL
	}
	s.updatePermissions(&state, true)
	saved, err := states.UpsertObserved(ctx, state, task.observation)
	if errors.Is(err, store.ErrConflict) || (err == nil && !saved.Authorized) {
		return errNoAuthorization
	}
	return err
}

func (s *Service) observedRepository(task candidate, details githubx.ForkDetails) store.ForkSyncState {
	state := task.previous
	state.GitHubRepoID = task.item.GitHubRepoID
	state.InstallationID = task.install.InstallationID
	state.Authorized = true
	state.FullName, state.DefaultBranch = task.inventory.FullName, task.inventory.DefaultBranch
	state.Archived = state.Archived || task.inventory.Archived
	state.Disabled = state.Disabled || task.inventory.Disabled
	if details.ID > 0 {
		state.FullName, state.DefaultBranch, state.Visibility = details.FullName, details.DefaultBranch, details.Visibility
		state.Archived, state.Disabled = details.Archived, details.Disabled
		state.ParentRepoID, state.ParentFullName, state.ParentDefaultBranch = 0, "", ""
		if details.Parent != nil {
			state.ParentRepoID, state.ParentFullName, state.ParentDefaultBranch = details.Parent.ID, details.Parent.FullName, details.Parent.DefaultBranch
		}
		state.SourceRepoID, state.SourceFullName, state.SourceDefaultBranch = 0, "", ""
		if details.Source != nil {
			state.SourceRepoID, state.SourceFullName, state.SourceDefaultBranch = details.Source.ID, details.Source.FullName, details.Source.DefaultBranch
		}
	}
	return state
}

// Clear permissions only on the snapshot this item observed. A newer binding wins.
func downgradeRepositoryObservation(ctx context.Context, states store.ForkSyncStateStore, task candidate) error {
	state, err := states.Get(ctx, task.item.GitHubRepoID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if state.InstallationID != task.install.InstallationID || !state.UpdatedAt.Equal(task.observation.StateUpdatedAt) || !state.Authorized {
		return nil
	}
	state.Authorized, state.Status = false, "unauthorized"
	_, err = states.UpsertObserved(ctx, state, task.observation)
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

// Revalidate the local scope before processing, any GitHub write, and at item completion.
func checkRepositoryObservation(ctx context.Context, data store.Store, task candidate) error {
	current, err := data.Installations().GetByInstallationID(ctx, task.install.InstallationID)
	if err = checkInstallationIdentity(current, err, task.install); err != nil {
		return err
	}
	state, err := data.ForkSyncStates().Get(ctx, task.item.GitHubRepoID)
	if errors.Is(err, store.ErrNotFound) {
		if !task.observation.StateUpdatedAt.IsZero() {
			return errNoAuthorization
		}
		return nil
	}
	if err != nil {
		return err
	}
	if state.InstallationID != task.install.InstallationID || !state.UpdatedAt.Equal(task.observation.StateUpdatedAt) {
		return errNoAuthorization
	}
	return nil
}

func checkInstallation(ctx context.Context, installations store.InstallationStore, expected store.GitHubInstallation) error {
	current, err := installations.GetByInstallationID(ctx, expected.InstallationID)
	return checkInstallationIdentity(current, err, expected)
}

func checkForkSyncModuleScope(ctx context.Context, data store.Store, install store.GitHubInstallation, githubRepoID int64, scheduled bool, mode string) error {
	var (
		scope store.ResolvedModuleScope
		err   error
	)
	if githubRepoID > 0 {
		repo, repoErr := data.Repositories().GetByGitHubRepoID(ctx, githubRepoID)
		if repoErr == nil && repo.Type == store.RepositoryTypeInstallation && repo.InstallationID != nil && strings.TrimSpace(*repo.InstallationID) != "" {
			scope, err = store.ResolveRepositoryModuleScope(ctx, data, repo, store.ModuleForkSync)
		} else if repoErr == nil || errors.Is(repoErr, store.ErrNotFound) {
			scope, err = store.ResolveAccountModuleScope(ctx, data, install, store.ModuleForkSync)
		} else {
			return repoErr
		}
	} else {
		scope, err = store.ResolveAccountModuleScope(ctx, data, install, store.ModuleForkSync)
	}
	if err != nil {
		return err
	}
	if !scope.Authorized || !scope.Allowed {
		return errInstallationScopeDisabled
	}
	if scheduled && !scope.AutoEnabled {
		return errInstallationScopeDisabled
	}
	if !scheduled && mode != "sync" && !scope.ManualReadAllowed {
		return errInstallationScopeDisabled
	}
	if mode == "sync" && !scope.WriteAllowed {
		return errInstallationScopeDisabled
	}
	return nil
}

func checkInstallationIdentity(current store.GitHubInstallation, err error, expected store.GitHubInstallation) error {
	if err == nil && !current.ForkSyncEnabled {
		return errInstallationScopeDisabled
	}
	if errors.Is(err, store.ErrNotFound) || (err == nil && (current.ID != expected.ID || current.Suspended == "true" || !current.UpdatedAt.Equal(expected.UpdatedAt))) {
		return errInstallationChanged
	}
	return err
}

var errNoAuthorization = errors.New("repository not present in an authorized installation")
var errInstallationScopeDisabled = errors.New("installation Fork Sync scope disabled")
var errInstallationChanged = fmt.Errorf("installation changed: %w", errNoAuthorization)
var errTokenUnavailable = errors.New("installation token unavailable")
var errInventoryUnavailable = errors.New("installation inventory unavailable")

// Clear grants when the repository is unavailable or the current inventory was not verified.
func (s *Service) updatePermissions(state *store.ForkSyncState, verified bool) {
	grants := func(permission string) (bool, bool) {
		if !verified || !state.Authorized || state.Archived || state.Disabled {
			return false, false
		}
		return forkPermission(s.GitHub.CachedInstallationPermission(state.InstallationID, permission))
	}
	state.ContentsRead, state.ContentsWrite = grants("contents")
	state.PullRequestsRead, state.PullRequestsWrite = grants("pull_requests")
	state.WorkflowsRead, state.WorkflowsWrite = grants("workflows")
}

func forkPermission(level string) (read, write bool) {
	return level == "read" || level == "write", level == "write"
}

func errorCode(err error) string {
	if err == nil {
		return ""
	}
	var status *githubx.HTTPStatusError
	var rate *githubx.RateLimitError
	var branch *branchReadError
	var transport net.Error
	if errors.As(err, &branch) && errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
		if branch.source {
			return "source_branch_not_found"
		}
		return "target_branch_not_found"
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, errHeadsChanged):
		return "heads_changed"
	case errors.Is(err, errUpstreamUnavailable):
		return "upstream_unavailable"
	case errors.Is(err, errBranchPolicyChanged):
		return "branch_mapping_changed"
	case errors.Is(err, errNoAuthorization):
		return "repository_not_authorized"
	case errors.Is(err, errTokenUnavailable):
		return "token_unavailable"
	case errors.Is(err, errInventoryUnavailable):
		return "inventory_unavailable"
	case errors.As(err, &rate):
		return "github_rate_limited"
	case errors.As(err, &status):
		return fmt.Sprintf("github_http_%d", status.StatusCode)
	case errors.As(err, &transport):
		return "github_network_error"
	default:
		return "fork_sync_failed"
	}
}

func errorMessage(err error) string {
	var branch *branchReadError
	if errors.As(err, &branch) {
		if branch.source {
			return fmt.Sprintf("无法读取上游源分支 %q，请检查分支是否存在及 GitHub App 的访问权限。", branch.branch)
		}
		return fmt.Sprintf("无法读取 Fork 目标分支 %q，请检查分支是否存在及 GitHub App 的访问权限。", branch.branch)
	}
	switch errorCode(err) {
	case "token_unavailable":
		return "当前没有可用的 GitHub 安装令牌，无法检查仓库。"
	case "inventory_unavailable":
		return "安装清单不可用，无法确认所选仓库是否为已授权的 Fork。"
	case "github_http_403", "github_http_404", "github_http_410":
		return "GitHub 拒绝访问，仓库、分支或安装授权可能已变更。"
	case "repository_not_authorized":
		return "未在已授权的安装仓库中找到所选仓库。"
	case "heads_changed":
		return "上游或 Fork 分支在检查后发生变更。"
	case "github_network_error", "timeout", "upstream_unavailable":
		return "无法读取上游或完成 GitHub 比较，请检查仓库访问与网络连接。"
	default:
		return errorCode(err)
	}
}

func retryableRead(err error) bool {
	var status *githubx.HTTPStatusError
	var rate *githubx.RateLimitError
	var transport net.Error
	return errors.As(err, &rate) || (errors.As(err, &status) && status.StatusCode >= http.StatusInternalServerError) ||
		(errors.As(err, &transport) && !errors.Is(err, context.DeadlineExceeded))
}

func waitCooldown(ctx context.Context) error {
	if cooling, delay := githubx.GlobalCoordinator().IsCoolingDown(); cooling {
		return wait(ctx, delay)
	}
	return ctx.Err()
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}
