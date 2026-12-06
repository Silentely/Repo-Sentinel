package store

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncstate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/systemsetting"
)

// RepositoryInMonitorScope checks the installation binding, including legacy numeric IDs.
func RepositoryInMonitorScope(ctx context.Context, installations InstallationStore, repo Repository) bool {
	if repo.InstallationID == nil || strings.TrimSpace(*repo.InstallationID) == "" {
		return repo.Type != RepositoryTypeInstallation
	}
	_, err := ResolveMonitorInstallation(ctx, installations, *repo.InstallationID)
	return err == nil
}

// ResolveMonitorInstallation resolves a current, monitoring-enabled installation binding.
func ResolveMonitorInstallation(ctx context.Context, installations InstallationStore, binding string) (GitHubInstallation, error) {
	raw := strings.TrimSpace(binding)
	var installation GitHubInstallation
	var err error
	if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
		installation, err = installations.GetByInstallationID(ctx, id)
	} else {
		installation, err = installations.Get(ctx, raw)
	}
	if err != nil {
		return GitHubInstallation{}, err
	}
	if !installation.AllowsMonitor() {
		return GitHubInstallation{}, ErrNotFound
	}
	return installation, nil
}

// --- installations ---

type installationStore struct {
	client     *entclient.Client
	invalidate func()
}

func (s *installationStore) Upsert(ctx context.Context, in GitHubInstallation) (GitHubInstallation, error) {
	// Use the persisted precision so callers can compare the returned installation version.
	now := time.Now().UTC().Truncate(time.Microsecond)
	existing, err := s.client.GitHubInstallation.Query().
		Where(githubinstallation.InstallationIDEQ(in.InstallationID)).
		Only(ctx)
	if err == nil {
		if existing.Revoked || (existing.AccountID != 0 && in.AccountID != 0 && existing.AccountID != in.AccountID) {
			return GitHubInstallation{}, ErrNotFound
		}
		entity, err := s.client.GitHubInstallation.UpdateOneID(existing.ID).
			Where(githubinstallation.RevokedEQ(false)).
			SetAccountID(max(existing.AccountID, in.AccountID)).
			SetAccountLogin(in.AccountLogin).
			SetAccountType(in.AccountType).
			SetTargetType(in.TargetType).
			SetPermissionsJSON(in.PermissionsJSON).
			SetSuspended(in.Suspended).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			return GitHubInstallation{}, mapStoreError(err)
		}
		s.invalidate()
		return installationFromEntity(entity), nil
	}
	if mapStoreError(err) != ErrNotFound {
		return GitHubInstallation{}, mapStoreError(err)
	}
	if in.ID == "" {
		in.ID = newID()
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}
	organization := strings.EqualFold(in.AccountType, "Organization")
	monitor, fork := !organization, !organization
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	defer tx.Rollback()
	if in.AccountID > 0 {
		prior, err := tx.GitHubInstallation.Query().
			Where(githubinstallation.AccountIDEQ(in.AccountID)).
			Order(entclient.Desc(githubinstallation.FieldInstallationID)).First(ctx)
		if err == nil {
			if prior.InstallationID > in.InstallationID {
				return GitHubInstallation{}, ErrNotFound
			}
			// An organization must confirm both module choices for the new grant.
			// The prior installation and repository policies remain available locally.
			monitor = !organization && prior.MonitorEnabled
			fork = !organization && prior.ForkSyncEnabled
			if err := revokeInstallation(ctx, tx, prior.InstallationID); err != nil {
				return GitHubInstallation{}, err
			}
		} else if !entclient.IsNotFound(err) {
			return GitHubInstallation{}, mapStoreError(err)
		}
	}
	entity, err := tx.GitHubInstallation.Create().
		SetID(in.ID).
		SetInstallationID(in.InstallationID).
		SetAccountID(in.AccountID).
		SetMonitorEnabled(monitor).
		SetForkSyncEnabled(fork).
		SetAccountLogin(in.AccountLogin).
		SetAccountType(in.AccountType).
		SetTargetType(in.TargetType).
		SetPermissionsJSON(in.PermissionsJSON).
		SetSuspended(in.Suspended).
		SetCreatedAt(in.CreatedAt.UTC()).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	if err := tx.Commit(); err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	s.invalidate()
	return installationFromEntity(entity), nil
}

// Uninstall retains the installation identity and revokes its Fork Sync grants.
func (s *installationStore) Uninstall(ctx context.Context, installationID int64) error {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	defer tx.Rollback()
	if err := revokeInstallation(ctx, tx, installationID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return mapStoreError(err)
	}
	s.invalidate()
	return nil
}

func revokeInstallation(ctx context.Context, tx *entclient.Tx, installationID int64) error {
	if _, err := tx.GitHubInstallation.Update().Where(githubinstallation.InstallationIDEQ(installationID)).
		SetRevoked(true).SetUpdatedAt(time.Now().UTC()).Save(ctx); err != nil {
		return mapStoreError(err)
	}
	if _, err := tx.ForkSyncState.Update().
		Where(forksyncstate.InstallationIDEQ(installationID)).
		SetAuthorized(false).SetStatus("unauthorized").
		SetContentsRead(false).SetContentsWrite(false).
		SetPullRequestsRead(false).SetPullRequestsWrite(false).
		SetWorkflowsRead(false).SetWorkflowsWrite(false).
		SetUpdatedAt(time.Now().UTC()).Save(ctx); err != nil {
		return mapStoreError(err)
	}
	return nil
}

func (s *installationStore) Get(ctx context.Context, id string) (GitHubInstallation, error) {
	entity, err := s.client.GitHubInstallation.Query().Where(githubinstallation.IDEQ(id), githubinstallation.RevokedEQ(false)).Only(ctx)
	if err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	return installationFromEntity(entity), nil
}

func (s *installationStore) GetByInstallationID(ctx context.Context, id int64) (GitHubInstallation, error) {
	entity, err := s.client.GitHubInstallation.Query().Where(githubinstallation.InstallationIDEQ(id), githubinstallation.RevokedEQ(false)).Only(ctx)
	if err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	return installationFromEntity(entity), nil
}

func (s *installationStore) List(ctx context.Context) ([]GitHubInstallation, error) {
	rows, err := s.client.GitHubInstallation.Query().Where(githubinstallation.RevokedEQ(false)).All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]GitHubInstallation, 0, len(rows))
	for _, row := range rows {
		out = append(out, installationFromEntity(row))
	}
	return out, nil
}

func (s *installationStore) SetModuleScope(ctx context.Context, id int64, monitor, fork bool) error {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	defer tx.Rollback()
	row, err := tx.GitHubInstallation.Query().Where(githubinstallation.InstallationIDEQ(id)).Only(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	scope := githubinstallation.And(githubinstallation.IDEQ(row.ID), githubinstallation.RevokedEQ(false))
	updated, err := tx.GitHubInstallation.Update().Where(scope).
		SetMonitorEnabled(monitor).SetForkSyncEnabled(fork).Save(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	if updated == 0 {
		return ErrNotFound
	}
	if !monitor {
		if err := writeMonitorFence(ctx, tx.Client(), id, time.Now().UTC()); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return mapStoreError(err)
	}
	s.invalidate()
	return nil
}

func writeMonitorFence(ctx context.Context, client *entclient.Client, id int64, when time.Time) error {
	_, err := (&settingsStore{client: client}).Upsert(ctx, SystemSetting{
		Key: monitorCleanupFenceKey(id), ValueJSON: json.RawMessage(`true`), UpdatedAt: when,
	})
	return err
}

func installationFromEntity(e *entclient.GitHubInstallation) GitHubInstallation {
	return GitHubInstallation{
		ID: e.ID, InstallationID: e.InstallationID, AccountLogin: e.AccountLogin,
		AccountID: e.AccountID, MonitorEnabled: e.MonitorEnabled, ForkSyncEnabled: e.ForkSyncEnabled, Revoked: e.Revoked,
		AccountType: e.AccountType, TargetType: e.TargetType, PermissionsJSON: e.PermissionsJSON,
		Suspended: e.Suspended, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// --- repositories ---

// LockMonitorScope serializes a monitoring commit with installation scope changes.
func (s *installationStore) LockMonitorScope(ctx context.Context, binding string, started time.Time) (bool, error) {
	id, numeric := strconv.ParseInt(binding, 10, 64)
	match := githubinstallation.IDEQ(binding)
	if numeric == nil {
		match = githubinstallation.InstallationIDEQ(id)
	}
	update := s.client.GitHubInstallation.Update().Where(match, githubinstallation.MonitorEnabledEQ(true),
		githubinstallation.RevokedEQ(false), githubinstallation.SuspendedNEQ("true"))
	count, err := update.SetMonitorEnabled(true).Save(ctx)
	if err != nil || count == 0 || started.IsZero() {
		return count > 0, mapStoreError(err)
	}
	if numeric != nil {
		row, err := s.client.GitHubInstallation.Query().Where(match).Only(ctx)
		if err != nil {
			return false, mapStoreError(err)
		}
		id = row.InstallationID
	}
	fenced, err := s.client.SystemSetting.Query().Where(
		systemsetting.KeyEQ(monitorCleanupFenceKey(id)),
		systemsetting.UpdatedAtGTE(started.UTC()),
	).Exist(ctx)
	return !fenced, mapStoreError(err)
}

func monitorCleanupFenceKey(id int64) string {
	return "monitor.cleanup.fence." + strconv.FormatInt(id, 10)
}

// MonitorScopeAt checks whether work queued at started still belongs to the
// current monitoring scope. The persisted stop time survives re-enabling.
func MonitorScopeAt(ctx context.Context, data Store, repo Repository, started time.Time) (bool, error) {
	if repo.Type != RepositoryTypeInstallation {
		return true, nil
	}
	if repo.InstallationID == nil {
		return false, nil
	}
	raw := *repo.InstallationID
	var in GitHubInstallation
	var err error
	if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
		in, err = data.Installations().GetByInstallationID(ctx, id)
	} else {
		in, err = data.Installations().Get(ctx, raw)
	}
	if err == ErrNotFound {
		return false, nil
	}
	if err != nil || !in.AllowsMonitor() {
		return false, err
	}
	var fence SystemSetting
	err = data.WithTx(ctx, func(tx Store) error {
		var err error
		fence, err = tx.Settings().Get(ctx, monitorCleanupFenceKey(in.InstallationID))
		return err
	})
	if err == ErrNotFound {
		return true, nil
	}
	return err == nil && started.After(fence.UpdatedAt), err
}
