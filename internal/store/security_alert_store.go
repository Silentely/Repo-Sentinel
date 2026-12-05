package store

import (
	"context"
	"errors"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/securityalert"
	"time"
)

type securityAlertStore struct {
	client     *entclient.Client
	readClient *entclient.Client
	// idsCache 由 storeImpl 共享（见 repoIDSets）；测试直构时可为 nil。
	idsCache *ttlValueCache[cachedRepoIDs]
}

func (s *securityAlertStore) effectiveReadClient() *entclient.Client {
	if s.readClient != nil {
		return s.readClient
	}
	return s.client
}

func (s *securityAlertStore) GetByIdentity(ctx context.Context, repoID, kind string, number int) (SecurityAlert, error) {
	entity, err := s.client.SecurityAlert.Query().
		Where(
			securityalert.RepositoryIDEQ(repoID),
			securityalert.AlertKindEQ(kind),
			securityalert.AlertNumberEQ(number),
		).Only(ctx)
	if err != nil {
		return SecurityAlert{}, mapStoreError(err)
	}
	return securityAlertFromEntity(entity), nil
}

func (s *securityAlertStore) UpsertIfNewer(ctx context.Context, in SecurityAlert) (SecurityAlert, bool, error) {
	now := time.Now().UTC()
	existing, err := s.GetByIdentity(ctx, in.RepositoryID, in.AlertKind, in.AlertNumber)
	if err == nil {
		if in.SourceUpdatedAt.Before(existing.SourceUpdatedAt) {
			return existing, false, nil
		}
		if in.SourceUpdatedAt.Equal(existing.SourceUpdatedAt) && in.StateHash == existing.StateHash {
			return existing, false, nil
		}
		entity, err := s.client.SecurityAlert.UpdateOneID(existing.ID).
			SetState(in.State).
			SetSeverity(in.Severity).
			SetRuleOrDependency(in.RuleOrDependency).
			SetDismissedReason(in.DismissedReason).
			SetHTMLURL(in.HTMLURL).
			SetSourceUpdatedAt(in.SourceUpdatedAt.UTC()).
			SetStateHash(in.StateHash).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			return SecurityAlert{}, false, mapStoreError(err)
		}
		return securityAlertFromEntity(entity), true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return SecurityAlert{}, false, err
	}
	if in.ID == "" {
		in.ID = newID()
	}
	entity, err := s.client.SecurityAlert.Create().
		SetID(in.ID).
		SetRepositoryID(in.RepositoryID).
		SetAlertKind(in.AlertKind).
		SetAlertNumber(in.AlertNumber).
		SetState(in.State).
		SetSeverity(in.Severity).
		SetRuleOrDependency(in.RuleOrDependency).
		SetDismissedReason(in.DismissedReason).
		SetHTMLURL(in.HTMLURL).
		SetSourceUpdatedAt(in.SourceUpdatedAt.UTC()).
		SetStateHash(in.StateHash).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return SecurityAlert{}, false, mapStoreError(err)
	}
	return securityAlertFromEntity(entity), true, nil
}

func (s *securityAlertStore) Get(ctx context.Context, id string) (SecurityAlert, error) {
	entity, err := s.client.SecurityAlert.Get(ctx, id)
	if err != nil {
		return SecurityAlert{}, mapStoreError(err)
	}
	return securityAlertFromEntity(entity), nil
}

func (s *securityAlertStore) SetIgnored(ctx context.Context, id string, ignored bool) error {
	err := s.client.SecurityAlert.UpdateOneID(id).
		SetIgnored(ignored).
		SetUpdatedAt(time.Now().UTC()).
		Exec(ctx)
	return mapStoreError(err)
}

func (s *securityAlertStore) List(ctx context.Context, f ListFilter) ([]SecurityAlert, PageResult, error) {
	f = NormalizeListFilter(f)
	rc := s.effectiveReadClient()
	q := rc.SecurityAlert.Query()
	if f.RepositoryID != "" {
		q = q.Where(securityalert.RepositoryIDEQ(f.RepositoryID))
		if visible, err := rc.Repository.Query().Where(repository.IDEQ(f.RepositoryID), visibleMonitorRepository).Exist(ctx); err != nil {
			return nil, PageResult{}, mapStoreError(err)
		} else if !visible {
			return nil, PageResult{Page: f.Page, PerPage: f.PerPage}, nil
		}
	} else if !f.IncludeArchivedRepos {
		ids, err := activeRepositoryIDs(ctx, rc, s.idsCache)
		if err != nil {
			return nil, PageResult{}, err
		}
		if len(ids) == 0 {
			return []SecurityAlert{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: 0}, nil
		}
		q = q.Where(securityalert.RepositoryIDIn(ids...))
	}
	if f.Kind != "" {
		q = q.Where(securityalert.AlertKindEQ(f.Kind))
	}
	if f.State != "" {
		q = q.Where(securityalert.StateEQ(f.State))
	}
	if f.OnlyIgnored {
		q = q.Where(securityalert.IgnoredEQ(true))
	} else if !f.IncludeIgnored {
		q = q.Where(securityalert.IgnoredEQ(false))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []SecurityAlert{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(securityalert.FieldSourceUpdatedAt), entclient.Asc(securityalert.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]SecurityAlert, 0, len(rows))
	repoIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, securityAlertFromEntity(row))
		repoIDs = append(repoIDs, row.RepositoryID)
	}
	names := repositoryNames(ctx, s.client, repoIDs, s.idsCache)
	for i := range out {
		if n, ok := names[out[i].RepositoryID]; ok {
			out[i].RepositoryFullName = n
		}
	}
	return out, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

func (s *securityAlertStore) CountOpen(ctx context.Context) (int, error) {
	ids, err := activeRepositoryIDs(ctx, s.client, s.idsCache)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := s.client.SecurityAlert.Query().Where(
		securityalert.StateIn("open", "reopened"),
		securityalert.IgnoredEQ(false),
		securityalert.RepositoryIDIn(ids...),
	).Count(ctx)
	return n, mapStoreError(err)
}

// ListByRepoKind 返回某仓库某类型全量本地告警（不分状态、按编号升序）。
// 对账差集用：告警数量有界（GitHub 侧上限数百条），无需分页。
func (s *securityAlertStore) ListByRepoKind(ctx context.Context, repoID, kind string) ([]SecurityAlert, error) {
	rows, err := s.client.SecurityAlert.Query().
		Where(
			securityalert.RepositoryIDEQ(repoID),
			securityalert.AlertKindEQ(kind),
		).
		Order(entclient.Asc(securityalert.FieldAlertNumber)).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]SecurityAlert, 0, len(rows))
	for _, row := range rows {
		out = append(out, securityAlertFromEntity(row))
	}
	return out, nil
}

func securityAlertFromEntity(e *entclient.SecurityAlert) SecurityAlert {
	return SecurityAlert{
		ID: e.ID, RepositoryID: e.RepositoryID, AlertKind: e.AlertKind, AlertNumber: e.AlertNumber,
		State: e.State, Severity: e.Severity, RuleOrDependency: e.RuleOrDependency,
		DismissedReason: e.DismissedReason, HTMLURL: e.HTMLURL, SourceUpdatedAt: e.SourceUpdatedAt,
		StateHash: e.StateHash, Ignored: e.Ignored, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// --- events ---
