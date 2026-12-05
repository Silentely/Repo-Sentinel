package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncbranchmapping"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/forksyncstate"
)

type ForkSyncBranchMapping struct {
	ID             string           `json:"id"`
	InstallationID int64            `json:"installation_id"`
	GitHubRepoID   int64            `json:"github_repo_id"`
	SourceBranch   string           `json:"source_branch"`
	TargetBranch   string           `json:"target_branch"`
	Enabled        bool             `json:"enabled"`
	Strategy       string           `json:"strategy,omitempty"`
	PeriodMinutes  int              `json:"period_minutes,omitempty"`
	ConfigVersion  string           `json:"config_version"`
	LastResult     *ForkSyncRunItem `json:"last_result,omitempty"`
	LastSyncedAt   *time.Time       `json:"last_synced_at,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
}

type ForkSyncBranchMappingStore interface {
	List(context.Context, int64) ([]ForkSyncBranchMapping, error)
	MinimumPeriod(context.Context, []int64) (int, error)
	Replace(context.Context, int64, int64, []ForkSyncBranchMapping) error
	SaveResult(context.Context, ForkSyncBranchMapping, ForkSyncRunItem) error
}

func (s *forkSyncBranchMappingStore) MinimumPeriod(ctx context.Context, installationIDs []int64) (int, error) {
	if len(installationIDs) == 0 {
		return 0, nil
	}
	row, err := s.store.client.ForkSyncBranchMapping.Query().
		Where(forksyncbranchmapping.EnabledEQ(true), forksyncbranchmapping.InstallationIDIn(installationIDs...),
			forksyncbranchmapping.PeriodMinutesGTE(5)).
		Order(forksyncbranchmapping.ByPeriodMinutes()).First(ctx)
	if entclient.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, mapStoreError(err)
	}
	return row.PeriodMinutes, nil
}

type forkSyncBranchMappingStore struct{ store *storeImpl }

func (s *storeImpl) ForkSyncBranchMappings() ForkSyncBranchMappingStore {
	return &forkSyncBranchMappingStore{store: s}
}

func (s *forkSyncBranchMappingStore) List(ctx context.Context, repoID int64) ([]ForkSyncBranchMapping, error) {
	rows, err := s.store.client.ForkSyncBranchMapping.Query().
		Where(forksyncbranchmapping.GithubRepoIDEQ(repoID)).
		Order(forksyncbranchmapping.ByID()).All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]ForkSyncBranchMapping, 0, len(rows))
	for _, row := range rows {
		item := ForkSyncBranchMapping{
			ID: row.ID, InstallationID: row.InstallationID, GitHubRepoID: row.GithubRepoID,
			SourceBranch: row.SourceBranch, TargetBranch: row.TargetBranch, Enabled: row.Enabled,
			Strategy: row.Strategy, PeriodMinutes: row.PeriodMinutes, ConfigVersion: row.ConfigVersion,
			CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			LastSyncedAt: row.LastSyncedAt,
		}
		if len(row.LastResult) > 0 {
			if err := json.Unmarshal(row.LastResult, &item.LastResult); err != nil {
				return nil, err
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *forkSyncBranchMappingStore) Replace(ctx context.Context, repoID, installationID int64, mappings []ForkSyncBranchMapping) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().Replace(ctx, repoID, installationID, mappings)
		})
	}
	if repoID <= 0 || installationID <= 0 || len(mappings) > 100 {
		return fmt.Errorf("invalid Fork Sync mapping configuration")
	}
	if err := s.lockRepository(ctx, repoID); err != nil {
		return err
	}
	client := s.store.client.ForkSyncBranchMapping
	existing, err := s.List(ctx, repoID)
	if err != nil {
		return err
	}
	type branches struct{ source, target string }
	previous := make(map[branches]ForkSyncBranchMapping, len(existing))
	byID := make(map[string]ForkSyncBranchMapping, len(existing))
	for _, item := range existing {
		previous[branches{item.SourceBranch, item.TargetBranch}] = item
		byID[item.ID] = item
	}
	if _, err := client.Delete().Where(forksyncbranchmapping.GithubRepoIDEQ(repoID)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	now := time.Now().UTC()
	used := make(map[string]bool, len(mappings))
	for _, item := range mappings {
		old := previous[branches{item.SourceBranch, item.TargetBranch}]
		if item.ID != "" {
			var found bool
			old, found = byID[item.ID]
			if !found || used[item.ID] || (item.ConfigVersion != "" && item.ConfigVersion != old.ConfigVersion) {
				return ErrConflict
			}
		}
		if old.ID != "" && used[old.ID] {
			return ErrConflict
		}
		used[old.ID] = old.ID != ""
		id, created, version := newID(), now, newID()
		if old.ID != "" {
			id, created = old.ID, old.CreatedAt
			if old.SourceBranch == item.SourceBranch && old.TargetBranch == item.TargetBranch &&
				old.Enabled == item.Enabled && old.Strategy == item.Strategy && old.PeriodMinutes == item.PeriodMinutes && old.InstallationID == installationID {
				version = old.ConfigVersion
			}
		}
		create := client.Create().SetID(id).SetGithubRepoID(repoID).SetInstallationID(installationID).
			SetSourceBranch(item.SourceBranch).SetTargetBranch(item.TargetBranch).SetEnabled(item.Enabled).
			SetStrategy(item.Strategy).SetPeriodMinutes(item.PeriodMinutes).SetConfigVersion(version).
			SetCreatedAt(created).SetUpdatedAt(now)
		if old.SourceBranch == item.SourceBranch && old.TargetBranch == item.TargetBranch && old.InstallationID == installationID {
			create.SetNillableLastSyncedAt(old.LastSyncedAt)
			if old.LastResult != nil {
				encoded, err := json.Marshal(old.LastResult)
				if err != nil {
					return err
				}
				create.SetLastResult(encoded)
			}
		}
		if err := create.Exec(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	return nil
}

func (s *forkSyncBranchMappingStore) SaveResult(ctx context.Context, mapping ForkSyncBranchMapping, item ForkSyncRunItem) error {
	if !s.store.inTx {
		return s.store.WithTx(ctx, func(tx Store) error {
			return tx.ForkSyncBranchMappings().SaveResult(ctx, mapping, item)
		})
	}
	if err := s.lockRepository(ctx, mapping.GitHubRepoID); err != nil {
		return err
	}
	if item.MappingID != mapping.ID || item.GitHubRepoID != mapping.GitHubRepoID ||
		item.SourceBranch != mapping.SourceBranch || item.TargetBranch != mapping.TargetBranch {
		return fmt.Errorf("Fork Sync result does not match its branch mapping")
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	update := s.store.client.ForkSyncBranchMapping.UpdateOneID(mapping.ID).
		Where(forksyncbranchmapping.ConfigVersionEQ(mapping.ConfigVersion)).
		SetLastResult(encoded)
	if item.Status == "synced" && item.FinishedAt != nil {
		update.SetLastSyncedAt(*item.FinishedAt)
	}
	return mapStoreError(update.Exec(ctx))
}

// Serialize replacements and observations on a stable repository row, including
// transitions through an empty mapping set. Do not alter its observation version.
func (s *forkSyncBranchMappingStore) lockRepository(ctx context.Context, repoID int64) error {
	query := s.store.client.ForkSyncState.Query().Where(forksyncstate.IDEQ(repoID))
	if s.store.driver.Dialect() == dialect.Postgres {
		query.Where(func(selector *entsql.Selector) { selector.ForUpdate() })
	}
	_, err := query.Only(ctx)
	return mapStoreError(err)
}
