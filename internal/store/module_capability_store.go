package store

import (
	"context"
	"strings"
	"time"

	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/modulecapabilitypolicy"
)

type moduleCapabilityStore struct {
	client     *entclient.Client
	invalidate func()
}

func (s *moduleCapabilityStore) Get(ctx context.Context, accountID int64, repositoryID string, module string) (ModuleCapabilityPolicy, error) {
	entity, err := s.client.ModuleCapabilityPolicy.Query().
		Where(
			modulecapabilitypolicy.AccountIDEQ(accountID),
			modulecapabilitypolicy.RepositoryIDEQ(strings.TrimSpace(repositoryID)),
			modulecapabilitypolicy.ModuleEQ(strings.TrimSpace(module)),
		).
		Only(ctx)
	if err != nil {
		return ModuleCapabilityPolicy{}, mapStoreError(err)
	}
	return moduleCapabilityFromEntity(entity), nil
}

func (s *moduleCapabilityStore) ListByAccount(ctx context.Context, accountID int64, repositoryID string) ([]ModuleCapabilityPolicy, error) {
	rows, err := s.client.ModuleCapabilityPolicy.Query().
		Where(
			modulecapabilitypolicy.AccountIDEQ(accountID),
			modulecapabilitypolicy.RepositoryIDEQ(strings.TrimSpace(repositoryID)),
		).
		Order(entclient.Asc(modulecapabilitypolicy.FieldModule)).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]ModuleCapabilityPolicy, 0, len(rows))
	for _, row := range rows {
		out = append(out, moduleCapabilityFromEntity(row))
	}
	return out, nil
}

func (s *moduleCapabilityStore) Upsert(ctx context.Context, in ModuleCapabilityPolicy) (ModuleCapabilityPolicy, error) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	repoID := strings.TrimSpace(in.RepositoryID)
	module := strings.TrimSpace(in.Module)

	existing, err := s.client.ModuleCapabilityPolicy.Query().
		Where(
			modulecapabilitypolicy.AccountIDEQ(in.AccountID),
			modulecapabilitypolicy.RepositoryIDEQ(repoID),
			modulecapabilitypolicy.ModuleEQ(module),
		).
		Only(ctx)
	if err == nil {
		entity, err := s.client.ModuleCapabilityPolicy.UpdateOneID(existing.ID).
			SetEnabled(in.Enabled).
			SetAutoEnabled(in.AutoEnabled).
			SetManualReadEnabled(in.ManualReadEnabled).
			SetWriteEnabled(in.WriteEnabled).
			SetUpdatedBy(strings.TrimSpace(in.UpdatedBy)).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			return ModuleCapabilityPolicy{}, mapStoreError(err)
		}
		if s.invalidate != nil {
			s.invalidate()
		}
		return moduleCapabilityFromEntity(entity), nil
	}
	if mapStoreError(err) != ErrNotFound {
		return ModuleCapabilityPolicy{}, mapStoreError(err)
	}

	if in.ID == "" {
		in.ID = newID()
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}
	entity, err := s.client.ModuleCapabilityPolicy.Create().
		SetID(in.ID).
		SetAccountID(in.AccountID).
		SetRepositoryID(repoID).
		SetModule(module).
		SetEnabled(in.Enabled).
		SetAutoEnabled(in.AutoEnabled).
		SetManualReadEnabled(in.ManualReadEnabled).
		SetWriteEnabled(in.WriteEnabled).
		SetUpdatedBy(strings.TrimSpace(in.UpdatedBy)).
		SetCreatedAt(in.CreatedAt.UTC()).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return ModuleCapabilityPolicy{}, mapStoreError(err)
	}
	if s.invalidate != nil {
		s.invalidate()
	}
	return moduleCapabilityFromEntity(entity), nil
}

func (s *moduleCapabilityStore) Delete(ctx context.Context, accountID int64, repositoryID string, module string) error {
	_, err := s.client.ModuleCapabilityPolicy.Delete().
		Where(
			modulecapabilitypolicy.AccountIDEQ(accountID),
			modulecapabilitypolicy.RepositoryIDEQ(strings.TrimSpace(repositoryID)),
			modulecapabilitypolicy.ModuleEQ(strings.TrimSpace(module)),
		).
		Exec(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	if s.invalidate != nil {
		s.invalidate()
	}
	return nil
}

func moduleCapabilityFromEntity(e *entclient.ModuleCapabilityPolicy) ModuleCapabilityPolicy {
	return ModuleCapabilityPolicy{
		ID:                e.ID,
		AccountID:         e.AccountID,
		RepositoryID:      e.RepositoryID,
		Module:            e.Module,
		Enabled:           e.Enabled,
		AutoEnabled:       e.AutoEnabled,
		ManualReadEnabled: e.ManualReadEnabled,
		WriteEnabled:      e.WriteEnabled,
		UpdatedBy:         e.UpdatedBy,
		CreatedAt:         e.CreatedAt,
		UpdatedAt:         e.UpdatedAt,
	}
}
