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

var errForkSyncRepositoryDisabled = errors.New("fork sync repository disabled")

func forkSyncMappingRepository(ctx context.Context, data store.Store, id int64) (store.ForkSyncState, error) {
	state, err := data.ForkSyncStates().Get(ctx, id)
	if err != nil {
		return state, err
	}
	if !state.Authorized || !installationAllowsForkSync(ctx, data, state.InstallationID) {
		return state, store.ErrNotFound
	}
	return state, nil
}

func forkSyncEnabledMappingRepository(ctx context.Context, data store.Store, id int64) (store.ForkSyncState, error) {
	state, err := forkSyncMappingRepository(ctx, data, id)
	if err != nil {
		return state, err
	}
	settings, err := forksync.LoadSettings(ctx, data.Settings())
	if err != nil {
		return state, err
	}
	policy, err := forksync.LoadPolicy(ctx, data.Settings(), settings, id)
	if err != nil {
		return state, err
	}
	if policy.UserDisabled() || policy.Strategy == forksync.Disabled {
		return state, errForkSyncRepositoryDisabled
	}
	return state, nil
}

// A branch request may follow a pause on another application instance.
func readForkSyncMappingRepository(ctx context.Context, data store.Store, id int64) (store.ForkSyncState, error) {
	var state store.ForkSyncState
	err := data.WithTx(ctx, func(tx store.Store) error {
		var err error
		state, err = forkSyncEnabledMappingRepository(ctx, tx, id)
		return err
	})
	return state, err
}

func (s *server) writeForkSyncMappingError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errForkSyncRepositoryDisabled) {
		s.writeAPIError(w, r, http.StatusConflict, "fork_sync_repository_disabled", nil)
		return
	}
	s.writeMappedError(w, r, err)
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
	var snapshot store.ForkSyncMappingSnapshot
	err := data.WithTx(ctx, func(tx store.Store) error {
		if _, err := forkSyncMappingRepository(ctx, tx, id); err != nil {
			return err
		}
		var err error
		snapshot, err = tx.ForkSyncBranchMappings().Snapshot(ctx, id)
		return err
	})
	if err != nil {
		s.writeForkSyncMappingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (s *server) getForkSyncMappingHistory(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "repoID"), 10, 64)
	data, ctx := s.dependencies.Store, r.Context()
	if _, err := forkSyncMappingRepository(ctx, data, id); err != nil {
		s.writeForkSyncMappingError(w, r, err)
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
		Revision string                         `json:"revision"`
	}
	if !s.decodeRequestJSON(w, r, &input) {
		return
	}
	if id <= 0 || input.Mappings == nil || input.Revision == "" || !forksync.ValidBranchMappings(*input.Mappings) {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	ctx := r.Context()
	var snapshot store.ForkSyncMappingSnapshot
	err := s.dependencies.Store.WithTx(ctx, func(tx store.Store) error {
		state, err := forkSyncEnabledMappingRepository(ctx, tx, id)
		if err != nil {
			return err
		}
		mappings := *input.Mappings
		if err := tx.ForkSyncBranchMappings().Replace(ctx, id, state.InstallationID, mappings, input.Revision); err != nil {
			return err
		}
		snapshot, err = tx.ForkSyncBranchMappings().Snapshot(ctx, id)
		if err != nil {
			return err
		}
		metadata, err := json.Marshal(snapshot.Mappings)
		if err != nil {
			return err
		}
		return s.forkSyncAudit(r, tx, "repositories.mappings", strconv.FormatInt(id, 10), metadata)
	})
	if errors.Is(err, store.ErrConflict) {
		s.writeAPIError(w, r, http.StatusConflict, "fork_sync_mapping_conflict", nil)
		return
	}
	if err != nil {
		s.writeForkSyncMappingError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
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
	state, err := readForkSyncMappingRepository(ctx, s.dependencies.Store, id)
	if err != nil {
		s.writeForkSyncMappingError(w, r, err)
		return
	}
	stillAllowed := func() bool {
		current, err := readForkSyncMappingRepository(ctx, s.dependencies.Store, id)
		if err == nil && current.InstallationID == state.InstallationID {
			return true
		}
		if err == nil {
			err = store.ErrNotFound
		}
		s.writeForkSyncMappingError(w, r, err)
		return false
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
	if !stillAllowed() {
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
	if !stillAllowed() {
		return
	}
	branches, next, err := client.ListForkBranches(ctx, token, name, page)
	if err != nil {
		s.writeForkSyncBranchReadError(w, r, err, side)
		return
	}
	if !stillAllowed() {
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
