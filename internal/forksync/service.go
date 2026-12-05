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
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

type RunRequest struct {
	Mode          string  `json:"mode"`
	RepositoryIDs []int64 `json:"repository_ids,omitempty"`
}

func (r RunRequest) Valid() bool {
	if (r.Mode != "check" && r.Mode != "sync" && r.Mode != "dry_run") || len(r.RepositoryIDs) > 1000 {
		return false
	}
	for _, id := range r.RepositoryIDs {
		if id <= 0 {
			return false
		}
	}
	return true
}

type Service struct {
	Store  store.Store
	GitHub *githubx.AppClient
	Logger *slog.Logger
}

type candidate struct {
	tokenUnavailable bool
	inventory        githubx.InstallationRepo
	install          store.GitHubInstallation
	token            string
	policy           RepositoryPolicy
	previous         store.ForkSyncState
	item             store.ForkSyncRunItem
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
		if len(recent) == 0 || time.Since(recent[0].CreatedAt) >= time.Duration(config.PeriodMinutes)*time.Minute {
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
	if !s.GitHub.Configured() || len(installations) == 0 {
		return "failed", errors.New("GitHub App has no installation available")
	}
	candidates, failures, err := s.collect(ctx, installations, request.RepositoryIDs, config, run.Trigger == "scheduled", run.Mode)
	if err != nil {
		return "failed", err
	}
	s.Logger.Info("fork sync discovery finished", "run_id", run.ID, "repositories", len(candidates), "installation_failures", failures)
	if len(candidates) == 0 && failures > 0 {
		return "failed", errors.New("installation discovery failed")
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
	writeSlot := make(chan struct{}, 1)
	var processed, failed atomic.Int64
	var wg sync.WaitGroup
	for range min(config.Workers, len(items)) {
		wg.Go(func() {
			for task := range work {
				started := time.Now()
				item := s.processItem(ctx, run, config, task, writeSlot)
				elapsed := time.Since(started)
				metrics.repository.observe(elapsed)
				n := processed.Add(1)
				switch item.Status {
				case "failed":
					failed.Add(1)
					metrics.failed.Add(1)
				case "synced":
					metrics.synced.Add(1)
					observeLastSync(time.Now().Unix())
				case "pending_pr", "conflict":
					metrics.pendingPR.Add(1)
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
	if failures > 0 || failed.Load() > 0 {
		if failed.Load() == int64(len(items)) {
			return "failed", nil
		}
		return "partial_success", nil
	}
	return "completed", nil
}

func (s *Service) collect(ctx context.Context, installations []store.GitHubInstallation, ids []int64, config Settings, scheduled bool, mode string) ([]candidate, int, error) {
	selected := make(map[int64]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	states := s.Store.ForkSyncStates()
	discovered := make(map[int64]candidate)
	uncertain := make(map[int64]bool)
	missingToken := make(map[int64]bool)
	failures := 0
	sort.Slice(installations, func(i, j int) bool { return installations[i].InstallationID < installations[j].InstallationID })
	for _, install := range installations {
		if install.Suspended == "true" {
			continue
		}
		if err := waitCooldown(ctx); err != nil {
			return nil, failures, err
		}
		token := s.GitHub.CachedReadInstallationToken(install.InstallationID)
		var err error
		if mode != "dry_run" && mode != "check" && token == "" {
			token, err = s.GitHub.InstallationToken(ctx, install.InstallationID)
		}
		if token == "" && err == nil {
			missingToken[install.InstallationID] = true
			err = errTokenUnavailable
		}
		var rows map[int64]DiscoveryItem
		if err == nil {
			rows, err = discoverInventory(ctx, s.GitHub, token)
		}
		if err != nil {
			failures++
			uncertain[install.InstallationID] = true
			s.Logger.Warn("fork sync installation discovery failed", "installation_id", install.InstallationID, "error_code", errorCode(err))
			continue
		}
		for id, row := range rows {
			if _, seen := discovered[id]; !seen {
				discovered[id] = candidate{inventory: row.Inventory, install: install, token: token}
			}
		}
	}
	existing := make(map[int64]store.ForkSyncState)
	for page := 1; ; page++ {
		rows, pagination, err := states.List(ctx, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return nil, failures, err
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
	for id, row := range existing {
		task, found := discovered[id]
		if row.Authorized && !found && !uncertain[row.InstallationID] {
			row.Authorized, row.Status = false, "unauthorized"
			if _, err := states.Upsert(ctx, row); err != nil {
				return nil, failures, err
			}
		}
		if found && task.inventory.Archived && !row.Archived {
			row.Archived = true
			if _, err := states.Upsert(ctx, row); err != nil {
				return nil, failures, err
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
		if scheduled && previous.LastCheckedAt != nil && previous.Authorized &&
			time.Since(*previous.LastCheckedAt) < time.Duration(policy.PeriodMinutes)*time.Minute {
			continue
		}
		task.previous, task.policy = previous, policy
		task.item = store.ForkSyncRunItem{
			ID: ulid.Make().String(), GitHubRepoID: id, Repository: task.inventory.FullName,
			ParentFullName: previous.ParentFullName, Strategy: string(policy.Strategy), Status: "queued",
		}
		work = append(work, task)
	}
	for id, row := range existing {
		if row.Authorized && missingToken[row.InstallationID] && len(ids) == 0 {
			selected[id] = true
		}
	}
	if len(missingToken) > 0 {
		installationIDs := make(map[string]int64)
		for _, install := range installations {
			if missingToken[install.InstallationID] {
				installationIDs[install.ID] = install.InstallationID
			}
		}
		for page := 1; ; page++ {
			repos, meta, err := s.Store.Repositories().List(ctx, store.ListFilter{Page: page, PerPage: 100, IncludeArchivedRepos: true})
			if err != nil {
				return nil, failures, err
			}
			for _, repo := range repos {
				if repo.Type != store.RepositoryTypeInstallation || repo.InstallationID == nil || repo.GitHubRepoID == nil {
					continue
				}
				id, installationID := *repo.GitHubRepoID, installationIDs[*repo.InstallationID]
				if installationID == 0 || (len(ids) > 0 && !selected[id]) {
					continue
				}
				if _, exists := existing[id]; !exists {
					existing[id] = store.ForkSyncState{InstallationID: installationID, FullName: repo.FullName}
					selected[id] = true
				}
			}
			if page*meta.PerPage >= meta.Total || len(repos) == 0 {
				break
			}
		}
	}
	for id := range selected {
		if _, found := discovered[id]; found {
			continue
		}
		previous := existing[id]
		work = append(work, candidate{previous: previous, tokenUnavailable: missingToken[previous.InstallationID] || (previous.InstallationID == 0 && len(missingToken) > 0), item: store.ForkSyncRunItem{
			ID: ulid.Make().String(), GitHubRepoID: id, Repository: previous.FullName,
			ParentFullName: previous.ParentFullName, Strategy: string(Monitor), Status: "queued",
		}})
	}
	sort.Slice(work, func(i, j int) bool { return work[i].item.GitHubRepoID < work[j].item.GitHubRepoID })
	return work, failures, nil
}

func (s *Service) processItem(ctx context.Context, run store.ForkSyncRun, config Settings, task candidate, writeSlot chan struct{}) store.ForkSyncRunItem {
	runs := s.Store.ForkSyncRuns()
	item := task.item
	if err := runs.StartItem(ctx, run.ID, run.ClaimToken, item.ID); err != nil {
		item.Status, item.ErrorCode = "failed", errorCode(err)
		return item
	}

	repoCtx, cancel := context.WithTimeout(ctx, time.Duration(config.RepoTimeoutSeconds)*time.Second)
	defer cancel()
	acquired := false
	defer func() {
		if acquired {
			<-writeSlot
		}
	}()
	beforeWrite := func(ctx context.Context) error {
		live, err := runs.Get(ctx, run.ID)
		if err != nil {
			return err
		}
		if live.ClaimToken != run.ClaimToken || live.CancelRequestedAt != nil || live.Status != "running" {
			return context.Canceled
		}
		settings, err := LoadSettings(ctx, s.Store.Settings())
		if err != nil {
			return err
		}
		policy, err := LoadPolicy(ctx, s.Store.Settings(), settings, item.GitHubRepoID)
		if err != nil {
			return err
		}
		if (run.Trigger == "scheduled" && !settings.Enabled) || policy.Strategy != task.policy.Strategy {
			return errors.New("Fork Sync write policy changed")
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
	var details githubx.ForkDetails
	var err error
	if task.token == "" {
		err = errNoAuthorization
		if task.tokenUnavailable {
			err = errTokenUnavailable
		}
	}
	mode := run.Mode
	if run.Trigger == "scheduled" && !config.Enabled && mode == "sync" {
		mode = "check"
	}
	if err == nil {
		for attempt := 1; ; attempt++ {
			item.Attempts = attempt
			started := time.Now().UTC()
			outcome = Outcome{}
			err = waitCooldown(repoCtx)
			if err == nil {
				details, err = detail(repoCtx, s.GitHub, task.token, task.inventory)
			}
			if err == nil {
				outcome, err = execute(repoCtx, s.GitHub, task.token, details, task.policy.Strategy, mode, authorize, beforeWrite,
					func(ctx context.Context, fork githubx.ForkDetails, inspection Inspection) (string, error) {
						return s.recordSyncPRIntent(ctx, task.install.InstallationID, fork, inspection)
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
		}
		if errors.Is(err, errTokenUnavailable) {
			item.Status = "skipped"
		}
	} else if outcome.Permission != "" {
		item.ErrorCode, item.ErrorMessage = outcome.Permission, "在 GitHub 批准安装所需的写权限。"
	}
	finalCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	finishErr := s.Store.WithTx(finalCtx, func(tx store.Store) error {
		if err := tx.ForkSyncRuns().FinishItem(finalCtx, run.ID, run.ClaimToken, item); err != nil {
			return err
		}
		if task.token == "" || run.Mode == "dry_run" || item.Status == "cancelled" {
			return nil
		}
		return s.saveState(finalCtx, tx.ForkSyncStates(), task, details, item)
	})
	if finishErr != nil {
		item.Status, item.ErrorCode = "failed", "persist_item_failed"
		return item
	}
	if err := s.notifyItem(finalCtx, config, run, task.previous, item, outcome.PRCreated); err != nil {
		s.Logger.Warn("fork sync notification enqueue failed", "run_id", run.ID, "repository", item.Repository)
	}
	return item
}

func (s *Service) saveState(ctx context.Context, states store.ForkSyncStateStore, task candidate, details githubx.ForkDetails, item store.ForkSyncRunItem) error {
	state := task.previous
	state.GitHubRepoID = item.GitHubRepoID
	state.InstallationID = task.install.InstallationID
	state.Authorized = true
	state.ContentsRead, state.ContentsWrite = forkPermission(s.GitHub.CachedInstallationPermission(state.InstallationID, "contents"))
	state.PullRequestsRead, state.PullRequestsWrite = forkPermission(s.GitHub.CachedInstallationPermission(state.InstallationID, "pull_requests"))
	state.WorkflowsRead, state.WorkflowsWrite = forkPermission(s.GitHub.CachedInstallationPermission(state.InstallationID, "workflows"))
	state.FullName, state.DefaultBranch = task.inventory.FullName, task.inventory.DefaultBranch
	state.Archived = state.Archived || task.inventory.Archived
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
	now := time.Now().UTC()
	state.LastCheckedAt = &now
	state.Status = item.Status
	if item.ForkSHA != "" {
		state.ForkSHA, state.UpstreamSHA, state.Ahead, state.Behind = item.ForkSHA, item.UpstreamSHA, item.Ahead, item.Behind
	}
	if item.Status == "synced" {
		state.ForkSHA, state.Behind, state.LastSyncedAt = item.AfterSHA, 0, &now
	}
	if item.PRNumber > 0 || item.Status == "synced" || item.Status == "already_current" || item.Status == "ahead" {
		state.PRNumber, state.PRURL = item.PRNumber, item.PRURL
	}
	_, err := states.Upsert(ctx, state)
	return err
}

var errNoAuthorization = errors.New("repository not present in an authorized installation")
var errTokenUnavailable = errors.New("no cached installation token")

func forkPermission(level string) (read, write bool) {
	return level == "read" || level == "write", level == "write"
}

func errorCode(err error) string {
	if err == nil {
		return ""
	}
	var status *githubx.HTTPStatusError
	var rate *githubx.RateLimitError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, errHeadsChanged):
		return "heads_changed"
	case errors.Is(err, errNoAuthorization):
		return "repository_not_authorized"
	case errors.Is(err, errTokenUnavailable):
		return "token_unavailable"
	case errors.As(err, &rate):
		return "github_rate_limited"
	case errors.As(err, &status):
		return fmt.Sprintf("github_http_%d", status.StatusCode)
	default:
		return "fork_sync_failed"
	}
}

func errorMessage(err error) string {
	switch errorCode(err) {
	case "token_unavailable":
		return "当前没有可用的缓存安装令牌，已跳过只读检查。"
	case "github_http_403", "github_http_404":
		return "GitHub 拒绝访问，仓库、分支或安装授权可能已变更。"
	case "repository_not_authorized":
		return "未在已授权的安装仓库中找到所选仓库。"
	case "heads_changed":
		return "上游或 Fork 分支在检查后发生变更。"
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
