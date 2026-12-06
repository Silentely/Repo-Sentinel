package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"

	"github.com/Silentely/Repo-Sentinel/internal/forksync"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func (s *server) forkSyncRoutes(r chi.Router) {
	r.Get("/overview", s.getForkSyncOverview)
	r.Get("/settings", s.getForkSyncSettings)
	r.Get("/repositories", s.listForkSyncRepositories)
	r.Get("/repositories/{repoID}/mappings", s.getForkSyncMappings)
	r.Get("/repositories/{repoID}/branches", s.listForkSyncBranches)
	r.Get("/repositories/{repoID}/mappings/{mappingID}/history", s.getForkSyncMappingHistory)
	r.Get("/runs", s.listForkSyncRuns)
	r.Get("/runs/{id}", s.getForkSyncRun)
	r.Group(func(r chi.Router) {
		r.Use(s.forkSyncAdminSession, s.csrfMiddleware)
		r.Put("/settings", s.putForkSyncSettings)
		r.Put("/repositories/policy", s.putForkSyncPolicy)
		r.Put("/repositories/{repoID}/mappings", s.putForkSyncMappings)
		r.Put("/repositories/disable", s.setForkSyncRepositoriesDisabled)
		r.Put("/repositories/restore", s.setForkSyncRepositoriesRestored)
		r.Post("/runs", s.enqueueForkSyncRun)
		r.Post("/runs/{id}/cancel", s.cancelForkSyncRun)
		r.Post("/runs/{id}/retry", s.retryForkSyncRun)
	})
}

func (s *server) forkSyncAdminSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if session, ok := sessionFromContext(r.Context()); !ok || session.AdminID == "" {
			s.writeAPIError(w, r, http.StatusForbidden, errorCodeForbidden, nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) forkSyncAudit(r *http.Request, tx store.Store, action, target string, metadata json.RawMessage) error {
	session, _ := sessionFromContext(r.Context())
	_, err := tx.Audits().Append(r.Context(), store.AuditLog{
		ID: ulid.Make().String(), Action: "fork_sync." + action, ActorType: "admin", ActorID: session.AdminID,
		TargetType: "fork_sync", TargetID: target, IPAddress: remoteIPFromContext(r.Context()), MetadataJSON: metadata,
	})
	return err
}

func (s *server) getForkSyncSettings(w http.ResponseWriter, r *http.Request) {
	data := s.dependencies.Store
	config, err := forksync.LoadSettings(r.Context(), data.Settings())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	recent, _, err := data.ForkSyncRuns().List(r.Context(), store.ListFilter{Kind: "scheduled", Page: 1, PerPage: 1})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	var next *time.Time
	if config.Enabled {
		period, err := forksync.SchedulingPeriod(r.Context(), data, config)
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		at := time.Now().UTC()
		if len(recent) > 0 {
			at = recent[0].CreatedAt.Add(period)
		}
		next = &at
	}
	writeJSON(w, http.StatusOK, struct {
		forksync.Settings
		NextScheduledAt *time.Time `json:"next_scheduled_at"`
	}{config, next})
}

func (s *server) putForkSyncSettings(w http.ResponseWriter, r *http.Request) {
	var config forksync.Settings
	if !s.decodeRequestJSON(w, r, &config) {
		return
	}
	if !config.Valid() {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	raw, _ := json.Marshal(config)
	session, _ := sessionFromContext(r.Context())
	err := s.dependencies.Store.WithTx(r.Context(), func(tx store.Store) error {
		_, err := tx.Settings().Upsert(r.Context(), store.SystemSetting{
			Key: forksync.SettingsKey, ValueJSON: raw, UpdatedBy: session.AdminID,
		})
		if err != nil {
			return err
		}
		return s.forkSyncAudit(r, tx, "settings.update", forksync.SettingsKey, raw)
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, config)
}

func forkSyncFilter(r *http.Request) store.ListFilter {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if size < 1 {
		size = 25
	}
	return store.ListFilter{
		Page: min(max(1, page), 100000), PerPage: min(100, size),
		SearchText: strings.TrimSpace(r.URL.Query().Get("q")), Status: strings.TrimSpace(r.URL.Query().Get("status")), Sort: r.URL.Query().Get("sort"),
	}
}

func forkSyncPage[T any](w http.ResponseWriter, items []T, page store.PageResult) {
	if items == nil {
		items = []T{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "page": page.Page, "page_size": page.PerPage, "total": page.Total})
}

func (s *server) listForkSyncRepositories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	data := s.dependencies.Store
	installationIDs, err := enabledForkSyncInstallations(ctx, data)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	config, err := forksync.LoadSettings(ctx, data.Settings())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	filter := forkSyncFilter(r)
	stateFilter := filter
	stateFilter.Status = ""
	type repo struct {
		store.ForkSyncState
		forksync.RepositoryPolicy
		UserDisabled bool                          `json:"user_disabled"`
		Mappings     []store.ForkSyncBranchMapping `json:"mappings,omitempty"`
		HasPendingPR bool                          `json:"has_pending_pr"`
	}
	rows := make([]repo, 0, filter.PerPage)
	page := store.PageResult{Page: filter.Page, PerPage: filter.PerPage}
	start := (filter.Page - 1) * filter.PerPage
	sortByResult := filter.Sort == "behind" || filter.Sort == "last_checked_at"
	scanAll := filter.Status != "" || sortByResult
	if scanAll {
		stateFilter.Page, stateFilter.PerPage = 1, 100
	}
	if sortByResult {
		stateFilter.Sort = "name"
	}
	for {
		states, meta, err := data.ForkSyncStates().ListForInstallations(ctx, installationIDs, stateFilter)
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		for _, state := range states {
			policy, err := forksync.LoadPolicy(ctx, data.Settings(), config, state.GitHubRepoID)
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			mappings, err := data.ForkSyncBranchMappings().List(ctx, state.GitHubRepoID)
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			state, pendingPR, err := forkSyncPullRequestView(ctx, data, state, mappings)
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			state.Status = forkSyncDisplayStatus(state, policy)
			pendingPR = pendingPR && state.Status != "user_disabled"
			match := filter.Status == "" || (filter.Status == "user_disabled" && state.Status == "user_disabled") ||
				(filter.Status == "enabled" && state.Status != "user_disabled" && state.Status != "github_disabled" && state.Status != "archived" && state.Status != "unauthorized") || filter.Status == state.Status
			switch filter.Status {
			case "pending_pr":
				match = pendingPR
			case "upstream_unavailable":
				match = state.Status != "user_disabled" && forkSyncRepositoryUpstreamUnavailable(state, mappings)
			case "sync_failed":
				match = state.Status == "sync_failed" || state.Status == "upstream_unavailable"
			}
			if !match {
				continue
			}
			if sortByResult || !scanAll || page.Total >= start && len(rows) < filter.PerPage {
				rows = append(rows, repo{ForkSyncState: state, RepositoryPolicy: policy, UserDisabled: policy.UserDisabled() || policy.Strategy == forksync.Disabled, Mappings: mappings, HasPendingPR: pendingPR})
			}
			page.Total++
		}
		if !scanAll {
			page.Total = meta.Total
			break
		}
		if len(states) == 0 || stateFilter.Page*meta.PerPage >= meta.Total {
			break
		}
		stateFilter.Page++
	}
	if sortByResult {
		sort.SliceStable(rows, func(i, j int) bool {
			if filter.Sort == "behind" {
				return rows[i].Behind > rows[j].Behind
			}
			left, right := rows[i].LastCheckedAt, rows[j].LastCheckedAt
			return left != nil && (right == nil || left.After(*right))
		})
		start = min(start, len(rows))
		rows = rows[start:min(start+filter.PerPage, len(rows))]
	}
	forkSyncPage(w, rows, page)
}

func forkSyncDisplayStatus(state store.ForkSyncState, policy forksync.RepositoryPolicy) string {
	if policy.UserDisabled() || policy.Strategy == forksync.Disabled {
		return "user_disabled"
	}
	if state.Disabled {
		return "github_disabled"
	}
	if state.Archived {
		return "archived"
	}
	if !state.Authorized {
		return "unauthorized"
	}
	if forkSyncUpstreamUnavailable(state.ErrorCode) {
		return "upstream_unavailable"
	}
	if state.Status == "pending_pr" || state.Status == "conflict" {
		return "pending_pr"
	}
	if state.Status == "failed" {
		return "sync_failed"
	}
	return state.Status
}

func forkSyncUpstreamUnavailable(code string) bool {
	switch code {
	case "github_http_403", "github_http_404", "github_http_408", "github_http_410",
		"timeout", "github_network_error", "upstream_unavailable", "parent_unavailable", "source_branch_not_found":
		return true
	}
	status, err := strconv.Atoi(strings.TrimPrefix(code, "github_http_"))
	return strings.HasPrefix(code, "github_http_") && err == nil && status >= 500 && status <= 599
}

func forkSyncRepositoryUpstreamUnavailable(state store.ForkSyncState, mappings []store.ForkSyncBranchMapping) bool {
	if !state.Authorized || state.Archived || state.Disabled {
		return false
	}
	if forkSyncUpstreamUnavailable(state.ErrorCode) {
		return true
	}
	for _, mapping := range mappings {
		if mapping.Enabled && mapping.InstallationID == state.InstallationID && mapping.LastResult != nil &&
			forkSyncUpstreamUnavailable(mapping.LastResult.ErrorCode) {
			return true
		}
	}
	return false
}

func (s *server) putForkSyncPolicy(w http.ResponseWriter, r *http.Request) {
	var input struct {
		forksync.RepositoryPolicy
		RepositoryIDs []int64 `json:"repository_ids"`
	}
	if !s.decodeRequestJSON(w, r, &input) {
		return
	}
	if len(input.RepositoryIDs) == 0 || len(input.RepositoryIDs) > 1000 || !input.Valid() ||
		input.UserDisabled() || input.DisabledPreviousStrategy != "" {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	err := s.dependencies.Store.WithTx(r.Context(), func(tx store.Store) error {
		config, err := forksync.LoadSettings(r.Context(), tx.Settings())
		if err != nil {
			return err
		}
		for _, id := range input.RepositoryIDs {
			state, err := tx.ForkSyncStates().Get(r.Context(), id)
			if err != nil {
				return err
			}
			if !installationAllowsForkSync(r.Context(), tx, state.InstallationID) {
				return store.ErrNotFound
			}
			current, err := forksync.LoadPolicy(r.Context(), tx.Settings(), config, id)
			if err != nil {
				return err
			}
			policy := input.RepositoryPolicy
			if current.UserDisabled() {
				policy = current
				policy.PeriodMinutes = input.PeriodMinutes
			}
			raw, _ := json.Marshal(policy)
			if _, err := tx.Settings().Upsert(r.Context(), store.SystemSetting{
				Key: forksync.PolicyKey(id), ValueJSON: raw, UpdatedBy: session.AdminID,
			}); err != nil {
				return err
			}
		}
		metadata, _ := json.Marshal(input)
		return s.forkSyncAudit(r, tx, "repositories.policy", "", metadata)
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, input.RepositoryPolicy)
}

func (s *server) setForkSyncRepositoriesDisabled(w http.ResponseWriter, r *http.Request) {
	s.setForkSyncRepositoriesUserDisabled(w, r, true)
}

func (s *server) setForkSyncRepositoriesRestored(w http.ResponseWriter, r *http.Request) {
	s.setForkSyncRepositoriesUserDisabled(w, r, false)
}

func (s *server) setForkSyncRepositoriesUserDisabled(w http.ResponseWriter, r *http.Request, disabled bool) {
	var input struct {
		RepositoryIDs []int64 `json:"repository_ids"`
		Reason        string  `json:"reason,omitempty"`
	}
	if !s.decodeRequestJSON(w, r, &input) {
		return
	}
	if len(input.RepositoryIDs) == 0 || len(input.RepositoryIDs) > 1000 || strings.TrimSpace(input.Reason) != input.Reason || len(input.Reason) > 500 {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	config, err := forksync.LoadSettings(r.Context(), s.dependencies.Store.Settings())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	session, _ := sessionFromContext(r.Context())
	now := time.Now().UTC()
	err = s.dependencies.Store.WithTx(r.Context(), func(tx store.Store) error {
		for _, id := range input.RepositoryIDs {
			state, err := tx.ForkSyncStates().Get(r.Context(), id)
			if err != nil {
				return err
			}
			if !installationAllowsForkSync(r.Context(), tx, state.InstallationID) {
				return store.ErrNotFound
			}
			policy, err := forksync.LoadPolicy(r.Context(), tx.Settings(), config, id)
			if err != nil {
				return err
			}
			if disabled {
				policy = policy.Disable(input.Reason, now)
			} else {
				policy = policy.Restore()
			}
			raw, _ := json.Marshal(policy)
			if _, err := tx.Settings().Upsert(r.Context(), store.SystemSetting{Key: forksync.PolicyKey(id), ValueJSON: raw, UpdatedBy: session.AdminID}); err != nil {
				return err
			}
		}
		metadata, _ := json.Marshal(map[string]any{"repository_ids": input.RepositoryIDs, "reason": input.Reason})
		action := "repositories.restore"
		if disabled {
			action = "repositories.disable"
		}
		return s.forkSyncAudit(r, tx, action, "", metadata)
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repository_ids": input.RepositoryIDs, "disabled": disabled})
}

type forkSyncRunView struct {
	store.ForkSyncRun
	Total          int                      `json:"total"`
	Processed      int                      `json:"processed"`
	Failed         int                      `json:"failed"`
	PendingPR      int                      `json:"pending_pr"`
	AlreadyCurrent int                      `json:"already_current"`
	Skipped        int                      `json:"skipped"`
	Disabled       int                      `json:"disabled"`
	Cancelled      int                      `json:"cancelled"`
	Succeeded      int                      `json:"succeeded"`
	Items          *[]store.ForkSyncRunItem `json:"items,omitempty"`
}

func runView(ctx context.Context, runs store.ForkSyncRunStore, run store.ForkSyncRun, details bool) (forkSyncRunView, error) {
	view := forkSyncRunView{ForkSyncRun: run}
	rows := []store.ForkSyncRunItem{}
	for page := 1; ; page++ {
		items, meta, err := runs.ListItems(ctx, run.ID, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return view, err
		}
		for _, item := range items {
			if forksync.IsUserDisabledItem(item) {
				view.Disabled++
				continue
			}
			view.Total++
			if item.Status != "queued" && item.Status != "running" {
				view.Processed++
			}
			switch item.Status {
			case "synced":
				view.Succeeded++
			case "failed":
				view.Failed++
			case "already_current":
				view.AlreadyCurrent++
			case "skipped":
				view.Skipped++
			case "cancelled":
				view.Cancelled++
			case "pending_pr", "conflict":
				view.PendingPR++
			}
		}
		if details {
			rows = append(rows, items...)
		}
		if page*meta.PerPage >= meta.Total || len(items) == 0 {
			break
		}
	}
	if details {
		view.Items = &rows
	}
	return view, nil
}

func (s *server) listForkSyncRuns(w http.ResponseWriter, r *http.Request) {
	runs := s.dependencies.Store.ForkSyncRuns()
	items, page, err := runs.List(r.Context(), forkSyncFilter(r))
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	views := make([]forkSyncRunView, 0, len(items))
	for _, run := range items {
		view, err := runView(r.Context(), runs, run, false)
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		views = append(views, view)
	}
	forkSyncPage(w, views, page)
}

func (s *server) getForkSyncRun(w http.ResponseWriter, r *http.Request) {
	runs := s.dependencies.Store.ForkSyncRuns()
	run, err := runs.Get(r.Context(), chi.URLParam(r, "id"))
	if err == nil {
		view, viewErr := runView(r.Context(), runs, run, true)
		if viewErr == nil {
			writeJSON(w, http.StatusOK, view)
			return
		}
		err = viewErr
	}
	s.writeMappedError(w, r, err)
}

func (s *server) enqueueForkSyncRun(w http.ResponseWriter, r *http.Request) {
	var input forksync.RunRequest
	if !s.decodeRequestJSON(w, r, &input) {
		return
	}
	s.writeQueuedForkSyncRun(w, r, input, "manual")
}

func (s *server) writeQueuedForkSyncRun(w http.ResponseWriter, r *http.Request, input forksync.RunRequest, trigger string) {
	if !input.Valid() {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	data := s.dependencies.Store
	session, _ := sessionFromContext(r.Context())
	var run store.ForkSyncRun
	err := data.WithTx(r.Context(), func(tx store.Store) error {
		ctx := r.Context()
		if trigger == "retry" {
			settings, err := forksync.LoadSettings(ctx, tx.Settings())
			if err != nil {
				return err
			}
			eligible := make([]int64, 0, len(input.RepositoryIDs))
			for _, id := range input.RepositoryIDs {
				state, err := tx.ForkSyncStates().Get(ctx, id)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				mappings, err := tx.ForkSyncBranchMappings().List(ctx, id)
				if err != nil {
					return err
				}
				state = forksync.AggregateBranchMappings(state, mappings)
				if !state.Authorized || state.Disabled || state.Archived || state.ErrorCode == "github_http_404" {
					continue
				}
				installation, err := tx.Installations().GetByInstallationID(ctx, state.InstallationID)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if !installation.AllowsForkSync() {
					continue
				}
				policy, err := forksync.LoadPolicy(ctx, tx.Settings(), settings, id)
				if err != nil {
					return err
				}
				if !policy.UserDisabled() && policy.Strategy != forksync.Disabled {
					eligible = append(eligible, id)
				}
			}
			if len(eligible) == 0 {
				return store.ErrConflict
			}
			input.RepositoryIDs = eligible
		} else {
			settings, err := forksync.LoadSettings(ctx, tx.Settings())
			if err != nil {
				return err
			}
			eligible := make([]int64, 0, len(input.RepositoryIDs))
			for _, id := range input.RepositoryIDs {
				state, err := tx.ForkSyncStates().Get(ctx, id)
				if err != nil {
					return err
				}
				policy, err := forksync.LoadPolicy(ctx, tx.Settings(), settings, id)
				if err != nil {
					return err
				}
				if policy.UserDisabled() || policy.Strategy == forksync.Disabled {
					continue
				}
				if !installationAllowsForkSync(ctx, tx, state.InstallationID) {
					return store.ErrNotFound
				}
				eligible = append(eligible, id)
			}
			if len(input.RepositoryIDs) > 0 && len(eligible) == 0 {
				return store.ErrConflict
			}
			input.RepositoryIDs = eligible
		}
		if err := s.filterForkSyncRunTargets(ctx, tx, &input, trigger == "retry"); err != nil {
			return err
		}
		raw, _ := json.Marshal(input)
		var err error
		run, err = tx.ForkSyncRuns().Enqueue(r.Context(), store.ForkSyncRun{
			Trigger: trigger, Mode: input.Mode, RequestedBy: session.AdminID, Config: raw,
		})
		if err != nil {
			return err
		}
		return s.forkSyncAudit(r, tx, "run."+trigger, run.ID, raw)
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": run.ID})
}

func (s *server) cancelForkSyncRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	err := s.dependencies.Store.WithTx(r.Context(), func(tx store.Store) error {
		if _, err := tx.ForkSyncRuns().RequestCancel(r.Context(), id); err != nil {
			return err
		}
		return s.forkSyncAudit(r, tx, "run.cancel", id, nil)
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

func (s *server) retryForkSyncRun(w http.ResponseWriter, r *http.Request) {
	var input forksync.RunRequest
	if r.ContentLength != 0 && !s.decodeRequestJSON(w, r, &input) {
		return
	}
	runs := s.dependencies.Store.ForkSyncRuns()
	run, err := runs.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	if run.Status == "queued" || run.Status == "running" {
		s.writeAPIError(w, r, http.StatusConflict, errorCodeConflict, nil)
		return
	}
	view, err := runView(r.Context(), runs, run, true)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	selection := input
	input.Mode = run.Mode
	input.RepositoryIDs = nil
	input.MappingID = ""
	input.Targets = nil
	selected := make(map[int64]bool)
	for _, item := range *view.Items {
		if item.ErrorCode != "github_http_404" && (item.Status == "failed" || item.Status == "interrupted" || item.Status == "cancelled") &&
			selection.Selects(item.GitHubRepoID, item.MappingID) {
			if !selected[item.GitHubRepoID] {
				input.RepositoryIDs = append(input.RepositoryIDs, item.GitHubRepoID)
				selected[item.GitHubRepoID] = true
			}
			input.Targets = append(input.Targets, forksync.RunTarget{RepositoryID: item.GitHubRepoID, MappingID: item.MappingID})
		}
	}
	if len(input.RepositoryIDs) == 0 {
		s.writeAPIError(w, r, http.StatusConflict, errorCodeConflict, nil)
		return
	}
	s.writeQueuedForkSyncRun(w, r, input, "retry")
}

func (s *server) getForkSyncOverview(w http.ResponseWriter, r *http.Request) {
	counts := map[string]int{"total": 0, "current": 0, "behind": 0, "diverged": 0, "pending_pr": 0, "failed": 0, "disabled": 0}
	settings, err := forksync.LoadSettings(r.Context(), s.dependencies.Store.Settings())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	installationIDs, err := enabledForkSyncInstallations(r.Context(), s.dependencies.Store)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	states := s.dependencies.Store.ForkSyncStates()
	for page := 1; ; page++ {
		rows, meta, err := states.ListForInstallations(r.Context(), installationIDs, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		for _, row := range rows {
			policy, err := forksync.LoadPolicy(r.Context(), s.dependencies.Store.Settings(), settings, row.GitHubRepoID)
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			if policy.UserDisabled() || policy.Strategy == forksync.Disabled {
				counts["disabled"]++
				continue
			}
			mappings, err := s.dependencies.Store.ForkSyncBranchMappings().List(r.Context(), row.GitHubRepoID)
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			row, pendingPR, err := forkSyncPullRequestView(r.Context(), s.dependencies.Store, row, mappings)
			if err != nil {
				s.writeMappedError(w, r, err)
				return
			}
			if forkSyncRepositoryUpstreamUnavailable(row, mappings) {
				counts["upstream_unavailable"]++
			}
			if !row.Authorized {
				continue
			}
			counts["total"]++
			if pendingPR {
				counts["pending_pr"]++
			}
			switch row.Status {
			case "already_current", "synced":
				counts["current"]++
			case "behind", "diverged", "failed":
				counts[row.Status]++
			}
		}
		if len(rows) == 0 || page*meta.PerPage >= meta.Total {
			break
		}
	}
	output := make(map[string]any, len(counts)+1)
	for key, count := range counts {
		output[key] = count
	}
	runs := s.dependencies.Store.ForkSyncRuns()
	run, err := runs.LatestFinishedSync(r.Context())
	if err == nil {
		view, viewErr := runView(r.Context(), runs, run, false)
		if viewErr != nil {
			s.writeMappedError(w, r, viewErr)
			return
		}
		output["latest_finished_sync"] = view
	} else if !errors.Is(err, store.ErrNotFound) {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, output)
}

func enabledForkSyncInstallations(ctx context.Context, data store.Store) ([]int64, error) {
	installations, err := data.Installations().List(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(installations))
	for _, installation := range installations {
		if installation.AllowsForkSync() {
			ids = append(ids, installation.InstallationID)
		}
	}
	return ids, nil
}

func enabledForkSyncRepositories(ctx context.Context, data store.Store) (map[int64]bool, error) {
	installationIDs, err := enabledForkSyncInstallations(ctx, data)
	if err != nil {
		return nil, err
	}
	allowed := make(map[int64]bool)
	settings, err := forksync.LoadSettings(ctx, data.Settings())
	if err != nil {
		return nil, err
	}
	for page := 1; ; page++ {
		states, meta, err := data.ForkSyncStates().ListForInstallations(ctx, installationIDs, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return nil, err
		}
		for _, state := range states {
			policy, err := forksync.LoadPolicy(ctx, data.Settings(), settings, state.GitHubRepoID)
			if err != nil {
				return nil, err
			}
			if policy.UserDisabled() || policy.Strategy == forksync.Disabled {
				continue
			}
			allowed[state.GitHubRepoID] = true
		}
		if len(states) == 0 || page*meta.PerPage >= meta.Total {
			return allowed, nil
		}
	}
}

func installationAllowsForkSync(ctx context.Context, data store.Store, installationID int64) bool {
	installation, err := data.Installations().GetByInstallationID(ctx, installationID)
	return err == nil && installation.AllowsForkSync()
}
