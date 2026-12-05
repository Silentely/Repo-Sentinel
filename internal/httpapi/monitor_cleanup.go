package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"
)

func (s *server) handleMonitorCleanupTargets(w http.ResponseWriter, r *http.Request) {
	targets, err := s.dependencies.Store.Repositories().MonitorCleanupTargets(r.Context())
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, targets)
}

func (s *server) handleMonitorCleanup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	idText := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idText, 10, 64)
	var body struct {
		Mode                store.MonitorCleanupMode `json:"mode"`
		Confirmation        string                   `json:"confirmation"`
		ConfirmInstallation string                   `json:"confirm_installation"`
	}
	if err != nil || id <= 0 || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) != nil || !body.Mode.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	data := s.dependencies.Store
	if body.Confirmation == "" {
		preview, err := data.Repositories().PreviewMonitorCleanup(ctx, id, body.Mode)
		if err != nil {
			s.writeMappedError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, preview)
		return
	}
	if body.Mode != store.MonitorCleanupStop && body.ConfirmInstallation != strconv.FormatInt(id, 10) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	err = data.WithTx(ctx, func(tx store.Store) error {
		if err := tx.Repositories().ApplyMonitorCleanup(ctx, id, body.Mode, body.Confirmation); err != nil {
			return err
		}
		session, _ := sessionFromContext(ctx)
		_, err := tx.Audits().Append(ctx, store.AuditLog{
			ID: ulid.Make().String(), Action: "installation.monitor_cleanup", ActorType: "admin", ActorID: session.AdminID,
			TargetType: "github_installation", TargetID: strconv.FormatInt(id, 10),
			IPAddress: remoteIPFromContext(ctx), MetadataJSON: auditMetadataJSON(map[string]any{"mode": body.Mode, "confirmation": body.Confirmation}),
		})
		return err
	})
	if err != nil {
		s.writeMappedError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
