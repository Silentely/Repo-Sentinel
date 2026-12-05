package store

import (
	"context"
	"strconv"
	"strings"
	"time"

	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncstate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
)

// RepositoryInMonitorScope checks the installation binding, including legacy numeric IDs.
func RepositoryInMonitorScope(ctx context.Context, installations InstallationStore, repo Repository) bool {
	if repo.InstallationID == nil || strings.TrimSpace(*repo.InstallationID) == "" {
		return true
	}
	raw := strings.TrimSpace(*repo.InstallationID)
	var installation GitHubInstallation
	var err error
	if id, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
		installation, err = installations.GetByInstallationID(ctx, id)
	} else {
		installation, err = installations.Get(ctx, raw)
	}
	return err == nil && installation.AllowsMonitor()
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
	monitor, fork := !organization || in.AccountID == 0, !organization || in.AccountID == 0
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
			// A previously saved Fork Sync choice follows the account. Organizations
			// require a fresh opt-in to ordinary monitoring after reinstallation.
			monitor, fork = !organization && prior.MonitorEnabled, prior.ForkSyncEnabled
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
	row, err := s.client.GitHubInstallation.Query().Where(githubinstallation.InstallationIDEQ(id)).Only(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	scope := githubinstallation.IDEQ(row.ID)
	if row.AccountID != 0 {
		scope = githubinstallation.AccountIDEQ(row.AccountID)
	}
	_, err = s.client.GitHubInstallation.Update().Where(scope).
		SetMonitorEnabled(monitor).SetForkSyncEnabled(fork).Save(ctx)
	if err == nil {
		s.invalidate()
	}
	return mapStoreError(err)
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
