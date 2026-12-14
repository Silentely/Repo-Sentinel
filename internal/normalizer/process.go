package normalizer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/botutil"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/textutil"
	"github.com/oklog/ulid/v2"
)

// Processor 将 Webhook 载荷规范化为领域状态与事件。
type Processor struct {
	Store store.Store
	// Logger 可选；跳过采集等静默路径留痕用（Debug 级，正常不刷屏）。
	Logger *slog.Logger
	// ForkSyncPullRequest is set only for opening webhooks verified by the Fork Sync service.
	ForkSyncPullRequest bool
	// ReceivedAt prevents delayed ordinary deliveries from crossing a cleanup.
	ReceivedAt time.Time
}

// Result 描述单次规范化结果。
type Result struct {
	Event           *store.Event
	ExistingEvent   *store.Event // 已入库的重复事件，供恢复通知阶段使用。
	Repository      *store.Repository
	Updated         bool
	SuppressNotify  bool
	StaleDiscarded  bool
	UnhandledAction bool
}

type envelope struct {
	Action string `json:"action"`
	// Sender star/watch 等以顶层 sender 传达动作主体。
	Sender ghUser `json:"sender"`
	// StarredAt star 事件发生时间（载荷字段 starred_at）。
	StarredAt time.Time `json:"starred_at"`
	// Repository may be object
	Repository *ghRepository `json:"repository"`
	// Installation
	Installation *ghInstallation `json:"installation"`
	// Issue / PR
	Issue       *ghIssue       `json:"issue"`
	PullRequest *ghPullRequest `json:"pull_request"`
	// Workflow
	WorkflowRun *ghWorkflowRun `json:"workflow_run"`
	// Alerts
	Alert *ghAlert `json:"alert"`
	// Release
	Release *ghRelease `json:"release"`
	// Push
	Ref     string     `json:"ref"`
	Before  string     `json:"before"`
	After   string     `json:"after"`
	Forced  bool       `json:"forced"`
	Compare string     `json:"compare"`
	Commits []ghCommit `json:"commits"`
	Pusher  *ghPusher  `json:"pusher"`
}

type ghCommit struct {
	ID        string    `json:"id"`
	Message   string    `json:"message"`
	Timestamp time.Time `json:"timestamp"`
	Author    struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"author"`
}

type ghPusher struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type ghRepository struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	FullName        string `json:"full_name"`
	Private         bool   `json:"private"`
	HTMLURL         string `json:"html_url"`
	DefaultBranch   string `json:"default_branch"`
	StargazersCount int64  `json:"stargazers_count"`
	Archived        bool   `json:"archived"`
	Disabled        bool   `json:"disabled"`
	Owner           struct {
		Login string `json:"login"`
	} `json:"owner"`
}

type ghInstallation struct {
	ID        int64  `json:"id"`
	Suspended string `json:"suspended"`
	Account   struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
}

type ghUser struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// ghLabel / ghMilestone 为 issue 与 PR 载荷共用的内嵌结构（字段一致，类型唯一）。
type ghLabel struct {
	Name string `json:"name"`
}

type ghMilestone struct {
	Title string `json:"title"`
}

type ghIssue struct {
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	State       string    `json:"state"`
	HTMLURL     string    `json:"html_url"`
	User        ghUser    `json:"user"`
	UpdatedAt   time.Time `json:"updated_at"`
	CreatedAt   time.Time `json:"created_at"`
	ClosedAt    time.Time `json:"closed_at"`
	Draft       bool      `json:"draft"`
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request"`
	Labels    []ghLabel    `json:"labels"`
	Assignees []ghUser     `json:"assignees"`
	Milestone *ghMilestone `json:"milestone"`
}

type ghPullRequest struct {
	Number    int          `json:"number"`
	Title     string       `json:"title"`
	Body      string       `json:"body"`
	State     string       `json:"state"`
	HTMLURL   string       `json:"html_url"`
	User      ghUser       `json:"user"`
	UpdatedAt time.Time    `json:"updated_at"`
	CreatedAt time.Time    `json:"created_at"`
	ClosedAt  time.Time    `json:"closed_at"`
	Draft     bool         `json:"draft"`
	Merged    bool         `json:"merged"`
	Labels    []ghLabel    `json:"labels"`
	Assignees []ghUser     `json:"assignees"`
	Milestone *ghMilestone `json:"milestone"`
	Head      struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type ghWorkflowRun struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	WorkflowID   int64      `json:"workflow_id"`
	RunNumber    int        `json:"run_number"`
	Event        string     `json:"event"`
	Status       string     `json:"status"`
	Conclusion   *string    `json:"conclusion"`
	HTMLURL      string     `json:"html_url"`
	HeadBranch   string     `json:"head_branch"`
	HeadSHA      string     `json:"head_sha"`
	RunAttempt   int        `json:"run_attempt"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	RunStartedAt *time.Time `json:"run_started_at"`
	Actor        ghUser     `json:"actor"`
}

type ghAlert struct {
	Number          int       `json:"number"`
	State           string    `json:"state"`
	HTMLURL         string    `json:"html_url"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Severity        string    `json:"severity"`
	DismissedReason string    `json:"dismissed_reason"`
	// dependabot
	Dependency *struct {
		Package struct {
			Name string `json:"name"`
		} `json:"package"`
	} `json:"dependency"`
	SecurityAdvisory *struct {
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
	} `json:"security_advisory"`
	// code scanning
	Rule *struct {
		ID          string `json:"id"`
		Description string `json:"description"`
		Severity    string `json:"severity"`
	} `json:"rule"`
	// secret scanning
	SecretType            string `json:"secret_type"`
	SecretTypeDisplayName string `json:"secret_type_display_name"`
}

type ghRelease struct {
	ID          int64     `json:"id"`
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Author      ghUser    `json:"author"`
}

// Process 处理已验签的 Webhook。
func (p *Processor) Process(ctx context.Context, eventType, deliveryID string, payload []byte) (Result, error) {
	if len(payload) == 0 {
		return Result{}, fmt.Errorf("empty payload")
	}
	var env envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return Result{}, fmt.Errorf("invalid payload: %w", err)
	}

	switch eventType {
	case "installation", "installation_repositories":
		// The installation upsert and any ordinary repository imports share the
		// transaction so scope cleanup cannot interleave with those imports.
		return p.processRepositoryScopeChange(ctx, func(tx *Processor) (Result, error) {
			return tx.processInstallation(ctx, eventType, env, payload)
		})
	case "repository":
		if env.Installation == nil && (env.Repository == nil || (env.Action != "archived" && !env.Repository.Disabled)) {
			return p.processRepositoryEvent(ctx, env)
		}
		return p.processRepositoryScopeChange(ctx, func(tx *Processor) (Result, error) {
			if env.Installation != nil {
				// Scope may be disabled, but the repository lifecycle still applies.
				if _, err := tx.Store.Installations().LockMonitorScope(ctx, strconv.FormatInt(env.Installation.ID, 10), time.Time{}); err != nil {
					return Result{}, err
				}
			}
			return tx.processRepositoryEvent(ctx, env)
		})
	default:
		if env.Installation == nil {
			return p.processBusinessEvent(ctx, eventType, deliveryID, env)
		}
		return p.processRepositoryScopeChange(ctx, func(tx *Processor) (Result, error) {
			allowed, err := tx.Store.Installations().LockMonitorScope(ctx, strconv.FormatInt(env.Installation.ID, 10), p.ReceivedAt)
			if err != nil || !allowed {
				return Result{SuppressNotify: true}, err
			}
			return tx.processBusinessEvent(ctx, eventType, deliveryID, env)
		})
	}
}

func (p *Processor) processBusinessEvent(ctx context.Context, eventType, deliveryID string, env envelope) (Result, error) {
	switch eventType {
	case "star":
		return p.processStar(ctx, env, deliveryID)
	case "watch":
		return p.processWatch(ctx, env, deliveryID)
	case "issues":
		return p.processIssue(ctx, env)
	case "pull_request":
		return p.processPullRequest(ctx, env)
	case store.WorkflowRunKind:
		return p.processWorkflowRun(ctx, env)
	case "dependabot_alert":
		return p.processSecurityAlert(ctx, store.AlertKindDependabot, env)
	case "code_scanning_alert":
		return p.processSecurityAlert(ctx, store.AlertKindCodeScanning, env)
	case "secret_scanning_alert":
		return p.processSecurityAlert(ctx, store.AlertKindSecretScanning, env)
	case store.ReleaseKind:
		return p.processRelease(ctx, env)
	case store.PushKind:
		return p.processPush(ctx, env)
	default:
		return Result{UnhandledAction: true}, nil
	}
}

func (p *Processor) processRepositoryScopeChange(ctx context.Context, process func(*Processor) (Result, error)) (Result, error) {
	var result Result
	err := p.Store.WithTx(ctx, func(tx store.Store) error {
		scoped := *p
		scoped.Store = tx
		var err error
		result, err = process(&scoped)
		return err
	})
	return result, err
}

func (p *Processor) ensureRepository(ctx context.Context, gh *ghRepository, installationID *string) (store.Repository, error) {
	return NormalizeRepository(ctx, p.Store, gh, installationID, p.Logger)
}

// resolveInstallation 从事件信封的 installation.id 解析本地安装主键。
// installation / installation_repositories 投递漏达时，仓库会首次由普通事件
// （issues / pull_request / workflow_run / 安全告警 / star / watch）建立；
// 若不回传该绑定，落库的 github_installation 行 installation_id 为 NULL，
// 对账在 resolveInstallationToken 处即失败，sync_status 永远停在 baseline_sync，
// 其事件又被 baseline 抑制通知——平台静默失去对该仓库的可见性。
// 解析不到（信封缺失或本地尚未同步该安装）时返回 nil：Upsert 会保留既有绑定
// 而非清空，store 层的安装绑定不变量负责拒绝真正无绑定的行。
func (p *Processor) resolveInstallation(ctx context.Context, env envelope) *string {
	if env.Installation == nil || p.Store == nil {
		return nil
	}
	inst, err := p.Store.Installations().GetByInstallationID(ctx, env.Installation.ID)
	if err != nil {
		return nil
	}
	return &inst.ID
}

func (p *Processor) processInstallation(ctx context.Context, eventType string, env envelope, payload []byte) (Result, error) {
	if env.Installation == nil {
		return Result{}, fmt.Errorf("missing installation")
	}
	if eventType == "installation" && env.Action == "deleted" {
		if err := p.Store.Installations().Uninstall(ctx, env.Installation.ID); err != nil {
			return Result{}, fmt.Errorf("uninstall GitHub App: %w", err)
		}
		return Result{Updated: true, SuppressNotify: true}, nil
	}
	// 透传载荷的挂起状态：GitHub 可挂起安装（如计费问题），保留源端值
	// 供管理台「已挂起」标识判断；载荷缺失或空串时回退未挂起。
	suspended := env.Installation.Suspended
	if suspended == "" {
		suspended = "false"
	}
	inst, err := p.Store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID:  env.Installation.ID,
		AccountID:       env.Installation.Account.ID,
		AccountLogin:    env.Installation.Account.Login,
		AccountType:     env.Installation.Account.Type,
		TargetType:      env.Installation.Account.Type,
		PermissionsJSON: map[string]any{},
		Suspended:       suspended,
	})
	if errors.Is(err, store.ErrNotFound) {
		return Result{SuppressNotify: true}, nil
	}
	if err != nil {
		return Result{}, err
	}
	allowMonitor := inst.AllowsMonitor()
	if allowMonitor && !p.ReceivedAt.IsZero() {
		allowMonitor, err = p.Store.Installations().LockMonitorScope(ctx, inst.ID, p.ReceivedAt)
		if err != nil {
			return Result{}, err
		}
	}
	instID := inst.ID
	var repo *store.Repository
	if allowMonitor && env.Repository != nil {
		r, err := p.ensureRepository(ctx, env.Repository, &instID)
		if err != nil {
			return Result{}, err
		}
		repo = &r
	}
	// installation.created 载荷顶层为 repositories；
	// installation_repositories 的 added/removed 为 repositories_added / repositories_removed。
	var extra struct {
		Repositories        []ghRepository `json:"repositories"`
		RepositoriesAdded   []ghRepository `json:"repositories_added"`
		RepositoriesRemoved []ghRepository `json:"repositories_removed"`
	}
	_ = json.Unmarshal(payload, &extra)
	seen := map[string]struct{}{}
	upsertList := func(list []ghRepository) error {
		if !allowMonitor {
			return nil
		}
		for i := range list {
			name := strings.TrimSpace(list[i].FullName)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			r, err := p.ensureRepository(ctx, &list[i], &instID)
			if err != nil {
				return err
			}
			repo = &r
		}
		return nil
	}
	if err := upsertList(extra.Repositories); err != nil {
		return Result{}, err
	}
	if err := upsertList(extra.RepositoriesAdded); err != nil {
		return Result{}, err
	}
	// repositories_removed：仓库被移出安装（授权收回）。GitHub 侧仓库仍存在，保留历史数据
	// 但暂停采集，等待重新授权后经对账或 added 事件恢复；本地不存在的条目属正常（未同步过），
	// Debug 留痕便于确认移除事件确实被消费而非漏处理。
	for _, removed := range extra.RepositoriesRemoved {
		if err := p.Store.ForkSyncStates().Invalidate(ctx, removed.ID, env.Installation.ID, false, false); err != nil {
			return Result{}, err
		}
		r, err := p.Store.Repositories().GetByGitHubRepoID(ctx, removed.ID)
		if errors.Is(err, store.ErrNotFound) && strings.TrimSpace(removed.FullName) != "" {
			r, err = p.Store.Repositories().GetByFullName(ctx, removed.FullName)
		}
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return Result{}, err
		}
		if (r.GitHubRepoID != nil && removed.ID > 0 && *r.GitHubRepoID != removed.ID) ||
			(r.InstallationID != nil && *r.InstallationID != instID) {
			continue
		}
		if err := p.Store.Repositories().UpdateSyncStatus(ctx, r.ID, store.SyncStatusUnavailable); err != nil {
			return Result{}, err
		}
		if p.Logger != nil {
			p.Logger.Debug("installation repository removed", "repo", r.FullName)
		}
	}
	return Result{Repository: repo, Updated: true, SuppressNotify: true}, nil
}

func (p *Processor) processRepositoryEvent(ctx context.Context, env envelope) (Result, error) {
	if env.Repository == nil {
		return Result{}, fmt.Errorf("missing repository")
	}
	var instID *string
	allowMonitor := true
	if env.Installation != nil {
		inst, err := p.Store.Installations().GetByInstallationID(ctx, env.Installation.ID)
		if err == nil {
			instID = &inst.ID
		}
		allowMonitor = err == nil && inst.AllowsMonitor()
		if allowMonitor && !p.ReceivedAt.IsZero() {
			allowMonitor, err = p.Store.Installations().LockMonitorScope(ctx, inst.ID, p.ReceivedAt)
			if err != nil {
				return Result{}, err
			}
		}
	}
	if env.Action == "archived" || env.Action == "deleted" || env.Action == "transferred" || env.Repository.Disabled {
		var installationID int64
		if env.Installation != nil {
			installationID = env.Installation.ID
		}
		if err := p.Store.ForkSyncStates().Invalidate(ctx, env.Repository.ID, installationID, env.Action == "archived", env.Repository.Disabled); err != nil {
			return Result{}, err
		}
	}
	var repo store.Repository
	var err error
	if allowMonitor {
		repo, err = p.ensureRepository(ctx, env.Repository, instID)
	} else {
		repo, err = p.Store.Repositories().GetByGitHubRepoID(ctx, env.Repository.ID)
		if errors.Is(err, store.ErrNotFound) && env.Repository.FullName != "" {
			repo, err = p.Store.Repositories().GetByFullName(ctx, env.Repository.FullName)
		}
		if errors.Is(err, store.ErrNotFound) || (err == nil && (instID == nil || repo.InstallationID == nil ||
			(*repo.InstallationID != *instID && *repo.InstallationID != strconv.FormatInt(env.Installation.ID, 10)) ||
			(repo.GitHubRepoID != nil && *repo.GitHubRepoID != env.Repository.ID))) {
			return Result{SuppressNotify: true}, nil
		}
	}
	if err != nil {
		return Result{}, err
	}
	// 仓库生命周期事件（归档/取消归档/删除/转移）是重要变更：Info 留痕便于审计。
	defer func() {
		if env.Action != "" && p.Logger != nil {
			p.Logger.Info("repository lifecycle event", "repo", repo.FullName, "action", env.Action)
		}
	}()
	switch env.Action {
	case "archived":
		// 归档走 UpdateSettings 联动：sync_status、is_archived 与全部能力开关一起收口，
		// 与设置页手动归档的结果完全一致。
		archived := true
		if err := p.Store.Repositories().UpdateSettings(ctx, repo.ID, store.RepositorySettings{IsArchived: &archived}); err != nil {
			return Result{}, err
		}
		repo.SyncStatus = store.SyncStatusArchived
		repo.IsArchived = true
	case "unarchived":
		archived := false
		if err := p.Store.Repositories().UpdateSettings(ctx, repo.ID, store.RepositorySettings{IsArchived: &archived}); err != nil && p.Logger != nil {
			p.Logger.Warn("repository lifecycle state update failed",
				"repo", repo.FullName, "action", env.Action, "error_code", "repo_state_update_failed", "error", err.Error())
		}
		repo.SyncStatus = store.SyncStatusActive
		repo.IsArchived = false
	case "renamed":
		if p.Logger != nil {
			p.Logger.Info("repository renamed lifecycle event handled", "repo", repo.FullName)
		}
	case "deleted":
		// 仓库已在 GitHub 删除：本地历史数据失去上游来源，级联删除仓库与全部关联数据，
		// 确保已打开的 PR/Issue、事件、告警、快照与待投递通知不残留。
		if err := p.Store.Repositories().DeleteRepository(ctx, repo.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return Result{}, fmt.Errorf("delete repository cascade: %w", err)
		}
		// 仓库行已删除：Result 不再携带 Repository（调用方仅用于日志展示）。
		return Result{Updated: true, SuppressNotify: true}, nil
	case "transferred":
		// 转移后 App 可能失去访问权：GitHub 侧仓库仍存在，保留数据但暂停采集，
		// 等待对账 404 兜底或后续事件恢复。
		if err := p.Store.Repositories().UpdateSyncStatus(ctx, repo.ID, store.SyncStatusUnavailable); err != nil && p.Logger != nil {
			p.Logger.Warn("repository lifecycle state update failed",
				"repo", repo.FullName, "action", env.Action, "error_code", "repo_state_update_failed", "error", err.Error())
		}
		repo.SyncStatus = store.SyncStatusUnavailable
	case "privatized":
		// IsPrivate 已由 ensureRepository（NormalizeRepository 用载荷 GetPrivate()）写入，
		// 此处仅同步内存态避免重复 Upsert；错误不会在未写库时被吞掉。
		repo.IsPrivate = true
	}
	return Result{Repository: &repo, Updated: true, SuppressNotify: true}, nil
}

// starCountMetric 快照指标名（与 store 层约定一致）。
const starCountMetric = "stargazers"

// processStar 处理 star 事件：创建事件 + 顺带写当日 star 计数快照。
// 载荷 repository.stargazers_count 为实时值，写入快照可捕捉对账间隔内的变化。
func (p *Processor) processStar(ctx context.Context, env envelope, deliveryID string) (Result, error) {
	if env.Repository == nil {
		return Result{}, fmt.Errorf("missing repository")
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	if ok, reason := p.ingestGate(ctx, repo, store.StarKind); !ok {
		p.logSkip(repo, store.StarKind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}
	if env.Repository.StargazersCount > 0 && p.Store != nil {
		date := time.Now().UTC().Format("2006-01-02")
		if !env.StarredAt.IsZero() {
			date = env.StarredAt.UTC().Format("2006-01-02")
		}
		if _, err := p.Store.RepoStatSnapshots().Upsert(ctx, store.RepoStatSnapshot{
			RepositoryID: repo.ID, Metric: starCountMetric, Value: env.Repository.StargazersCount, SampleDate: date,
		}); err != nil {
			// 快照是辅助指标：失败只留痕降级，不能阻断 star 事件落库
			//（failed 行不参与重放，返回错误会让 star 事件永久丢失）。
			if p.Logger != nil {
				p.Logger.Warn("star snapshot upsert failed, continue",
					"repo", repo.FullName, "error_code", "star_snapshot_upsert_failed", "error", err.Error())
			}
		}
	}
	actor := strings.TrimSpace(env.Sender.Login)
	if actor == "" {
		actor = "unknown"
	}
	action := normalizeAction(env.Action)
	var starredAt time.Time
	var hash string
	var fpTime time.Time
	if env.StarredAt.IsZero() {
		// 载荷无 starred_at 的回退分支：以 deliveryID 为幂等键，
		// accepted 行重放同一载荷时指纹稳定，不产生重复事件。
		starredAt = time.Now().UTC()
		hash = StateHash(actor, deliveryID, action)
	} else {
		starredAt = env.StarredAt.UTC()
		fpTime = starredAt
		// 同秒多个用户 star 会撞指纹：StateHash 纳入 actor 与纳秒时间戳保证唯一。
		hash = StateHash(actor, starredAt.Format(time.RFC3339Nano), action)
	}
	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived
	fp := Fingerprint("webhook", repo.FullName, store.StarKind, ResourceIdentity(store.StarKind, 0, 0), action, fpTime, hash)
	if existing, err := p.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		p.eventDuplicate(repo, store.StarKind, action)
		return Result{Repository: &repo, ExistingEvent: &existing, SuppressNotify: suppress}, nil
	}
	title := repo.FullName
	ev := store.Event{
		ID: ulid.Make().String(), Source: "webhook", Kind: store.StarKind, Action: action,
		RepositoryID: &repo.ID, Title: title, Actor: actor,
		SenderIsBot: botutil.IsBotUser(env.Sender.Login, env.Sender.Type),
		OccurredAt:  starredAt, SourceUpdatedAt: &starredAt, HTMLURL: repo.HTMLURL,
		PayloadSummary:       map[string]any{"count": env.Repository.StargazersCount},
		SuppressNotification: suppress, DedupeFingerprint: fp, StateHash: hash,
	}
	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			p.eventDuplicate(repo, ev.Kind, ev.Action)
			return Result{Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
		}
		return Result{}, err
	}
	return Result{Event: &created, Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
}

// processWatch 处理 watch 事件（GitHub 仅发送 started，无取消事件）。
func (p *Processor) processWatch(ctx context.Context, env envelope, deliveryID string) (Result, error) {
	if env.Repository == nil {
		return Result{}, fmt.Errorf("missing repository")
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	if ok, reason := p.ingestGate(ctx, repo, store.WatchKind); !ok {
		p.logSkip(repo, store.WatchKind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}
	actor := strings.TrimSpace(env.Sender.Login)
	if actor == "" {
		actor = "unknown"
	}
	occurredAt := time.Now().UTC()
	action := normalizeAction(env.Action)
	// watch 载荷无时间戳：指纹以 deliveryID 为幂等键，accepted 行重放同一载荷
	// 不产生重复事件（此前用 time.Now() 参与指纹，重放即新指纹、事件级幂等失效）。
	hash := StateHash(actor, deliveryID, action)
	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived
	fp := Fingerprint("webhook", repo.FullName, store.WatchKind, ResourceIdentity(store.WatchKind, 0, 0), action, time.Time{}, hash)
	if existing, err := p.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		p.eventDuplicate(repo, store.WatchKind, action)
		return Result{Repository: &repo, ExistingEvent: &existing, SuppressNotify: suppress}, nil
	}
	title := repo.FullName
	ev := store.Event{
		ID: ulid.Make().String(), Source: "webhook", Kind: store.WatchKind, Action: action,
		RepositoryID: &repo.ID, Title: title, Actor: actor,
		SenderIsBot: botutil.IsBotUser(env.Sender.Login, env.Sender.Type),
		OccurredAt:  occurredAt, SourceUpdatedAt: &occurredAt, HTMLURL: repo.HTMLURL,
		PayloadSummary:       map[string]any{},
		SuppressNotification: suppress, DedupeFingerprint: fp, StateHash: hash,
	}
	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			p.eventDuplicate(repo, ev.Kind, ev.Action)
			return Result{Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
		}
		return Result{}, err
	}
	return Result{Event: &created, Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
}

func (p *Processor) processIssue(ctx context.Context, env envelope) (Result, error) {
	if env.Issue == nil || env.Repository == nil {
		return Result{}, fmt.Errorf("missing issue payload")
	}
	// PR 也可能以 issues 事件出现
	kind := store.WorkItemKindIssue
	if env.Issue.PullRequest != nil {
		kind = store.WorkItemKindPR
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	if env.Action == "deleted" {
		if p.Store != nil {
			if err := p.Store.WorkItems().DeleteByRepoNumber(ctx, repo.ID, env.Issue.Number); err != nil && !errors.Is(err, store.ErrNotFound) {
				return Result{}, fmt.Errorf("delete issue work item: %w", err)
			}
		}
		return Result{Repository: &repo, Updated: true, SuppressNotify: true}, nil
	}
	issue := env.Issue
	hash := StateHash(kind, issue.State, issue.Title, issue.User.Login, milestoneTitle(issue.Milestone), strconv.FormatBool(issue.Draft))
	updatedAt := issue.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	item := store.WorkItem{
		RepositoryID:    repo.ID,
		Number:          issue.Number,
		Kind:            kind,
		State:           issue.State,
		Title:           issue.Title,
		Author:          issue.User.Login,
		AuthorIsBot:     botutil.IsBotUser(issue.User.Login, issue.User.Type),
		LabelsJSON:      labelsToAny(issue.Labels),
		AssigneesJSON:   assigneesToAny(issue.Assignees),
		Milestone:       milestoneTitle(issue.Milestone),
		Draft:           issue.Draft,
		HTMLURL:         issue.HTMLURL,
		SourceUpdatedAt: updatedAt,
		StateHash:       hash,
	}
	var extra map[string]any
	if trimmed := strings.TrimSpace(issue.Body); trimmed != "" {
		extra = map[string]any{"body": textutil.TruncateUTF8Bytes(trimmed, textutil.MaxBodyTextBytes)}
	}
	return p.processWorkItem(ctx, repo, item, env.Action, workItemOccurredAt(env.Action, updatedAt, issue.CreatedAt, issue.ClosedAt), env.Sender, extra)
}

func (p *Processor) processPullRequest(ctx context.Context, env envelope) (Result, error) {
	if env.PullRequest == nil || env.Repository == nil {
		return Result{}, fmt.Errorf("missing pull_request payload")
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	pr := env.PullRequest
	hash := StateHash(store.WorkItemKindPR, pr.State, pr.Title, pr.User.Login, milestoneTitle(pr.Milestone), strconv.FormatBool(pr.Draft))
	updatedAt := pr.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	item := store.WorkItem{
		RepositoryID:    repo.ID,
		Number:          pr.Number,
		Kind:            store.WorkItemKindPR,
		State:           pr.State,
		Title:           pr.Title,
		Author:          pr.User.Login,
		AuthorIsBot:     botutil.IsBotUser(pr.User.Login, pr.User.Type),
		LabelsJSON:      labelsToAny(pr.Labels),
		AssigneesJSON:   assigneesToAny(pr.Assignees),
		Milestone:       milestoneTitle(pr.Milestone),
		Draft:           pr.Draft,
		Merged:          pr.Merged,
		HTMLURL:         pr.HTMLURL,
		SourceUpdatedAt: updatedAt,
		StateHash:       hash,
	}
	var extra map[string]any
	if trimmed := strings.TrimSpace(pr.Body); trimmed != "" {
		extra = map[string]any{"body": textutil.TruncateUTF8Bytes(trimmed, textutil.MaxBodyTextBytes)}
	}
	if env.Action == "synchronize" && pr.Head.SHA != "" {
		if extra == nil {
			extra = make(map[string]any)
		}
		extra["head_sha"] = pr.Head.SHA
	}
	res, err := p.processWorkItem(ctx, repo, item, env.Action, workItemOccurredAt(env.Action, updatedAt, pr.CreatedAt, pr.ClosedAt), env.Sender, extra)
	if err != nil {
		return res, err
	}
	if res.Event != nil && env.PullRequest.Merged {
		// merged 不在 StateHash 内，UpsertIfNewer 会恒早退，必须定向置位。
		// 用本次解析出的 repo.ID 而非 *res.Event.RepositoryID：事件行的仓库关联并非置位标记
		// 的前提，指针解引用在这里只会带来空指针风险而无额外信息。
		if err := p.Store.WorkItems().MarkMerged(ctx, repo.ID, env.PullRequest.Number); err != nil {
			return res, fmt.Errorf("mark merged: %w", err)
		}
	}
	return res, nil
}

func workItemOccurredAt(action string, updatedAt, createdAt, closedAt time.Time) time.Time {
	if action == "opened" && !createdAt.IsZero() {
		return createdAt
	}
	if action == "closed" && !closedAt.IsZero() {
		return closedAt
	}
	return updatedAt
}

// processWorkItem 处理 issue/PR 共用的落库与事件创建：
// 能力门禁 → UpsertIfNewer → 指纹去重 → Event 落库。
func (p *Processor) processWorkItem(ctx context.Context, repo store.Repository, item store.WorkItem, action string, occurredAt time.Time, sender ghUser, extraPayload map[string]any) (Result, error) {
	kind := item.Kind
	action = normalizeAction(action)
	// 能力门禁：对应类型开关关闭或仓库已归档时不再采集（不更新数据、不创建事件）。
	if ok, reason := p.ingestGate(ctx, repo, kind); !ok {
		p.logSkip(repo, kind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}
	saved, updated, err := p.Store.WorkItems().UpsertIfNewer(ctx, item, nil)
	if err != nil {
		return Result{}, err
	}
	// 生命周期事件独立于工作项状态，工作项仍按时间防止倒退。
	if !updated && !WorkItemLifecycleAction(action) && !(kind == store.WorkItemKindPR && action == "synchronize") {
		return Result{Repository: &repo, StaleDiscarded: true}, nil
	}
	eventItem := saved
	if !updated {
		eventItem = item
	}
	senderIsBot := botutil.IsBotUser(sender.Login, sender.Type)
	if updated && saved.Ignored && !senderIsBot && isUnarchiveAction(action) {
		if unerr := p.Store.WorkItems().SetIgnored(ctx, saved.ID, false); unerr != nil {
			if p.Logger != nil {
				p.Logger.Warn("failed to auto-unarchive work item",
					"work_item_id", saved.ID,
					"repo", repo.FullName,
					"number", saved.Number,
					"error", unerr,
				)
			}
		} else {
			saved.Ignored = false
			p.logAutoUnarchive(repo, saved, action, sender.Login)
		}
	}
	forkSyncOrigin := p.ForkSyncPullRequest && kind == store.WorkItemKindPR && action == "opened"
	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived || forkSyncOrigin
	legacyFP := Fingerprint("webhook", repo.FullName, kind, ResourceIdentity(kind, int64(eventItem.Number), 0), action, eventItem.SourceUpdatedAt, item.StateHash)
	fp := legacyFP
	if WorkItemLifecycleAction(action) {
		fp = WorkItemEventFingerprint(repo.ID, kind, int64(item.Number), action, occurredAt)
	} else if sha, _ := extraPayload["head_sha"].(string); sha != "" {
		fp = Fingerprint("webhook", repo.FullName, kind, ResourceIdentity(kind, int64(item.Number), 0), action, occurredAt, sha)
	}
	existing, err := findWorkItemEvent(ctx, p.Store.Events(), item, action, fp, legacyFP)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Result{}, err
	}
	if err == nil {
		p.eventDuplicate(repo, kind, action)
		return Result{Repository: &repo, ExistingEvent: &existing, Updated: updated, SuppressNotify: suppress}, nil
	}
	num := int64(eventItem.Number)
	srcUpdated := eventItem.SourceUpdatedAt
	payloadSummary := map[string]any{
		"state": eventItem.State, "draft": eventItem.Draft,
		"labels": item.LabelsJSON, "assignees": item.AssigneesJSON, "milestone": item.Milestone,
	}
	if forkSyncOrigin {
		payloadSummary["automation_source"] = "fork_sync"
	}
	for k, v := range extraPayload {
		payloadSummary[k] = v
	}
	ev := store.Event{
		ID: ulid.Make().String(), Source: "webhook", Kind: kind, Action: action,
		RepositoryID: &repo.ID, SubjectNumber: &num, Title: eventItem.Title, Actor: eventItem.Author,
		SenderIsBot: botutil.IsBotUser(sender.Login, sender.Type),
		OccurredAt:  occurredAt, SourceUpdatedAt: &srcUpdated, HTMLURL: eventItem.HTMLURL,
		PayloadSummary:       payloadSummary,
		SuppressNotification: suppress, DedupeFingerprint: fp, StateHash: item.StateHash,
	}
	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			p.eventDuplicate(repo, ev.Kind, ev.Action)
			return Result{Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
		}
		return Result{}, err
	}
	return Result{Event: &created, Repository: &repo, Updated: updated, SuppressNotify: suppress}, nil
}

func (p *Processor) processWorkflowRun(ctx context.Context, env envelope) (Result, error) {
	if env.WorkflowRun == nil || env.Repository == nil {
		return Result{}, fmt.Errorf("missing workflow_run payload")
	}
	if env.WorkflowRun.ID == 0 {
		return Result{}, fmt.Errorf("missing workflow_run id")
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, fmt.Errorf("ensure repository: %w", err)
	}
	// 能力门禁：Actions 关闭或仓库已归档时不再采集。
	if ok, reason := p.ingestGate(ctx, repo, store.WorkflowRunKind); !ok {
		p.logSkip(repo, store.WorkflowRunKind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}
	run := env.WorkflowRun
	in, hash := normalizeWorkflowRun(run, env.Repository.FullName, repo.ID)
	if run.Status == "completed" {
		t := run.UpdatedAt
		in.RunCompletedAt = &t
	}
	// 恢复检测需要"上一次已完成运行"的结论作为基线，必须在本次写入之前查询，
	// 否则 LatestCompleted 会命中刚写入的当前运行，恢复事件将永不触发。
	var prevRun *store.WorkflowRun
	if run.Status == "completed" && run.Conclusion != nil && *run.Conclusion == "success" {
		if prev, err := p.Store.WorkflowRuns().LatestCompleted(ctx, repo.ID, run.WorkflowID, run.HeadBranch); err == nil {
			prevRun = &prev
		}
	}
	_, updated, err := p.Store.WorkflowRuns().UpsertIfNewer(ctx, in)
	if err != nil {
		return Result{}, fmt.Errorf("upsert workflow_run: %w", err)
	}
	// 仅 completed 产生业务事件
	if run.Status != "completed" || run.Conclusion == nil {
		return Result{Repository: &repo, Updated: updated, StaleDiscarded: !updated, SuppressNotify: true}, nil
	}
	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived
	fp := Fingerprint("webhook", repo.FullName, store.WorkflowRunKind, ResourceIdentity("workflow_run", 0, run.ID), *run.Conclusion, run.UpdatedAt, hash)
	if existing, err := p.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		p.eventDuplicate(repo, store.WorkflowRunKind, "completed")
		return Result{Repository: &repo, ExistingEvent: &existing, Updated: updated, SuppressNotify: suppress}, nil
	}
	runID := run.ID
	srcUpdated := run.UpdatedAt
	ev := store.Event{
		ID: ulid.Make().String(), Source: "webhook", Kind: store.WorkflowRunKind, Action: "completed",
		RepositoryID: &repo.ID, Title: run.Name, Actor: in.Actor, WorkflowRunID: &runID,
		SenderIsBot:        botutil.IsBotUser(env.Sender.Login, env.Sender.Type),
		WorkflowConclusion: *run.Conclusion, OccurredAt: run.UpdatedAt, SourceUpdatedAt: &srcUpdated,
		HTMLURL: run.HTMLURL,
		PayloadSummary: map[string]any{
			"workflow_name": in.WorkflowName, "run_number": run.RunNumber, "head_branch": run.HeadBranch,
			"head_sha": shortSHA(run.HeadSHA), "status": run.Status, "conclusion": *run.Conclusion, "attempt": run.RunAttempt,
		},
		SuppressNotification: suppress, DedupeFingerprint: fp, StateHash: hash,
	}
	if store.IsFailureConclusion(*run.Conclusion) && *run.Conclusion != "cancelled" {
		attr := githubx.ClassifyCIFailure(*run.Conclusion, "")
		ev.PayloadSummary["failure_attribution"] = attr
		if attr.CanRetry {
			ev.PayloadSummary["can_retry"] = true
			ev.PayloadSummary["retry_advice"] = attr.Advice
		}
	}
	// 恢复检测：上一次 completed 运行为失败结论时，本次成功视为恢复。
	if prevRun != nil && prevRun.GitHubRunID != run.ID && !prevRun.RunUpdatedAt.After(run.UpdatedAt) && prevRun.Conclusion != nil && store.IsFailureConclusion(*prevRun.Conclusion) {
		ev.Action = "recovered"
		ev.PayloadSummary["previous_conclusion"] = *prevRun.Conclusion
	}
	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			p.eventDuplicate(repo, ev.Kind, ev.Action)
			return Result{Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
		}
		return Result{}, err
	}
	return Result{Event: &created, Repository: &repo, Updated: updated, SuppressNotify: suppress}, nil
}

// normalizeWorkflowRun 清洗 workflow_run 载荷并补默认值，构造入库模型与状态哈希。
// GitHub 偶发缺字段：入库前补默认值，避免 Ent 必填校验失败。
func normalizeWorkflowRun(run *ghWorkflowRun, repoFullName string, repoID string) (store.WorkflowRun, string) {
	conclusion := ""
	if run.Conclusion != nil {
		conclusion = *run.Conclusion
	}
	if run.RunAttempt <= 0 {
		run.RunAttempt = 1
	}
	if strings.TrimSpace(run.Status) == "" {
		run.Status = "unknown"
	}
	if run.UpdatedAt.IsZero() {
		if !run.CreatedAt.IsZero() {
			run.UpdatedAt = run.CreatedAt
		} else {
			run.UpdatedAt = time.Now().UTC()
		}
	}
	name := strings.TrimSpace(run.Name)
	if name == "" {
		name = "workflow"
	}
	actor := strings.TrimSpace(run.Actor.Login)
	if actor == "" {
		actor = "unknown"
	}
	if strings.TrimSpace(run.HeadBranch) == "" {
		run.HeadBranch = "unknown"
	}
	if strings.TrimSpace(run.HeadSHA) == "" {
		run.HeadSHA = "0000000000000000000000000000000000000000"
	}
	if strings.TrimSpace(run.HTMLURL) == "" {
		run.HTMLURL = "https://github.com/" + repoFullName + "/actions/runs/" + strconv.FormatInt(run.ID, 10)
	}
	hash := StateHash(strconv.FormatInt(run.ID, 10), run.Status, conclusion, strconv.Itoa(run.RunAttempt), run.HeadSHA)
	in := store.WorkflowRun{
		RepositoryID:     repoID,
		GitHubRunID:      run.ID,
		GitHubWorkflowID: run.WorkflowID,
		WorkflowName:     name,
		RunNumber:        run.RunNumber,
		Event:            run.Event,
		HeadBranch:       run.HeadBranch,
		HeadSHA:          run.HeadSHA,
		Status:           run.Status,
		Conclusion:       run.Conclusion,
		Actor:            actor,
		RunAttempt:       run.RunAttempt,
		HTMLURL:          run.HTMLURL,
		RunStartedAt:     run.RunStartedAt,
		RunUpdatedAt:     run.UpdatedAt,
		StateHash:        hash,
	}
	return in, hash
}

func (p *Processor) processSecurityAlert(ctx context.Context, kind string, env envelope) (Result, error) {
	if env.Alert == nil || env.Repository == nil {
		return Result{}, fmt.Errorf("missing alert payload")
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	// 能力门禁：告警关闭或仓库已归档时不再采集。
	if ok, reason := p.ingestGate(ctx, repo, kind); !ok {
		p.logSkip(repo, kind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}
	a := env.Alert
	severity := a.Severity
	rule := ""
	switch kind {
	case store.AlertKindDependabot:
		if a.SecurityAdvisory != nil {
			if severity == "" {
				severity = a.SecurityAdvisory.Severity
			}
			rule = a.SecurityAdvisory.Summary
		}
		if a.Dependency != nil {
			rule = a.Dependency.Package.Name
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
		// 永不保存 secret 值
	}
	updatedAt := a.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = a.CreatedAt
	}
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	hash := StateHash(kind, a.State, severity, rule, a.DismissedReason)
	in := store.SecurityAlert{
		RepositoryID: repo.ID, AlertKind: kind, AlertNumber: a.Number, State: a.State,
		Severity: severity, RuleOrDependency: rule, DismissedReason: a.DismissedReason,
		HTMLURL: a.HTMLURL, SourceUpdatedAt: updatedAt, StateHash: hash,
	}
	_, updated, err := p.Store.SecurityAlerts().UpsertIfNewer(ctx, in)
	if err != nil {
		return Result{}, err
	}
	if !updated && strings.TrimSpace(env.Action) == "" {
		return Result{Repository: &repo, StaleDiscarded: true}, nil
	}
	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived
	fp := Fingerprint("webhook", repo.FullName, kind, ResourceIdentity(kind, int64(a.Number), 0), env.Action, updatedAt, hash)
	if existing, err := p.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		p.eventDuplicate(repo, kind, normalizeAction(env.Action))
		return Result{Repository: &repo, ExistingEvent: &existing, Updated: updated, SuppressNotify: suppress}, nil
	}
	num := int64(a.Number)
	srcUpdated := updatedAt
	ev := store.Event{
		ID: ulid.Make().String(), Source: "webhook", Kind: kind, Action: normalizeAction(env.Action),
		RepositoryID: &repo.ID, SubjectNumber: &num, Title: rule, Severity: severity,
		SenderIsBot: botutil.IsBotUser(env.Sender.Login, env.Sender.Type),
		OccurredAt:  updatedAt, SourceUpdatedAt: &srcUpdated, HTMLURL: a.HTMLURL,
		PayloadSummary:       map[string]any{"state": a.State, "severity": severity, "rule_or_dependency": rule},
		SuppressNotification: suppress, DedupeFingerprint: fp, StateHash: hash,
	}
	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			p.eventDuplicate(repo, ev.Kind, ev.Action)
			return Result{Repository: &repo, Updated: true, SuppressNotify: suppress}, nil
		}
		return Result{}, err
	}
	return Result{Event: &created, Repository: &repo, Updated: updated, SuppressNotify: suppress}, nil
}

// ingestGate 判定该仓库是否应继续采集指定类型数据，返回是否允许与拒绝原因。
// 顺序：全局功能开关 → 监控总开关 → 归档/不可用 → 仓库级能力开关。
// 关闭时直接跳过（不写领域数据、不创建事件）；基线同步中的仓库仍可采集（仅抑制通知）。
// 前置判定与 store.RepoAllowsKind 保持同步：若后者调整门禁语义，此处原因归类需一并核对。
func (p *Processor) ingestGate(ctx context.Context, repo store.Repository, kind string) (bool, string) {
	if p.Store != nil && !store.KindFeatureEnabled(ctx, p.Store.Settings(), kind) {
		return false, "feature_disabled"
	}
	if !repo.MonitorEnabled {
		return false, "monitor_off"
	}
	if repo.IsArchived || repo.SyncStatus == store.SyncStatusArchived || repo.SyncStatus == store.SyncStatusUnavailable {
		return false, "archived_or_unavailable"
	}
	if !store.RepoAllowsKind(&repo, kind) {
		return false, "capability_off"
	}
	if p.Store != nil {
		if module := store.ModuleForKind(kind); module != "" && !store.RepositoryAllowsModuleAuto(ctx, p.Store, repo, module) {
			return false, "module_capability_off"
		}
	}
	return true, ""
}

// logSkip 记录采集跳过原因（Debug 级）："收到事件但没写数据"的静默路径，
// 排查时能区分功能关闭、监控关闭、归档/不可用与能力开关四种原因。
func (p *Processor) logSkip(repo store.Repository, kind, reason string) {
	if p.Logger == nil {
		return
	}
	p.Logger.Debug("webhook ingest skipped", "repo", repo.FullName, "kind", kind, "reason", reason)
}

// eventDuplicate 记录事件指纹冲突（重复 webhook 送达）留痕：去重是预期行为，
// 但需要与"逻辑异常没写库"区分，Debug 输出便于排查。
func (p *Processor) eventDuplicate(repo store.Repository, kind, action string) {
	if p.Logger == nil {
		return
	}
	p.Logger.Debug("webhook event duplicate skipped", "repo", repo.FullName, "kind", kind, "action", action)
}

func isUnarchiveAction(action string) bool {
	norm := normalizeAction(action)
	switch norm {
	case "reopened", "assigned", "review_requested", "synchronize":
		return true
	default:
		return false
	}
}

func (p *Processor) logAutoUnarchive(repo store.Repository, item store.WorkItem, action, sender string) {
	if p.Logger == nil {
		return
	}
	p.Logger.Info("work item auto-unarchived", "repo", repo.FullName, "number", item.Number, "action", action, "sender", sender)
}

func normalizeAction(action string) string {
	action = strings.TrimSpace(action)
	if action == "" {
		return "unhandled_action"
	}
	return action
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// 以下三个转换函数供 issue/PR 共用：两类载荷的标签、指派人与里程碑结构一致，
// 避免各自重复转换逻辑。

func labelsToAny(labels []ghLabel) []any {
	out := make([]any, 0, len(labels))
	for _, l := range labels {
		out = append(out, l.Name)
	}
	return out
}

func assigneesToAny(assignees []ghUser) []any {
	out := make([]any, 0, len(assignees))
	for _, a := range assignees {
		out = append(out, a.Login)
	}
	return out
}

func milestoneTitle(m *ghMilestone) string {
	if m == nil {
		return ""
	}
	return m.Title
}

const maxReleaseNotesStored = 8000

func (p *Processor) processRelease(ctx context.Context, env envelope) (Result, error) {
	if env.Repository == nil {
		return Result{}, fmt.Errorf("missing repository")
	}
	if env.Release == nil {
		return Result{UnhandledAction: true}, nil
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	if ok, reason := p.ingestGate(ctx, repo, store.ReleaseKind); !ok {
		p.logSkip(repo, store.ReleaseKind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}

	rel := env.Release
	if rel.Draft {
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}

	actor := strings.TrimSpace(rel.Author.Login)
	if actor == "" {
		actor = strings.TrimSpace(env.Sender.Login)
	}
	if actor == "" {
		actor = "unknown"
	}
	action := normalizeAction(env.Action)
	occurredAt := rel.PublishedAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}

	stateHash := "id:" + strconv.FormatInt(rel.ID, 10)
	fp := Fingerprint(
		"webhook", repo.FullName, store.ReleaseKind,
		ResourceIdentity(store.ReleaseKind, rel.ID, 0),
		action, occurredAt, stateHash,
	)

	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived
	if existing, err := p.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		p.eventDuplicate(repo, store.ReleaseKind, action)
		return Result{Repository: &repo, ExistingEvent: &existing, SuppressNotify: suppress}, nil
	}

	title := strings.TrimSpace(rel.Name)
	tagName := strings.TrimSpace(rel.TagName)
	if title == "" {
		title = tagName
	}
	if title == "" {
		title = "Release " + strconv.FormatInt(rel.ID, 10)
	}

	notes := textutil.TruncateUTF8Bytes(rel.Body, maxReleaseNotesStored)
	num := rel.ID
	src := occurredAt

	ev := store.Event{
		ID:                   ulid.Make().String(),
		Source:               "webhook",
		Kind:                 store.ReleaseKind,
		Action:               action,
		RepositoryID:         &repo.ID,
		Title:                title,
		SubjectNumber:        &num,
		Actor:                actor,
		SenderIsBot:          botutil.IsBotUser(actor, ""),
		OccurredAt:           occurredAt,
		SourceUpdatedAt:      &src,
		HTMLURL:              strings.TrimSpace(rel.HTMLURL),
		SuppressNotification: suppress,
		DedupeFingerprint:    fp,
		StateHash:            stateHash,
		PayloadSummary: map[string]any{
			"tag_name":   tagName,
			"prerelease": rel.Prerelease,
			"notes":      notes,
			"repository": repo.FullName,
		},
	}

	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		return Result{}, err
	}
	return Result{Repository: &repo, Event: &created, Updated: true, SuppressNotify: suppress}, nil
}

func isPRMergeCommit(msg string) bool {
	msg = strings.TrimSpace(msg)
	if strings.HasPrefix(msg, "Merge pull request #") {
		return true
	}
	if strings.HasPrefix(msg, "Merge branch '") || strings.HasPrefix(msg, "Merge branch \"") {
		return true
	}
	firstLine := msg
	if idx := strings.IndexByte(msg, '\n'); idx != -1 {
		firstLine = strings.TrimSpace(msg[:idx])
	}
	if idx := strings.LastIndex(firstLine, "(#"); idx != -1 && strings.HasSuffix(firstLine, ")") {
		numStr := firstLine[idx+2 : len(firstLine)-1]
		if _, err := strconv.Atoi(numStr); err == nil {
			return true
		}
	}
	return false
}

func isDirectPushCandidate(env envelope) bool {
	if env.Forced {
		return true
	}
	if strings.Trim(env.Before, "0") == "" {
		return false
	}
	if len(env.Commits) == 0 {
		return false
	}
	allPRMerges := true
	for _, c := range env.Commits {
		if !isPRMergeCommit(c.Message) {
			allPRMerges = false
			break
		}
	}
	return !allPRMerges
}

func (p *Processor) processPush(ctx context.Context, env envelope) (Result, error) {
	if env.Repository == nil {
		return Result{UnhandledAction: true}, nil
	}
	repo, err := p.ensureRepository(ctx, env.Repository, p.resolveInstallation(ctx, env))
	if err != nil {
		return Result{}, err
	}
	if ok, reason := p.ingestGate(ctx, repo, store.PushKind); !ok {
		p.logSkip(repo, store.PushKind, reason)
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}

	targetBranch := strings.TrimPrefix(env.Ref, "refs/heads/")
	defaultBranch := repo.DefaultBranch
	if defaultBranch == "" && env.Repository.DefaultBranch != "" {
		defaultBranch = env.Repository.DefaultBranch
	}
	if defaultBranch == "" {
		defaultBranch = "main"
	}

	// 仅监控默认保护分支上的直接提交（非默认分支或无提交的静默放行）
	if targetBranch != defaultBranch || len(env.Commits) == 0 {
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}

	// 过滤 PR 合并（含 Squash Merge 与常规 Merge Commit）及分支初始化
	if !isDirectPushCandidate(env) {
		return Result{Repository: &repo, SuppressNotify: true}, nil
	}

	actor := ""
	if env.Pusher != nil && strings.TrimSpace(env.Pusher.Name) != "" {
		actor = strings.TrimSpace(env.Pusher.Name)
	} else if strings.TrimSpace(env.Sender.Login) != "" {
		actor = strings.TrimSpace(env.Sender.Login)
	} else {
		actor = "unknown"
	}

	var srcTime time.Time
	if len(env.Commits) > 0 && !env.Commits[len(env.Commits)-1].Timestamp.IsZero() {
		srcTime = env.Commits[len(env.Commits)-1].Timestamp.UTC()
	}
	hash := StateHash("push", env.After, actor, strconv.FormatBool(env.Forced))
	fp := Fingerprint("webhook", repo.FullName, store.PushKind, env.After, "direct_push", srcTime, hash)

	if existing, err := p.Store.Events().GetByFingerprint(ctx, fp); err == nil {
		p.eventDuplicate(repo, store.PushKind, "direct_push")
		return Result{Repository: &repo, ExistingEvent: &existing, SuppressNotify: true}, nil
	}

	summary := fmt.Sprintf("直接向 %s 分支提交了 %d 个 Commit", targetBranch, len(env.Commits))
	if env.Forced {
		summary = "⚠️ [强制推送 FORCE PUSH] " + summary
	}

	suppress := repo.SyncStatus == store.SyncStatusBaseline || repo.SyncStatus == store.SyncStatusArchived

	occurredAt := time.Now().UTC()
	if !srcTime.IsZero() {
		occurredAt = srcTime
	}

	ev := store.Event{
		ID:                   ulid.Make().String(),
		Source:               "webhook",
		Kind:                 store.PushKind,
		Action:               "direct_push",
		RepositoryID:         &repo.ID,
		Title:                summary,
		Actor:                actor,
		Severity:             "high",
		SenderIsBot:          botutil.IsBotUser(actor, ""),
		OccurredAt:           occurredAt,
		SourceUpdatedAt:      &occurredAt,
		HTMLURL:              env.Compare,
		SuppressNotification: suppress,
		DedupeFingerprint:    fp,
		StateHash:            hash,
		PayloadSummary: map[string]any{
			"branch":     targetBranch,
			"commit_cnt": len(env.Commits),
			"forced":     env.Forced,
			"compare":    env.Compare,
			"repository": repo.FullName,
		},
	}

	created, err := p.Store.Events().Create(ctx, ev)
	if err != nil {
		return Result{}, err
	}
	return Result{Repository: &repo, Event: &created, Updated: true, SuppressNotify: suppress}, nil
}
