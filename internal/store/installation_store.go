package store

import (
	"context"
	"time"

	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncstate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
)

// --- installations ---

type installationStore struct{ client *entclient.Client }

func (s *installationStore) Upsert(ctx context.Context, in GitHubInstallation) (GitHubInstallation, error) {
	// Use the persisted precision so callers can compare the returned installation version.
	now := time.Now().UTC().Truncate(time.Microsecond)
	existing, err := s.client.GitHubInstallation.Query().
		Where(githubinstallation.InstallationIDEQ(in.InstallationID)).
		Only(ctx)
	if err == nil {
		entity, err := s.client.GitHubInstallation.UpdateOneID(existing.ID).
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
	entity, err := s.client.GitHubInstallation.Create().
		SetID(in.ID).
		SetInstallationID(in.InstallationID).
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
	return installationFromEntity(entity), nil
}

// Uninstall removes the installation and revokes its Fork Sync grants in one transaction.
func (s *installationStore) Uninstall(ctx context.Context, installationID int64) error {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	defer tx.Rollback()
	if _, err := tx.GitHubInstallation.Delete().Where(githubinstallation.InstallationIDEQ(installationID)).Exec(ctx); err != nil {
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
	return mapStoreError(tx.Commit())
}

func (s *installationStore) Get(ctx context.Context, id string) (GitHubInstallation, error) {
	entity, err := s.client.GitHubInstallation.Get(ctx, id)
	if err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	return installationFromEntity(entity), nil
}

func (s *installationStore) GetByInstallationID(ctx context.Context, id int64) (GitHubInstallation, error) {
	entity, err := s.client.GitHubInstallation.Query().Where(githubinstallation.InstallationIDEQ(id)).Only(ctx)
	if err != nil {
		return GitHubInstallation{}, mapStoreError(err)
	}
	return installationFromEntity(entity), nil
}

func (s *installationStore) List(ctx context.Context) ([]GitHubInstallation, error) {
	rows, err := s.client.GitHubInstallation.Query().All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]GitHubInstallation, 0, len(rows))
	for _, row := range rows {
		out = append(out, installationFromEntity(row))
	}
	return out, nil
}

func installationFromEntity(e *entclient.GitHubInstallation) GitHubInstallation {
	return GitHubInstallation{
		ID: e.ID, InstallationID: e.InstallationID, AccountLogin: e.AccountLogin,
		AccountType: e.AccountType, TargetType: e.TargetType, PermissionsJSON: e.PermissionsJSON,
		Suspended: e.Suspended, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// --- repositories ---
