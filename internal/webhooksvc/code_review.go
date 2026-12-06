package webhooksvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	htmlpkg "html"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/botutil"
	"github.com/Silentely/Repo-Sentinel/internal/jev"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/rules"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

// 手动触发接口按错误类别映射 HTTP 状态码（见 httpapi.handleTriggerWorkItemAIReview）：
// 能力未启用/依赖缺失 → 503，在途冲突 → 409，目标不可审查 → 400（信息可回传），
// 资源不存在 → 404；其余内部错误经 writeMappedError 脱敏映射，不回传原始错误。
var (
	// ErrReviewNotEnabled 表示 AI 代码审查能力未启用。
	ErrReviewNotEnabled = errors.New("ai code review is not enabled")
	// ErrReviewInProgress 表示同一 PR 的审查任务已在途。
	ErrReviewInProgress = errors.New("ai code review is already in progress for this pr")
	// ErrReviewUnavailable 表示审查依赖未装配或暂时不可用（GitHub 客户端缺失、head SHA 不可得等）。
	ErrReviewUnavailable = errors.New("ai code review dependency unavailable")
	// ErrInvalidReviewTarget 表示目标工作项不是可审查的 PR。
	ErrInvalidReviewTarget = errors.New("work item is not a reviewable pull request")
	// errPRDiffUnavailable 表示 PR Diff 拉取为空（无变更或不可访问）。
	errPRDiffUnavailable = errors.New("pr diff is empty or unavailable")
)

// ReviewOptions 定义手动触发 PR 审查时的可选参数。
type ReviewOptions struct {
	ForceDeepReview bool `json:"force_deep_review"`
}

// ghPRPayload 用于提取 pull_request 事件的核心元数据与 diff。
type ghPRPayload struct {
	Action      string `json:"action"`
	Number      int    `json:"number"`
	PullRequest struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		User   struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"user"`
		Draft bool `json:"draft"`
		Head  struct {
			SHA string `json:"sha"`
		} `json:"head"`
	} `json:"pull_request"`
	Repository struct {
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
		Name     string `json:"name"`
		FullName string `json:"full_name"`
	} `json:"repository"`
	Installation *struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Sender *struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"sender"`
}

// IsBotUser 判断指定 GitHub 用户名或类型是否为机器人账户。
// 转发至 botutil.IsBotUser 保证系统判定逻辑单一真实源。
func IsBotUser(login, userType string) bool {
	return botutil.IsBotUser(login, userType)
}

// maybeTriggerAICodeReview 检查是否满足 PR AI 审查触发条件（opened 或 synchronize），并异步执行审查与可选评论回写。
func (s *Service) maybeTriggerAICodeReview(res normalizer.Result, body []byte) {
	started := time.Now().UTC()
	if s.AI == nil || !s.AI.IsCodeReviewEnabled() {
		return
	}
	if res.Event == nil || res.Event.Kind != store.WorkItemKindPR {
		return
	}
	if !res.Event.CreatedAt.IsZero() {
		started = res.Event.CreatedAt
	}

	var payload ghPRPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return
	}

	action := strings.ToLower(strings.TrimSpace(payload.Action))
	// 仅在 PR 打开 (opened) 或更新 commit (synchronize) 时触发审查
	if action != "opened" && action != "synchronize" {
		return
	}
	// 草稿 PR 不做主动审查
	if payload.PullRequest.Draft {
		return
	}

	owner := payload.Repository.Owner.Login
	repo := payload.Repository.Name
	if owner == "" || repo == "" {
		owner, repo = store.SplitFullName(payload.Repository.FullName)
	}
	prNum := payload.PullRequest.Number
	if prNum == 0 {
		prNum = payload.Number
	}
	if owner == "" || repo == "" || prNum == 0 {
		return
	}
	fullName := payload.Repository.FullName
	if fullName == "" {
		fullName = owner + "/" + repo
	}

	author := payload.PullRequest.User.Login
	userType := payload.PullRequest.User.Type
	if userType == "" && payload.Sender != nil && payload.Sender.Login == author {
		userType = payload.Sender.Type
	}

	// 机器人 PR 默认跳过自动审查，避免消耗配额（用户可在监控台手动按需触发）
	if IsBotUser(author, userType) {
		if s.Logger != nil {
			s.Logger.Info("ai code review skipped: bot author", "repo", fullName, "pr", prNum, "author", author)
		}
		return
	}

	// 审查报告挂在 ai.pr_review.<workItemID> 上；工作项缺失时直接跳过，
	// 避免白耗一次 AI 调用后结果无处落库。
	lookupCtx, cancelLookup := context.WithTimeout(s.baseContext(), 5*time.Second)
	repository, itemID := s.lookupReviewTarget(lookupCtx, fullName, prNum)
	allowed, scopeErr := store.MonitorScopeAt(lookupCtx, s.Store, repository, started)
	if scopeErr == nil && allowed {
		allowed = store.RepositoryAllowsModuleAuto(lookupCtx, s.Store, repository, store.ModuleAIReview)
	}
	cancelLookup()
	if itemID == "" || scopeErr != nil || !allowed {
		if s.Logger != nil {
			s.Logger.Debug("ai code review skipped: work item not found", "repo", fullName, "pr", prNum)
		}
		return
	}

	prefix := reviewKeyPrefix(fullName, prNum)
	key := reviewKey(fullName, prNum, payload.PullRequest.Head.SHA)
	var installationID int64
	if payload.Installation != nil {
		installationID = payload.Installation.ID
	}
	var isPrivate bool
	if s.Store != nil {
		lookupCtx, cancelLookup := context.WithTimeout(s.baseContext(), 5*time.Second)
		if repoRec, err := s.Store.Repositories().GetByFullName(lookupCtx, fullName); err == nil {
			isPrivate = repoRec.IsPrivate
			if installationID <= 0 {
				installationID = s.resolveRepoInstallationID(lookupCtx, repoRec)
			}
		}
		cancelLookup()
	}
	req := prReviewRequest{
		fullName:       fullName,
		owner:          owner,
		repo:           repo,
		prNum:          prNum,
		itemID:         itemID,
		title:          payload.PullRequest.Title,
		author:         payload.PullRequest.User.Login,
		headSHA:        payload.PullRequest.Head.SHA,
		installationID: installationID,
		updatedBy:      "ai_code_review",
		automatic:      true,
		isPrivate:      isPrivate,
		startedAt:      started,
		repository:     repository,
	}

	delay := s.ReviewDebounceDelay
	if delay <= 0 {
		delay = defaultReviewDebounceDelay
	}

	s.getDebouncer().schedule(prefix, key, req, delay, func(firedKey string, firedReq prReviewRequest) {
		if !s.tracker().acquire(firedKey) {
			return
		}
		s.launchReview(firedKey, firedReq)
	})
}

// lookupWorkItemID 解析 PR 工作项 ID（审查报告的挂载点）；仓库或工作项缺失时返回空串。
func (s *Service) lookupReviewTarget(ctx context.Context, fullName string, prNum int) (store.Repository, string) {
	if s.Store == nil {
		return store.Repository{}, ""
	}
	repoRec, err := s.Store.Repositories().GetByFullName(ctx, fullName)
	if err != nil {
		return store.Repository{}, ""
	}
	item, err := s.Store.WorkItems().GetByRepoNumber(ctx, repoRec.ID, prNum)
	if err != nil {
		return store.Repository{}, ""
	}
	return repoRec, item.ID
}

// baseContext 返回服务生命周期 context；未注入（测试直构）时回退 context.Background()。
func (s *Service) baseContext() context.Context {
	if s.Background != nil {
		return s.Background
	}
	return context.Background()
}

// prReviewRequest 汇集单次 PR 审查管线的完整输入，由 webhook 自动触发与手动触发两条路径构造。
type prReviewRequest struct {
	fullName string
	owner    string
	repo     string
	prNum    int
	itemID   string
	title    string
	author   string
	headSHA  string
	// installationID GitHub App 安装 ID；<=0 表示无安装上下文（令牌为空，仅公开仓可拉 Diff）。
	installationID int64
	// updatedBy 写入 ai.pr_review.<itemID> 设置时的操作来源标识。
	updatedBy string
	// automatic 标识 Webhook 自动触发，按自动能力门控并复用同一 head SHA 的已有结果。
	automatic       bool
	forceDeepReview bool
	isPrivate       bool
	startedAt       time.Time
	repository      store.Repository
}

func (s *Service) checkReviewScope(ctx context.Context, req prReviewRequest) error {
	current, err := s.Store.Repositories().Get(ctx, req.repository.ID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current.InstallationID, req.repository.InstallationID) || current.Type != req.repository.Type {
		return ErrReviewUnavailable
	}
	allowed, err := store.MonitorScopeAt(ctx, s.Store, current, req.startedAt)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrReviewUnavailable
	}
	if req.automatic {
		allowed = store.RepositoryAllowsModuleAuto(ctx, s.Store, current, store.ModuleAIReview)
	} else {
		allowed = store.RepositoryAllowsModuleManualRead(ctx, s.Store, current, store.ModuleAIReview)
	}
	if !allowed {
		return ErrReviewUnavailable
	}
	return nil
}

func (s *Service) evaluatePRGate(ctx context.Context, req prReviewRequest, diff string) (bool, string) {
	if req.forceDeepReview {
		return false, ""
	}
	if s.JevRuntime == nil {
		return false, ""
	}
	snap := s.JevRuntime.Snapshot()
	if !snap.Enabled || !snap.CascadeGateEnabled {
		return false, ""
	}

	files, err := ai.AnalyzeReviewFiles(diff)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Debug("pr review cascade gate: analyze files failed, fallback to deep review", "repo", req.fullName, "pr", req.prNum, "error", err)
		}
		return false, ""
	}

	localGate := ai.LocalReviewGate(files)
	var skipReason string

	switch localGate {
	case "skip":
		skipReason = "local_documentation_only"
	case "consult":
		if req.isPrivate && !snap.AllowPrivateState {
			if s.Logger != nil {
				s.Logger.Debug("pr review cascade gate: private repo state not allowed for jev, fallback to deep review", "repo", req.fullName, "pr", req.prNum)
			}
			return false, ""
		}
		cli := s.JevRuntime.Client("review")
		if cli == nil {
			return false, ""
		}
		skip, err := shouldSkipByJev(ctx, cli, files)
		if err != nil {
			if s.Logger != nil {
				s.Logger.Warn("pr review cascade gate: jev evaluation failed, fallback to deep review", "repo", req.fullName, "pr", req.prNum, "error", err, "error_class", jev.ClassifyError(err))
			}
			return false, ""
		}
		if skip {
			skipReason = "jev_documentation_only"
		}
	default:
		return false, ""
	}

	if skipReason == "" {
		return false, ""
	}

	if snap.Mode == "shadow" {
		jev.GlobalMetrics().RecordWouldSkip()
		if s.Logger != nil {
			s.Logger.Info("[shadow] pr review cascade gate would skip", "repo", req.fullName, "pr", req.prNum, "reason", skipReason)
		}
		return false, ""
	}

	jev.GlobalMetrics().RecordSkipped()
	if s.Logger != nil {
		s.Logger.Info("pr review cascade gate skipped deep review", "repo", req.fullName, "pr", req.prNum, "reason", skipReason)
	}
	return true, skipReason
}

// runPRReview 执行「拉取 Diff → AI 审查 → 持久化 → 可选评论回写 → 高危预警」的公共管线，
// 由两条触发路径共用，避免双份实现随修 bug 漂移。返回 nil 结果表示幂等跳过；
// 各步骤失败以包装错误返回，由调用方统一留痕。
func (s *Service) runPRReview(ctx context.Context, req prReviewRequest) (*ai.CodeReviewResult, error) {
	if err := s.checkReviewScope(ctx, req); err != nil {
		return nil, err
	}
	if req.automatic && s.reviewAlreadyStored(ctx, req.itemID, req.headSHA) {
		return nil, nil
	}
	token := s.resolveInstallationToken(ctx, req.installationID, req.fullName, req.prNum)

	var diff string
	if s.GitHub != nil {
		if err := s.checkReviewScope(ctx, req); err != nil {
			return nil, err
		}
		d, err := s.GitHub.GetPRDiff(ctx, token, req.owner, req.repo, req.prNum)
		if err != nil {
			return nil, fmt.Errorf("get pr diff: %w", err)
		}
		diff = d
	}
	if strings.TrimSpace(diff) == "" {
		return nil, errPRDiffUnavailable
	}
	if err := s.checkReviewScope(ctx, req); err != nil {
		return nil, err
	}

	// === Task 7: 级联门控与 Jev 咨询 ===
	if shouldSkip, reason := s.evaluatePRGate(ctx, req, diff); shouldSkip {
		skipRes := &ai.CodeReviewResult{
			Summary:           "PR 仅包含文档变更，已通过级联门控跳过深度审查。",
			Score:             100,
			Confidence:        5,
			Category:          "Documentation",
			MergeRisk:         "Minimal",
			MaintainerVerdict: "Ready to Merge",
			MaintainerAction:  "放心合入",
			MaintainerTip:     "文档变更已跳过深度代码审查",
			EffortEstimate:    "极速审阅 (1-2min)",
			ReviewStatus:      "skipped",
			SkipReason:        reason,
			DecisionModel:     "jev",
			DecisionPolicy:    "cascade_gate",
			HeadSHA:           req.headSHA,
			ReviewedAt:        time.Now().UTC(),
		}
		if err := s.persistPRReview(ctx, req, skipRes); err != nil {
			return nil, err
		}
		return skipRes, nil
	}

	if err := s.checkReviewScope(ctx, req); err != nil {
		return nil, err
	}
	reviewRes, err := s.AI.ReviewPR(ctx, req.fullName, req.title, req.author, diff)
	if err != nil {
		return nil, fmt.Errorf("ai review pr: %w", err)
	}
	reviewRes.HeadSHA = req.headSHA
	if reviewRes.ReviewStatus == "" {
		reviewRes.ReviewStatus = "reviewed"
	}
	if reviewRes.DecisionPolicy == "" {
		reviewRes.DecisionPolicy = "direct_review"
	}
	if reviewRes.QuickCommand == "" && req.prNum > 0 {
		if reviewRes.MaintainerVerdict == "Ready to Merge" {
			reviewRes.QuickCommand = fmt.Sprintf("gh pr merge %d --squash --repo %s", req.prNum, req.fullName)
		} else if reviewRes.MaintainerVerdict == "Block Risk" {
			reviewRes.QuickCommand = fmt.Sprintf("gh pr close %d --repo %s", req.prNum, req.fullName)
		} else {
			reviewRes.QuickCommand = fmt.Sprintf("gh pr checkout %d --repo %s", req.prNum, req.fullName)
		}
	}

	// 先持久化审查结果，评论回写失败时管理台仍可查看报告。
	if err := s.persistPRReview(ctx, req, reviewRes); err != nil {
		return nil, err
	}
	s.commentOnPR(ctx, req, token, reviewRes)

	// 若存在高危安全风险或评分过低，联动 Outbox 发送多渠道安全预警。
	if len(reviewRes.SecurityRisks) > 0 || reviewRes.Score < 60 {
		if item, err := s.Store.WorkItems().Get(ctx, req.itemID); err == nil {
			s.notifyHighRiskReview(ctx, req.fullName, req.prNum, &item, reviewRes, req.startedAt)
		}
	}
	return reviewRes, nil
}

// launchReview 在独立 goroutine 中执行审查管线：脱离调用方取消（手动触发的响应返回、
// 停机取消都不应中断在途审查的持久化闭环），panic 兜底，失败统一 Warn 留痕。
func (s *Service) launchReview(key string, req prReviewRequest) {
	go func() {
		defer s.tracker().release(key)
		defer func() {
			if recovered := recover(); recovered != nil && s.Logger != nil {
				s.Logger.Error("ai code review panic recovered", "repo", req.fullName, "pr", req.prNum, "error", recovered)
			}
		}()
		ctx, cancel := s.reviewContext()
		defer cancel()
		if _, err := s.runPRReview(ctx, req); err != nil && s.Logger != nil {
			s.Logger.Warn("ai code review failed", "repo", req.fullName, "pr", req.prNum, "error", err.Error())
		}
	}()
}

// reviewContext 为单次审查建立执行预算：预算取 max(2min, AI 配置超时+处理余量)，
// 并脱离生命周期 context 的取消，保证关闭过程中在途审查可完整落库（由 WaitReviews 排空等待）。
func (s *Service) reviewContext() (context.Context, context.CancelFunc) {
	budget := 2 * time.Minute
	if configured := s.AI.EffectiveTimeout() + webhookProcessMargin; configured > budget {
		budget = configured
	}
	return context.WithTimeout(context.WithoutCancel(s.baseContext()), budget)
}

// resolveInstallationToken 解析 App 安装令牌；失败留 Warn 并返回空串
// （降级为仅公开仓可拉 Diff、不做评论回写），不阻塞审查主流程。
func (s *Service) resolveInstallationToken(ctx context.Context, installationID int64, fullName string, prNum int) string {
	if s.GitHub == nil || installationID <= 0 {
		return ""
	}
	tok, err := s.GitHub.InstallationToken(ctx, installationID)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("ai code review: resolve installation token failed", "repo", fullName, "pr", prNum, "error", err)
		}
		return ""
	}
	return tok
}

// persistPRReview 序列化并写入审查结果（ai.pr_review.<itemID>）。
func (s *Service) persistPRReview(ctx context.Context, req prReviewRequest, res *ai.CodeReviewResult) error {
	if !res.CommentedOnPR && s.reviewCommentedForHead(ctx, req.itemID, req.headSHA) {
		res.CommentedOnPR = true
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("marshal review result: %w", err)
	}
	write := func(tx store.Store) error {
		_, err := tx.Settings().Upsert(ctx, store.SystemSetting{
			ID: ulid.Make().String(), Key: "ai.pr_review." + req.itemID, ValueJSON: raw,
			UpdatedAt: time.Now().UTC(), UpdatedBy: req.updatedBy,
		})
		return err
	}
	if req.installationID > 0 {
		repo, err := s.Store.Repositories().GetByFullName(ctx, req.fullName)
		if err != nil {
			return fmt.Errorf("reload review repository: %w", err)
		}
		installation, err := s.Store.Installations().GetByInstallationID(ctx, req.installationID)
		if err != nil || repo.InstallationID == nil || (*repo.InstallationID != installation.ID &&
			*repo.InstallationID != strconv.FormatInt(req.installationID, 10)) {
			return ErrReviewUnavailable
		}
		if err := store.WithMonitorRepository(ctx, s.Store, repo, req.startedAt, write); err != nil {
			return fmt.Errorf("persist review result: %w", err)
		}
	} else if err := write(s.Store); err != nil {
		return fmt.Errorf("persist review result: %w", err)
	}
	if s.OnBroadcast != nil && req.itemID != "" {
		s.OnBroadcast("ai_review.changed", "work_item", req.itemID)
	}
	return nil
}

// commentOnPR 可选模式 B：审查结果持久化成功后在 GitHub PR 下发表评论。
// 评论失败与「已评论」状态回写失败均留 Warn（两条触发路径行为一致，排障有迹可循）；
// 同一 head SHA 已评论过则跳过，避免手动重复触发时刷屏。
func (s *Service) commentOnPR(ctx context.Context, req prReviewRequest, token string, res *ai.CodeReviewResult) {
	if !s.AI.ShouldCommentOnPR() || s.GitHub == nil || token == "" {
		return
	}
	if s.reviewCommentedForHead(ctx, req.itemID, req.headSHA) {
		return
	}
	repo, err := s.Store.Repositories().GetByFullName(ctx, req.fullName)
	if err != nil || !store.RepositoryInMonitorScope(ctx, s.Store.Installations(), repo) ||
		!store.RepositoryAllowsModuleWrite(ctx, s.Store, repo, store.ModuleAIReview) {
		return
	}
	installation, err := s.Store.Installations().GetByInstallationID(ctx, req.installationID)
	if err != nil || !installation.AllowsMonitor() {
		return
	}
	if repo.InstallationID != nil && *repo.InstallationID != installation.ID &&
		*repo.InstallationID != strconv.FormatInt(installation.InstallationID, 10) {
		return
	}
	commentMD := ai.FormatPRComment(res)
	if err := s.checkReviewScope(ctx, req); err != nil {
		return
	}
	if err := s.GitHub.CreateIssueComment(ctx, token, req.owner, req.repo, req.prNum, commentMD); err != nil {
		if s.Logger != nil {
			s.Logger.Warn("ai code review: comment on pr failed", "repo", req.fullName, "pr", req.prNum, "error", err)
		}
		return
	}
	res.CommentedOnPR = true
	if err := s.persistPRReview(ctx, req, res); err != nil && s.Logger != nil {
		s.Logger.Warn("ai code review: persist comment status failed", "repo", req.fullName, "pr", req.prNum, "error", err.Error())
	}
	if s.Logger != nil {
		s.Logger.Info("ai code review: commented on pr", "repo", req.fullName, "pr", req.prNum)
	}
}

// reviewAlreadyStored 判断该 PR 是否已有同一 head SHA 的审查结果（跳过重试重复审查）。
// 调用方 prReviewRequest 已持有 itemID（审查报告挂载点），直接按 ai.pr_review.<itemID>
// 单查即可，无需再经 GetByFullName → GetByRepoNumber 两次解析。
func (s *Service) reviewAlreadyStored(ctx context.Context, itemID, headSHA string) bool {
	if s.Store == nil || strings.TrimSpace(headSHA) == "" || itemID == "" {
		return false
	}
	setting, err := s.Store.Settings().Get(ctx, "ai.pr_review."+itemID)
	if err != nil {
		return false
	}
	var result ai.CodeReviewResult
	if err := json.Unmarshal(setting.ValueJSON, &result); err != nil {
		return false
	}
	return result.HeadSHA == headSHA
}

// reviewCommentedForHead 判断该 head SHA 的既有审查结果是否已发表过评论，
// 避免手动重复触发同一提交时在 PR 下刷出多条审查评论。
func (s *Service) reviewCommentedForHead(ctx context.Context, itemID, headSHA string) bool {
	if strings.TrimSpace(headSHA) == "" || s.Store == nil {
		return false
	}
	setting, err := s.Store.Settings().Get(ctx, "ai.pr_review."+itemID)
	if err != nil {
		return false
	}
	var previous ai.CodeReviewResult
	if err := json.Unmarshal(setting.ValueJSON, &previous); err != nil {
		return false
	}
	return previous.HeadSHA == headSHA && previous.CommentedOnPR
}

// TriggerWorkItemReview 手动触发指定 PR 工作项的 AI 代码审查（保持旧接口兼容）。
func (s *Service) TriggerWorkItemReview(ctx context.Context, workItemID string) (string, error) {
	return s.TriggerWorkItemReviewWithOptions(ctx, workItemID, ReviewOptions{ForceDeepReview: false})
}

// TriggerWorkItemReviewWithOptions 手动触发指定 PR 工作项的 AI 代码审查，支持传入选项（如 ForceDeepReview）。
func (s *Service) TriggerWorkItemReviewWithOptions(ctx context.Context, workItemID string, opts ReviewOptions) (string, error) {
	started := time.Now().UTC()
	// 校验顺序：资源存在性（404）→ 目标可审查性（400）→ 能力开关（503）→ 依赖装配（503），
	// 让调用方优先拿到最精确的资源/入参错误。
	if s.Store == nil {
		return "", ErrReviewUnavailable
	}

	item, err := s.Store.WorkItems().Get(ctx, workItemID)
	if err != nil {
		return "", fmt.Errorf("get work item: %w", err)
	}
	if item.Kind != store.WorkItemKindPR || item.Number <= 0 {
		return "", fmt.Errorf("%w: kind=%s number=%d", ErrInvalidReviewTarget, item.Kind, item.Number)
	}
	if s.AI == nil || !s.AI.IsCodeReviewEnabled() {
		return "", ErrReviewNotEnabled
	}
	if s.GitHub == nil {
		return "", ErrReviewUnavailable
	}
	repoRec, err := s.Store.Repositories().Get(ctx, item.RepositoryID)
	if err != nil {
		return "", fmt.Errorf("get repository: %w", err)
	}
	if allowed, err := store.MonitorScopeAt(ctx, s.Store, repoRec, started); err != nil || !allowed {
		return "", fmt.Errorf("%w: installation monitor scope disabled", ErrReviewUnavailable)
	}
	if !store.RepositoryAllowsModuleManualRead(ctx, s.Store, repoRec, store.ModuleAIReview) {
		return "", fmt.Errorf("%w: ai_review module capability disabled", ErrReviewUnavailable)
	}
	owner, repo := repoRec.Owner, repoRec.Name
	if owner == "" || repo == "" {
		owner, repo = store.SplitFullName(repoRec.FullName)
	}
	if owner == "" || repo == "" {
		return "", fmt.Errorf("%w: invalid repository full name %q", ErrInvalidReviewTarget, repoRec.FullName)
	}
	fullName := repoRec.FullName
	if fullName == "" {
		fullName = owner + "/" + repo
	}

	// head SHA 是在途互斥 key 与前端轮询比对基准：获取失败无法定义本次审查目标，
	// 直接报错由用户重试。预算 10s，远低于 HTTP WriteTimeout。
	// 前置按 fullName#number# 前缀拒绝同 PR 的在途审查：这是有意比 SHA 粒度更宽——
	// 同一 PR 换 commit 后并发审查会各自消耗 AI 配额，并争抢同一 ai.pr_review.<itemID>
	// 挂载点（后写覆盖先写）。代价是该 PR 的新 head SHA 需等在途任务结束后重试；
	// 精确的同 SHA 去重仍由下方 acquire 负责。
	s.getDebouncer().cancel(reviewKeyPrefix(fullName, item.Number))
	if s.tracker().inFlightPrefix(reviewKeyPrefix(fullName, item.Number)) {
		return "", ErrReviewInProgress
	}
	installationID := s.resolveRepoInstallationID(ctx, repoRec)
	token := s.resolveInstallationToken(ctx, installationID, fullName, item.Number)
	if repoRec.IsPrivate && token == "" {
		return "", fmt.Errorf("%w: private repository requires valid github installation token", ErrReviewUnavailable)
	}
	headCtx, cancelHead := context.WithTimeout(ctx, 10*time.Second)
	detail, err := s.GitHub.GetPRDetail(headCtx, token, owner, repo, item.Number)
	cancelHead()
	if err != nil {
		if repoRec.IsPrivate && strings.Contains(err.Error(), "404") {
			return "", fmt.Errorf("%w: github pr not found or github app lacks access to private repository: %w", ErrReviewUnavailable, err)
		}
		return "", fmt.Errorf("get pr detail: %w", err)
	}
	headSHA := strings.TrimSpace(detail.Head.SHA)
	if headSHA == "" {
		return "", fmt.Errorf("%w: pr head sha unavailable", ErrReviewUnavailable)
	}

	key := reviewKey(fullName, item.Number, headSHA)
	if !s.tracker().acquire(key) {
		return "", ErrReviewInProgress
	}
	s.launchReview(key, prReviewRequest{
		fullName:        fullName,
		owner:           owner,
		repo:            repo,
		prNum:           item.Number,
		itemID:          item.ID,
		title:           item.Title,
		author:          item.Author,
		headSHA:         headSHA,
		installationID:  installationID,
		updatedBy:       "manual_trigger",
		forceDeepReview: opts.ForceDeepReview,
		isPrivate:       repoRec.IsPrivate,
		startedAt:       started,
		repository:      repoRec,
	})
	return headSHA, nil
}

// resolveRepoInstallationID 解析仓库所属 GitHub installation ID (int64)。
// 解析顺序：
// 1. 若 repo.InstallationID 为内部存储主键（ULID），从本地 installations 表获取对应记录；
// 2. 若 repo.InstallationID 为纯数字，直接按 GitHub installation ID 解析（兼顾测试与直接保存安装编号的场景）；
// 3. 单 App 部署回退：系统内若仅有一条安装记录，直接复用该安装；
// 4. 解析失败返回 0。
func (s *Service) resolveRepoInstallationID(ctx context.Context, repo store.Repository) int64 {
	if s.Store != nil && repo.InstallationID != nil && *repo.InstallationID != "" {
		raw := strings.TrimSpace(*repo.InstallationID)
		if inst, err := s.Store.Installations().Get(ctx, raw); err == nil && inst.InstallationID > 0 {
			return inst.InstallationID
		}
		if id := parseInstallationID(&raw); id > 0 {
			if inst, err := s.Store.Installations().GetByInstallationID(ctx, id); err == nil && inst.InstallationID > 0 {
				return inst.InstallationID
			}
			return id
		}
	}
	if s.Store != nil {
		all, err := s.Store.Installations().List(ctx)
		if err == nil && len(all) == 1 && all[0].InstallationID > 0 {
			// 单 App 回退不校验该安装是否拥有目标仓库访问权限：多组织部署而当前 App
			// 仅装到其它组织时，下游 resolveInstallationToken 会拿不到 token，
			// 私有仓审查路径以 ErrReviewUnavailable 安全拒绝。此处 Warn 留痕，
			// 便于运维识别「回退命中但实际无权」的部署缺口。
			if s.Logger != nil {
				s.Logger.Warn("installation id resolved via single-app fallback",
					"repo", repo.FullName, "installation_id", all[0].InstallationID,
					"account_login", all[0].AccountLogin)
			}
			return all[0].InstallationID
		}
	}
	return 0
}

// parseInstallationID 将仓库记录中的安装 ID 字符串解析为 int64；缺失或非法时返回 0。
func parseInstallationID(raw *string) int64 {
	if raw == nil {
		return 0
	}
	id, err := strconv.ParseInt(strings.TrimSpace(*raw), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (s *Service) notifyHighRiskReview(ctx context.Context, repoFullName string, prNum int, item *store.WorkItem, res *ai.CodeReviewResult, started time.Time) {
	if s.Store == nil || res == nil || item == nil {
		return
	}
	repo, err := s.Store.Repositories().Get(ctx, item.RepositoryID)
	if err != nil {
		return
	}
	channels, err := s.Store.Channels().List(ctx)
	if err != nil || len(channels) == 0 {
		return
	}

	var hasSub bool
	for _, ch := range channels {
		if ch.Enabled && ch.AcceptsKind(store.WorkItemKindPR) {
			hasSub = true
			break
		}
	}
	if !hasSub {
		return
	}

	// 链接做 scheme/host 校验，过滤非法 URL（与 rules/engine.go 的 SafeHTTPURL 同口径）。
	htmlURL := rules.SafeHTTPURL(item.HTMLURL)
	if htmlURL == "" {
		htmlURL = "https://github.com/" + repoFullName + "/pull/" + strconv.Itoa(prNum)
	}
	repoURL := "https://github.com/" + repoFullName

	// 根据评分与安全隐患自适应预警等级
	levelEmoji := "⚠️"
	levelText := "PR 代码评估风险提示"
	titlePrefix := "代码评估告警"
	scoreBadge := "需关注"
	if len(res.SecurityRisks) > 0 {
		levelEmoji = "🚨"
		levelText = "PR 代码评估安全预警"
		titlePrefix = "安全代码评估预警"
		if res.Score < 40 {
			scoreBadge = "高危安全风险"
		} else {
			scoreBadge = "存在安全风险"
		}
	} else if res.Score < 60 {
		levelEmoji = "🚨"
		levelText = "PR 代码评估高危告警"
		titlePrefix = "高危代码评估告警"
		scoreBadge = "高危风险"
	}

	capsule := BuildCodeReviewGlanceableCapsule(res)

	title := levelEmoji + " [" + titlePrefix + "] " + repoFullName + " PR #" + strconv.Itoa(prNum) + " 发现潜在风险 (评分: " + strconv.Itoa(res.Score) + ")"
	var sb strings.Builder
	sb.Grow(512)
	sb.WriteString(levelEmoji)
	sb.WriteString(" <b>")
	sb.WriteString(levelText)
	sb.WriteString("</b>\n<code>")
	sb.WriteString(htmlpkg.EscapeString(capsule))
	sb.WriteString("</code>\n仓库：<a href=\"")
	sb.WriteString(repoURL)
	sb.WriteString("\">")
	sb.WriteString(htmlpkg.EscapeString(repoFullName))
	sb.WriteString("</a>\nPR：<a href=\"")
	sb.WriteString(htmlURL)
	sb.WriteString("\">#")
	sb.WriteString(strconv.Itoa(prNum))
	sb.WriteString(" ")
	sb.WriteString(htmlpkg.EscapeString(item.Title))
	sb.WriteString("</a>\n")
	if item.Author != "" {
		sb.WriteString("作者：<code>")
		sb.WriteString(htmlpkg.EscapeString(item.Author))
		sb.WriteString("</code>\n")
	}
	sb.WriteString("综合评分：<b>")
	sb.WriteString(strconv.Itoa(res.Score))
	sb.WriteString(" / 100</b> (")
	sb.WriteString(scoreBadge)
	sb.WriteString(")\n")
	if res.MaintainerAction != "" {
		sb.WriteString("🎯 <b>建议操作：</b>")
		sb.WriteString(htmlpkg.EscapeString(res.MaintainerAction))
		sb.WriteString("\n")
	}
	if res.EffortEstimate != "" {
		sb.WriteString("⏱️ <b>预估精力：</b>")
		sb.WriteString(htmlpkg.EscapeString(res.EffortEstimate))
		sb.WriteString("\n")
	}

	if len(res.SecurityRisks) > 0 {
		sb.WriteString("\n🚨 <b>安全风险：</b>\n")
		for _, r := range res.SecurityRisks {
			sb.WriteString("• " + htmlpkg.EscapeString(r) + "\n")
		}
	}
	if len(res.BreakingRisks) > 0 {
		sb.WriteString("\n💥 <b>破坏性变更：</b>\n")
		for _, b := range res.BreakingRisks {
			sb.WriteString("• " + htmlpkg.EscapeString(b) + "\n")
		}
	}
	if res.Summary != "" {
		sb.WriteString("\n<blockquote expandable><b>📝 评估结论（点击展开）</b>\n" + htmlpkg.EscapeString(res.Summary) + "\n</blockquote>\n")
	}

	// 增加处置建议
	sb.WriteString("\n💡 <b>处置建议：</b>\n")
	if len(res.SecurityRisks) > 0 {
		sb.WriteString("• 检测到潜在安全风险或不可信外链，请人工核验；若确认违规请直接关闭 PR 并屏蔽可疑提交者。\n")
	} else {
		sb.WriteString("• 评分较低或包含破坏性变更，建议要求作者补充向下兼容处理与单元测试。\n")
	}

	sb.WriteString("\n🔗 <a href=\"" + htmlURL + "\">在 GitHub 查看完整 PR</a>\n")

	body := sb.String()

	shaKey := res.HeadSHA
	if shaKey == "" {
		shaKey = item.StateHash
	}

	now := time.Now().UTC()
	for _, ch := range channels {
		if !ch.Enabled || !ch.AcceptsKind(store.WorkItemKindPR) {
			continue
		}
		// 审查结论属于常规事件，同样受渠道免打扰时段约束：静默期内延迟到恢复时刻投递，
		// 避免"静默时段只对规则通知生效、AI 审查照常打扰"的行为不一致。
		nextAttempt := now
		if action, resumeAt := rules.DecideQuietHours(ch, nil, now); action == rules.ActionDeferQuietHours {
			nextAttempt = resumeAt
		}
		idem := ch.ID + ":ai_review:" + item.ID + ":" + shaKey
		if err := store.WithMonitorRepository(ctx, s.Store, repo, started, func(tx store.Store) error {
			_, err := tx.Outbox().Create(ctx, store.NotificationOutbox{
				ID:             ulid.Make().String(),
				ChannelID:      ch.ID,
				IdempotencyKey: idem,
				Status:         store.OutboxPending,
				NextAttemptAt:  nextAttempt,
				Title:          title,
				BodyText:       body,
				HTMLURL:        htmlURL,
				BodyJSON: map[string]any{
					"work_item_id":  item.ID,
					"repository_id": repo.ID,
					"repository":    repoFullName,
					"kind":          store.WorkItemKindPR,
					"pr_number":     prNum,
					"score":         res.Score,
					"head_sha":      res.HeadSHA,
				},
				ParseMode: "HTML",
			})
			return err
		}); err != nil && !errors.Is(err, store.ErrConflict) && s.Logger != nil {
			s.Logger.Warn("ai code review: create outbox alert failed", "repo", repoFullName, "pr", prNum, "channel", ch.ID, "error", err)
		}
	}
}

// BuildCodeReviewGlanceableCapsule 构建一瞥式决策胶囊（Glanceable Capsule）。
func BuildCodeReviewGlanceableCapsule(res *ai.CodeReviewResult) string {
	if res == nil {
		return ""
	}
	scoreBadge := "需关注"
	if res.Score >= 85 {
		scoreBadge = "优秀"
	} else if res.Score >= 60 {
		scoreBadge = "良好"
	} else {
		scoreBadge = "高危风险"
	}

	capsuleEmoji := "🟢"
	capsuleText := "建议合入"
	switch res.MaintainerVerdict {
	case "Ready to Merge":
		capsuleEmoji = "🟢"
		capsuleText = "建议合入"
	case "Needs Tests":
		capsuleEmoji = "🟡"
		capsuleText = "建议补测"
	case "Needs Manual Review":
		capsuleEmoji = "🟠"
		capsuleText = "需重点核验"
	case "Block Risk":
		capsuleEmoji = "🔴"
		capsuleText = "建议阻断"
	default:
		if len(res.SecurityRisks) > 0 || res.Score < 60 {
			capsuleEmoji = "🔴"
			capsuleText = "高危阻断"
		} else {
			capsuleEmoji = "🟢"
			capsuleText = "建议合入"
		}
	}
	capsule := fmt.Sprintf("[%s %s · 评分 %d · %s]", capsuleEmoji, capsuleText, res.Score, scoreBadge)
	if res.EffortEstimate != "" {
		capsule = fmt.Sprintf("[%s %s · 评分 %d · %s · %s]", capsuleEmoji, capsuleText, res.Score, scoreBadge, res.EffortEstimate)
	}
	return capsule
}
