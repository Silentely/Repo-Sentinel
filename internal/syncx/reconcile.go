package syncx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/singleflight"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/botutil"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/textutil"
	"github.com/oklog/ulid/v2"
)

// ErrReconcileInProgress 全量对账进行中：调度器与 HTTP 手动触发并发时跳过本轮，
// 避免双轮对账同时打 GitHub API 并争抢数据库连接。
var ErrReconcileInProgress = errors.New("reconcile_in_progress")

// Evaluator 补偿性通知评估器（对账发现漏发事件时触发通知评估）。
type Evaluator interface {
	Evaluate(ctx context.Context, res normalizer.Result, repoFullName string) error
}

const maxCompensatoryNotificationsPerRound = 10

// Reconciler 自有仓库 API 对账与首次基线。
type Reconciler struct {
	Store  store.Store
	GitHub *githubx.AppClient
	Logger *slog.Logger
	// 单次仓库请求预算（防打爆 API）
	MaxPages int
	// OnRun 可选：每次对账执行回调（指标等）。
	OnRun func()
	// Evaluator 可选：对账自愈发现漏发事件时的补偿性通知评估器。
	Evaluator Evaluator

	// reconcileAllBusy 全量对账互斥（跨调度器与 HTTP 触发共享）：防重入。
	reconcileAllBusy atomic.Bool
	// repoSingleFlight 单仓对账并发互斥：防止调度器、HTTP 手动触发、MCP 并发对账同一仓库产生竞态与 API 放大。
	repoSingleFlight singleflight.Group
}

// maxPages 返回单仓单资源翻页预算：未显式配置时取 3。
// 只读访问器：此前在 ReconcileRepository 内惰性写共享字段（数据竞争隐患），收敛为纯读。
func (r *Reconciler) maxPages() int {
	if r.MaxPages <= 0 {
		return 3
	}
	return r.MaxPages
}

// ReconcileRepository 对单仓执行增量或基线同步。
func (r *Reconciler) ReconcileRepository(ctx context.Context, repo store.Repository) error {
	_, err, _ := r.repoSingleFlight.Do(repo.ID, func() (any, error) {
		return nil, r.reconcileRepositoryInternal(ctx, repo)
	})
	return err
}

func (r *Reconciler) reconcileRepositoryInternal(ctx context.Context, repo store.Repository) error {
	if repo.Type != store.RepositoryTypeInstallation {
		return nil
	}
	// 监控总开关关闭或仓库已归档：不再采集，与设置页开关语义一致。
	if !repo.MonitorEnabled || repo.IsArchived {
		return nil
	}
	started := time.Now().UTC()
	token, err := r.resolveInstallationToken(ctx, repo)
	if err != nil {
		return err
	}

	ctx = context.WithValue(ctx, reconcileStarted{}, started)
	isBaseline := repo.SyncStatus == store.SyncStatusBaseline
	var since *time.Time
	if !isBaseline {
		if cur, err := r.Store.Cursors().Get(ctx, repo.ID, "issues"); err == nil && cur.CursorValue != "" {
			if t, e := time.Parse(time.RFC3339, cur.CursorValue); e == nil {
				// 重叠 30 秒
				t = t.Add(-30 * time.Second)
				since = &t
			}
		}
	}

	// 全局功能开关：与「关于与设置 → 功能模块」一致，关闭后整类停止对账。
	features := store.LoadFeatureFlags(ctx, r.Store.Settings())
	r.syncStarSnapshot(ctx, token, repo, features)

	wantIssues := features.Issues && repo.IssuesEnabled && store.RepositoryAllowsModuleAuto(ctx, r.Store, repo, store.ModuleIssues)
	wantPRs := features.PullRequests && repo.PrEnabled && store.RepositoryAllowsModuleAuto(ctx, r.Store, repo, store.ModulePullRequests)
	wantActions := features.Actions && repo.ActionsEnabled && store.RepositoryAllowsModuleAuto(ctx, r.Store, repo, store.ModuleActions)
	wantAlerts := features.SecurityAlerts && repo.AlertsEnabled && store.RepositoryAllowsModuleAuto(ctx, r.Store, repo, store.ModuleSecurity)

	// Issues 与 PR 共用 GitHub Issues API：任一仍开启才需要拉取。
	issuesSynced := false
	softFailed := false
	if wantIssues || wantPRs {
		soft, err := r.syncIssues(ctx, token, repo, since, isBaseline, wantIssues, wantPRs)
		if err != nil {
			// 上游 404/410（仓库已删除或不可见）：兜底标记 unavailable 并终止本轮，
			// 与外部仓轮询的降级语义一致；webhook repository.deleted 漏投递时靠此路径收口。
			if r.markUnavailableIfGone(ctx, repo, err) {
				return nil
			}
			return err
		}
		softFailed = soft
		// 存在工作项读取/持久化失败时不推进 issues 游标：下轮仍从 since 重拉，
		// 事件指纹幂等保证不会重复通知，失败的条目得以补齐。
		issuesSynced = !soft
	}
	if wantActions {
		if err := r.syncWorkflows(ctx, token, repo); err != nil {
			// 限流是全安装级信号：不能当作单仓软失败吞掉，必须终止本轮。
			if githubx.IsRateLimited(err) {
				return err
			}
			if r.markUnavailableIfGone(ctx, repo, err) {
				return nil
			}
			// Actions 权限不足时软失败
			softFailed = true
			if r.Logger != nil {
				r.Logger.Warn("workflow reconcile soft-fail", "repo", repo.FullName, "error_code", "reconcile_workflows", "error", err.Error())
			}
		}
	}
	if wantAlerts {
		for _, kind := range []string{store.AlertKindDependabot, store.AlertKindCodeScanning, store.AlertKindSecretScanning} {
			if err := r.syncAlerts(ctx, token, repo, kind); err != nil {
				if githubx.IsRateLimited(err) {
					return err
				}
				if alertUnavailable(kind, err) {
					// 仓库未开启该功能（或 App 未授权）：静态配置反复对账结果不变，静默跳过。
					if r.Logger != nil {
						r.Logger.Debug("alerts feature unavailable, skip", "repo", repo.FullName, "kind", kind, "error", err.Error())
					}
					continue
				}
				softFailed = true
				if r.Logger != nil {
					r.Logger.Warn("alerts reconcile soft-fail", "repo", repo.FullName, "kind", kind, "error_code", "reconcile_alerts", "error", err.Error())
				}
			}
		}
	}

	r.finalizeSyncState(ctx, repo, isBaseline, issuesSynced, softFailed)
	return nil
}

// resolveInstallationToken 解析仓库所属 installation 并换取访问令牌。
// 查找顺序：本地 ID → GitHub installation ID → 单 installation 部署回退。
func (r *Reconciler) resolveInstallationToken(ctx context.Context, repo store.Repository) (string, error) {
	if repo.InstallationID == nil || *repo.InstallationID == "" {
		return "", fmt.Errorf("missing_installation")
	}
	if r.GitHub == nil || !r.GitHub.Configured() {
		return "", ErrAppNotConfigured
	}
	inst, err := r.Store.Installations().Get(ctx, *repo.InstallationID)
	if err != nil {
		if id, e := strconv.ParseInt(*repo.InstallationID, 10, 64); e == nil {
			inst, err = r.Store.Installations().GetByInstallationID(ctx, id)
		}
	}
	if err != nil {
		return "", fmt.Errorf("installation_lookup: %w", err)
	}
	if !inst.AllowsMonitor() {
		return "", fmt.Errorf("installation_monitor_disabled")
	}
	return r.GitHub.InstallationToken(ctx, inst.InstallationID)
}

// syncStarSnapshot 采集 star 计数快照：独立于各资源同步，失败不阻断主流程（软失败）。
type reconcileStarted struct{}

func (r *Reconciler) monitorCommit(ctx context.Context, repo store.Repository, write func(store.Store) error) error {
	started, _ := ctx.Value(reconcileStarted{}).(time.Time)
	return store.WithMonitorRepository(ctx, r.Store, repo, started, write)
}

func (r *Reconciler) syncStarSnapshot(ctx context.Context, token string, repo store.Repository, features store.FeatureFlags) {
	if !features.Stars || !repo.StarsEnabled {
		return
	}
	meta, _, err := r.GitHub.GetRepository(ctx, token, repo.Owner, repo.Name)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("star snapshot reconcile failed", "repo", repo.FullName, "error_code", "star_snapshot_failed", "error", err.Error())
		}
		return
	}
	if meta.StargazersCount <= 0 {
		return
	}
	if err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
		_, err := tx.RepoStatSnapshots().Upsert(ctx, store.RepoStatSnapshot{
			RepositoryID: repo.ID, Metric: "stargazers", Value: meta.StargazersCount,
			SampleDate: time.Now().UTC().Format("2006-01-02"),
		})
		return err
	}); err != nil && r.Logger != nil {
		r.Logger.Warn("star snapshot upsert failed", "repo", repo.FullName, "error_code", "star_snapshot_upsert_failed", "error", err.Error())
	}
}

// finalizeSyncState 推进单仓同步状态：写回同步时间/软失败标记/基线完成态与 issues 游标。
// 只改本轮负责的同步进度字段：仓库行在开轮后被并发归档、删除或改开关是常态
// （collapseArchived / repository.deleted / 设置页），因此写回前必须重新读取当前行——
// 行已删除则放弃写回（不得复活），并以当前行的值为基准，避免用开轮前的旧快照
// 覆盖掉并发写入的状态。
func (r *Reconciler) finalizeSyncState(ctx context.Context, repo store.Repository, isBaseline, issuesSynced, softFailed bool) {
	errorCode := "repo_reload_failed"
	err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
		now := time.Now().UTC()
		current, err := tx.Repositories().Get(ctx, repo.ID)
		if err != nil {
			return err
		}
		errorCode = "repo_sync_write_failed"
		current.LastSyncedAt = &now
		current.LastSyncErrorCode = ""
		if softFailed {
			current.LastSyncErrorCode = "reconcile_partial"
		}
		if isBaseline && !softFailed && current.SyncStatus == store.SyncStatusBaseline {
			current.SyncStatus = store.SyncStatusActive
			current.BaselineFinishedAt = &now
		}
		if _, err := tx.Repositories().Upsert(ctx, current); err != nil {
			return err
		}
		if issuesSynced {
			_, err = tx.Cursors().Upsert(ctx, store.SyncCursor{
				RepositoryID: repo.ID, Resource: "issues", CursorValue: now.Format(time.RFC3339),
				LastSuccessAt: &now,
			})
		}
		return err
	})
	if err != nil {
		if r.Logger != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			r.Logger.Warn("reconcile state write failed", "repo", repo.FullName, "error_code", errorCode, "error", err.Error())
		}
		return
	}
	if r.Logger != nil {
		// 单仓对账成功留痕（Debug）：排查"某仓到底对账过没有"不必依赖调度成功日志。
		r.Logger.Debug("reconcile ok",
			"repo", repo.FullName,
			"baseline", isBaseline,
			"issues_synced", issuesSynced,
			"soft_failed", softFailed)
	}
}

// 单仓单轮对账的 PR enrich 预算（每个 PR 需要 reviews/reviewers/detail/check-runs 共 4 次 API 调用）。
// PR 密集的仓库若无预算约束，一轮对账即可耗尽 installation token 的 5000 次/时配额。
const prEnrichBudgetPerRound = 25

// syncIssues 同步单仓 Issues 与 PR。返回 softFailed=true 表示存在读取或持久化失败：
// 调用方据此标记仓库部分失败且不推进 issues 游标（下轮重拉补齐）。
func (r *Reconciler) syncIssues(ctx context.Context, token string, repo store.Repository, since *time.Time, baseline, wantIssues, wantPRs bool) (softFailed bool, err error) {
	enrichBudget := prEnrichBudgetPerRound
	compensatoryCount := 0
	if !baseline && r.Evaluator != nil {
		compensatoryCount, err = r.retryReconciledNotifications(ctx, repo)
		softFailed = err != nil
	}

	// PR Check/Status 上下文改用 GraphQL 单批拉取（仅需 PR、且非基线时每仓一次）：
	// 权限缺失时按计划跳过本轮 enrich（严禁回退 REST）；网络/5xx 时回退既有 REST enrich。
	var prContexts map[int][]githubx.CheckOrStatusContext
	graphqlChecks := false
	skipEnrich := false
	if wantPRs && !baseline {
		contexts, permissionDenied, ferr := r.fetchPRContextsBatch(ctx, token, repo)
		switch {
		case ferr == nil:
			prContexts = contexts
			graphqlChecks = true
		case permissionDenied:
			skipEnrich = true
			if r.Logger != nil {
				r.Logger.Warn("graphql pr enrich permission denied, skip enrich this round",
					"repo", repo.FullName, "error_code", "graphql_permission_denied", "error", ferr.Error())
			}
		default:
			if r.Logger != nil {
				r.Logger.Warn("graphql pr enrich failed, fall back to REST",
					"repo", repo.FullName, "error_code", "graphql_fallback", "error", ferr.Error())
			}
		}
	}

	for page := 1; page <= r.maxPages(); page++ {
		items, remaining, err := r.GitHub.ListIssues(ctx, token, repo.Owner, repo.Name, since, page)
		if err != nil {
			return softFailed, err
		}
		if remaining > 0 && remaining < 50 {
			if r.Logger != nil {
				// 配额告急需要人工介入：与文件内其余留痕同为 Warn + error_code，可按码聚合告警。
				r.Logger.Warn("github rate low", "remaining", remaining, "repo", repo.FullName, "error_code", "github_rate_low")
			}
		}
		if len(items) == 0 {
			break
		}
		for _, it := range items {
			kind := store.WorkItemKindIssue
			if it.PullRequest != nil {
				kind = store.WorkItemKindPR
			}
			// Issues API 混合返回 issue 与 PR：按全局 + 仓库级开关决定采集谁。
			if kind == store.WorkItemKindIssue && !wantIssues {
				continue
			}
			if kind == store.WorkItemKindPR && !wantPRs {
				continue
			}
			labels := make([]any, 0, len(it.Labels))
			for _, l := range it.Labels {
				labels = append(labels, l.Name)
			}
			assignees := make([]any, 0, len(it.Assignees))
			for _, a := range it.Assignees {
				assignees = append(assignees, a.Login)
			}
			milestone := ""
			if it.Milestone != nil {
				milestone = it.Milestone.Title
			}
			hash := normalizer.StateHash(kind, it.State, it.Title, it.User.Login, milestone, strconv.FormatBool(it.Draft))
			item := store.WorkItem{
				RepositoryID: repo.ID, Number: it.Number, Kind: kind, State: it.State, Title: it.Title,
				Author: it.User.Login, AuthorIsBot: botutil.IsBotUser(it.User.Login, it.User.Type),
				LabelsJSON: labels, AssigneesJSON: assignees, Milestone: milestone,
				Draft: it.Draft, HTMLURL: it.HTMLURL, SourceUpdatedAt: it.UpdatedAt, StateHash: hash,
			}
			if it.PullRequest != nil {
				item.Merged = !it.PullRequest.MergedAt.IsZero()
			}

			// PR 审核/检查状态 enrich（仅对 PR 且非基线同步）：
			// 每次调用需 4 次 GitHub API，对新/变化/检查进行中的 PR 才触发，且受单轮预算约束。
			// 已查旧行透传给 UpsertIfNewer 复用（避免同行二次 SELECT）。
			var knownExisting *store.WorkItem
			if kind == store.WorkItemKindPR && !baseline {
				existing, err := r.Store.WorkItems().GetByRepoNumber(ctx, repo.ID, it.Number)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					// 读失败不能把零值当作"不存在"：否则既白烧一轮 enrich，
					// UpsertIfNewer 内查再次失败还会撞唯一索引，错误又被下面的分支吞掉。
					// 跳过本条，靠不推进游标的下轮重拉补齐。
					if r.Logger != nil {
						r.Logger.Warn("reconcile work item read failed",
							"repo", repo.FullName, "kind", kind, "number", it.Number,
							"error_code", "work_item_read_failed", "error", err.Error())
					}
					softFailed = true
					continue
				}
				knownExisting = &existing
				if existing.ID != "" {
					// 先沿用已存储的审核/检查字段：UpsertIfNewer 用入参全量覆盖，
					// 预算耗尽跳过 enrich 时不能把已有数据清零。
					item.ReviewState = existing.ReviewState
					item.ReviewDecision = existing.ReviewDecision
					item.Reviewers = existing.Reviewers
					item.CheckStatus = existing.CheckStatus
					item.CheckConclusion = existing.CheckConclusion
					item.ChecksTotal = existing.ChecksTotal
					item.ChecksPassed = existing.ChecksPassed
				}
				stale := existing.ID == "" || existing.StateHash != hash || existing.CheckStatus == "pending"
				if stale && enrichBudget > 0 && !skipEnrich {
					enrichBudget--
					ctxs := prContexts[it.Number]
					r.enrichPullRequest(ctx, token, repo, it.Number, &item, ctxs, graphqlChecks && ctxs != nil)
					// enrich 耗时秒级：已查旧行的新鲜度判定不能再复用（webhook 并发写入会被回滚），
					// 传 nil 让 UpsertIfNewer 写入前自查。
					knownExisting = nil
				}
			}

			var created store.Event
			err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
				var previous store.WorkItem
				if !baseline {
					// Read under the installation lock. A webhook may have run during PR enrichment.
					var err error
					previous, err = tx.WorkItems().GetByRepoNumber(ctx, repo.ID, it.Number)
					if err != nil && !errors.Is(err, store.ErrNotFound) {
						return err
					}
					knownExisting = &previous
				}
				saved, updated, err := tx.WorkItems().UpsertIfNewer(ctx, item, knownExisting)
				if err != nil || baseline {
					return err
				}
				var action string
				var occurredAt time.Time
				if !it.UpdatedAt.Before(saved.SourceUpdatedAt) && saved.State == it.State {
					action, occurredAt = reconcileWorkItemAction(repo, previous, it)
				}
				if action == "" {
					if !updated {
						return nil
					}
					action, occurredAt = "updated", saved.SourceUpdatedAt
				}
				atCapacity := r.Evaluator != nil && compensatoryCount >= maxCompensatoryNotificationsPerRound
				created, err = createReconciledWorkItemEvent(ctx, tx, repo, saved, it, action, occurredAt, atCapacity)
				if err != nil || created.ID == "" || action == "updated" || r.Evaluator == nil {
					return err
				}
				return stageReconciledNotification(ctx, tx, repo.ID, created.ID)
			})
			if errors.Is(err, errCompensationBudget) {
				// Keep the cursor so skipped items can be picked up by the next round.
				softFailed = true
				if r.Logger != nil {
					r.Logger.Warn("compensatory notification burst limit reached", "repo", repo.FullName, "limit", maxCompensatoryNotificationsPerRound)
				}
				continue
			}
			if errors.Is(err, store.ErrConflict) {
				return true, nil
			}
			if err != nil {
				// 写入失败与"无变化/基线期"是两回事：合并处理会让工作项静默停留在旧状态，
				// 无事件无通知且每轮重复发生，必须留痕并计入软失败。
				softFailed = true
				if r.Logger != nil {
					r.Logger.Warn("reconcile work item upsert failed",
						"repo", repo.FullName, "kind", kind, "number", it.Number,
						"error_code", "reconcile_upsert_failed", "error", err.Error())
				}
				continue
			}
			if created.ID == "" || created.Action == "updated" || r.Evaluator == nil {
				continue
			}
			compensatoryCount++
			if err := r.evaluateReconciledNotification(ctx, repo, created, false); err != nil {
				softFailed = true
			}
		}
		if len(items) < 100 {
			break
		}
	}
	return softFailed, nil
}

var errCompensationBudget = errors.New("compensatory notification limit reached")

func reconcileWorkItemAction(repo store.Repository, previous store.WorkItem, item githubx.IssueItem) (string, time.Time) {
	if item.State == "open" {
		createdAt := item.CreatedAt
		if previous.ID == "" && createdAt.IsZero() {
			createdAt = item.UpdatedAt
		}
		// A known snapshot can predate its opened webhook. The API's creation time
		// and completed baseline establish that this was created while monitored.
		if repo.BaselineFinishedAt == nil && previous.ID == "" ||
			repo.BaselineFinishedAt != nil && createdAt.After(*repo.BaselineFinishedAt) {
			return "opened", createdAt
		}
	}
	if item.State == "closed" {
		closedAt := item.ClosedAt
		if closedAt.IsZero() && item.PullRequest != nil {
			closedAt = item.PullRequest.MergedAt
		}
		if !closedAt.IsZero() && (previous.State == "open" ||
			repo.BaselineFinishedAt != nil && closedAt.After(*repo.BaselineFinishedAt)) {
			return "closed", closedAt
		}
	}
	return "", time.Time{}
}

func createReconciledWorkItemEvent(ctx context.Context, tx store.Store, repo store.Repository, saved store.WorkItem, item githubx.IssueItem, action string, occurredAt time.Time, atCapacity bool) (store.Event, error) {
	num := int64(saved.Number)
	fp := normalizer.WorkItemEventFingerprint(repo.ID, saved.Kind, num, action, occurredAt)
	if action == "updated" {
		fp = normalizer.Fingerprint("reconcile", repo.FullName, saved.Kind, normalizer.ResourceIdentity(saved.Kind, num, 0), "reconcile", occurredAt, saved.StateHash)
		if _, err := tx.Events().GetByFingerprint(ctx, fp); !errors.Is(err, store.ErrNotFound) {
			return store.Event{}, err
		}
	} else {
		lookupTime := occurredAt
		if action == "opened" {
			lookupTime = time.Time{}
		}
		if _, err := tx.Events().FindWorkItemEvent(ctx, repo.ID, saved.Kind, num, action, lookupTime); !errors.Is(err, store.ErrNotFound) {
			return store.Event{}, err
		}
		if atCapacity {
			return store.Event{}, errCompensationBudget
		}
	}
	src := saved.SourceUpdatedAt
	payload := map[string]any{
		"state": saved.State, "draft": saved.Draft, "labels": saved.LabelsJSON, "assignees": saved.AssigneesJSON, "milestone": saved.Milestone,
	}
	if action == "opened" && saved.Kind == store.WorkItemKindIssue {
		payload["body"] = textutil.TruncateUTF8Bytes(strings.TrimSpace(item.Body), textutil.MaxBodyTextBytes)
	}
	return tx.Events().Create(ctx, store.Event{
		ID: ulid.Make().String(), Source: "reconcile", Kind: saved.Kind, Action: action,
		RepositoryID: &repo.ID, SubjectNumber: &num, Title: saved.Title, Actor: saved.Author,
		SenderIsBot: saved.AuthorIsBot, OccurredAt: occurredAt, SourceUpdatedAt: &src, HTMLURL: saved.HTMLURL,
		DedupeFingerprint: fp,
		StateHash:         saved.StateHash, PayloadSummary: payload,
	})
}

// fetchPRContextsBatch 用一次 GraphQL 批量拉取 OPEN PR 及其 Check/Status 上下文，
// 返回 number → contexts 映射，供单仓对账复用（替代逐 PR 的 GetPRDetail + ListCheckRuns）。
//
// 返回 (contexts, skipEnrich, err)：
//   - err == nil：批量成功，contexts 可用；
//   - errors.Is(err, ErrGraphQLPermissionDenied)：权限缺失，skipEnrich=true，
//     按计划严禁回退 REST（同 token 亦无权限），本轮跳过 PR enrich；
//   - 其它错误（网络/5xx/超时）：skipEnrich=false，调用方回退既有 REST enrich。
func (r *Reconciler) fetchPRContextsBatch(ctx context.Context, token string, repo store.Repository) (map[int][]githubx.CheckOrStatusContext, bool, error) {
	if r.GitHub == nil {
		return nil, false, nil
	}
	res, err := r.GitHub.FetchPullRequestsBatch(ctx, token, repo.Owner, repo.Name, prEnrichBudgetPerRound, "")
	if err != nil {
		if errors.Is(err, githubx.ErrGraphQLPermissionDenied) {
			return nil, true, err
		}
		return nil, false, err
	}
	contextsByNumber := make(map[int][]githubx.CheckOrStatusContext, len(res.PullRequests))
	for _, pr := range res.PullRequests {
		contextsByNumber[pr.Number] = pr.Contexts
	}
	return contextsByNumber, false, nil
}

// applyGraphQLCheckContexts 由 GraphQL 联合类型上下文回填检查统计。
// 口径与 REST ListCheckRuns 路径保持一致：成功计入 passed，失败结论或错误状态置 failure，
// 其余为 pending；无上下文的 PR 视为 success（与 REST 零 check 的行为一致）。
func applyGraphQLCheckContexts(item *store.WorkItem, contexts []githubx.CheckOrStatusContext) {
	passed := 0
	hasFailure := false
	for _, c := range contexts {
		if c.Typename == "StatusContext" {
			switch strings.ToUpper(c.State) {
			case "SUCCESS":
				passed++
			case "FAILURE", "ERROR":
				hasFailure = true
			}
			continue
		}
		switch strings.ToUpper(c.Conclusion) {
		case "SUCCESS":
			passed++
		case "FAILURE", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
			hasFailure = true
		}
	}
	item.ChecksTotal = len(contexts)
	item.ChecksPassed = passed
	switch {
	case hasFailure:
		item.CheckStatus = "failure"
		item.CheckConclusion = "failure"
	case passed == len(contexts):
		item.CheckStatus = "success"
		item.CheckConclusion = "success"
	default:
		item.CheckStatus = "pending"
		item.CheckConclusion = "pending"
	}
}

// enrichPullRequest 拉取 PR 的审核结论、评审人与检查状态并回填到 item。
// 尽力而为：单个 API 失败只记日志，不清空已从现有记录沿用的字段。
//
// useGraphQLChecks 为 true 时，检查统计直接由 graphqlContexts 回填，跳过
// GetPRDetail + ListCheckRuns 两次 REST 调用（见 fetchPRContextsBatch）；
// 否则沿用 REST 路径（网络故障回退）。reviews / requested reviewers 无对应
// GraphQL 字段，始终走 REST。
//
// 性能：reviews / requested reviewers / PR 详情三个调用互不依赖，并发发出后单 PR
// 由 4 次串行网络 RTT 降为 2 轮（首轮并行 + 依赖详情 head SHA 的 Check Runs）。
// 各 goroutine 只写自己的局部变量，wg.Wait 后由主协程统一回填 item，
// 避免多 goroutine 并发写同一结构体字段。
func (r *Reconciler) enrichPullRequest(ctx context.Context, token string, repo store.Repository, number int, item *store.WorkItem, graphqlContexts []githubx.CheckOrStatusContext, useGraphQLChecks bool) {
	owner, name := repo.Owner, repo.Name
	var (
		reviews      []githubx.PRReviewItem
		reviewErr    error
		reviewers    []string
		reviewersErr error
		prDetail     githubx.PRDetailItem
		prErr        error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		reviews, reviewErr = r.GitHub.ListPRReviews(ctx, token, owner, name, number)
	}()
	go func() {
		defer wg.Done()
		reviewers, reviewersErr = r.GitHub.ListRequestedReviewers(ctx, token, owner, name, number)
	}()
	if !useGraphQLChecks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prDetail, prErr = r.GitHub.GetPRDetail(ctx, token, owner, name, number)
		}()
	}
	wg.Wait()

	// 获取 Review 状态
	if reviewErr == nil && len(reviews) > 0 {
		// 找到最新的 Review（按 SubmittedAt 时间排序）
		latestReview := reviews[0]
		for _, rv := range reviews[1:] {
			if rv.SubmittedAt.After(latestReview.SubmittedAt) {
				latestReview = rv
			}
		}
		item.ReviewState = latestReview.State
		// 计算审核决策：仅两种终态有决策；其余状态（COMMENTED/DISMISSED 等）清空，
		// 否则旧终态会与新状态残留为矛盾对（如 COMMENTED + changes_requested）。
		if latestReview.State == "APPROVED" {
			item.ReviewDecision = "approved"
		} else if latestReview.State == "CHANGES_REQUESTED" {
			item.ReviewDecision = "changes_requested"
		} else {
			item.ReviewDecision = ""
		}
	}

	// 获取 Requested Reviewers
	if reviewersErr == nil {
		item.Reviewers = reviewers
	}

	// GraphQL 批量上下文优先：一次批量调用已覆盖 OPEN PR 的 Check/Status 上下文。
	if useGraphQLChecks {
		applyGraphQLCheckContexts(item, graphqlContexts)
		return
	}

	// 获取 Check Runs（依赖 PR 详情的 head SHA，Issues API 不返回此字段）
	if prErr == nil && prDetail.Head.SHA != "" {
		checkRuns, checkErr := r.GitHub.ListCheckRuns(ctx, token, owner, name, prDetail.Head.SHA)
		if checkErr == nil {
			item.ChecksTotal = len(checkRuns)
			passed := 0
			hasFailure := false
			for _, cr := range checkRuns {
				if cr.Conclusion == "success" {
					passed++
				} else if cr.Conclusion == "failure" || cr.Conclusion == "timed_out" {
					hasFailure = true
				}
			}
			item.ChecksPassed = passed
			if hasFailure {
				item.CheckStatus = "failure"
				item.CheckConclusion = "failure"
			} else if passed == len(checkRuns) {
				item.CheckStatus = "success"
				item.CheckConclusion = "success"
			} else {
				item.CheckStatus = "pending"
				item.CheckConclusion = "pending"
			}
		}
	}
}

func (r *Reconciler) syncWorkflows(ctx context.Context, token string, repo store.Repository) error {
	for page := 1; page <= r.maxPages(); page++ {
		items, _, err := r.GitHub.ListWorkflowRuns(ctx, token, repo.Owner, repo.Name, page)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			break
		}
		for _, run := range items {
			hash := normalizer.StateHash(strconv.FormatInt(run.ID, 10), run.Status, strPtr(run.Conclusion), strconv.Itoa(run.RunAttempt), run.HeadSHA)
			in := store.WorkflowRun{
				RepositoryID: repo.ID, GitHubRunID: run.ID, GitHubWorkflowID: run.WorkflowID,
				WorkflowName: run.Name, RunNumber: run.RunNumber, Event: run.Event, HeadBranch: run.HeadBranch,
				HeadSHA: run.HeadSHA, Status: run.Status, Conclusion: run.Conclusion, Actor: run.Actor.Login,
				RunAttempt: run.RunAttempt, HTMLURL: run.HTMLURL, RunUpdatedAt: run.UpdatedAt, StateHash: hash,
			}
			if err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
				_, _, err := tx.WorkflowRuns().UpsertIfNewer(ctx, in)
				return err
			}); err != nil && r.Logger != nil {
				// 运行落库失败会导致后续轮询重复拉取并重复产生事件，必须留痕。
				r.Logger.Warn("workflow run upsert failed", "repo", repo.FullName, "run_id", run.ID, "error_code", "workflow_run_upsert_failed", "error", err.Error())
			}
		}
		if len(items) < 50 {
			break
		}
	}
	return nil
}

func (r *Reconciler) syncAlerts(ctx context.Context, token string, repo store.Repository, kind string) error {
	switch kind {
	case store.AlertKindDependabot:
		return r.syncDependabotAlerts(ctx, token, repo)
	case store.AlertKindCodeScanning:
		return r.syncPageAlerts(ctx, token, repo, kind)
	case store.AlertKindSecretScanning:
		return r.syncPageAlerts(ctx, token, repo, kind)
	}
	return nil
}

// syncDependabotAlerts 用游标分页拉取 dependabot alerts。
func (r *Reconciler) syncDependabotAlerts(ctx context.Context, token string, repo store.Repository) error {
	var cursor string
	seen := make(map[int]struct{})
	complete := false
	for page := 1; page <= r.maxPages(); page++ {
		items, next, _, err := r.GitHub.ListDependabotAlerts(ctx, token, repo.Owner, repo.Name, cursor)
		if err != nil {
			return err
		}
		r.saveAlerts(ctx, repo, store.AlertKindDependabot, items)
		for _, a := range items {
			seen[a.Number] = struct{}{}
		}
		if next == "" {
			complete = true
			break
		}
		cursor = next
	}
	// 仅完整翻页后才做差集：页数预算截断时远端集合不完整，不能据此判定"已消失"。
	if complete {
		r.retireMissingAlerts(ctx, repo, store.AlertKindDependabot, seen)
	}
	return nil
}

// syncPageAlerts 用传统 page 分页拉取 code_scanning / secret_scanning alerts。
func (r *Reconciler) syncPageAlerts(ctx context.Context, token string, repo store.Repository, kind string) error {
	var listFn func(context.Context, string, string, string, int) ([]githubx.AlertItem, int, error)
	switch kind {
	case store.AlertKindCodeScanning:
		listFn = r.GitHub.ListCodeScanningAlerts
	case store.AlertKindSecretScanning:
		listFn = r.GitHub.ListSecretScanningAlerts
	default:
		return nil
	}
	seen := make(map[int]struct{})
	complete := false
	for page := 1; page <= r.maxPages(); page++ {
		items, _, err := listFn(ctx, token, repo.Owner, repo.Name, page)
		if err != nil {
			return err
		}
		r.saveAlerts(ctx, repo, kind, items)
		for _, a := range items {
			seen[a.Number] = struct{}{}
		}
		if len(items) < 50 {
			complete = true
			break
		}
	}
	if complete {
		r.retireMissingAlerts(ctx, repo, kind, seen)
	}
	return nil
}

// saveAlerts 将告警列表写入 store。
func (r *Reconciler) saveAlerts(ctx context.Context, repo store.Repository, kind string, all []githubx.AlertItem) {
	for _, a := range all {
		severity := a.Severity
		rule := ""
		switch kind {
		case store.AlertKindDependabot:
			if a.Dependency != nil {
				rule = a.Dependency.Package.Name
			}
			if a.SecurityAdvisory != nil && severity == "" {
				severity = a.SecurityAdvisory.Severity
			}
		case store.AlertKindCodeScanning:
			if a.Rule != nil {
				rule = a.Rule.ID
				if severity == "" {
					severity = a.Rule.Severity
				}
			}
		case store.AlertKindSecretScanning:
			rule = a.SecretTypeDisplayName
			if rule == "" {
				rule = a.SecretType
			}
		}
		updated := a.UpdatedAt
		if updated.IsZero() {
			updated = a.CreatedAt
		}
		hash := normalizer.StateHash(kind, a.State, severity, rule, a.DismissedReason)
		if err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
			_, _, err := tx.SecurityAlerts().UpsertIfNewer(ctx, store.SecurityAlert{
				RepositoryID: repo.ID, AlertKind: kind, AlertNumber: a.Number, State: a.State,
				Severity: severity, RuleOrDependency: rule, DismissedReason: a.DismissedReason,
				HTMLURL: a.HTMLURL, SourceUpdatedAt: updated, StateHash: hash,
			})
			return err
		}); err != nil && r.Logger != nil {
			// 告警落库失败会导致下次对账重复拉取并重复产生事件，必须留痕。
			r.Logger.Warn("security alert upsert failed", "repo", repo.FullName, "alert_number", a.Number, "kind", kind, "error_code", "alert_upsert_failed", "error", err.Error())
		}
	}
}

// retireMissingAlerts 差集对账：远端完整列表里已消失的本地非终态告警标记为 withdrawn。
// GitHub 撤回告警时不推送 webhook、也不再出现在列表 API（单独访问返回 404 withdrawn），
// 若不收口，本地行会永远停留在最后一次看到的 open 状态（如"已修复却仍显示待处理"）。
// 前提：调用方已确认本轮完整翻页（未被 MaxPages 截断），seen 覆盖源端全量。
func (r *Reconciler) retireMissingAlerts(ctx context.Context, repo store.Repository, kind string, seen map[int]struct{}) {
	local, err := r.Store.SecurityAlerts().ListByRepoKind(ctx, repo.ID, kind)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("security alert diff list failed", "repo", repo.FullName, "kind", kind, "error_code", "alert_diff_list_failed", "error", err.Error())
		}
		return
	}
	now := time.Now().UTC()
	for _, a := range local {
		if _, ok := seen[a.AlertNumber]; ok {
			continue
		}
		if isTerminalAlertState(a.State) {
			// 已是终态（fixed/dismissed/auto_dismissed/withdrawn）不再重复处理。
			continue
		}
		hash := normalizer.StateHash(kind, store.AlertStateWithdrawn, a.Severity, a.RuleOrDependency, "withdrawn_by_source")
		var updated bool
		if err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
			var err error
			_, updated, err = tx.SecurityAlerts().UpsertIfNewer(ctx, store.SecurityAlert{
				RepositoryID: repo.ID, AlertKind: kind, AlertNumber: a.AlertNumber,
				State: store.AlertStateWithdrawn, Severity: a.Severity,
				RuleOrDependency: a.RuleOrDependency, DismissedReason: "withdrawn_by_source",
				HTMLURL: a.HTMLURL, SourceUpdatedAt: now, StateHash: hash,
			})
			return err
		}); err != nil {
			if r.Logger != nil {
				r.Logger.Warn("security alert withdraw failed", "repo", repo.FullName, "alert_number", a.AlertNumber, "kind", kind, "error_code", "alert_withdraw_failed", "error", err.Error())
			}
		} else if updated {
			if r.Logger != nil {
				r.Logger.Debug("security alert withdrawn by reconcile", "repo", repo.FullName, "alert_number", a.AlertNumber, "kind", kind)
			}
			r.recordWithdrawnEvent(ctx, repo, kind, a, now, hash)
		}
	}
}

// recordWithdrawnEvent 为被撤回的告警落一条抑制通知的事件：管理台事件流可追溯
// 「这条待处理告警去哪了」，但不推送通知、也不进入定期报告（digest 排除抑制事件）。
// 先更新状态再补事件：事件创建失败只丢留痕，不影响状态收口；状态已是 withdrawn 后
// 终态守卫保证不会重复触发。
func (r *Reconciler) recordWithdrawnEvent(ctx context.Context, repo store.Repository, kind string, a store.SecurityAlert, now time.Time, hash string) {
	fp := normalizer.Fingerprint("reconcile", repo.FullName, kind, normalizer.ResourceIdentity(kind, int64(a.AlertNumber), 0), store.AlertStateWithdrawn, now, hash)
	if _, err := r.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		return // 幂等：指纹唯一索引兜底，同轮重复落库时直接跳过。
	}
	num := int64(a.AlertNumber)
	srcUpdated := now
	ev := store.Event{
		Source: "reconcile", Kind: kind, Action: store.AlertStateWithdrawn,
		RepositoryID: &repo.ID, SubjectNumber: &num, Title: a.RuleOrDependency, Severity: a.Severity,
		OccurredAt: now, SourceUpdatedAt: &srcUpdated, HTMLURL: a.HTMLURL,
		PayloadSummary: map[string]any{
			"state": store.AlertStateWithdrawn, "severity": a.Severity, "rule_or_dependency": a.RuleOrDependency,
		},
		SuppressNotification: true, DedupeFingerprint: fp, StateHash: hash,
	}
	if err := r.monitorCommit(ctx, repo, func(tx store.Store) error {
		_, err := tx.Events().Create(ctx, ev)
		return err
	}); err != nil {
		if r.Logger != nil {
			r.Logger.Warn("security alert withdraw event failed", "repo", repo.FullName, "alert_number", a.AlertNumber, "kind", kind, "error_code", "alert_withdraw_event_failed", "error", err.Error())
		}
	}
}

// isTerminalAlertState 终态告警不再参与差集重标：保留用户或源端已确认的状态，
// 只有仍处于待处理语义（open/reopened 等）的本地行才可能被撤回标记覆盖。
func isTerminalAlertState(state string) bool {
	switch state {
	case "fixed", "dismissed", "auto_dismissed", store.AlertStateWithdrawn:
		return true
	}
	return false
}

// alertUnavailable 判断告警 API 的错误是否为"功能未开启"不可恢复状态。
// 功能未开启的仓库反复对账永远是同一结果，应静默跳过而非标记 soft-fail。
// 判定依据：dependabot 端点返回 400（已改用游标分页后不应再出现）；
// code_scanning 返回 403/404（Advanced Security 未启用）；
// secret_scanning 返回 404（Secret Scanning 未启用）。
func alertUnavailable(kind string, err error) bool {
	var httpErr *githubx.HTTPStatusError
	if !errors.As(err, &httpErr) {
		return false
	}
	switch kind {
	case store.AlertKindDependabot:
		// 游标分页改完后若仍返回 400，说明仓库不支持 Dependabot alerts；
		// 公开仓库未开启 Dependabot 时 GitHub 也可能返回 403。
		return httpErr.StatusCode == http.StatusBadRequest || httpErr.StatusCode == http.StatusForbidden
	case store.AlertKindCodeScanning:
		// 403（Advanced Security 未启用）或 404（仓库不存在/不可见）。
		return httpErr.StatusCode == http.StatusForbidden || httpErr.StatusCode == http.StatusNotFound
	case store.AlertKindSecretScanning:
		// 404（Secret Scanning 未启用或仓库不可见）。
		return httpErr.StatusCode == http.StatusNotFound
	}
	return false
}

func strPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// markUnavailableIfGone 将对账中遇到的 404/410 错误映射为本地 unavailable 状态，返回是否已标记。
// 404/410 表示上游仓库已删除或对当前 App 不可见（转私有 / 授权被收回），继续对账只会反复失败；
// 403/5xx/限流属于临时或权限问题，不在此处理。安全告警的"功能未开启"404 已在 syncAlerts 内部消化，
// 不会传播到此处。
func (r *Reconciler) markUnavailableIfGone(ctx context.Context, repo store.Repository, err error) bool {
	var stErr *githubx.HTTPStatusError
	if !errors.As(err, &stErr) || (stErr.StatusCode != http.StatusNotFound && stErr.StatusCode != http.StatusGone) {
		return false
	}
	if uerr := r.monitorCommit(ctx, repo, func(tx store.Store) error {
		return tx.Repositories().UpdateSyncStatus(ctx, repo.ID, store.SyncStatusUnavailable)
	}); uerr != nil {
		if r.Logger != nil {
			r.Logger.Warn("mark repo unavailable failed", "repo", repo.FullName, "error_code", "repo_unavailable_mark_failed", "error", uerr.Error())
		}
		return false
	}
	if r.Logger != nil {
		r.Logger.Warn("repo gone on github, marked unavailable", "repo", repo.FullName, "error_code", "repo_marked_unavailable", "status_code", stErr.StatusCode)
	}
	return true
}

// ReconcileAll 对账全部自有仓（受预算限制：每轮最多 N 个）。
// maxRateLimitWait 限流后单轮等待预算上限：超出说明上游要求长时间冷却（如主配额耗尽），
// 直接结束本轮等待下一调度周期，避免把对账轮拉得过长。
// 保持 var 而非 const：测试会临时覆盖该值以覆盖"超出预算停止本轮"分支。
var maxRateLimitWait = 2 * time.Minute

func (r *Reconciler) ReconcileAll(ctx context.Context, limit int) error {
	if r.OnRun != nil {
		r.OnRun()
	}
	// 全量对账互斥下沉到 Reconciler：调度器（每 6h）与 HTTP 手动触发共用同一原子锁，
	// 进行中再触发直接返回 ErrReconcileInProgress，避免双轮并发打爆 GitHub 配额。
	if !r.reconcileAllBusy.CompareAndSwap(false, true) {
		return ErrReconcileInProgress
	}
	defer r.reconcileAllBusy.Store(false)
	if limit <= 0 {
		limit = 10
	}
	if err := r.Store.Repositories().ConvergeArchived(ctx, store.RepositoryTypeInstallation); err != nil {
		return err
	}
	// 保留候选余量供上游限流时继续尝试后续仓库。
	repos, err := r.Store.Repositories().ListSyncCandidates(ctx, store.RepositoryTypeInstallation, limit*3)
	if err != nil {
		return err
	}
	n := 0
	// 限流等待预算：每轮最多按上游建议等待一次，二次限流说明冷却不足，直接停止本轮。
	rateLimitWaited := false
	for _, repo := range repos {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if repo.SyncStatus == store.SyncStatusArchived || repo.SyncStatus == store.SyncStatusUnavailable {
			continue
		}
		if repo.IsArchived {
			// GitHub 侧已归档但本地状态未联动（历史数据）：顺手收口归档，
			// UpdateSettings 会一并关闭监控与全部能力开关。
			collapseArchived(ctx, r.Store, r.Logger, "reconcile archived repo state update failed", repo)
			continue
		}
		// 监控总开关关闭的仓库不参与对账。
		if !repo.MonitorEnabled {
			continue
		}
		if err := r.ReconcileRepository(ctx, repo); err != nil {
			if githubx.IsRateLimited(err) {
				wait := githubx.RetryAfterOf(err)
				if wait > 0 && wait <= maxRateLimitWait && !rateLimitWaited {
					// 上游要求短暂冷却：等完继续处理剩余候选，不让单仓限流拖垮整轮。
					rateLimitWaited = true
					if r.Logger != nil {
						r.Logger.Warn("rate limited, wait and continue", "error_code", "rate_limited_wait", "retry_after", wait.String(), "repo", repo.FullName)
					}
					select {
					case <-time.After(wait):
					case <-ctx.Done():
						return ctx.Err()
					}
					continue
				}
				// 超出等待预算或冷却后仍限流：停止本轮，避免逐仓连环请求放大次限流。
				if r.Logger != nil {
					r.Logger.Warn("rate limited, stop round", "error_code", "rate_limited_round_stopped", "retry_after", wait.String(), "repo", repo.FullName)
				}
				return nil
			}
			if r.Logger != nil {
				r.Logger.Error("reconcile failed", "repo", repo.FullName, "error_code", "reconcile_failed", "error", err.Error())
			}
		}
		n++
		if n >= limit {
			break
		}
	}
	return nil
}
