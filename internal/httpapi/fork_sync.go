package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
	r.Get("/runs", s.listForkSyncRuns)
	r.Get("/runs/{id}", s.getForkSyncRun)
	r.Group(func(r chi.Router) {
		r.Use(s.forkSyncAdminSession, s.csrfMiddleware)
		r.Put("/settings", s.putForkSyncSettings)
		r.Put("/repositories/policy", s.putForkSyncPolicy)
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
		at := time.Now().UTC()
		if len(recent) > 0 {
			at = recent[0].CreatedAt.Add(time.Duration(config.PeriodMinutes) * time.Minute)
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
		SearchText: strings.TrimSpace(r.URL.Query().Get("q")), Status: r.URL.Query().Get("status"), Sort: r.URL.Query().Get("sort"),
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
	states, page, err := data.ForkSyncStates().ListForInstallations(ctx, installationIDs, forkSyncFilter(r))
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	type repo struct {
		store.ForkSyncState
		forksync.RepositoryPolicy
	}
	rows := make([]repo, 0, len(states))
	for _, state := range states {
		policy, err := forksync.LoadPolicy(ctx, data.Settings(), config, state.GitHubRepoID)
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		rows = append(rows, repo{state, policy})
	}
	forkSyncPage(w, rows, page)
}

func (s *server) putForkSyncPolicy(w http.ResponseWriter, r *http.Request) {
	var input struct {
		forksync.RepositoryPolicy
		RepositoryIDs []int64 `json:"repository_ids"`
	}
	if !s.decodeRequestJSON(w, r, &input) {
		return
	}
	if len(input.RepositoryIDs) == 0 || len(input.RepositoryIDs) > 1000 || !input.Valid() {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	raw, _ := json.Marshal(input.RepositoryPolicy)
	err := s.dependencies.Store.WithTx(r.Context(), func(tx store.Store) error {
		for _, id := range input.RepositoryIDs {
			state, err := tx.ForkSyncStates().Get(r.Context(), id)
			if err != nil {
				return err
			}
			if !installationAllowsForkSync(r.Context(), tx, state.InstallationID) {
				return store.ErrNotFound
			}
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

type forkSyncRunView struct {
	store.ForkSyncRun
	Total          int                      `json:"total"`
	Processed      int                      `json:"processed"`
	Failed         int                      `json:"failed"`
	PendingPR      int                      `json:"pending_pr"`
	AlreadyCurrent int                      `json:"already_current"`
	Skipped        int                      `json:"skipped"`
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
		view.Total = meta.Total
		for _, item := range items {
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
				if policy.Strategy != forksync.Disabled {
					eligible = append(eligible, id)
				}
			}
			if len(eligible) == 0 {
				return store.ErrConflict
			}
			input.RepositoryIDs = eligible
		} else {
			for _, id := range input.RepositoryIDs {
				state, err := tx.ForkSyncStates().Get(ctx, id)
				if err != nil {
					return err
				}
				if !installationAllowsForkSync(ctx, tx, state.InstallationID) {
					return store.ErrNotFound
				}
			}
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
	selected := make(map[int64]bool, len(input.RepositoryIDs))
	for _, id := range input.RepositoryIDs {
		selected[id] = true
	}
	input.Mode = run.Mode
	input.RepositoryIDs = nil
	for _, item := range *view.Items {
		if item.ErrorCode != "github_http_404" && (item.Status == "failed" || item.Status == "interrupted" || item.Status == "cancelled") &&
			(len(selected) == 0 || selected[item.GitHubRepoID]) {
			input.RepositoryIDs = append(input.RepositoryIDs, item.GitHubRepoID)
		}
	}
	if len(input.RepositoryIDs) == 0 {
		s.writeAPIError(w, r, http.StatusConflict, errorCodeConflict, nil)
		return
	}
	s.writeQueuedForkSyncRun(w, r, input, "retry")
}

func (s *server) getForkSyncOverview(w http.ResponseWriter, r *http.Request) {
	counts := map[string]int{"total": 0, "current": 0, "behind": 0, "diverged": 0, "pending_pr": 0, "failed": 0}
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
			if !row.Authorized {
				continue
			}
			counts["total"]++
			switch row.Status {
			case "already_current", "synced":
				counts["current"]++
			case "behind", "diverged", "failed":
				counts[row.Status]++
			case "pending_pr", "conflict":
				counts["pending_pr"]++
			}
		}
		if len(rows) == 0 || page*meta.PerPage >= meta.Total {
			break
		}
	}
	writeJSON(w, http.StatusOK, counts)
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
	for page := 1; ; page++ {
		states, meta, err := data.ForkSyncStates().ListForInstallations(ctx, installationIDs, store.ListFilter{Page: page, PerPage: 100})
		if err != nil {
			return nil, err
		}
		for _, state := range states {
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
