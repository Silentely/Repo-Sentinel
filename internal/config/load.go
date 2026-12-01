package config

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Load 按默认值、YAML 文件、环境变量的顺序合并配置，并返回已校验配置。
func Load(ctx context.Context, options LoadOptions) (Config, error) {
	if ctx != nil {
		select {
		case <-ctx.Done():
			return Config{}, ctx.Err()
		default:
		}
	}

	cfg := defaultConfig()
	var explicit poolExplicitFlags

	if options.ConfigPath != "" {
		fileSystem := options.FileSystem
		if fileSystem == nil {
			fileSystem = osFileSystem{}
		}
		data, err := fs.ReadFile(fileSystem, options.ConfigPath)
		if err != nil {
			return Config{}, fmt.Errorf("read config file %q: %w", options.ConfigPath, err)
		}
		explicit, err = decodeYAML(data, &cfg)
		if err != nil {
			return Config{}, err
		}
	}

	lookupEnv := options.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	envExplicit, err := applyEnvironment(&cfg, lookupEnv)
	if err != nil {
		return Config{}, err
	}
	explicit.maxOpen = explicit.maxOpen || envExplicit.maxOpen
	explicit.maxIdle = explicit.maxIdle || envExplicit.maxIdle
	cfg.Database.Driver = strings.TrimSpace(cfg.Database.Driver)
	cfg.HTTP.Addr = strings.TrimSpace(cfg.HTTP.Addr)

	if cfg.Database.Driver == "postgres" {
		if !explicit.maxOpen {
			cfg.Database.MaxOpenConns = defaultPostgresMaxOpenConns
		}
		// PostgreSQL 下空闲连接应与上限同量级，否则每次请求都重建 TCP 连接。
		if !explicit.maxIdle {
			cfg.Database.MaxIdleConns = cfg.Database.MaxOpenConns
		}
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// osFileSystem 是极小的操作系统文件适配器，允许测试注入 fs.FS。
type osFileSystem struct{}

func (osFileSystem) Open(name string) (fs.File, error) {
	return os.Open(name)
}

// poolExplicitFlags 记录连接池参数是否被显式配置，区分"用户意图"与"可再推导的默认值"。
type poolExplicitFlags struct {
	maxOpen bool
	maxIdle bool
}

func decodeYAML(data []byte, cfg *Config) (poolExplicitFlags, error) {
	var root yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&root); err != nil {
		if err == io.EOF {
			return poolExplicitFlags{}, nil
		}
		return poolExplicitFlags{}, newValidationError("config file", "YAML contains an invalid document")
	}
	if err := validateYAMLTypedFields(&root); err != nil {
		return poolExplicitFlags{}, err
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		return poolExplicitFlags{}, newValidationError("config file", "YAML contains an unknown or invalid field")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return poolExplicitFlags{}, newValidationError("config file", "YAML must contain one document")
	}

	return poolExplicitFlags{
		maxOpen: yamlHasKey(&root, "database", "max_open_conns"),
		maxIdle: yamlHasKey(&root, "database", "max_idle_conns"),
	}, nil
}

func yamlHasKey(root *yaml.Node, path ...string) bool {
	return yamlValue(root, path...) != nil
}

func yamlValue(root *yaml.Node, path ...string) *yaml.Node {
	node := root
	if node == nil {
		return nil
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}
		node = node.Content[0]
	}
	for _, key := range path {
		if node == nil || node.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				next = node.Content[i+1]
				break
			}
		}
		if next == nil {
			return nil
		}
		node = next
	}
	return node
}

func validateYAMLTypedFields(root *yaml.Node) error {
	checks := []struct {
		field    string
		path     []string
		message  string
		validate func(*yaml.Node) bool
	}{
		{field: "database.max_open_conns", path: []string{"database", "max_open_conns"}, message: "must be an integer", validate: yamlInt},
		{field: "database.max_idle_conns", path: []string{"database", "max_idle_conns"}, message: "must be an integer", validate: yamlInt},
		{field: "github.app_id", path: []string{"github", "app_id"}, message: "must be an integer", validate: yamlInt64},
		{field: "admin.session_ttl", path: []string{"admin", "session_ttl"}, message: "must be a duration", validate: yamlDuration},
		{field: "setup.allow_remote", path: []string{"setup", "allow_remote"}, message: "must be a boolean", validate: yamlBool},
		{field: "http.tma.enabled", path: []string{"http", "tma", "enabled"}, message: "must be a boolean", validate: yamlBool},
		{field: "notify.http_webhook.allow_private", path: []string{"notify", "http_webhook", "allow_private"}, message: "must be a boolean", validate: yamlBool},
	}
	for _, check := range checks {
		node := yamlValue(root, check.path...)
		if node == nil || node.Tag == "!!null" {
			continue
		}
		if !check.validate(node) {
			return newValidationError(check.field, check.message)
		}
	}
	return nil
}

func yamlInt(node *yaml.Node) bool {
	var value int
	return node.Decode(&value) == nil
}

func yamlInt64(node *yaml.Node) bool {
	var value int64
	return node.Decode(&value) == nil
}

func yamlBool(node *yaml.Node) bool {
	var value bool
	return node.Decode(&value) == nil
}

func yamlDuration(node *yaml.Node) bool {
	var value time.Duration
	return node.Decode(&value) == nil
}

func applyEnvironment(cfg *Config, lookup func(string) (string, bool)) (poolExplicitFlags, error) {
	var explicit poolExplicitFlags
	if value, ok := lookup("REPOSENTINEL_HTTP_ADDR"); ok {
		cfg.HTTP.Addr = value
	}
	if value, ok := lookup("REPOSENTINEL_PUBLIC_BASE_URL"); ok {
		cfg.HTTP.PublicBaseURL = value
	}
	if value, ok := lookup("REPOSENTINEL_HTTP_TRUSTED_PROXIES"); ok {
		cfg.HTTP.TrustedProxies = parseStringSliceEnvironment(value)
	}
	if value, ok := lookup("REPOSENTINEL_TMA_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_TMA_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.HTTP.TMA.Enabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_TMA_APP_LINK"); ok {
		cfg.HTTP.TMA.AppLink = strings.TrimSpace(value)
	}
	if value, ok := lookup("REPOSENTINEL_DATABASE_DRIVER"); ok {
		cfg.Database.Driver = value
	}
	if value, ok := lookup("REPOSENTINEL_DATABASE_URL"); ok {
		cfg.Database.URL = value
	}
	if value, ok := lookup("REPOSENTINEL_DATABASE_MAX_OPEN_CONNS"); ok {
		parsed, err := parseIntEnvironment("REPOSENTINEL_DATABASE_MAX_OPEN_CONNS", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Database.MaxOpenConns = parsed
		explicit.maxOpen = true
	}
	if value, ok := lookup("REPOSENTINEL_DATABASE_MAX_IDLE_CONNS"); ok {
		parsed, err := parseIntEnvironment("REPOSENTINEL_DATABASE_MAX_IDLE_CONNS", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Database.MaxIdleConns = parsed
		explicit.maxIdle = true
	}
	if value, ok := lookup("REPOSENTINEL_ADMIN_USERNAME"); ok {
		cfg.Admin.Username = value
	}
	if value, ok := lookup("REPOSENTINEL_ADMIN_PASSWORD"); ok {
		cfg.Admin.Password = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_ADMIN_SESSION_TTL"); ok {
		parsed, err := parseDurationEnvironment("REPOSENTINEL_ADMIN_SESSION_TTL", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Admin.SessionTTL = parsed
	}
	if value, ok := lookup("REPOSENTINEL_SETUP_ALLOW_REMOTE"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_SETUP_ALLOW_REMOTE", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Setup.AllowRemote = parsed
	}
	if value, ok := lookup("REPOSENTINEL_ENCRYPTION_KEY"); ok {
		cfg.Encryption.CurrentKey = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_ENCRYPTION_KEY_PREVIOUS"); ok {
		cfg.Encryption.PreviousKey = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_GITHUB_APP_ID"); ok {
		parsed, err := parseInt64Environment("REPOSENTINEL_GITHUB_APP_ID", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.GitHub.AppID = parsed
	}
	if value, ok := lookup("REPOSENTINEL_GITHUB_CLIENT_ID"); ok {
		cfg.GitHub.ClientID = value
	}
	if value, ok := lookup("REPOSENTINEL_GITHUB_PRIVATE_KEY_PATH"); ok {
		cfg.GitHub.PrivateKeyPath = value
	}
	if value, ok := lookup("REPOSENTINEL_GITHUB_WEBHOOK_SECRET"); ok {
		cfg.GitHub.WebhookSecret = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_GITHUB_WEBHOOK_PREVIOUS_SECRET"); ok {
		cfg.GitHub.WebhookPreviousSecret = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_EXTERNAL_PAT"); ok {
		cfg.GitHub.ExternalPAT = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_STARRED_USERNAME"); ok {
		cfg.GitHub.StarredUsername = value
	}
	if value, ok := lookup("REPOSENTINEL_TELEGRAM_TOKEN"); ok {
		cfg.Notify.Telegram.Token = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_TELEGRAM_CHAT_ID"); ok {
		cfg.Notify.Telegram.ChatID = value
	}
	if value, ok := lookup("REPOSENTINEL_TELEGRAM_ALLOWED_USER_IDS"); ok {
		cfg.Notify.Telegram.AllowedUserIDs = value
	} else if value, ok := lookup("REPOSENTINEL_CHATOPS_TELEGRAM_ALLOWED_USER_IDS"); ok {
		cfg.Notify.Telegram.AllowedUserIDs = value
	}
	if value, ok := lookup("REPOSENTINEL_HTTP_WEBHOOK_URL"); ok {
		cfg.Notify.HTTPWebhook.URL = value
	}
	if value, ok := lookup("REPOSENTINEL_HTTP_WEBHOOK_SECRET"); ok {
		cfg.Notify.HTTPWebhook.Secret = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_HTTP_WEBHOOK_ALLOW_PRIVATE"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_HTTP_WEBHOOK_ALLOW_PRIVATE", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Notify.HTTPWebhook.AllowPrivate = parsed
	}
	if value, ok := lookup("REPOSENTINEL_CHATOPS_ALLOW_UNVERIFIED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_CHATOPS_ALLOW_UNVERIFIED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.ChatOps.AllowUnverifiedCallbacks = parsed
	}
	if value, ok := lookup("REPOSENTINEL_CHATOPS_ALLOW_EMPTY_WHITELIST"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_CHATOPS_ALLOW_EMPTY_WHITELIST", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.ChatOps.AllowEmptyOperatorWhitelist = parsed
	}
	if value, ok := lookup("REPOSENTINEL_NOTIFY_FAILOVER_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_NOTIFY_FAILOVER_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Notify.Failover.Enabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_NOTIFY_FAILOVER_MAX_FAILURES"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_NOTIFY_FAILOVER_MAX_FAILURES", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Notify.Failover.MaxFailures = n
	}
	if value, ok := lookup("REPOSENTINEL_LOG_FORMAT"); ok {
		cfg.Logging.Format = value
	}
	if value, ok := lookup("REPOSENTINEL_LOG_LEVEL"); ok {
		cfg.Logging.Level = value
	}
	// 设计规格使用 LOG_* 作为标准变量；放在兼容别名之后以保证确定性优先级。
	if value, ok := lookup("LOG_FORMAT"); ok {
		cfg.Logging.Format = value
	}
	if value, ok := lookup("LOG_LEVEL"); ok {
		cfg.Logging.Level = value
	}
	if value, ok := lookup("REPOSENTINEL_METRICS_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_METRICS_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Metrics.Enabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_METRICS_TOKEN"); ok {
		cfg.Metrics.Token = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_UPDATE_CHECK"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_UPDATE_CHECK", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.UpdateCheck.Enabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_UPDATE_CHECK_URL"); ok {
		cfg.UpdateCheck.URL = value
	}
	if value, ok := lookup("REPOSENTINEL_UPDATE_CHECK_TOKEN"); ok {
		cfg.UpdateCheck.Token = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_AGGREGATION_WINDOW"); ok {
		d, err := time.ParseDuration(value)
		if err != nil {
			return poolExplicitFlags{}, newValidationError("REPOSENTINEL_AGGREGATION_WINDOW", "must be a duration")
		}
		cfg.Aggregation.Window = d
	}
	if value, ok := lookup("REPOSENTINEL_AGGREGATION_BURST_THRESHOLD"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_AGGREGATION_BURST_THRESHOLD", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Aggregation.BurstThreshold = n
	}
	if value, ok := lookup("REPOSENTINEL_AGGREGATION_BURST_WINDOW"); ok {
		d, err := time.ParseDuration(value)
		if err != nil {
			return poolExplicitFlags{}, newValidationError("REPOSENTINEL_AGGREGATION_BURST_WINDOW", "must be a duration")
		}
		cfg.Aggregation.BurstWindow = d
	}
	if value, ok := lookup("REPOSENTINEL_AI_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.Enabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_AI_BASE_URL"); ok {
		cfg.AI.BaseURL = value
	}
	if value, ok := lookup("REPOSENTINEL_AI_API_KEY"); ok {
		cfg.AI.APIKey = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_AI_MODEL"); ok {
		cfg.AI.Model = value
	}
	if value, ok := lookup("REPOSENTINEL_AI_TIMEOUT"); ok {
		d, err := time.ParseDuration(value)
		if err != nil {
			return poolExplicitFlags{}, newValidationError("REPOSENTINEL_AI_TIMEOUT", "must be a duration")
		}
		cfg.AI.Timeout = d
	}
	if value, ok := lookup("REPOSENTINEL_AI_MAX_TOKENS"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_AI_MAX_TOKENS", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.MaxTokens = n
	}
	if value, ok := lookup("REPOSENTINEL_AI_RETRIES"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_AI_RETRIES", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.Retries = n
	}
	if value, ok := lookup("REPOSENTINEL_AI_DIGEST_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_DIGEST_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.DigestEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_AI_TRIAGE_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_TRIAGE_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.TriageEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_AI_RELEASE_SUMMARY_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_RELEASE_SUMMARY_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.ReleaseSummaryEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_AI_CODE_REVIEW_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_CODE_REVIEW_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.CodeReviewEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_AI_CODE_REVIEW_COMMENT_ON_PR"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_CODE_REVIEW_COMMENT_ON_PR", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.CodeReviewCommentOnPR = parsed
	}
	if value, ok := lookup("REPOSENTINEL_AI_FAILURE_ANALYSIS_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_AI_FAILURE_ANALYSIS_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.AI.FailureAnalysisEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_OAUTH_CLIENT_ID"); ok {
		cfg.OAuth.ClientID = value
	}
	if value, ok := lookup("REPOSENTINEL_OAUTH_CLIENT_SECRET"); ok {
		cfg.OAuth.ClientSecret = NewSecret(value)
	}

	if value, ok := lookup("REPOSENTINEL_JEV_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_JEV_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.Enabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_JEV_BASE_URL"); ok {
		cfg.Jev.BaseURL = value
	}
	if value, ok := lookup("REPOSENTINEL_JEV_API_KEY"); ok {
		cfg.Jev.APIKey = NewSecret(value)
	}
	if value, ok := lookup("REPOSENTINEL_JEV_MODEL"); ok {
		cfg.Jev.Model = value
	}
	if value, ok := lookup("REPOSENTINEL_JEV_MODE"); ok {
		cfg.Jev.Mode = value
	}
	if value, ok := lookup("REPOSENTINEL_JEV_RETRIES"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_JEV_RETRIES", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.Retries = n
	}
	if value, ok := lookup("REPOSENTINEL_JEV_NOISE_FILTER_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_JEV_NOISE_FILTER_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.NoiseFilterEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_JEV_ROUTING_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_JEV_ROUTING_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.RoutingEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_JEV_CASCADE_GATE_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_JEV_CASCADE_GATE_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.CascadeGateEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_JEV_CHATOPS_GUARDRAIL_ENABLED"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_JEV_CHATOPS_GUARDRAIL_ENABLED", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.ChatOpsGuardrailEnabled = parsed
	}
	if value, ok := lookup("REPOSENTINEL_JEV_ALLOW_PRIVATE_STATE"); ok {
		parsed, err := parseBoolEnvironment("REPOSENTINEL_JEV_ALLOW_PRIVATE_STATE", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.AllowPrivateState = parsed
	}

	if value, ok := lookup("REPOSENTINEL_JEV_NOTIFICATION_TIMEOUT"); ok {
		d, err := time.ParseDuration(value)
		if err != nil {
			return poolExplicitFlags{}, newValidationError("REPOSENTINEL_JEV_NOTIFICATION_TIMEOUT", "must be a duration")
		}
		cfg.Jev.Notification.Timeout = d
	}
	if value, ok := lookup("REPOSENTINEL_JEV_NOTIFICATION_MAX_CONCURRENCY"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_JEV_NOTIFICATION_MAX_CONCURRENCY", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.Notification.MaxConcurrency = n
	}

	if value, ok := lookup("REPOSENTINEL_JEV_REVIEW_TIMEOUT"); ok {
		d, err := time.ParseDuration(value)
		if err != nil {
			return poolExplicitFlags{}, newValidationError("REPOSENTINEL_JEV_REVIEW_TIMEOUT", "must be a duration")
		}
		cfg.Jev.Review.Timeout = d
	}
	if value, ok := lookup("REPOSENTINEL_JEV_REVIEW_MAX_CONCURRENCY"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_JEV_REVIEW_MAX_CONCURRENCY", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.Review.MaxConcurrency = n
	}

	if value, ok := lookup("REPOSENTINEL_JEV_CHATOPS_TIMEOUT"); ok {
		d, err := time.ParseDuration(value)
		if err != nil {
			return poolExplicitFlags{}, newValidationError("REPOSENTINEL_JEV_CHATOPS_TIMEOUT", "must be a duration")
		}
		cfg.Jev.ChatOps.Timeout = d
	}
	if value, ok := lookup("REPOSENTINEL_JEV_CHATOPS_MAX_CONCURRENCY"); ok {
		n, err := parseIntEnvironment("REPOSENTINEL_JEV_CHATOPS_MAX_CONCURRENCY", value)
		if err != nil {
			return poolExplicitFlags{}, err
		}
		cfg.Jev.ChatOps.MaxConcurrency = n
	}

	return explicit, nil
}

func parseIntEnvironment(name, value string) (int, error) {
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, newValidationError(name, "must be an integer")
	}
	return parsed, nil
}

func parseInt64Environment(name, value string) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, newValidationError(name, "must be an integer")
	}
	return parsed, nil
}

func parseBoolEnvironment(name, value string) (bool, error) {
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, newValidationError(name, "must be a boolean")
	}
	return parsed, nil
}

func parseDurationEnvironment(name, value string) (time.Duration, error) {
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, newValidationError(name, "must be a duration")
	}
	return parsed, nil
}

func parseStringSliceEnvironment(value string) []string {
	parts := strings.Split(value, ",")
	var result []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
