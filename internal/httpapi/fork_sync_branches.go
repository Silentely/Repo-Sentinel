package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"

	"github.com/Silentely/Repo-Sentinel/internal/forksync"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func forkSyncMappingRepository(ctx context.Context, data store.Store, id int64) (store.ForkSyncState, error) {
	state, err := data.ForkSyncStates().Get(ctx, id)
	if err != nil {
		return state, err
	}
	if !installationAllowsForkSync(ctx, data, state.InstallationID) {
		return state, store.ErrNotFound
	}
	return state, nil
}

func (s *server) filterForkSyncRunTargets(ctx context.Context, data store.Store, input *forksync.RunRequest, retry bool) error {
	targets := input.Targets
	if input.MappingID != "" {
		targets = []forksync.RunTarget{{RepositoryID: input.RepositoryIDs[0], MappingID: input.MappingID}}
	}
	if len(targets) == 0 {
		return nil
	}
	eligible := make([]forksync.RunTarget, 0, len(targets))
	rowsByRepository := make(map[int64][]store.ForkSyncBranchMapping)
	for _, target := range targets {
		if !slices.Contains(input.RepositoryIDs, target.RepositoryID) {
			continue
		}
		rows, loaded := rowsByRepository[target.RepositoryID]
		if !loaded {
			var err error
			rows, err = data.ForkSyncBranchMappings().List(ctx, target.RepositoryID)
			if err != nil {
				return err
			}
			rowsByRepository[target.RepositoryID] = rows
		}
		allowed := target.MappingID == "" && len(rows) == 0
		for _, row := range rows {
			if row.ID == target.MappingID && row.Enabled {
				state, err := data.ForkSyncStates().Get(ctx, target.RepositoryID)
				if err != nil {
					return err
				}
				allowed = row.InstallationID == state.InstallationID
				break
			}
		}
		if !allowed {
			if !retry {
				return store.ErrConflict
			}
			continue
		}
		eligible = append(eligible, target)
	}
	if len(eligible) == 0 {
		return store.ErrConflict
	}
	input.Targets, input.MappingID = eligible, ""
	return nil
}

func (s *server) getForkSyncMappings(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "repoID"), 10, 64)
	data, ctx := s.dependencies.Store, r.Context()
	if _, err := forkSyncMappingRepository(ctx, data, id); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	rows, err := data.ForkSyncBranchMappings().List(ctx, id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": rows})
}

func (s *server) getForkSyncMappingHistory(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "repoID"), 10, 64)
	data, ctx := s.dependencies.Store, r.Context()
	if _, err := forkSyncMappingRepository(ctx, data, id); err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	mappingID := chi.URLParam(r, "mappingID")
	if mappingID == "default" {
		mappingID = ""
	} else if _, err := ulid.ParseStrict(mappingID); err != nil {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	items, page, err := data.ForkSyncRuns().ListMappingItems(ctx, id, mappingID, forkSyncFilter(r))
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	forkSyncPage(w, items, page)
}

func (s *server) putForkSyncMappings(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "repoID"), 10, 64)
	var input struct {
		Mappings *[]store.ForkSyncBranchMapping `json:"mappings"`
	}
	if !s.decodeRequestJSON(w, r, &input) {
		return
	}
	if id <= 0 || input.Mappings == nil || !forksync.ValidBranchMappings(*input.Mappings) {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	ctx := r.Context()
	var rows []store.ForkSyncBranchMapping
	err := s.dependencies.Store.WithTx(ctx, func(tx store.Store) error {
		state, err := forkSyncMappingRepository(ctx, tx, id)
		if err != nil {
			return err
		}
		mappings := *input.Mappings
		if err := tx.ForkSyncBranchMappings().Replace(ctx, id, state.InstallationID, mappings); err != nil {
			return err
		}
		rows, err = tx.ForkSyncBranchMappings().List(ctx, id)
		if err != nil {
			return err
		}
		metadata, err := json.Marshal(rows)
		if err != nil {
			return err
		}
		return s.forkSyncAudit(r, tx, "repositories.mappings", strconv.FormatInt(id, 10), metadata)
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": rows})
}

func (s *server) listForkSyncBranches(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "repoID"), 10, 64)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	side, query := r.URL.Query().Get("side"), strings.TrimSpace(r.URL.Query().Get("q"))
	if id <= 0 || (side != "source" && side != "target") || len(query) > 255 || page > 1000 {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	ctx := r.Context()
	state, err := forkSyncMappingRepository(ctx, s.dependencies.Store, id)
	if err != nil || !state.Authorized {
		if err == nil {
			err = store.ErrNotFound
		}
		s.writeMappedError(w, r, err)
		return
	}
	client := s.dependencies.AppClient
	if client == nil || !client.Configured() {
		s.writeAPIError(w, r, http.StatusServiceUnavailable, "github_app_not_configured", nil)
		return
	}
	token, err := client.ReadInstallationToken(ctx, state.InstallationID)
	if err != nil {
		s.writeForkSyncBranchReadError(w, r, err, side)
		return
	}
	fork, err := client.GetForkDetails(ctx, token, state.FullName)
	if err != nil {
		s.writeForkSyncBranchReadError(w, r, err, side)
		return
	}
	if fork.ID != id || !fork.Fork || fork.Parent == nil {
		s.writeMappedError(w, r, store.ErrNotFound)
		return
	}
	name := fork.FullName
	if side == "source" {
		name = fork.Parent.FullName
	}
	branches, next, err := client.ListForkBranches(ctx, token, name, page)
	if err != nil {
		s.writeForkSyncBranchReadError(w, r, err, side)
		return
	}
	current, err := forkSyncMappingRepository(ctx, s.dependencies.Store, id)
	if err != nil || !current.Authorized || current.InstallationID != state.InstallationID {
		if err == nil {
			err = store.ErrNotFound
		}
		s.writeMappedError(w, r, err)
		return
	}
	filtered := make([]string, 0, len(branches))
	for _, branch := range branches {
		if strings.Contains(strings.ToLower(branch), strings.ToLower(query)) {
			filtered = append(filtered, branch)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": filtered, "next_page": next})
}

func (s *server) writeForkSyncBranchReadError(w http.ResponseWriter, r *http.Request, err error, side string) {
	var rate *githubx.RateLimitError
	status := http.StatusBadGateway
	if errors.As(err, &rate) {
		status = http.StatusTooManyRequests
	}
	s.writeAPIError(w, r, status, "fork_sync_branches_unavailable", map[string]any{"side": side})
}
