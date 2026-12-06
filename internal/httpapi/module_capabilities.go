package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"
)

type moduleCapabilityUpdateRequest struct {
	Module            string `json:"module"`
	RepositoryID      string `json:"repository_id,omitempty"`
	Reset             bool   `json:"reset,omitempty"`
	Enabled           *bool  `json:"enabled,omitempty"`
	AutoEnabled       *bool  `json:"auto_enabled,omitempty"`
	ManualReadEnabled *bool  `json:"manual_read_enabled,omitempty"`
	WriteEnabled      *bool  `json:"write_enabled,omitempty"`
}

var errCapabilityRepositoryMismatch = errors.New("repository installation mismatch")

func (s *server) handleGetInstallationCapabilities(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	installation, err := s.dependencies.Store.Installations().GetByInstallationID(r.Context(), id)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	items, err := store.ResolveAccountModuleMatrix(r.Context(), s.dependencies.Store, installation)
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installation_id":   installation.InstallationID,
		"account_id":        installation.AccountID,
		"account_login":     installation.AccountLogin,
		"account_type":      installation.AccountType,
		"monitor_enabled":   installation.MonitorEnabled,
		"fork_sync_enabled": installation.ForkSyncEnabled,
		"items":             items,
	})
}

func (s *server) handleUpdateInstallationCapabilities(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, nil)
		return
	}
	var body moduleCapabilityUpdateRequest
	if !s.decodeRequestJSON(w, r, &body) {
		return
	}
	module := strings.TrimSpace(body.Module)
	if !store.IsValidCapabilityModule(module) {
		s.writeAPIError(w, r, http.StatusBadRequest, errorCodeValidationFailed, map[string]any{"field": "module"})
		return
	}

	ctx := r.Context()
	session, _ := sessionFromContext(ctx)
	actor := session.AdminID
	repoID := strings.TrimSpace(body.RepositoryID)
	var resolved store.ResolvedModuleScope
	err = s.dependencies.Store.WithTx(ctx, func(tx store.Store) error {
		installation, err := tx.Installations().GetByInstallationID(ctx, id)
		if err != nil {
			return err
		}
		if installation.AccountID <= 0 {
			return store.ErrConflict
		}
		var repo store.Repository
		if repoID != "" {
			repo, err = tx.Repositories().Get(ctx, repoID)
			if err != nil {
				return err
			}
			if repo.Type != store.RepositoryTypeInstallation || repo.InstallationID == nil || !matchesInstallationBinding(*repo.InstallationID, installation) {
				return errCapabilityRepositoryMismatch
			}
		}
		if body.Reset {
			if err := tx.ModuleCapabilities().Delete(ctx, installation.AccountID, repoID, module); err != nil {
				return err
			}
		} else {
			current, err := tx.ModuleCapabilities().Get(ctx, installation.AccountID, repoID, module)
			if errors.Is(err, store.ErrNotFound) {
				current = store.ModuleCapabilityPolicy{
					AccountID:         installation.AccountID,
					RepositoryID:      repoID,
					Module:            module,
					Enabled:           true,
					AutoEnabled:       true,
					ManualReadEnabled: true,
					WriteEnabled:      true,
				}
			} else if err != nil {
				return err
			}
			if body.Enabled != nil {
				current.Enabled = *body.Enabled
			}
			if body.AutoEnabled != nil {
				current.AutoEnabled = *body.AutoEnabled
			}
			if body.ManualReadEnabled != nil {
				current.ManualReadEnabled = *body.ManualReadEnabled
			}
			if body.WriteEnabled != nil {
				current.WriteEnabled = *body.WriteEnabled
			}
			current.UpdatedBy = actor
			if _, err := tx.ModuleCapabilities().Upsert(ctx, current); err != nil {
				return err
			}
		}
		_, err = tx.Audits().Append(ctx, store.AuditLog{
			ID:         ulid.Make().String(),
			Action:     "installation.module_capability.update",
			ActorType:  "admin",
			ActorID:    actor,
			TargetType: "github_account",
			TargetID:   strconv.FormatInt(installation.AccountID, 10),
			IPAddress:  remoteIPFromContext(ctx),
			MetadataJSON: auditMetadataJSON(map[string]any{
				"installation_id": installation.InstallationID,
				"account_id":      installation.AccountID,
				"account_login":   installation.AccountLogin,
				"repository_id":   repoID,
				"module":          module,
				"reset":           body.Reset,
				"enabled":         body.Enabled,
				"auto_enabled":    body.AutoEnabled,
				"manual_read":     body.ManualReadEnabled,
				"write_enabled":   body.WriteEnabled,
			}),
		})
		if err != nil {
			return err
		}
		if repoID != "" {
			resolved, err = store.ResolveRepositoryModuleScope(ctx, tx, repo, module)
		} else {
			resolved, err = store.ResolveAccountModuleScope(ctx, tx, installation, module)
		}
		return err
	})
	if errors.Is(err, errCapabilityRepositoryMismatch) {
		s.writeAPIError(w, r, http.StatusForbidden, errorCodeForbidden, map[string]any{
			"reason": "repository_installation_mismatch",
		})
		return
	}
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resolved)
}

func matchesInstallationBinding(binding string, installation store.GitHubInstallation) bool {
	trimmed := strings.TrimSpace(binding)
	if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return id == installation.InstallationID
	}
	return trimmed != "" && trimmed == installation.ID
}
