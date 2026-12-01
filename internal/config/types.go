package config

import (
	"io/fs"
	"time"
)

// Config 汇总 RepoSentinel 的全部配置。
type Config struct {
	HTTP        HTTPConfig           `yaml:"http"`
	Database    DatabaseConfig       `yaml:"database"`
	Admin       AdminBootstrapConfig `yaml:"admin"`
	Setup       SetupConfig          `yaml:"setup"`
	Encryption  EncryptionConfig     `yaml:"encryption"`
	GitHub      GitHubConfig         `yaml:"github"`
	Notify      NotifyConfig         `yaml:"notify"`
	Logging     LoggingConfig        `yaml:"logging"`
	Metrics     MetricsConfig        `yaml:"metrics"`
	UpdateCheck UpdateCheckConfig    `yaml:"update_check"`
	Aggregation AggregationConfig    `yaml:"aggregation"`
	AI          AIConfig             `yaml:"ai"`
	OAuth       OAuthConfig          `yaml:"oauth"`
	Jev         JevConfig            `yaml:"jev"`
	ChatOps     ChatOpsConfig        `yaml:"chatops"`
}

// ChatOpsConfig 控制各 IM 平台回调鉴权与操作员白名单的兼容开关（默认全部 Fail-Closed）。
type ChatOpsConfig struct {
	AllowUnverifiedCallbacks    bool `yaml:"allow_unverified_callbacks"`
	AllowEmptyOperatorWhitelist bool `yaml:"allow_empty_operator_whitelist"`
}

// OAuthConfig 描述面向 Agent 的 OAuth 2.0 client-credentials 客户端凭据。
// 未配置时 discovery 元数据仍发布，但 /oauth/token 拒绝签发令牌。
type OAuthConfig struct {
	// ClientID Agent 客户端标识，建议形如 reposentinel-agent。
	ClientID string `yaml:"client_id"`
	// ClientSecret 通过 REPOSENTINEL_OAUTH_CLIENT_SECRET 注入，不写入配置文件。
	ClientSecret Secret `yaml:"client_secret"`
}

// AIConfig 描述可选的 LLM 集成（OpenAI 兼容 Chat Completions）。
// 默认关闭；开启时须提供 API Key，可通过 BaseURL 接入任意 OpenAI 兼容网关（含本地模型）。
type AIConfig struct {
	// Enabled 总开关；false 时不发起任何 AI 请求。
	Enabled bool `yaml:"enabled"`
	// BaseURL OpenAI 兼容端点，形如 https://api.openai.com/v1。
	BaseURL string `yaml:"base_url"`
	// APIKey 通过 REPOSENTINEL_AI_API_KEY 注入，不写入配置文件。
	APIKey Secret `yaml:"api_key"`
	// Model 模型名，默认 gpt-4o-mini。
	Model string `yaml:"model"`
	// Timeout 单次请求超时，默认 30s。
	Timeout time.Duration `yaml:"timeout"`
	// MaxTokens 输出 token 上限，默认 800。
	MaxTokens int `yaml:"max_tokens"`
	// Retries 瞬时失败（超时/网络/5xx/空响应）自动重试次数，默认 1；0 表示不重试。
	Retries int `yaml:"retries"`
	// DigestEnabled 是否启用智能简报（每日/周报/月报），默认 true。
	DigestEnabled bool `yaml:"digest_enabled"`
	// TriageEnabled 是否启用实时安全告警 AI 分诊，默认 true。
	TriageEnabled bool `yaml:"triage_enabled"`
	// ReleaseSummaryEnabled 是否启用 star 仓库新 release 的更新速览，默认 true。
	ReleaseSummaryEnabled bool `yaml:"release_summary_enabled"`
	// CodeReviewEnabled 是否启用 PR 智能代码审查与安全审计，默认 true。
	CodeReviewEnabled bool `yaml:"code_review_enabled"`
	// CodeReviewCommentOnPR 是否在 GitHub PR 下发表评论，默认 false。
	CodeReviewCommentOnPR bool `yaml:"code_review_comment_on_pr"`
	// FailureAnalysisEnabled 是否启用 Actions 失败运行的 AI 归因诊断，默认 true；
	// 与安全告警分诊（triage_enabled）相互独立。
	FailureAnalysisEnabled bool `yaml:"failure_analysis_enabled"`
}

// MetricsConfig 描述 Prometheus /metrics 暴露策略。
type MetricsConfig struct {
	// Enabled 默认 true；设为 false 可关闭路由注册。
	Enabled bool `yaml:"enabled"`
	// Token 可选 Bearer；非空时 /metrics 必须携带 Authorization: Bearer <token>。
	Token Secret `yaml:"token"`
}

// UpdateCheckConfig 描述关于页远程版本检查（对齐 TG-SignPulse：可关、HTTPS、soft-fail）。
type UpdateCheckConfig struct {
	// Enabled 默认 true；内网可关。
	Enabled bool `yaml:"enabled"`
	// URL 默认 GitHub API releases/latest；可换自定义 HTTPS JSON 源。
	URL string `yaml:"url"`
	// Token 可选，仅 JSON/API 路径使用（如私有仓库或提高配额）。
	Token Secret `yaml:"token"`
}

// AggregationConfig 描述通知短时合并窗口。多实例时依赖 Outbox 幂等键去重，进程内合并仍为 best-effort。
type AggregationConfig struct {
	// Window 同仓同类事件合并窗口，默认 60s。
	Window time.Duration `yaml:"window"`
	// BurstThreshold 超频阈值，默认 15。
	BurstThreshold int `yaml:"burst_threshold"`
	// BurstWindow 超频统计窗口，默认 5m。
	BurstWindow time.Duration `yaml:"burst_window"`
}

// LoadOptions 提供可注入的配置来源，避免加载过程依赖隐晦的全局状态。
type LoadOptions struct {
	ConfigPath string
	FileSystem fs.FS
	LookupEnv  func(string) (string, bool)
}

// TMAConfig 描述 Telegram Web Mini App (TMA) 配置。
type TMAConfig struct {
	Enabled bool   `yaml:"enabled"`
	AppLink string `yaml:"app_link"`
}

// HTTPConfig 描述 HTTP 监听地址与对外访问地址。
type HTTPConfig struct {
	Addr           string    `yaml:"addr"`
	PublicBaseURL  string    `yaml:"public_base_url"`
	TrustedProxies []string  `yaml:"trusted_proxies"`
	TMA            TMAConfig `yaml:"tma"`
}

// DatabaseConfig 描述数据库驱动、连接地址和连接池上限。
type DatabaseConfig struct {
	Driver       string `yaml:"driver"`
	URL          string `yaml:"url"`
	MaxOpenConns int    `yaml:"max_open_conns"`
	MaxIdleConns int    `yaml:"max_idle_conns"`
}

// AdminBootstrapConfig 描述初始管理员凭据与会话时长。
type AdminBootstrapConfig struct {
	Username   string        `yaml:"username"`
	Password   Secret        `yaml:"password"`
	SessionTTL time.Duration `yaml:"session_ttl"`
}

// SetupConfig 描述首次设置流程的远程访问策略。
type SetupConfig struct {
	AllowRemote bool `yaml:"allow_remote"`
}

// EncryptionConfig 描述当前与上一把数据加密密钥。
type EncryptionConfig struct {
	CurrentKey  Secret `yaml:"current_key"`
	PreviousKey Secret `yaml:"previous_key"`
}

// GitHubConfig 描述 GitHub 凭据。
type GitHubConfig struct {
	AppID                 int64  `yaml:"app_id"`
	ClientID              string `yaml:"client_id"`
	PrivateKeyPath        string `yaml:"private_key_path"`
	WebhookSecret         Secret `yaml:"webhook_secret"`
	WebhookPreviousSecret Secret `yaml:"webhook_previous_secret"`
	ExternalPAT           Secret `yaml:"external_pat"`
	StarredUsername       string `yaml:"starred_username"`
}

// NotifyConfig 描述 Telegram 和通用 HTTP Webhook 通知目标。
type NotifyConfig struct {
	Telegram    TelegramConfig       `yaml:"telegram"`
	HTTPWebhook HTTPWebhookConfig    `yaml:"http_webhook"`
	Failover    NotifyFailoverConfig `yaml:"failover"`
}

// NotifyFailoverConfig 描述跨渠道自动故障转移策略（默认关闭）。
type NotifyFailoverConfig struct {
	Enabled     bool              `yaml:"enabled"`
	MaxFailures int               `yaml:"max_failures"`
	RouteMap    map[string]string `yaml:"route_map"`
}

// TelegramConfig 描述 Telegram 机器人通知目标。
type TelegramConfig struct {
	Token          Secret `yaml:"token"`
	ChatID         string `yaml:"chat_id"`
	AllowedUserIDs string `yaml:"allowed_user_ids"`
}

// HTTPWebhookConfig 描述通用 HTTP Webhook 发送目标。
type HTTPWebhookConfig struct {
	URL          string `yaml:"url"`
	Secret       Secret `yaml:"secret"`
	AllowPrivate bool   `yaml:"allow_private"`
}

// LoggingConfig 描述日志输出级别与格式。
type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// PlaneConfig 描述 Jev 单个决策面的运行预算与并发控制。
type PlaneConfig struct {
	Timeout        time.Duration `yaml:"timeout"`
	MaxConcurrency int           `yaml:"max_concurrency"`
}

// JevConfig 描述 TypeSafe AI System One 判别式决策引擎的接入配置。
type JevConfig struct {
	Enabled                 bool        `yaml:"enabled"`
	BaseURL                 string      `yaml:"base_url"`
	APIKey                  Secret      `yaml:"api_key"`
	Model                   string      `yaml:"model"`
	Mode                    string      `yaml:"mode"` // shadow 或 active
	Retries                 int         `yaml:"retries"`
	NoiseFilterEnabled      bool        `yaml:"noise_filter_enabled"`
	RoutingEnabled          bool        `yaml:"routing_enabled"`
	CascadeGateEnabled      bool        `yaml:"cascade_gate_enabled"`
	ChatOpsGuardrailEnabled bool        `yaml:"chatops_guardrail_enabled"`
	AllowPrivateState       bool        `yaml:"allow_private_state"`
	Notification            PlaneConfig `yaml:"notification"`
	Review                  PlaneConfig `yaml:"review"`
	ChatOps                 PlaneConfig `yaml:"chatops"`
}
