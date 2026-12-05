package store

import (
	"context"
	entsql "entgo.io/ent/dialect/sql"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/notificationchannel"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/predicate"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repository"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/repostatsnapshot"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/securityalert"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workflowrun"
	"github.com/Silentely/Repo-Sentinel/internal/store/ent/workitem"
	"time"
)

// Dashboard 聚合统计。结果按 dashboardCacheTTL 短缓存：统计容忍秒级陈旧
// （前端 30s 轮询，直读时 3s 内命中缓存），不做逐写失效；
// 活跃/归档清单经 repoIDSets 短缓存，与各列表/计数查询共享同一份仓库扫描。
func (s *storeImpl) Dashboard(ctx context.Context) (DashboardStats, error) {
	if cached, ok := s.dashboardCache.Get(); ok {
		return cached, nil
	}
	rc := s.effectiveReadClient()
	var stats DashboardStats
	sets, err := repoIDSets(ctx, rc, s.repoIDsCache)
	if err != nil {
		return stats, err
	}
	activeIDs, archivedIDs := sets.active, sets.archived
	if len(activeIDs) == 0 {
		stats.OpenIssues = 0
		stats.OpenPulls = 0
		stats.FailedActions = 0
		stats.OpenSecurity = 0
	} else {
		// Issues 与 PR 同在 work_items 表：一次按 kind 分组的聚合取回两个计数，
		// 消掉原先两次全表计数各自的往返。
		var workRows []struct {
			Kind  string
			Count int
		}
		if err := rc.WorkItem.Query().Where(
			workitem.StateEQ("open"),
			workitem.IgnoredEQ(false),
			workitem.RepositoryIDIn(activeIDs...),
		).GroupBy(workitem.FieldKind).
			Aggregate(func(sel *entsql.Selector) string { return entsql.Count("*") }).
			Scan(ctx, &workRows); err != nil {
			return stats, mapStoreError(err)
		}
		for _, row := range workRows {
			switch row.Kind {
			case WorkItemKindIssue:
				stats.OpenIssues = row.Count
			case WorkItemKindPR:
				stats.OpenPulls = row.Count
			}
		}
		if stats.FailedActions, err = rc.WorkflowRun.Query().Where(
			workflowrun.ConclusionIn(FailedConclusions()...),
			workflowrun.IgnoredEQ(false),
			workflowrun.RepositoryIDIn(activeIDs...),
		).Count(ctx); err != nil {
			return stats, mapStoreError(err)
		}
		if stats.OpenSecurity, err = rc.SecurityAlert.Query().Where(
			securityalert.StateIn("open", "reopened"),
			securityalert.IgnoredEQ(false),
			securityalert.RepositoryIDIn(activeIDs...),
		).Count(ctx); err != nil {
			return stats, mapStoreError(err)
		}
	}
	if stats.Events24h, err = countEventsSince(ctx, rc, time.Now().UTC().Add(-24*time.Hour), archivedIDs); err != nil {
		return stats, err
	}
	if stats.OutboxDead, err = s.Outbox().CountByStatus(ctx, OutboxDead); err != nil {
		return stats, err
	}
	// 活跃/基线同时只需 repositories 表一次按 sync_status 分组的聚合。
	var repoRows []struct {
		SyncStatus string `sql:"sync_status"`
		Count      int
	}
	if err := rc.Repository.Query().
		Where(visibleMonitorRepository, repository.MonitorEnabledEQ(true), repository.IsArchivedEQ(false)).
		GroupBy(repository.FieldSyncStatus).
		Aggregate(func(sel *entsql.Selector) string { return entsql.Count("*") }).
		Scan(ctx, &repoRows); err != nil {
		return stats, mapStoreError(err)
	}
	for _, row := range repoRows {
		switch row.SyncStatus {
		case SyncStatusActive:
			stats.ReposActive = row.Count
		case SyncStatusBaseline:
			stats.ReposBaseline = row.Count
		}
	}
	channels, err := rc.NotificationChannel.Query().Where(notificationchannel.EnabledEQ(true)).Count(ctx)
	if err != nil {
		return stats, mapStoreError(err)
	}
	stats.ChannelsEnabled = channels

	// 活跃仓库新鲜度遥测：过滤 sync_status IN ('active', 'baseline_sync') AND is_archived = false
	activeRepos, err := rc.Repository.Query().
		Where(
			visibleMonitorRepository,
			repository.SyncStatusIn(SyncStatusActive, SyncStatusBaseline),
			repository.MonitorEnabledEQ(true),
			repository.IsArchivedEQ(false),
		).
		All(ctx)
	if err != nil {
		return stats, mapStoreError(err)
	}

	now := time.Now().UTC()
	freshness := &SyncFreshnessSummary{
		AsOf: now,
	}
	if len(activeRepos) > 0 {
		var maxLag int64 = -1
		var mostLaggedName string
		var laggingCount int
		var hasSyncError bool

		for _, repo := range activeRepos {
			if repo.LastSyncErrorCode != "" {
				hasSyncError = true
			}
			var lag int64
			if repo.LastSyncedAt != nil {
				lag = int64(now.Sub(*repo.LastSyncedAt).Seconds())
			} else if repo.BaselineStartedAt != nil {
				lag = int64(now.Sub(*repo.BaselineStartedAt).Seconds())
			} else if !repo.CreatedAt.IsZero() {
				lag = int64(now.Sub(repo.CreatedAt).Seconds())
			}
			if lag < 0 {
				lag = 0
			}
			if lag > 300 {
				laggingCount++
			}
			if lag > maxLag {
				maxLag = lag
				mostLaggedName = repo.FullName
			}
		}
		if maxLag < 0 {
			maxLag = 0
		}
		freshness.MaxLagSeconds = maxLag
		freshness.LaggingRepoCount = laggingCount
		freshness.MostLaggedRepoName = mostLaggedName
		freshness.HasSyncError = hasSyncError
	}
	stats.Freshness = freshness

	s.dashboardCache.Set(stats)
	return stats, nil
}

// StarTrend 汇总全部活跃监控仓的 star 快照为按日总趋势。
// days>0 时仅返回最近 days 天（含今天，缺数据日不补 0）；days<=0 返回全部（从最早快照日起）。
// 每仓某日无快照时向前补最近一次快照值；范围内首日之前无快照的仓，从该仓首个快照日起参与求和。
func (s *storeImpl) StarTrend(ctx context.Context, days int) ([]StarTrendPoint, error) {
	rc := s.effectiveReadClient()
	repoIDs, err := rc.Repository.Query().
		Where(
			visibleMonitorRepository,
			repository.IsArchivedEQ(false),
			repository.SyncStatusNotIn(SyncStatusArchived, SyncStatusUnavailable),
			repository.MonitorEnabledEQ(true),
			repository.StarsEnabledEQ(true),
		).
		Select(repository.FieldID).
		Strings(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	if len(repoIDs) == 0 {
		return []StarTrendPoint{}, nil
	}
	end := time.Now().UTC().Format("2006-01-02")
	from := ""
	if days > 0 {
		from = time.Now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	}
	// 窗口查询：days>0 只加载窗口内快照，避免把整个快照历史读进内存。
	q := rc.RepoStatSnapshot.Query().
		Where(repostatsnapshot.RepositoryIDIn(repoIDs...), repostatsnapshot.MetricEQ(MetricStargazers))
	if days > 0 {
		q = q.Where(repostatsnapshot.SampleDateGTE(from))
	}
	rows, err := q.Order(entclient.Asc(repostatsnapshot.FieldSampleDate)).All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	// 窗口起点之前可能已有快照（前向补值的种值）：每仓取起点前最近一条，
	// 使窗口曲线的首日求和与全量载入语义一致。
	seeds := map[string]int64{}
	if days > 0 {
		if seeds, err = s.stargazerSeeds(ctx, repoIDs, from); err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 && len(seeds) == 0 {
		return []StarTrendPoint{}, nil
	}
	// 按仓库分组，日期升序。
	byRepo := map[string][]RepoStatSnapshot{}
	var earliest string
	for _, e := range rows {
		snap := repoStatSnapshotFromEntity(e)
		byRepo[snap.RepositoryID] = append(byRepo[snap.RepositoryID], snap)
		if earliest == "" || snap.SampleDate < earliest {
			earliest = snap.SampleDate
		}
	}
	start := earliest
	if days > 0 {
		// 窗口起点即曲线起点；无种值时起点不得早于首个在窗快照（该日前总数必然为 0，省略）。
		start = from
		if len(seeds) == 0 && earliest > from {
			start = earliest
		}
	}
	if start > end {
		return []StarTrendPoint{}, nil
	}
	// 逐日向前补值求和：每仓序列升序且日期单增，游标只前进不回头，
	// 整体 O(快照数 + 天数×仓数)。
	type repoCursor struct {
		snaps []RepoStatSnapshot
		idx   int
		last  int64
		has   bool
	}
	cursors := make(map[string]*repoCursor, len(byRepo)+len(seeds))
	for id, snaps := range byRepo {
		cursors[id] = &repoCursor{snaps: snaps}
	}
	for id, v := range seeds {
		if c, ok := cursors[id]; ok {
			c.last, c.has = v, true
		} else {
			cursors[id] = &repoCursor{last: v, has: true}
		}
	}
	out := []StarTrendPoint{}
	for d := start; ; {
		var total int64
		for _, c := range cursors {
			for c.idx < len(c.snaps) && c.snaps[c.idx].SampleDate <= d {
				c.last = c.snaps[c.idx].Value
				c.has = true
				c.idx++
			}
			if c.has {
				total += c.last
			}
		}
		out = append(out, StarTrendPoint{Date: d, Total: total})
		if d >= end {
			break
		}
		t, _ := time.Parse("2006-01-02", d)
		d = t.AddDate(0, 0, 1).Format("2006-01-02")
	}
	return out, nil
}

// stargazerSeeds 返回每仓在窗口起点（不含）之前最近一条 stargazers 快照值，
// 作为逐日前向补值的种值。先 GroupBy 各仓最大日期（1 次查询），再按
// (repository_id, metric, sample_date) 唯一索引一次取回对应行，与窗口行数无关。
func (s *storeImpl) stargazerSeeds(ctx context.Context, repoIDs []string, from string) (map[string]int64, error) {
	rc := s.effectiveReadClient()
	var maxRows []struct {
		RepositoryID string `json:"repository_id"`
		MaxDate      string `json:"max_date"`
	}
	if err := rc.RepoStatSnapshot.Query().
		Where(
			repostatsnapshot.RepositoryIDIn(repoIDs...),
			repostatsnapshot.MetricEQ(MetricStargazers),
			repostatsnapshot.SampleDateLT(from),
		).
		GroupBy(repostatsnapshot.FieldRepositoryID).
		Aggregate(func(sel *entsql.Selector) string {
			return entsql.As(entsql.Max(repostatsnapshot.FieldSampleDate), "max_date")
		}).
		Scan(ctx, &maxRows); err != nil {
		return nil, mapStoreError(err)
	}
	if len(maxRows) == 0 {
		return map[string]int64{}, nil
	}
	preds := make([]predicate.RepoStatSnapshot, 0, len(maxRows))
	for _, m := range maxRows {
		preds = append(preds, repostatsnapshot.And(
			repostatsnapshot.RepositoryIDEQ(m.RepositoryID),
			repostatsnapshot.SampleDateEQ(m.MaxDate),
		))
	}
	seedRows, err := rc.RepoStatSnapshot.Query().
		Where(repostatsnapshot.MetricEQ(MetricStargazers), repostatsnapshot.Or(preds...)).
		Select(repostatsnapshot.FieldRepositoryID, repostatsnapshot.FieldValue).
		All(ctx)
	if err != nil {
		return nil, mapStoreError(err)
	}
	seeds := make(map[string]int64, len(seedRows))
	for _, row := range seedRows {
		seeds[row.RepositoryID] = row.Value
	}
	return seeds, nil
}

// --- repo stat snapshots ---
