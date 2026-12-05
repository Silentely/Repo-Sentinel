package store

import (
	"context"
	entsql "entgo.io/ent/dialect/sql"
	"fmt"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/event"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/githubinstallation"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/notificationoutbox"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repostatsnapshot"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/securityalert"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/synccursor"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/systemsetting"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workflowrun"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workitem"
	"time"
)

type repositoryStore struct {
	client *entclient.Client
	// idsCache 与 storeImpl 共享：写路径成功后失效，保证活跃/归档集合立即可见。
	idsCache *ttlValueCache[cachedRepoIDs]
	// settingsCache 与 storeImpl 共享：级联删除直删 ai.pr_review.* 等设置键后
	// 须逐键失效，否则 5s TTL 内 Settings().Get 仍可能返回已删除的数据。nil 安全。
	settingsCache        *settingsCache
	onIDsInvalidate      func()
	onSettingsInvalidate func(string)
}

func (s *repositoryStore) invalidateIDs() {
	if s.onIDsInvalidate != nil {
		s.onIDsInvalidate()
		return
	}
	s.idsCache.Invalidate()
}

func (s *repositoryStore) invalidateSetting(key string) {
	if s.onSettingsInvalidate != nil {
		s.onSettingsInvalidate(key)
		return
	}
	s.settingsCache.Invalidate(key)
}

func (s *repositoryStore) Upsert(ctx context.Context, in Repository) (Repository, error) {
	now := time.Now().UTC()
	var existing *entclient.Repository
	var err error
	if in.ID != "" {
		existing, err = s.client.Repository.Get(ctx, in.ID)
		if err != nil && mapStoreError(err) != ErrNotFound {
			return Repository{}, mapStoreError(err)
		}
	}
	if existing == nil && in.GitHubRepoID != nil && *in.GitHubRepoID > 0 {
		existing, err = s.client.Repository.Query().Where(repository.GithubRepoIDEQ(*in.GitHubRepoID)).Only(ctx)
		if err != nil && mapStoreError(err) != ErrNotFound {
			return Repository{}, mapStoreError(err)
		}
	}
	if existing == nil {
		existing, err = s.client.Repository.Query().Where(repository.FullNameEQ(in.FullName)).Only(ctx)
		if err != nil && mapStoreError(err) != ErrNotFound {
			return Repository{}, mapStoreError(err)
		}
	}
	if existing != nil {
		// 类型降级守卫：安装仓改判为外部仓会退出安装对账并改走匿名轮询，私有仓随即被
		// 404 钉成 unavailable 并永久跳过（ingestGate / RepoAllowsKind / ReconcileAll /
		// PollAll 全部跳过），属于监控能力的静默丢失。采集方式由安装事件与设置页决定，
		// 任何写路径都不得单方面改写它。
		if in.Type != existing.Type && existing.Type == RepositoryTypeInstallation {
			return Repository{}, fmt.Errorf(
				"store: cannot reclassify installation repository %q as %s", existing.FullName, in.Type)
		}
		// 能力开关由 UpdateSettings 单独管理；Upsert 仅同步元数据，保留用户配置。
		upd := s.client.Repository.UpdateOneID(existing.ID).
			SetType(in.Type).
			SetSyncStatus(in.SyncStatus).
			SetOwner(in.Owner).
			SetName(in.Name).
			SetFullName(in.FullName).
			SetIsArchived(in.IsArchived).
			SetIsPrivate(in.IsPrivate).
			SetHTMLURL(in.HTMLURL).
			SetDefaultBranch(in.DefaultBranch).
			SetLastSyncErrorCode(in.LastSyncErrorCode).
			SetUpdatedAt(now)
		if in.GitHubRepoID != nil {
			upd.SetGithubRepoID(*in.GitHubRepoID)
		}
		if in.InstallationID != nil {
			upd.SetInstallationID(*in.InstallationID)
		}
		if in.BaselineStartedAt != nil {
			upd.SetBaselineStartedAt(*in.BaselineStartedAt)
		}
		if in.BaselineFinishedAt != nil {
			upd.SetBaselineFinishedAt(*in.BaselineFinishedAt)
		}
		if in.LastSyncedAt != nil {
			upd.SetLastSyncedAt(*in.LastSyncedAt)
		}
		entity, err := upd.Save(ctx)
		if err != nil {
			return Repository{}, mapStoreError(err)
		}
		s.invalidateIDs()
		return repositoryFromEntity(entity), nil
	}
	if in.ID == "" {
		in.ID = newID()
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = now
	}
	if in.SyncStatus == "" {
		in.SyncStatus = SyncStatusBaseline
	}
	c := s.client.Repository.Create().
		SetID(in.ID).
		SetType(in.Type).
		SetSyncStatus(in.SyncStatus).
		SetOwner(in.Owner).
		SetName(in.Name).
		SetFullName(in.FullName).
		SetIsArchived(in.IsArchived).
		SetIsPrivate(in.IsPrivate).
		SetHTMLURL(in.HTMLURL).
		SetDefaultBranch(in.DefaultBranch).
		SetLastSyncErrorCode(in.LastSyncErrorCode).
		SetCreatedAt(in.CreatedAt.UTC()).
		SetUpdatedAt(now)
	if in.GitHubRepoID != nil {
		c.SetGithubRepoID(*in.GitHubRepoID)
	}
	if in.InstallationID != nil {
		c.SetInstallationID(*in.InstallationID)
	}
	// 与更新路径保持一致：可选时间字段在创建时同样要落库。
	if in.BaselineStartedAt != nil {
		c.SetBaselineStartedAt(*in.BaselineStartedAt)
	}
	if in.BaselineFinishedAt != nil {
		c.SetBaselineFinishedAt(*in.BaselineFinishedAt)
	}
	if in.LastSyncedAt != nil {
		c.SetLastSyncedAt(*in.LastSyncedAt)
	}
	entity, err := c.Save(ctx)
	if err != nil {
		return Repository{}, mapStoreError(err)
	}
	s.invalidateIDs()
	return repositoryFromEntity(entity), nil
}

func (s *repositoryStore) Get(ctx context.Context, id string) (Repository, error) {
	entity, err := s.client.Repository.Get(ctx, id)
	if err != nil {
		return Repository{}, mapStoreError(err)
	}
	return repositoryFromEntity(entity), nil
}

func (s *repositoryStore) GetByFullName(ctx context.Context, fullName string) (Repository, error) {
	entity, err := s.client.Repository.Query().Where(repository.FullNameEQ(fullName)).Only(ctx)
	if err != nil {
		return Repository{}, mapStoreError(err)
	}
	return repositoryFromEntity(entity), nil
}

func (s *repositoryStore) GetByGitHubRepoID(ctx context.Context, githubID int64) (Repository, error) {
	entity, err := s.client.Repository.Query().Where(repository.GithubRepoIDEQ(githubID)).Only(ctx)
	if err != nil {
		return Repository{}, mapStoreError(err)
	}
	return repositoryFromEntity(entity), nil
}

func (s *repositoryStore) List(ctx context.Context, f ListFilter) ([]Repository, PageResult, error) {
	f = NormalizeListFilter(f)
	q := s.client.Repository.Query().Where(visibleMonitorRepository)
	if f.Kind != "" {
		q = q.Where(repository.TypeEQ(f.Kind))
	}
	if f.Status != "" {
		q = q.Where(repository.SyncStatusEQ(f.Status))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	if total == 0 || (f.Page-1)*f.PerPage >= total {
		return []Repository{}, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
	}
	rows, err := q.Order(entclient.Desc(repository.FieldUpdatedAt), entclient.Asc(repository.FieldID)).
		Offset((f.Page - 1) * f.PerPage).Limit(f.PerPage).All(ctx)
	if err != nil {
		return nil, PageResult{}, mapStoreError(err)
	}
	out := make([]Repository, 0, len(rows))
	for _, row := range rows {
		out = append(out, repositoryFromEntity(row))
	}
	return out, PageResult{Page: f.Page, PerPage: f.PerPage, Total: total}, nil
}

// visibleMonitorRepository requires a current, enabled binding for installation repositories.
func visibleMonitorRepository(repos *entsql.Selector) {
	installations := entsql.Table(githubinstallation.Table)
	active := entsql.Select(installations.C(githubinstallation.FieldID)).From(installations).
		Where(entsql.And(
			entsql.Or(
				entsql.ColumnsEQ(installations.C(githubinstallation.FieldID), repos.C(repository.FieldInstallationID)),
				entsql.P(func(b *entsql.Builder) {
					b.WriteString("CAST(").Ident(installations.C(githubinstallation.FieldInstallationID)).
						WriteString(" AS TEXT) = ").Ident(repos.C(repository.FieldInstallationID))
				}),
			),
			entsql.EQ(installations.C(githubinstallation.FieldRevoked), false),
			entsql.NEQ(installations.C(githubinstallation.FieldSuspended), "true"),
			entsql.EQ(installations.C(githubinstallation.FieldMonitorEnabled), true),
		))
	repos.Where(entsql.Or(
		entsql.NEQ(repos.C(repository.FieldType), RepositoryTypeInstallation),
		entsql.Exists(active),
	))
}

// ConvergeArchived repairs historical archive flags outside the candidate limit.
func (s *repositoryStore) ConvergeArchived(ctx context.Context, repoType string) error {
	count, err := s.client.Repository.Update().Where(
		repository.TypeEQ(repoType),
		repository.IsArchivedEQ(true),
		repository.SyncStatusNotIn(SyncStatusArchived, SyncStatusUnavailable),
	).SetSyncStatus(SyncStatusArchived).
		SetMonitorEnabled(false).SetIssuesEnabled(false).SetPrEnabled(false).
		SetActionsEnabled(false).SetAlertsEnabled(false).SetStarsEnabled(false).
		SetWatchesEnabled(false).SetUpdatedAt(time.Now().UTC()).Save(ctx)
	if count > 0 {
		s.invalidateIDs()
	}
	return mapStoreError(err)
}

func (s *repositoryStore) ListSyncCandidates(ctx context.Context, repoType string, limit int) ([]Repository, error) {
	if limit <= 0 {
		limit = 20
	}
	query := s.client.Repository.Query().
		Where(
			repository.TypeEQ(repoType),
			repository.MonitorEnabledEQ(true),
			repository.IsArchivedEQ(false),
			repository.SyncStatusNotIn(SyncStatusArchived, SyncStatusUnavailable),
		)
	if repoType == RepositoryTypeInstallation {
		query.Where(func(repos *entsql.Selector) {
			installations := entsql.Table(githubinstallation.Table)
			bound := entsql.Select(installations.C(githubinstallation.FieldID)).
				From(installations).
				Where(entsql.And(
					entsql.NEQ(installations.C(githubinstallation.FieldSuspended), "true"),
					entsql.EQ(installations.C(githubinstallation.FieldRevoked), false),
					entsql.EQ(installations.C(githubinstallation.FieldMonitorEnabled), true),
					entsql.Or(
						entsql.ColumnsEQ(installations.C(githubinstallation.FieldID), repos.C(repository.FieldInstallationID)),
						entsql.P(func(b *entsql.Builder) {
							b.WriteString("CAST(").Ident(installations.C(githubinstallation.FieldInstallationID)).
								WriteString(" AS TEXT) = ").Ident(repos.C(repository.FieldInstallationID))
						}),
					),
				))
			repos.Where(entsql.Exists(bound))
		})
	}
	rows, err := query.
		Order(repository.ByLastSyncedAt(entsql.OrderAsc(), entsql.OrderNullsFirst()), repository.ByID()).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	out := make([]Repository, 0, len(rows))
	for _, row := range rows {
		out = append(out, repositoryFromEntity(row))
	}
	return out, nil
}

func (s *repositoryStore) UpdateSyncStatus(ctx context.Context, id, status string) error {
	err := s.client.Repository.UpdateOneID(id).
		SetSyncStatus(status).
		SetUpdatedAt(time.Now().UTC()).
		Exec(ctx)
	if err == nil {
		s.invalidateIDs()
	}
	return mapStoreError(err)
}

// DeleteRepository 级联删除仓库及其全部关联数据，整体在一个事务内完成。
// 删除顺序：先取该仓库的事件 ID，删除引用这些事件的 Outbox 投递（通知正文虽已快照，
// 但事件与仓库行即将消失，继续投递没有意义）；再删事件、工作项、运行、告警、游标与
// 指标快照；最后删仓库行本身。仓库不存在时返回 ErrNotFound，调用方可按幂等语义忽略。
func (s *repositoryStore) DeleteRepository(ctx context.Context, id string) error {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	defer func() { _ = tx.Rollback() }()

	eventIDs, err := tx.Event.Query().Where(event.RepositoryIDEQ(id)).IDs(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	if len(eventIDs) > 0 {
		if _, err := tx.NotificationOutbox.Delete().
			Where(notificationoutbox.EventIDIn(eventIDs...)).Exec(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	if _, err := tx.Event.Delete().Where(event.RepositoryIDEQ(id)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	// 清理该仓库所有 WorkItem 关联的 PR 审查等系统设置
	workItemIDs, err := tx.WorkItem.Query().Where(workitem.RepositoryIDEQ(id)).IDs(ctx)
	if err != nil {
		return mapStoreError(err)
	}
	var reviewKeys []string
	if len(workItemIDs) > 0 {
		reviewKeys = make([]string, 0, len(workItemIDs)*2)
		for _, wid := range workItemIDs {
			reviewKeys = append(reviewKeys, "ai.pr_review."+wid)
			reviewKeys = append(reviewKeys, "ai.issue_triage."+wid)
		}
		if _, err := tx.SystemSetting.Delete().Where(systemsetting.KeyIn(reviewKeys...)).Exec(ctx); err != nil {
			return mapStoreError(err)
		}
	}
	if _, err := tx.WorkItem.Delete().Where(workitem.RepositoryIDEQ(id)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	if _, err := tx.WorkflowRun.Delete().Where(workflowrun.RepositoryIDEQ(id)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	if _, err := tx.SecurityAlert.Delete().Where(securityalert.RepositoryIDEQ(id)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	if _, err := tx.SyncCursor.Delete().Where(synccursor.RepositoryIDEQ(id)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	if _, err := tx.RepoStatSnapshot.Delete().Where(repostatsnapshot.RepositoryIDEQ(id)).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	if err := tx.Repository.DeleteOneID(id).Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	if err := tx.Commit(); err != nil {
		return mapStoreError(err)
	}
	s.invalidateIDs()
	// 事务内直删的设置键绕过了 settingsStore.Upsert 的缓存失效路径，这里逐键失效，
	// 保证删除后立即不可见（而非等待 5s TTL 过期）。
	for _, key := range reviewKeys {
		s.invalidateSetting(key)
	}
	return nil
}

func (s *repositoryStore) UpdateSettings(ctx context.Context, id string, settings RepositorySettings) error {
	upd := s.client.Repository.UpdateOneID(id).SetUpdatedAt(time.Now().UTC())
	if settings.MonitorEnabled != nil {
		upd.SetMonitorEnabled(*settings.MonitorEnabled)
	}
	if settings.IssuesEnabled != nil {
		upd.SetIssuesEnabled(*settings.IssuesEnabled)
	}
	if settings.PrEnabled != nil {
		upd.SetPrEnabled(*settings.PrEnabled)
	}
	if settings.ActionsEnabled != nil {
		upd.SetActionsEnabled(*settings.ActionsEnabled)
	}
	if settings.AlertsEnabled != nil {
		upd.SetAlertsEnabled(*settings.AlertsEnabled)
	}
	if settings.StarsEnabled != nil {
		upd.SetStarsEnabled(*settings.StarsEnabled)
	}
	if settings.WatchesEnabled != nil {
		upd.SetWatchesEnabled(*settings.WatchesEnabled)
	}
	if settings.IsArchived != nil {
		upd.SetIsArchived(*settings.IsArchived)
		if *settings.IsArchived {
			// 归档时联动关闭所有能力开关，避免界面显示矛盾。
			upd.SetSyncStatus(SyncStatusArchived)
			upd.SetMonitorEnabled(false)
			upd.SetIssuesEnabled(false)
			upd.SetPrEnabled(false)
			upd.SetActionsEnabled(false)
			upd.SetAlertsEnabled(false)
			upd.SetStarsEnabled(false)
			upd.SetWatchesEnabled(false)
		} else {
			// 取消归档时恢复所有能力开关。
			upd.SetSyncStatus(SyncStatusActive)
			upd.SetMonitorEnabled(true)
			upd.SetIssuesEnabled(true)
			upd.SetPrEnabled(true)
			upd.SetActionsEnabled(true)
			upd.SetAlertsEnabled(true)
			upd.SetStarsEnabled(true)
			upd.SetWatchesEnabled(true)
		}
	}
	if err := upd.Exec(ctx); err != nil {
		return mapStoreError(err)
	}
	s.invalidateIDs()
	return nil
}

func (s *repositoryStore) CountByType(ctx context.Context, repoType string) (int, error) {
	n, err := s.client.Repository.Query().Where(repository.TypeEQ(repoType)).Count(ctx)
	return n, mapStoreError(err)
}

func repositoryFromEntity(e *entclient.Repository) Repository {
	return Repository{
		ID: e.ID, Type: e.Type, SyncStatus: e.SyncStatus, GitHubRepoID: e.GithubRepoID,
		Owner: e.Owner, Name: e.Name, FullName: e.FullName, InstallationID: e.InstallationID,
		IsArchived: e.IsArchived, IsPrivate: e.IsPrivate,
		MonitorEnabled: e.MonitorEnabled, IssuesEnabled: e.IssuesEnabled,
		PrEnabled: e.PrEnabled, ActionsEnabled: e.ActionsEnabled, AlertsEnabled: e.AlertsEnabled,
		StarsEnabled: e.StarsEnabled, WatchesEnabled: e.WatchesEnabled,
		HTMLURL: e.HTMLURL, DefaultBranch: e.DefaultBranch,
		BaselineStartedAt: e.BaselineStartedAt, BaselineFinishedAt: e.BaselineFinishedAt,
		LastSyncedAt: e.LastSyncedAt, LastSyncErrorCode: e.LastSyncErrorCode,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}
