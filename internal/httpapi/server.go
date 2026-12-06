package httpapi

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/auth"
	"github.com/Silentely/Repo-Sentinel/internal/buildinfo"
	"github.com/Silentely/Repo-Sentinel/internal/chatops"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/cryptox"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/jev"
	"github.com/Silentely/Repo-Sentinel/internal/plugin"
	"github.com/Silentely/Repo-Sentinel/internal/rules"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/syncx"
	"github.com/Silentely/Repo-Sentinel/internal/updatecheck"
	"github.com/Silentely/Repo-Sentinel/internal/webhooksvc"
	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/oklog/ulid/v2"
)

const (
	// SessionCookieName 是服务端 Session 原始令牌的固定 Cookie 名。
	SessionCookieName = "reposentinel_session"
	// CSRFCookieName 是双提交 CSRF 原始令牌的固定 Cookie 名。
	CSRFCookieName = "reposentinel_csrf"
	// CSRFHeaderName 是写请求携带双提交令牌的固定 Header 名。
	CSRFHeaderName = "X-CSRF-Token"
	// webhookProcessConcurrency 限制 webhook 后台处理并发数：突发事件（如仓库批量推送）
	// 不会无限起 goroutine 同时写库/调 GitHub API，超出部分排队等待而非丢弃。
	webhookProcessConcurrency = 32
)

// ReadyChecker 报告迁移、数据库与核心依赖是否已就绪。
type ReadyChecker interface {
	Ready(context.Context) error
}

// ReadyCheckFunc 将普通函数适配为 ReadyChecker。
type ReadyCheckFunc func(context.Context) error

// Ready 执行就绪检查。
func (f ReadyCheckFunc) Ready(ctx context.Context) error {
	return f(ctx)
}

// Dependencies 是 HTTP 管理面的显式最小依赖集合。
type Dependencies struct {
	Config         config.Config
	Store          store.Store
	AdminStore     store.AdminStore
	AdminService   *auth.AdminService
	SessionService *auth.SessionService
	CSRF           auth.CSRFTokens
	LoginLimiter   *auth.LoginLimiter
	// TOTPLimiter 是第二因子（动态码）路径的独立令牌桶：与 LoginLimiter 分桶，
	// 使一次完整登录仍只消耗第一因子的一份额度，同时给动态码尝试单独的上界。
	TOTPLimiter   *auth.LoginLimiter
	BuildInfo     buildinfo.Info
	Ready         ReadyChecker
	Logger        *slog.Logger
	SchemaVersion string
	Frontend      fs.FS
	KeyRing       *cryptox.KeyRing
	Aggregator    *rules.Aggregator
	Reconciler    *syncx.Reconciler
	// UpdateChecker 可选；关于页远程版本检查。
	UpdateChecker *updatecheck.Checker
	// GitHubRuntime 可选；管理台可编辑的 GitHub 配置（env 优先，DB 补缺）。
	GitHubRuntime *githubx.RuntimeConfig
	AppClient     *githubx.AppClient
	// Background 用于 Webhook 异步规范化；关闭时由 App 取消。
	Background context.Context
	// AI 可选；默认 rules.Engine 的安全告警分诊客户端（webhooksvc 透传）。
	AI *ai.Client
	// AIRuntime 可选；管理台可编辑的 AI 配置（env 优先，DB 补缺）。
	AIRuntime     *ai.RuntimeConfig
	JevRuntime    *jev.RuntimeConfig
	JevHTTPClient *http.Client
	// StarredPoller 可选；star 仓库 release 追踪轮询（配置保存/立即同步触发）。
	StarredPoller *syncx.StarredReleasePoller
	// Scheduler 可选；后台调度器只读运行快照（供统一任务中心聚合）。
	Scheduler *syncx.Scheduler
	// WebhookService 可选；由 App 持有时可在关闭前等待异步 PR 审查任务排空。
	WebhookService *webhooksvc.Service
	// SSEHub 可选；用于实时事件推流（若未传则在 New 中自动创建）。
	SSEHub          *SSEHub
	ChatOpsExecutor ChatOpsActionExecutor
	ChatOpsService  chatops.Service
	PluginManager   *plugin.Manager
}

type server struct {
	dependencies   Dependencies
	secureCookies  bool
	trustedProxies []*net.IPNet
	// webhookSvc 承担 Webhook 后台管线（规范化 → 通知 → 状态机），装配一次复用。
	webhookSvc *webhooksvc.Service
	// reconcileAllRunning 防止全量对账并发触发（对账会大量调用 GitHub API 并写库）。
	reconcileAllRunning atomic.Bool
	// triageInFlight 防止同一 Issue 重复消耗 AI 配额。
	triageInFlight sync.Map
	// webhookSem 控制 webhook 后台处理并发；容量见 webhookProcessConcurrency。
	webhookSem chan struct{}
	// loginSem 控制 Argon2id 认证并发计算上限，防止 CPU 耗尽。
	loginSem        chan struct{}
	totpTickets     *auth.TOTPTicketManager
	sseHub          *SSEHub
	chatOpsExecutor ChatOpsActionExecutor
	chatOpsService  chatops.Service
	pluginManager   *plugin.Manager
	startedAt       time.Time
	workerID        string
	ghProbeMu       sync.Mutex
	ghProbeCache    *gitHubProbe
	ghProbeAt       time.Time
	ghProbeSF       singleflight.Group
	tmaLimiter      *tmaRateLimiter
	tmaBotCacheMu   sync.RWMutex
	tmaBotCache     *botTokenCacheEntry
	bgMu            sync.Mutex
	bgWG            sync.WaitGroup
	draining        bool
}

func (s *server) getWorkerID() string {
	if s == nil {
		return "worker-" + ulid.Make().String()
	}
	if s.workerID == "" {
		s.workerID = "worker-" + ulid.Make().String()
	}
	return s.workerID
}

// safeGo 以后台 goroutine 执行 fn；panic 只记录日志，不拖垮整个进程。
// recoveryMiddleware 只能护住同步请求路径，后台任务必须单独设防。
func (s *server) safeGo(name string, fn func()) {
	s.bgMu.Lock()
	if s.draining {
		s.bgMu.Unlock()
		return
	}
	s.bgWG.Add(1)
	s.bgMu.Unlock()

	go func() {
		defer s.bgWG.Done()
		defer func() {
			if rec := recover(); rec != nil {
				if s.dependencies.Logger != nil {
					s.dependencies.Logger.Error(
						"background task panic",
						"task", name,
						"error_code", "background_panic",
						"panic", fmt.Sprint(rec),
					)
				}
			}
		}()
		fn()
	}()
}

// Drain 拒绝新的后台异步任务并等待既有 safeGo 任务在 ctx 期限内退出。
func (s *server) Drain(ctx context.Context) error {
	s.bgMu.Lock()
	s.draining = true
	s.bgMu.Unlock()

	done := make(chan struct{})
	go func() {
		s.bgWG.Wait()
		close(done)
	}()

	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *server) getTOTPTickets() *auth.TOTPTicketManager {
	if s == nil {
		return auth.NewTOTPTicketManager(3 * time.Minute)
	}
	if s.totpTickets != nil {
		return s.totpTickets
	}
	s.totpTickets = auth.NewTOTPTicketManager(3 * time.Minute)
	return s.totpTickets
}

func (s *server) getTrustedProxies() []*net.IPNet {
	if s == nil {
		return nil
	}
	if s.trustedProxies != nil {
		return s.trustedProxies
	}
	if len(s.dependencies.Config.HTTP.TrustedProxies) > 0 {
		return parseTrustedSubnets(s.dependencies.Config.HTTP.TrustedProxies)
	}
	return nil
}

// acquireWebhookSlot 领取 webhook 处理槽位；槽位满时阻塞等待（事件不丢弃）。
// ctx 为 nil 时其 Done 通道永不就绪，等价于始终等待；关闭期间返回 false 不再排队。
// webhookSem 未装配（直接构造的测试 server）时不限制并发。
func (s *server) acquireWebhookSlot(ctx context.Context) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if s.webhookSem == nil {
		return true
	}
	select {
	case s.webhookSem <- struct{}{}:
		if ctx != nil && ctx.Err() != nil {
			<-s.webhookSem
			return false
		}
		return true
	case <-ctx.Done():
		return false
	}
}

// releaseWebhookSlot 归还 webhook 处理槽位，与 acquireWebhookSlot 配对使用。
func (s *server) releaseWebhookSlot() {
	if s.webhookSem == nil {
		return
	}
	<-s.webhookSem
}

// processWebhookAsync 后台执行 webhook 管线（规范化 → 通知 → 状态机），带并发限流。
// 超出并发上限的投递排队等待而非丢弃；实例关闭期间不再排队新工作，
// 已入队行的状态标记仍由 Process 内部脱离取消的 context 完成。
func (s *server) processWebhookAsync(rowID, eventType, deliveryID, claimToken string, body []byte) {
	s.safeGo("webhook_process", func() {
		if s.acquireWebhookSlot(s.dependencies.Background) {
			defer s.releaseWebhookSlot()
			s.webhookSvc.Process(rowID, eventType, deliveryID, claimToken, body)
		} else if s.webhookSvc != nil {
			s.webhookSvc.MarkFailed(rowID, deliveryID, eventType, "shutdown_canceled", claimToken)
		}
	})
}

// New 创建管理 API HTTP Handler。
func New(dependencies Dependencies) http.Handler {
	if dependencies.Logger == nil {
		dependencies.Logger = slog.Default()
	}
	if dependencies.Ready == nil {
		dependencies.Ready = ReadyCheckFunc(func(context.Context) error { return nil })
	}
	if dependencies.LoginLimiter == nil {
		dependencies.LoginLimiter = auth.NewLoginLimiter(nil)
	}
	if dependencies.TOTPLimiter == nil {
		dependencies.TOTPLimiter = auth.NewLoginLimiter(nil)
	}
	if dependencies.AppClient == nil && dependencies.GitHubRuntime != nil {
		dependencies.AppClient = dependencies.GitHubRuntime.Client
	}
	if strings.TrimSpace(dependencies.SchemaVersion) == "" {
		dependencies.SchemaVersion = "unknown"
	}

	webhookService := dependencies.WebhookService
	if webhookService == nil {
		webhookService = &webhooksvc.Service{
			Store:     dependencies.Store,
			Logger:    dependencies.Logger,
			Evaluator: dependencies.Aggregator,
			GitHub: func() *githubx.AppClient {
				if dependencies.GitHubRuntime != nil {
					return dependencies.GitHubRuntime.Client
				}
				return nil
			}(),
			AI:         dependencies.AI,
			Background: dependencies.Background,
			OnFailed:   MetricsIncWebhookFailed,
		}
	}
	sseHub := dependencies.SSEHub
	if sseHub == nil {
		sseHub = NewSSEHub(dependencies.Logger)
	}
	if webhookService.OnBroadcast == nil {
		webhookService.OnBroadcast = func(topic, resource, resourceID string) {
			sseHub.Broadcast(SSEEvent{
				ID:         ulid.Make().String(),
				Topic:      topic,
				Version:    1,
				OccurredAt: time.Now().UTC(),
				Resource:   resource,
				ResourceID: resourceID,
			})
		}
	}
	if webhookService.OnBroadcastStage == nil {
		webhookService.OnBroadcastStage = func(stage, deliveryID string, durationMS int64, detail string) {
			sseHub.Broadcast(SSEEvent{
				ID:         ulid.Make().String(),
				Topic:      "delivery.stage",
				Version:    1,
				OccurredAt: time.Now().UTC(),
				Resource:   "webhook_delivery",
				ResourceID: deliveryID,
				Stage:      stage,
				DurationMS: durationMS,
				Detail:     detail,
			})
		}
	}
	s := &server{
		dependencies:    dependencies,
		secureCookies:   usesSecureCookies(initialPublicBaseURL(dependencies)),
		trustedProxies:  parseTrustedSubnets(dependencies.Config.HTTP.TrustedProxies),
		webhookSem:      make(chan struct{}, webhookProcessConcurrency),
		loginSem:        make(chan struct{}, 3),
		totpTickets:     auth.NewTOTPTicketManager(3 * time.Minute),
		webhookSvc:      webhookService,
		sseHub:          sseHub,
		chatOpsExecutor: dependencies.ChatOpsExecutor,
		startedAt:       time.Now(),
		workerID:        "worker-" + ulid.Make().String(),
		tmaLimiter:      newTMARateLimiter(),
	}
	if s.dependencies.Background != nil && s.dependencies.Store != nil {
		s.startOrphanRecoveryWorker(s.dependencies.Background)
	}
	if s.chatOpsExecutor == nil && dependencies.GitHubRuntime != nil {
		s.chatOpsExecutor = &GitHubChatOpsExecutor{Store: dependencies.Store, Client: dependencies.GitHubRuntime.Client}
	}
	s.chatOpsService = dependencies.ChatOpsService
	s.pluginManager = dependencies.PluginManager
	if s.chatOpsService == nil {
		s.chatOpsService = chatops.NewService(chatops.Dependencies{
			Store:                       dependencies.Store,
			Executor:                    s.chatOpsExecutor,
			Logger:                      dependencies.Logger,
			SafeGo:                      s.safeGo,
			JevRuntime:                  dependencies.JevRuntime,
			AllowEmptyOperatorWhitelist: dependencies.Config.ChatOps.AllowEmptyOperatorWhitelist,
		})
	}
	// 若运行时 Public Base URL 来自管理台，启动后仍以当前快照为准（见 cookiesSecure）。
	router := chi.NewRouter()
	router.Use(s.requestIDMiddleware)
	router.Use(s.realIPMiddleware)
	router.Use(s.accessLogMiddleware)
	router.Use(s.recoveryMiddleware)
	router.Use(s.securityHeadersMiddleware)
	router.Use(agentLinkHeadersMiddleware)

	router.Get("/health/live", s.handleLive)
	router.Get("/health/ready", s.handleReady)
	router.Get("/healthz", s.handleLive)
	router.Get("/readyz", s.handleReady)
	if dependencies.Config.Metrics.Enabled {
		router.Get("/metrics", s.handleMetrics)
	}
	router.Post(githubx.WebhookPath, s.handleGitHubWebhook)
	router.Post("/chatops/telegram/callback", s.handleTelegramChatOpsCallback)
	router.Post("/chatops/feishu/callback", s.handleFeishuChatOpsCallback)
	router.Post("/chatops/slack/callback", s.handleSlackChatOpsCallback)

	// Agent 发现端点（RFC 8288 / 9727 / 9728 / 8414、sitemap、MCP、Auth.md）。
	router.Group(func(disco chi.Router) {
		disco.Use(chimiddleware.Compress(5))
		disco.Get("/robots.txt", s.handleRobotsTXT)
		disco.Get("/sitemap.xml", s.handleSitemapXML)
		disco.Get("/auth.md", s.handleAuthMD)
		disco.Get("/openapi.json", s.handleOpenAPIJSON)
		disco.Get("/.well-known/api-catalog", s.handleWellKnownAPICatalog)
		disco.Get("/.well-known/oauth-authorization-server", s.handleWellKnownOAuthAuthorizationServer)
		disco.Get("/.well-known/oauth-protected-resource", s.handleWellKnownOAuthProtectedResource)
		disco.Get("/.well-known/agent-skills/index.json", s.handleWellKnownAgentSkillsIndex)
		disco.Get("/.well-known/agent-skills/reposentinel-api/SKILL.md", s.handleAgentSkillsArtifact)
	})
	router.Get("/.well-known/mcp/server-card.json", s.handleWellKnownMCPCard)
	router.Get("/oauth/jwks", s.handleOAuthJWKS)
	router.Get("/oauth/authorize", s.handleOAuthAuthorize)
	router.Post("/oauth/authorize", s.handleOAuthAuthorize)
	router.Post("/oauth/token", s.handleOAuthToken)
	router.Post("/mcp", s.authenticationMiddleware(s.csrfMiddleware(s.storeGuardMiddleware(http.HandlerFunc(s.handleMCP)))).ServeHTTP)

	router.Route("/api/v1/tma", func(tma chi.Router) {
		tma.Use(s.tmaFeatureFlagMiddleware)
		tma.Use(s.tmaOriginMiddleware)
		tma.Use(s.storeGuardMiddleware)
		tma.Use(s.tmaAuthMiddleware)
		tma.Use(s.tmaRateLimitMiddleware)

		tma.Get("/dashboard", s.handleTMADashboard)
		tma.Get("/events/{id}", s.handleTMAGetEvent)
		tma.Get("/events/{id}/diff", s.handleTMAGetEventDiff)
		tma.Get("/events/{id}/logs", s.handleTMAGetEventLogs)
		tma.Post("/actions", s.handleTMAAction)
		tma.Post("/quiet-hours", s.handleTMAToggleQuietHours)
	})

	router.Route("/api/v1", func(api chi.Router) {
		// SSE 实时流不得经过 gzip 压缩缓冲，否则 Flush/WriteDeadline 行为与流式推送退化。
		api.With(s.authenticationMiddleware, s.storeGuardMiddleware).
			Get("/events/stream", s.handleEventStream)

		api.Group(func(compressed chi.Router) {
			compressed.Use(chimiddleware.Compress(5))
			compressed.Get("/setup/status", s.handleSetupStatus)
			compressed.Post("/setup", s.handleSetup)
			compressed.Post("/auth/login", s.handleLogin)
			compressed.Post("/auth/login/2fa", s.handleLogin2FA)
			// 公开极简构建信息：登录页页脚展示真实版本（不暴露配置细节）。
			compressed.Get("/system/build-info", s.handleBuildInfo)

			compressed.Group(func(protected chi.Router) {
				protected.Use(s.authenticationMiddleware)
				// Store 统一守卫：未装配时受保护路由一律 503，避免各 handler 遗漏 nil 检查。
				protected.Use(s.storeGuardMiddleware)
				protected.Get("/auth/session", s.handleSession)
				protected.Get("/system/version", s.handleVersion)
				protected.Get("/system/health", s.handleSystemHealth)
				protected.Get("/system/capabilities", http.HandlerFunc(s.handleCapabilities))
				protected.Get("/dashboard", s.handleDashboard)
				protected.Get("/stats/star-trend", s.handleStarTrend)
				protected.Get("/repositories", s.handleListRepositories)
				protected.Get("/work-items", s.handleListWorkItems)
				protected.Get("/work-items/{id}/ai-review", s.handleGetWorkItemAIReview)
				protected.Get("/work-items/{id}/ai-triage", s.handleGetWorkItemAITriage)
				protected.Get("/workflow-runs", s.handleListWorkflowRuns)
				protected.Get("/security-alerts", s.handleListSecurityAlerts)
				protected.Get("/events", s.handleListEvents)
				protected.Get("/notifications/outbox", s.handleListOutbox)
				protected.Get("/notifications/channels", s.handleListChannels)
				protected.Get("/notifications/metrics", s.handleNotificationMetrics)
				protected.Get("/notifications/backup", s.handleExportNotificationBackup)
				protected.Get("/notifications/sla", s.handleNotificationSLA)
				protected.Get("/digest/history", s.handleListDigestHistory)
				protected.Get("/widget/status", s.handleWidgetStatus)
				protected.Route("/fork-sync", s.forkSyncRoutes)
				protected.With(s.forkSyncAdminSession).Get("/tasks", s.handleListTasks)
				protected.Get("/github/installations", s.handleListInstallations)
				protected.With(s.forkSyncAdminSession, s.csrfMiddleware).Put("/github/installations/{id}/scope", s.handleInstallationScope)
				protected.With(s.forkSyncAdminSession).Get("/github/installations/{id}/capabilities", s.handleGetInstallationCapabilities)
				protected.With(s.forkSyncAdminSession, s.csrfMiddleware).Put("/github/installations/{id}/capabilities", s.handleUpdateInstallationCapabilities)
				protected.With(s.forkSyncAdminSession).Get("/github/monitor-cleanup", s.handleMonitorCleanupTargets)
				protected.With(s.forkSyncAdminSession, s.csrfMiddleware).Post("/github/monitor-cleanup/{id}", s.handleMonitorCleanup)
				protected.Get("/github/config", s.handleGetGitHubConfig)
				protected.Get("/github/manifest", s.handleGetGitHubManifest)
				protected.Get("/ai/config", s.handleGetAIConfig)
				protected.Get("/jev/config", s.handleGetJevConfig)
				protected.Get("/system/jev", s.handleGetJevConfig)
				protected.Get("/starred-releases/config", s.handleGetStarredReleasesConfig)
				protected.Get("/starred-releases/trackers", s.handleListStarredTrackers)
				protected.Get("/system/settings", s.handleGetSettings)
				protected.Get("/admin/2fa", s.handleGet2FA)
				protected.Get("/webhook-deliveries", s.handleListWebhookDeliveries)
				protected.Get("/webhook-deliveries/{id}", s.handleGetWebhookDelivery)
				protected.Get("/stats/actions-insights", s.handleActionsInsights)
				protected.Get("/stats/health", s.handleRepositoryHealth)
				protected.Get("/system/plugins", s.handleListPlugins)
				protected.Group(func(mutating chi.Router) {
					mutating.Use(s.csrfMiddleware)
					// Agent 令牌的能力边界在作用域层收口：read 令牌即使通过认证也不能进入写路由。
					mutating.Use(s.agentWriteScopeMiddleware)
					mutating.Post("/auth/logout", s.handleLogout)
					mutating.Post("/auth/password", s.handleChangePassword)
					mutating.Post("/admin/2fa/setup", s.handleSetup2FA)
					mutating.Post("/admin/2fa/enable", s.handleEnable2FA)
					mutating.Post("/admin/2fa/disable", s.handleDisable2FA)
					mutating.Put("/notifications/channels/{type}", s.handleUpsertChannel)
					mutating.Post("/notifications/channels/test-all", s.handleTestAllChannels)
					mutating.Post("/notifications/channels/{type}/test", s.handleTestChannel)
					mutating.Post("/rules/dry-run", s.handleRulesDryRun)
					mutating.Delete("/notifications/channels/{type}", s.handleDeleteChannel)
					mutating.Patch("/notifications/channels/{type}/toggle", s.handleToggleChannel)
					mutating.Post("/notifications/outbox/{id}/retry", s.handleRetryOutbox)
					// 批量重试失败投递（固定段优先于 {id} 参数段匹配）。
					mutating.Post("/notifications/outbox/retry-dead", s.handleRetryAllOutboxDead)
					mutating.Post("/repositories/{id}/activate", s.handleActivateRepository)
					// 创建外部仓库同为状态变更，纳入 CSRF 与写作用域组。
					mutating.Post("/repositories/external", s.handleAddExternalRepository)
					mutating.Post("/repositories/{id}/reconcile", s.handleReconcileRepository)
					mutating.Patch("/repositories/{id}/settings", s.handleUpdateRepositorySettings)
					mutating.Delete("/repositories/{id}", s.handleDeleteRepository)
					mutating.Post("/work-items/{id}/ai-review", s.handleTriggerWorkItemAIReview)
					mutating.Post("/work-items/{id}/ai-triage", s.handleTriggerWorkItemAITriage)
					mutating.Patch("/work-items/{id}/ignored", s.handleSetWorkItemIgnored)
					mutating.Delete("/work-items/{id}", s.handleDeleteWorkItem)
					mutating.Post("/work-items/batch-ignore", s.handleBatchSetWorkItemIgnored)
					mutating.Patch("/workflow-runs/{id}/ignored", s.handleSetWorkflowRunIgnored)
					mutating.Patch("/security-alerts/{id}/ignored", s.handleSetSecurityAlertIgnored)
					mutating.Post("/sync/reconcile", s.handleReconcileAll)
					mutating.Put("/system/settings", s.handlePutSettings)
					mutating.Put("/github/config", s.handlePutGitHubConfig)
					mutating.Put("/ai/config", s.handlePutAIConfig)
					mutating.Put("/jev/config", s.handlePutJevConfig)
					mutating.Put("/system/jev", s.handlePutJevConfig)
					mutating.Post("/jev/test", s.handlePostJevTest)
					mutating.Post("/system/jev/test", s.handlePostJevTest)
					mutating.Post("/ai/test", s.handleTestAIConfig)
					mutating.Put("/starred-releases/config", s.handlePutStarredReleasesConfig)
					mutating.Post("/starred-releases/sync", s.handleSyncStarredReleases)
					mutating.Post("/starred-releases/trackers/{id}/state", s.handleSetStarredTrackerState)
					mutating.Delete("/starred-releases/trackers/{id}", s.handleDeleteStarredTracker)
					mutating.Post("/github/sync-repositories", s.handleSyncInstallationRepositories)
					mutating.Post("/github/manifest/exchange", s.handleExchangeGitHubManifest)
					mutating.Post("/chatops/web-action", s.handleChatOpsWebAction)
					mutating.Post("/system/version/check", s.handleVersionCheck)
					mutating.Post("/webhook-deliveries/{id}/replay", s.handleReplayWebhookDelivery)
				})
			})
		})
	})
	notFound := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.writeAPIError(w, r, http.StatusNotFound, errorCodeNotFound, nil)
	})
	spa := newSPAHandler(dependencies.Frontend, notFound)
	router.NotFound(s.markdownNegotiationMiddleware(spa).ServeHTTP)
	// 路径存在但方法不符：返回 405 与语义化错误码（此前与 404 混为一体，MCP/OAuth
	// 客户端按方法探测时被误导）。已知 POST-only 端点补 Allow 提示（RFC 9110 §15.5.6）。
	router.MethodNotAllowed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp", "/oauth/token", "/webhooks/github", "/chatops/telegram/callback", "/chatops/feishu/callback", "/chatops/slack/callback":
			w.Header().Set("Allow", http.MethodPost)
		}
		s.writeAPIError(w, r, http.StatusMethodNotAllowed, errorCodeMethodNotAllowed, nil)
	}).ServeHTTP)
	return &routerWithDrainer{Handler: router, srv: s}
}

type routerWithDrainer struct {
	http.Handler
	srv *server
}

func (r *routerWithDrainer) Drain(ctx context.Context) error {
	if r == nil || r.srv == nil {
		return nil
	}
	return r.srv.Drain(ctx)
}

func usesSecureCookies(publicBaseURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(publicBaseURL))
	return err == nil && strings.EqualFold(parsed.Scheme, "https")
}

// initialPublicBaseURL 返回启动时的规范外部地址，口径与 effectivePublicBaseURL 一致：
// 优先运行时快照（env 基线），其次静态配置。secureCookies 缓存字段据此初始化，
// 避免只读静态配置而在运行时以 https 提供 PublicBaseURL 时失配。
func initialPublicBaseURL(dependencies Dependencies) string {
	if dependencies.GitHubRuntime != nil {
		if base := strings.TrimSpace(dependencies.GitHubRuntime.Snapshot().PublicBaseURL); base != "" {
			return base
		}
	}
	return dependencies.Config.HTTP.PublicBaseURL
}
