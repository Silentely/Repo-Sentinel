package githubx

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/buildinfo"
	"github.com/golang-jwt/jwt/v5"
)

// ErrAppNotConfigured GitHub App 未配置或不可用（App ID/私钥缺失）。
// 定义为包级 sentinel：syncx 与 HTTP 层通过 errors.Is 统一判定，避免字符串错误漂移。
var ErrAppNotConfigured = errors.New("github_app_not_configured")

// AppClient 使用 GitHub App 私钥签发 JWT，并缓存 Installation Token。
type AppClient struct {
	AppID          int64
	PrivateKeyPath string
	// PrivateKeyPEM 可选：内存中的 PEM 明文（管理台写入）；优先于路径文件。
	PrivateKeyPEM string
	HTTP          *http.Client
	BaseURL       string // 默认 https://api.github.com

	mu          sync.Mutex
	key         *rsa.PrivateKey
	cache       map[int64]cachedToken
	readCache   map[int64]cachedToken
	branchPages map[branchPageKey]cachedBranchPage
	// inflight 合并同一 installation 的并发 token 获取，避免对签发端点惊群请求。
	inflight map[int64]*tokenCall
}

type cachedToken struct {
	Token       string
	ExpiresAt   time.Time
	Permissions map[string]string
}

type InstallationAccount struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Type      string `json:"type"`
	AvatarURL string `json:"avatar_url"`
}

type AppInstallation struct {
	ID          int64               `json:"id"`
	Account     InstallationAccount `json:"account"`
	SuspendedAt *string             `json:"suspended_at"`
}

// tokenCall 代表一个在途的 installation token 获取；done 关闭后结果可用。
type tokenCall struct {
	done  chan struct{}
	token string
	err   error
}

// NewAppClient 创建客户端；AppID 或私钥为空时仍可构造，调用时再报错。
func NewAppClient(appID int64, privateKeyPath string) *AppClient {
	return &AppClient{
		AppID:          appID,
		PrivateKeyPath: privateKeyPath,
		HTTP:           &http.Client{Timeout: 30 * time.Second},
		BaseURL:        "https://api.github.com",
		cache:          make(map[int64]cachedToken),
		inflight:       make(map[int64]*tokenCall),
	}
}

// Configure 热更新 App 身份与私钥来源，并清空缓存密钥与 Installation Token。
func (c *AppClient) Configure(appID int64, privateKeyPath, privateKeyPEM string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.AppID = appID
	c.PrivateKeyPath = strings.TrimSpace(privateKeyPath)
	c.PrivateKeyPEM = strings.TrimSpace(privateKeyPEM)
	c.key = nil
	c.cache = make(map[int64]cachedToken)
	c.readCache = nil
	c.branchPages = nil
	c.inflight = make(map[int64]*tokenCall)
}

// Configured 表示具备 App 调用条件（App ID + 路径或内存 PEM 其一）。
func (c *AppClient) Configured() bool {
	if c == nil || c.AppID <= 0 {
		return false
	}
	return strings.TrimSpace(c.PrivateKeyPath) != "" || strings.TrimSpace(c.PrivateKeyPEM) != ""
}

// HasPrivateKeyMaterial 表示已配置路径或 PEM（不验证文件是否可读）。
func (c *AppClient) HasPrivateKeyMaterial() bool {
	if c == nil {
		return false
	}
	if strings.TrimSpace(c.PrivateKeyPEM) != "" {
		return true
	}
	path := strings.TrimSpace(c.PrivateKeyPath)
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func (c *AppClient) loadKey() (*rsa.PrivateKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key != nil {
		return c.key, nil
	}
	var raw []byte
	var err error
	if pemText := strings.TrimSpace(c.PrivateKeyPEM); pemText != "" {
		raw = []byte(pemText)
	} else {
		path := strings.TrimSpace(c.PrivateKeyPath)
		if path == "" {
			return nil, fmt.Errorf("missing private key")
		}
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read private key: %w", err)
		}
	}
	key, err := parseRSAPrivateKeyPEM(raw)
	if err != nil {
		return nil, err
	}
	c.key = key
	return key, nil
}

func parseRSAPrivateKeyPEM(raw []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("invalid pem private key")
	}
	var key *rsa.PrivateKey
	var err error
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		parsed, e := x509.ParsePKCS8PrivateKey(block.Bytes)
		if e != nil {
			return nil, e
		}
		var ok bool
		key, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("not rsa private key")
		}
	default:
		return nil, fmt.Errorf("unsupported key type %s", block.Type)
	}
	if err != nil {
		return nil, err
	}
	return key, nil
}

// ValidatePrivateKeyPEM 校验 PEM 是否为可用的 RSA 私钥（不落盘）。
func ValidatePrivateKeyPEM(pemText string) error {
	_, err := parseRSAPrivateKeyPEM([]byte(strings.TrimSpace(pemText)))
	return err
}

// AppJWT 签发短时 App JWT（约 9 分钟）。
func (c *AppClient) AppJWT() (string, error) {
	if !c.Configured() {
		return "", ErrAppNotConfigured
	}
	key, err := c.loadKey()
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"iat": now.Add(-30 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(c.AppID, 10),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	return token.SignedString(key)
}

// InstallationToken 获取并缓存 installation access token。
// 并发调用同一 installation 时合并为一次签发请求，避免惊群放大 GitHub 调用。
func (c *AppClient) InstallationToken(ctx context.Context, installationID int64) (string, error) {
	if !c.Configured() {
		return "", ErrAppNotConfigured
	}
	c.mu.Lock()
	if c.inflight == nil {
		c.inflight = make(map[int64]*tokenCall)
	}
	// 快路径：缓存命中且余量充足（2 分钟安全边际）。
	if tok, ok := c.cache[installationID]; ok && time.Now().Before(tok.ExpiresAt.Add(-2*time.Minute)) {
		c.mu.Unlock()
		return tok.Token, nil
	}
	// 慢路径：同一 installation 已有在途获取时共享其结果。
	if call, ok := c.inflight[installationID]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.token, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &tokenCall{done: make(chan struct{})}
	c.inflight[installationID] = call
	c.mu.Unlock()

	go func() {
		fetchCtx, fetchCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer fetchCancel()
		result, err := c.fetchInstallationToken(fetchCtx, installationID, nil)

		c.mu.Lock()
		if err == nil {
			if c.cache == nil {
				c.cache = make(map[int64]cachedToken)
			}
			c.cache[installationID] = result
		}
		call.token, call.err = result.Token, err
		close(call.done)
		delete(c.inflight, installationID)
		c.mu.Unlock()
	}()

	select {
	case <-call.done:
		return call.token, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// CachedInstallationToken returns an existing token without issuing a request.
func (c *AppClient) CachedInstallationToken(installationID int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	tok, ok := c.cache[installationID]
	if !ok || time.Now().After(tok.ExpiresAt.Add(-2*time.Minute)) {
		return ""
	}
	return tok.Token
}

func (c *AppClient) CachedReadInstallationToken(id int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	token := c.readCache[id]
	if time.Until(token.ExpiresAt) > 2*time.Minute {
		return token.Token
	}
	return ""
}

func (c *AppClient) ReadInstallationToken(ctx context.Context, id int64) (string, error) {
	if !c.Configured() {
		return "", ErrAppNotConfigured
	}
	if token := c.CachedReadInstallationToken(id); token != "" {
		return token, nil
	}
	permissions := map[string]string{"contents": "read"}
	body, err := json.Marshal(map[string]any{"permissions": permissions})
	if err != nil {
		return "", err
	}
	token, err := c.fetchInstallationToken(ctx, id, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	for _, level := range token.Permissions {
		if level != "read" {
			return "", errors.New("installation token has non-read permissions")
		}
	}
	if token.Token == "" || token.Permissions["contents"] != "read" || time.Until(token.ExpiresAt) <= 2*time.Minute {
		return "", errors.New("installation token lacks required read permissions")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readCache == nil {
		c.readCache = make(map[int64]cachedToken)
	}
	c.readCache[id] = token
	return token.Token, nil
}

// fetchInstallationToken 执行实际的 token 签发请求（须在锁外调用）。
func (c *AppClient) CachedInstallationPermission(installationID int64, permission string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if token := c.cache[installationID]; token.Token != "" && time.Until(token.ExpiresAt) > 2*time.Minute {
		return token.Permissions[permission]
	}
	if token := c.readCache[installationID]; token.Token != "" && time.Until(token.ExpiresAt) > 2*time.Minute {
		return token.Permissions[permission]
	}
	return ""
}

func (c *AppClient) fetchInstallationToken(ctx context.Context, installationID int64, bodyReader io.Reader) (cachedToken, error) {
	jwtToken, err := c.AppJWT()
	if err != nil {
		return cachedToken{}, err
	}
	base := strings.TrimSpace(c.BaseURL)
	if base == "" {
		base = "https://api.github.com"
	}
	url := base + "/app/installations/" + strconv.FormatInt(installationID, 10) + "/access_tokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bodyReader)
	if err != nil {
		return cachedToken{}, err
	}
	req.Header.Set("Authorization", "Bearer "+jwtToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return cachedToken{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if ok, rle := parseRateLimitError(resp, body); ok {
		return cachedToken{}, rle
	}
	if resp.StatusCode == http.StatusForbidden {
		return cachedToken{}, fmt.Errorf("installation_token_http_%d", resp.StatusCode)
	}
	if resp.StatusCode >= 300 {
		return cachedToken{}, fmt.Errorf("installation_token_http_%d", resp.StatusCode)
	}
	var parsed struct {
		Token       string            `json:"token"`
		ExpiresAt   time.Time         `json:"expires_at"`
		Permissions map[string]string `json:"permissions"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return cachedToken{}, err
	}
	return cachedToken{Token: parsed.Token, ExpiresAt: parsed.ExpiresAt, Permissions: parsed.Permissions}, nil
}

// ProbeRateLimit 查询首个未暂停安装的 REST 配额，不汇总各安装的独立配额。
// App JWT 只用于发现安装；/rate_limit 必须使用 installation access token。
func (c *AppClient) ProbeRateLimit(ctx context.Context) (limit int, remaining int, err error) {
	if !c.Configured() {
		return 0, 0, ErrAppNotConfigured
	}
	jwt, err := c.AppJWT()
	if err != nil {
		return 0, 0, err
	}
	var installationID int64
	for page := 1; ; page++ {
		var installations []struct {
			ID          int64   `json:"id"`
			SuspendedAt *string `json:"suspended_at"`
		}
		_, link, err := c.DoJSONPage(ctx, http.MethodGet, fmt.Sprintf("/app/installations?per_page=100&page=%d", page), jwt, &installations)
		if err != nil {
			return 0, 0, fmt.Errorf("github_probe_installations: %w", err)
		}
		for _, installation := range installations {
			if installation.ID > 0 && installation.SuspendedAt == nil {
				installationID = installation.ID
				break
			}
		}
		if installationID > 0 || !strings.Contains(link, `rel="next"`) {
			break
		}
	}
	if installationID == 0 {
		return 0, 0, errors.New("github_app_no_active_installation")
	}
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return 0, 0, fmt.Errorf("github_probe_token: %w", err)
	}
	var res struct {
		Resources struct {
			Core struct {
				Limit     int `json:"limit"`
				Remaining int `json:"remaining"`
			} `json:"core"`
		} `json:"resources"`
	}
	_, err = c.DoJSON(ctx, http.MethodGet, "/rate_limit", token, &res)
	if err != nil {
		return 0, 0, fmt.Errorf("github_probe_rate_limit: %w", err)
	}
	return res.Resources.Core.Limit, res.Resources.Core.Remaining, nil
}

func (c *AppClient) ListInstallations(ctx context.Context) ([]AppInstallation, error) {
	if !c.Configured() {
		return nil, ErrAppNotConfigured
	}
	jwt, err := c.AppJWT()
	if err != nil {
		return nil, err
	}
	installations := make([]AppInstallation, 0)
	for page := 1; ; page++ {
		var rows []AppInstallation
		_, link, err := c.DoJSONPage(ctx, http.MethodGet, fmt.Sprintf("/app/installations?per_page=100&page=%d", page), jwt, &rows)
		if err != nil {
			return nil, fmt.Errorf("github_list_installations: %w", err)
		}
		installations = append(installations, rows...)
		if !strings.Contains(link, `rel="next"`) {
			return installations, nil
		}
	}
}

// DoJSON 使用 bearer token 请求 GitHub API。
func (c *AppClient) DoJSON(ctx context.Context, method, path, token string, out any) (rateRemaining int, err error) {
	rateRemaining, _, err = c.doJSON(ctx, method, path, token, out)
	return rateRemaining, err
}

// DoJSONPage 与 DoJSON 相同，额外返回响应的 Link header，供游标分页端点使用。
func (c *AppClient) DoJSONPage(ctx context.Context, method, path, token string, out any) (rateRemaining int, link string, err error) {
	return c.doJSON(ctx, method, path, token, out)
}

// doJSON 请求 GitHub API 并返回剩余配额与 Link header。
func (c *AppClient) doJSON(ctx context.Context, method, path, token string, out any) (rateRemaining int, link string, err error) {
	rateRemaining, link, _, err = c.doJSONReq(ctx, method, path, token, "", out)
	return rateRemaining, link, err
}

// doJSONConditional 与 doJSON 相同，额外支持 If-None-Match 条件请求并返回响应 ETag：
// 304 时返回 errNotModified（调用方以 etag 推进游标），供 release 轮询等低带宽场景使用。
func (c *AppClient) doJSONConditional(ctx context.Context, method, path, token, ifNoneMatch string, out any) (rateRemaining int, etag string, err error) {
	rateRemaining, _, etag, err = c.doJSONReq(ctx, method, path, token, ifNoneMatch, out)
	return rateRemaining, etag, err
}

// defaultGitHubTransport 针对出站 GitHub API 优化的 HTTP Transport：
// 提高 MaxIdleConnsPerHost，避免高频对账与多仓库轮询时因 Go 默认 host 限制 (2) 频繁断开重建 TLS 连接。
var defaultGitHubTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          100,
	MaxIdleConnsPerHost:   10,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

// defaultHTTPClient 未注入 HTTP 客户端时的包级共享默认实例（复用连接池）。
// 请求路径只读共享字段：并行调用不再由懒初始化裸写 c.HTTP/c.BaseURL（数据竞争隐患）。
var defaultHTTPClient = &http.Client{
	Timeout:   30 * time.Second,
	Transport: defaultGitHubTransport,
}

// httpClient 返回请求使用的 HTTP 客户端：未注入时回退包级共享默认（只做只读回退，不回写字段）。
func (c *AppClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTPClient
}

// baseURL 返回 API 基地址：未配置时回退官方地址（只读回退，不回写字段）。
func (c *AppClient) baseURL() string {
	if c.BaseURL == "" {
		return "https://api.github.com"
	}
	return c.BaseURL
}

// doJSONReq 请求 GitHub API 并返回剩余配额、Link header 与响应 ETag。
// 错误分类：429 与 403（X-RateLimit-Remaining=0 或 body 含 rate limit）→ github_rate_limited；
// 其余 403/4xx/5xx → HTTPStatusError（403 需区分限流与权限/功能未开启，不能一律当限流）；
// 304（条件请求命中）→ errNotModified。
func (c *AppClient) doJSONReq(ctx context.Context, method, path, token, ifNoneMatch string, out any) (rateRemaining int, link, etag string, err error) {
	return c.doJSONWithBody(ctx, method, path, token, ifNoneMatch, nil, out)
}

func (c *AppClient) doJSONWithBody(ctx context.Context, method, path, token, ifNoneMatch string, input, out any) (rateRemaining int, link, etag string, err error) {
	var requestBody io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return 0, "", "", err
		}
		requestBody = bytes.NewReader(raw)
	}
	full := path
	if strings.HasPrefix(path, "/") {
		full = c.baseURL() + path
	}
	req, err := http.NewRequestWithContext(ctx, method, full, requestBody)
	if err != nil {
		return 0, "", "", err
	}
	// 出站标识：GitHub 要求 UA 识别客户端来源，未设置会命中默认 Go UA。
	req.Header.Set("User-Agent", githubClientUA())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	client := c.httpClient()
	if requestBody != nil {
		req.Header.Set("Content-Type", "application/json")
		// A rename or transfer can redirect to a different API resource.
		// Require callers to rediscover the destination before writing to it.
		writeClient := *client
		writeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &writeClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer resp.Body.Close()
	if v := resp.Header.Get("X-RateLimit-Remaining"); v != "" {
		rateRemaining, _ = strconv.Atoi(v)
	}
	link = resp.Header.Get("Link")
	etag = resp.Header.Get("ETag")
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusNotModified {
		return rateRemaining, link, etag, errNotModified
	}
	if ok, rle := parseRateLimitError(resp, body); ok {
		return rateRemaining, link, etag, rle
	}
	if resp.StatusCode >= 300 {
		return rateRemaining, link, etag, statusError(resp.StatusCode, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return rateRemaining, link, etag, err
		}
	}
	return rateRemaining, link, etag, nil
}

// statusError 构造 HTTPStatusError。
func statusError(status int, _ []byte) error {
	return &HTTPStatusError{StatusCode: status}
}

// githubClientUA GitHub REST 出站请求的 User-Agent 标识。
func githubClientUA() string {
	return buildinfo.UserAgent("GitHubClient")
}

var errNotModified = fmt.Errorf("not_modified")

// RateLimitError GitHub 限流错误：429 次限流或配额耗尽的 403。
// RetryAfter 为上游建议的等待时长（0 表示未知），调用方按自身预算决定等待或放弃本轮。
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string { return "github_rate_limited" }

// IsRateLimited 判断错误是否为 GitHub 限流（429 或配额耗尽的 403）。
func IsRateLimited(err error) bool {
	var rle *RateLimitError
	return errors.As(err, &rle)
}

// RetryAfterOf 返回限流错误携带的建议等待时长；非限流错误返回 0。
func RetryAfterOf(err error) time.Duration {
	var rle *RateLimitError
	if errors.As(err, &rle) {
		return rle.RetryAfter
	}
	return 0
}

// parseRetryAfterHeader 解析 Retry-After 响应头：整数秒或 HTTP 日期。
// 头缺失、格式非法或日期已过期时返回 0。
func parseRetryAfterHeader(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if secs, err := strconv.Atoi(h); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		return d
	}
	return 0
}

// resetDelta 把 X-RateLimit-Reset（unix 秒）换算为剩余等待时长；缺失或已过期返回 0。
func resetDelta(header string) time.Duration {
	ts, err := strconv.ParseInt(strings.TrimSpace(header), 10, 64)
	if err != nil {
		return 0
	}
	d := time.Until(time.Unix(ts, 0))
	if d <= 0 {
		return 0
	}
	return d
}

// HTTPStatusError 携带 GitHub API 的 HTTP 状态码，便于调用方按状态分类
// （如 404/403 判定功能未开启或仓库不可见，其余错误视为临时故障）。
type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string { return "github_http_" + strconv.Itoa(e.StatusCode) }
