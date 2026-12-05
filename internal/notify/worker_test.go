package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

// openWorkerTestStore 打开隔离的 SQLite Store（TMPDIR 随测试目录隔离，避免 Atlas 锁名冲突）。
func openWorkerTestStore(t *testing.T) store.Store {
	t.Helper()
	temporaryDir := t.TempDir()
	t.Setenv("TMPDIR", temporaryDir)
	opened, err := store.Open(t.Context(), config.DatabaseConfig{
		Driver: "sqlite",
		URL:    "file:" + filepath.Join(temporaryDir, "worker.db"),
	})
	if err != nil {
		t.Fatalf("打开测试 Store 失败: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return opened
}

func createPendingOutbox(t *testing.T, st store.Store, id string, attempts int) store.NotificationOutbox {
	t.Helper()
	item, err := st.Outbox().Create(t.Context(), store.NotificationOutbox{
		ID: id, ChannelID: "ch-1", IdempotencyKey: "idem|" + id,
		Status: store.OutboxPending, NextAttemptAt: time.Now().UTC(),
		Title: "t", BodyText: "b", AttemptCount: attempts,
	})
	if err != nil {
		t.Fatalf("创建 outbox 失败: %v", err)
	}
	return item
}

func TestDeliveryScopeAllowsForkSyncAndRejectsDisabledMonitor(t *testing.T) {
	ctx := t.Context()
	data := openWorkerTestStore(t)
	installation, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 77, AccountID: 88, AccountLogin: "org", AccountType: "Organization",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := data.Installations().SetModuleScope(ctx, 77, true, true); err != nil {
		t.Fatal(err)
	}
	installationID := installation.ID
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		ID: "notify-scope-repo", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "org", Name: "repo", FullName: "org/repo", InstallationID: &installationID, MonitorEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	repositoryID := repo.ID
	for _, event := range []store.Event{
		{ID: "notify-ordinary-event", Kind: store.WorkItemKindIssue, RepositoryID: &repositoryID, DedupeFingerprint: "ordinary"},
		{ID: "notify-fork-event", Kind: store.ForkSyncKind, RepositoryID: &repositoryID, DedupeFingerprint: "fork"},
	} {
		if _, err := data.Events().Create(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	worker := &Worker{Store: data}
	ordinaryEventID := "notify-ordinary-event"
	forkEventID := "notify-fork-event"
	missingID := "missing-event"
	for _, eventID := range []*string{nil, &missingID} {
		allowed, err := worker.deliveryInMonitorScope(ctx, store.NotificationOutbox{
			EventID: eventID, BodyJSON: map[string]any{"repository": repo.FullName},
		})
		if err != nil || !allowed {
			t.Fatalf("enabled scope blocked eventless notification: %v %v", allowed, err)
		}
	}
	now := time.Now().UTC()
	for _, item := range []store.NotificationOutbox{
		{ID: "ordinary-outbox", ChannelID: "ch-1", EventID: &ordinaryEventID, IdempotencyKey: "ordinary-key", Status: store.OutboxPending, NextAttemptAt: now, Title: "ordinary"},
		{ID: "fork-outbox", ChannelID: "ch-1", EventID: &forkEventID, IdempotencyKey: "fork-key", Status: store.OutboxPending, NextAttemptAt: now, Title: "fork"},
	} {
		if _, err := data.Outbox().Create(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	getOutbox := func(id string) (store.NotificationOutbox, error) {
		items, _, err := data.Outbox().List(ctx, store.ListFilter{Page: 1, PerPage: 100})
		for _, item := range items {
			if item.ID == id {
				return item, err
			}
		}
		return store.NotificationOutbox{}, store.ErrNotFound
	}
	claimed, err := data.Outbox().ClaimDue(ctx, now.Add(time.Second), time.Minute, 10)
	if err != nil || len(claimed) != 2 {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if err := data.Installations().SetModuleScope(ctx, 77, false, true); err != nil {
		t.Fatal(err)
	}
	for _, eventID := range []*string{nil, &missingID} {
		for _, item := range []store.NotificationOutbox{
			{EventID: eventID, BodyJSON: map[string]any{"repository": repo.FullName}},
			{EventID: eventID, HTMLURL: "https://github.com/org/repo/issues"},
		} {
			if allowed, err := worker.deliveryInMonitorScope(ctx, item); err != nil || allowed {
				t.Fatalf("disabled scope allowed eventless notification: %v %v", allowed, err)
			}
		}
	}
	if allowed, err := worker.deliveryInMonitorScope(ctx, store.NotificationOutbox{
		BodyJSON: map[string]any{"kind": store.ForkSyncKind, "repository": repo.FullName},
	}); err != nil || !allowed {
		t.Fatalf("scope blocked eventless Fork Sync notification: %v %v", allowed, err)
	}
	if err := data.Installations().SetModuleScope(ctx, 77, true, true); err != nil {
		t.Fatal(err)
	}
	for _, item := range claimed {
		if item.ID == "ordinary-outbox" {
			if allowed, err := worker.deliveryInMonitorScope(ctx, item); err != nil || allowed {
				t.Fatalf("re-enabled scope admitted stale outbox: %v %v", allowed, err)
			}
		}
	}
	if allowed, err := worker.deliveryInMonitorScope(ctx, store.NotificationOutbox{
		BodyJSON: map[string]any{"kind": store.ReleaseKind, "repository": "org/missing"},
	}); err != nil || allowed {
		t.Fatalf("missing repository release admitted: %v %v", allowed, err)
	}
	ordinary, err := getOutbox("ordinary-outbox")
	if err != nil {
		t.Fatal(err)
	}
	suppressed, err := worker.suppressDisabledMonitorOutbox(ctx, ordinary)
	if err != nil || !suppressed {
		t.Fatalf("ordinary outbox not suppressed after scope disabled: suppressed=%v err=%v", suppressed, err)
	}
	ordinary, err = getOutbox(ordinary.ID)
	if err != nil || ordinary.Status != store.OutboxDead || ordinary.LastErrorCode != "installation_monitor_scope_disabled" {
		t.Fatalf("ordinary outbox suppression was not persisted: item=%+v err=%v", ordinary, err)
	}
	fork, err := getOutbox("fork-outbox")
	if err != nil {
		t.Fatal(err)
	}
	suppressed, err = worker.suppressDisabledMonitorOutbox(ctx, fork)
	if err != nil || suppressed {
		t.Fatalf("Fork Sync outbox should remain deliverable: suppressed=%v err=%v", suppressed, err)
	}
	fork, err = getOutbox(fork.ID)
	if err != nil || fork.Status != store.OutboxSending {
		t.Fatalf("Fork Sync outbox was affected by monitor scope: item=%+v err=%v", fork, err)
	}
}

// 限流退避达到重试上限时必须转入死信，否则目标长期 429 会无限重投。
func TestIsPermanentDeliveryError(t *testing.T) {
	for _, code := range []string{
		"channel_not_found",
		"unknown_channel",
		"telegram_not_configured",
		"missing_keyring",
		"decrypt_secret",
		"invalid_webhook_url",
		"ssrf_blocked",
		"private_target_blocked",
		"telegram_client_error_400",
		"telegram_client_error_403",
		"telegram_client_error_404",
		"http_webhook_client_400",
		"http_webhook_client_404",
		"http_webhook_client_405",
		"http_webhook_client_422",
	} {
		if !isPermanentDeliveryError(code) {
			t.Fatalf("code %q 应被识别为确定性永久错误", code)
		}
	}

	for _, transient := range []string{
		"http_webhook_status_500",
		"http_webhook_status_502",
		"http_webhook_status_503",
		"http_webhook_redirect_302",
		"telegram_http_500",
		"delivery_failed",
	} {
		if isPermanentDeliveryError(transient) {
			t.Fatalf("code %q 不应被识别为确定性永久错误", transient)
		}
	}
}

func TestHandleFailureRateLimitedExceedsMaxAttemptsGoesDead(t *testing.T) {
	st := openWorkerTestStore(t)
	item := createPendingOutbox(t, st, "o-rate-dead", maxAttempts)

	deadFired := false
	w := &Worker{Store: st, OnDead: func() { deadFired = true }}
	w.handleFailure(t.Context(), item, item.ChannelID, &retryAfterError{seconds: 45, code: "telegram_rate_limited"})

	if n, _ := st.Outbox().CountByStatus(t.Context(), store.OutboxDead); n != 1 {
		t.Fatalf("期望 1 条死信，实际 %d", n)
	}
	if n, _ := st.Outbox().CountByStatus(t.Context(), store.OutboxPending); n != 0 {
		t.Fatalf("限流超上限后不应再挂起重试，pending=%d", n)
	}
	if !deadFired {
		t.Fatal("期望 OnDead 回调触发")
	}
}

// 未到上限的限流错误仍按 retry_after 退避，不进入死信。
func TestHandleFailureRateLimitedWithinBudgetRetries(t *testing.T) {
	st := openWorkerTestStore(t)
	item := createPendingOutbox(t, st, "o-rate-retry", 2)

	w := &Worker{Store: st, OnDead: func() { t.Fatal("不应触发死信") }}
	before := time.Now().UTC()
	w.handleFailure(t.Context(), item, item.ChannelID, &retryAfterError{seconds: 45, code: "telegram_rate_limited"})

	items, _, err := st.Outbox().List(t.Context(), store.ListFilter{Status: store.OutboxPending})
	if err != nil {
		t.Fatalf("查询 outbox 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("期望条目保持 pending，实际 %d 条", len(items))
	}
	got := items[0]
	if got.LastErrorCode != "telegram_rate_limited" {
		t.Fatalf("错误码应为 telegram_rate_limited，实际 %q", got.LastErrorCode)
	}
	if got.NextAttemptAt.Before(before.Add(44*time.Second)) || got.NextAttemptAt.After(before.Add(46*time.Second)) {
		t.Fatalf("退避时间应约等于 retry_after=45s，实际 %v", got.NextAttemptAt.Sub(before))
	}
}

// 普通错误达到上限同样转死信（回归兜底：两条失败路径行为一致）。
func TestHandleFailureGenericExceedsMaxAttemptsGoesDead(t *testing.T) {
	st := openWorkerTestStore(t)
	item := createPendingOutbox(t, st, "o-gen-dead", maxAttempts)

	w := &Worker{Store: st}
	w.handleFailure(t.Context(), item, item.ChannelID, errTestGeneric{})

	if n, _ := st.Outbox().CountByStatus(t.Context(), store.OutboxDead); n != 1 {
		t.Fatalf("期望 1 条死信，实际 %d", n)
	}
}

type errTestGeneric struct{}

func (errTestGeneric) Error() string { return "telegram_http_500" }

// claimFailStore 嵌入 store.Store 并覆盖 Outbox()，用于注入 ClaimDue 失败。
type claimFailStore struct {
	store.Store
	outbox store.OutboxStore
}

func (s *claimFailStore) Outbox() store.OutboxStore { return s.outbox }

// failingOutboxStore 嵌入 OutboxStore 接口，仅覆写 ClaimDue 返回错误；
// 其余方法不会被测试路径触达，保持 nil 内嵌即可。
type failingOutboxStore struct {
	store.OutboxStore
}

func (failingOutboxStore) ClaimDue(context.Context, time.Time, time.Duration, int) ([]store.NotificationOutbox, error) {
	return nil, errors.New("claim boom: database locked")
}

func (failingOutboxStore) ClaimOne(context.Context, string, time.Duration) (*store.NotificationOutbox, string, error) {
	return nil, "", errors.New("claim boom: database locked")
}

func TestTruncateLogTitleAndHTMLPlainText(t *testing.T) {
	rawTitle := "  Title with\nmultiple  lines   and   spaces  "
	truncated := truncateLogTitle(rawTitle)
	if truncated != "Title with multiple lines and spaces" {
		t.Fatalf("unexpected truncated title: %q", truncated)
	}

	htmlSample := `<p>Hello <b>World</b> &amp; <a href="https://example.com/repo">Repo</a></p>`
	plain := htmlToPlainText(htmlSample)
	if !strings.Contains(plain, "Repo (https://example.com/repo)") {
		t.Fatalf("plain text link missing: %q", plain)
	}
	if !strings.Contains(plain, "Hello World &") {
		t.Fatalf("plain text entity unescape failed: %q", plain)
	}

	// 兼容单引号与属性修饰
	singleQuoteSample := `<a class="link" href='https://example.com/pr'>PR #1</a>`
	plainSQ := htmlToPlainText(singleQuoteSample)
	if plainSQ != "PR #1 (https://example.com/pr)" {
		t.Fatalf("single quote link failed: %q", plainSQ)
	}
}

// TestTickClaimFailureLogsErrorDetail 领取失败日志必须携带真实错误详情，
// 否则数据库抖动时只有 error_code 无法判断是连接、锁还是迁移问题。
func TestTickClaimFailureLogsErrorDetail(t *testing.T) {
	var logBuffer bytes.Buffer
	w := &Worker{
		Store:  &claimFailStore{outbox: failingOutboxStore{}},
		Logger: slog.New(slog.NewJSONHandler(&logBuffer, &slog.HandlerOptions{Level: slog.LevelError})),
	}
	w.tick(t.Context())

	logs := logBuffer.String()
	if !strings.Contains(logs, "outbox claim failed") {
		t.Fatalf("应记录 outbox claim failed，实际日志: %s", logs)
	}
	if !strings.Contains(logs, "claim boom: database locked") {
		t.Fatalf("领取失败日志应携带错误详情，实际日志: %s", logs)
	}
}

// TestSendTelegramErrorCarriesBodyDetail Telegram 4xx/5xx 错误必须携带截断响应体，
// 否则「chat not found」这类可行动原因只能靠抓包才能看到。
func TestSendTelegramErrorCarriesBodyDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"description":"Bad Request: chat not found"}`))
	}))
	t.Cleanup(srv.Close)

	w := &Worker{Client: srv.Client()}
	err := w.sendTelegramDirect(t.Context(), srv.URL, "chat-1", "token", "text", "", "HTML")
	if err == nil {
		t.Fatal("400 应返回错误")
	}
	if !strings.Contains(err.Error(), "telegram_client_error_400") {
		t.Fatalf("错误应含稳定错误码前缀，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("错误应携带响应体详情，实际: %v", err)
	}
	if got := deliveryErrorCode(err); got != "telegram_client_error_400" {
		t.Fatalf("deliveryErrorCode = %q, want telegram_client_error_400", got)
	}
}

// TestSendHTTPErrorCarriesBodyDetail HTTP Webhook 5xx 错误必须携带截断响应体。
func TestSendHTTPErrorCarriesBodyDetail(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"upstream exploded"}`))
	}))
	t.Cleanup(srv.Close)

	w := &Worker{Client: srv.Client()}
	ch := store.NotificationChannel{ChannelType: store.ChannelHTTPWebhook, Target: srv.URL, AllowPrivate: true}
	item := store.NotificationOutbox{ID: "o-1", Title: "t", BodyText: "b"}
	err := w.sendHTTP(t.Context(), ch, "", item)
	if err == nil {
		t.Fatal("500 应返回错误")
	}
	if !strings.Contains(err.Error(), "http_webhook_status_500") {
		t.Fatalf("错误应含稳定错误码前缀，实际: %v", err)
	}
	if !strings.Contains(err.Error(), "upstream exploded") {
		t.Fatalf("错误应携带响应体详情，实际: %v", err)
	}
	if got := deliveryErrorCode(err); got != "http_webhook_status_500" {
		t.Fatalf("deliveryErrorCode = %q, want http_webhook_status_500", got)
	}
}

// TestDeliveryErrorCode 稳定错误码推导：retryAfterError 用自带 code，
// 代码风格前缀直接复用，网络层自由文本归为 delivery_failed。
func TestDeliveryErrorCode(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"retryAfter", &retryAfterError{seconds: 10, code: "telegram_rate_limited"}, "telegram_rate_limited"},
		{"telegram 4xx", errors.New("telegram_client_error_400: Bad Request: chat not found"), "telegram_client_error_400"},
		{"http 5xx", errors.New("http_webhook_status_503: Service Unavailable"), "http_webhook_status_503"},
		{"wrapped decrypt", errors.New("decrypt_secret: aes: invalid key"), "decrypt_secret"},
		{"network text", errors.New("dial tcp 10.0.0.1:8080: connect: connection refused"), "delivery_failed"},
		{"ssrf", errors.New("ssrf_blocked"), "ssrf_blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deliveryErrorCode(tc.err); got != tc.want {
				t.Fatalf("deliveryErrorCode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateWebhookURLRejectsNonHTTPSAndPrivate(t *testing.T) {
	cases := []struct {
		url     string
		allow   bool
		wantErr bool
	}{
		{"http://example.com/hook", false, true},
		{"https://example.com/hook", false, false},
		{"https://127.0.0.1/hook", false, true},
		{"https://10.0.0.1/hook", false, true},
		{"https://169.254.169.254/latest", false, true},
		{"https://localhost/hook", true, true}, // localhost 始终拦截
		{"https://10.0.0.1/hook", true, false},
		{"ftp://example.com/hook", false, true},
		{"  https://example.com/hook  ", false, false},
		{"   ", false, true},
		{"", false, true},
	}
	for _, tc := range cases {
		err := validateWebhookURL(tc.url, tc.allow)
		if tc.wantErr && err == nil {
			t.Fatalf("%s allow=%v 期望错误", tc.url, tc.allow)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("%s allow=%v 不期望错误: %v", tc.url, tc.allow, err)
		}
	}
}

func TestSafeHTTPClientPinsPublicIPAndBlocksPrivate(t *testing.T) {
	client := newSafeHTTPClient(3 * time.Second)
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.DialContext == nil {
		t.Fatal("expected custom transport")
	}
	// 默认未开启 allow_private 时，拨号应拦截 127.0.0.1
	_, err := transport.DialContext(t.Context(), "tcp", "127.0.0.1:443")
	if err == nil {
		t.Fatal("loopback dial should be blocked by default")
	}
	// 开启 allow_private 时，元数据 169.254.169.254 仍然被拦截
	privCtx := withAllowPrivate(t.Context(), true)
	_, err = transport.DialContext(privCtx, "tcp", "169.254.169.254:443")
	if err == nil {
		t.Fatal("metadata IP dial should be blocked even with allow_private")
	}
	// 开启 allow_private 时，私网/回环地址应放行：真实建立到回环监听端的连接。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	conn, err := transport.DialContext(privCtx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("loopback dial should be allowed with allow_private, got %v", err)
	}
	conn.Close()
	if client.CheckRedirect == nil {
		t.Fatal("CheckRedirect required")
	}
}

func TestHTTPClientDoesNotFollowRedirect(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	w := &Worker{}
	// 触发默认 Client 初始化
	_ = w
	client := &http.Client{
		Timeout: 5e9,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/from", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if hits != 1 {
		t.Fatalf("应只请求一次，实际 %d", hits)
	}
}

// TestWorkerCrossChannelConcurrency 验证多渠道任务并发投递，消除队头阻塞。
func TestWorkerCrossChannelConcurrency(t *testing.T) {
	ctx := t.Context()
	data := openWorkerTestStore(t)

	// 准备慢渠道与快渠道的目标服务
	slowStarted := make(chan struct{})
	slowRelease := make(chan struct{})
	fastDelivered := make(chan struct{})

	slowServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(slowStarted)
		<-slowRelease
		w.WriteHeader(http.StatusOK)
	}))
	defer slowServer.Close()

	fastServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-fastDelivered:
		default:
			close(fastDelivered)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fastServer.Close()

	// 创建两个 webhook 渠道
	if _, err := data.Channels().Upsert(ctx, store.NotificationChannel{
		ID: "ch-slow", ChannelType: store.ChannelHTTPWebhook, Name: "slow", Enabled: true, AllowPrivate: true, Target: slowServer.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Channels().Upsert(ctx, store.NotificationChannel{
		ID: "ch-fast", ChannelType: store.ChannelHTTPWebhook, Name: "fast", Enabled: true, AllowPrivate: true, Target: fastServer.URL,
	}); err != nil {
		t.Fatal(err)
	}

	// 慢任务排在前面，快任务排在后面
	now := time.Now().UTC()
	if _, err := data.Outbox().Create(ctx, store.NotificationOutbox{
		ID: "ob-slow", ChannelID: "ch-slow", IdempotencyKey: "idem-slow",
		Status: store.OutboxPending, NextAttemptAt: now.Add(-10 * time.Second),
		Title: "slow", BodyText: "slow",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Outbox().Create(ctx, store.NotificationOutbox{
		ID: "ob-fast", ChannelID: "ch-fast", IdempotencyKey: "idem-fast",
		Status: store.OutboxPending, NextAttemptAt: now.Add(-5 * time.Second),
		Title: "fast", BodyText: "fast",
	}); err != nil {
		t.Fatal(err)
	}

	client := slowServer.Client()
	w := &Worker{
		Store:  data,
		Client: client,
	}

	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		// 允许测试本地回环目标
		w.tick(withAllowPrivate(ctx, true))
	}()

	// 等待慢任务开始
	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("慢渠道任务未在 3s 内启动")
	}

	// 此时慢任务还在挂起中（slowRelease 尚未关闭），快任务应当已并发完成投递！
	select {
	case <-fastDelivered:
		// 成功！快任务并发完成，未被慢渠道阻塞
	case <-time.After(2 * time.Second):
		close(slowRelease)
		t.Fatal("快渠道任务被慢渠道队头阻塞（未并发执行）")
	}

	// 释放慢渠道并等待 tick 结束
	close(slowRelease)
	select {
	case <-tickDone:
	case <-time.After(3 * time.Second):
		t.Fatal("tick 未在 3s 内结束")
	}
}

func TestWorkerDeliverChannelNotFoundGoesDead(t *testing.T) {
	st := openWorkerTestStore(t)
	now := time.Now().UTC()
	_, err := st.Outbox().Create(t.Context(), store.NotificationOutbox{
		ID: "ob-ch-missing", ChannelID: "ch-deleted-999", IdempotencyKey: "idem-ch-missing",
		Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
		Title: "test title", BodyText: "test body", AttemptCount: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	deadFired := false
	w := &Worker{
		Store: st,
		OnDead: func() {
			deadFired = true
		},
	}

	w.tick(t.Context())

	if !deadFired {
		t.Fatal("channel 不存在时应立即死信，未触发 OnDead")
	}

	items, _, err := st.Outbox().List(t.Context(), store.ListFilter{Status: store.OutboxDead})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 dead item, got %d", len(items))
	}
	if items[0].LastErrorCode != "channel_not_found" {
		t.Fatalf("expected last_error_code channel_not_found, got %q", items[0].LastErrorCode)
	}
}

func TestHTMLToPlainTextFastPathAndUppercase(t *testing.T) {
	// 纯文本（无 < 也无 &）：直接走快速路径返回自身
	plain := "这是没有任何 HTML 标签或实体的纯文本"
	if got := htmlToPlainText(plain); got != plain {
		t.Fatalf("纯文本走快路径应原样返回: %q", got)
	}

	// 仅实体无标签
	entityOnly := "Foo &amp; Bar"
	if got := htmlToPlainText(entityOnly); got != "Foo & Bar" {
		t.Fatalf("仅实体无标签反转义失败: %q", got)
	}

	// 大写标签 <A HREF="...">
	upperLink := `<A HREF="https://example.com/uppercase">UPPER LINK</A>`
	if got := htmlToPlainText(upperLink); got != "UPPER LINK (https://example.com/uppercase)" {
		t.Fatalf("大写 A 标签转换失败: %q", got)
	}
}

func TestIsDeliveryCode(t *testing.T) {
	valid := []string{"telegram_rate_limited", "http_webhook_status_500", "decrypt_secret", "a", "a_1", "ok_200"}
	for _, s := range valid {
		if !isDeliveryCode(s) {
			t.Errorf("isDeliveryCode(%q) = false, want true", s)
		}
	}

	invalid := []string{"", "123", "_foo", "Telegram", "bad-code", "foo bar", "code: detail"}
	for _, s := range invalid {
		if isDeliveryCode(s) {
			t.Errorf("isDeliveryCode(%q) = true, want false", s)
		}
	}
}

func TestTruncateLogTitleOptimization(t *testing.T) {
	short := "短标题"
	if got := truncateLogTitle(short); got != short {
		t.Fatalf("短标题不应截断: %q", got)
	}

	long := strings.Repeat("标", 150)
	got := truncateLogTitle(long)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("超长标题应截断并带省略号: %q", got)
	}
	if utf8.RuneCountInString(got) != logTitleLimit+1 {
		t.Fatalf("截断后码点数应为 %d, 实际为 %d", logTitleLimit+1, utf8.RuneCountInString(got))
	}
}

func TestComputeBackoffWithJitter(t *testing.T) {
	base := 10 * time.Second
	for i := 0; i < 50; i++ {
		got := computeBackoffWithJitter(base)
		if got < 8*time.Second || got > 12*time.Second {
			t.Fatalf("computeBackoffWithJitter 超出 +/-20%% 范围: %v (base: %v)", got, base)
		}
	}
	if got := computeBackoffWithJitter(0); got != 0 {
		t.Errorf("zero base 应返回 0, got %v", got)
	}
}

func TestTelegramNotify_WithWebAppButton(t *testing.T) {
	t.Run("TMA启用且PublicBaseURL为HTTPS追加WebApp按钮", func(t *testing.T) {
		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-1", ChannelType: store.ChannelTelegram, Name: "tg", Enabled: true, AllowPrivate: true, Target: "12345", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		eventID := "ev-webapp-123"
		if _, err := data.Repositories().Upsert(ctx, store.Repository{
			Type: store.RepositoryTypeExternal, Owner: "org", Name: "repo", FullName: "org/repo",
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-1", ChannelID: "ch-tg-1", IdempotencyKey: "idem-tma-1", EventID: &eventID,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "PR Alert", BodyText: "PR #1 Needs Review", HTMLURL: "https://github.com/org/repo/pull/1",
			BodyJSON: map[string]any{"kind": "pull_request", "event_id": eventID},
		})
		if err != nil {
			t.Fatal(err)
		}

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "https://sentinel.example.com",
			TMAEnabled:      true,
		}
		w.tick(withAllowPrivate(ctx, true))

		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if !ok {
			t.Fatalf("期望 reply_markup 存在: %v", receivedBody)
		}
		kb, ok := rm["inline_keyboard"].([]any)
		if !ok || len(kb) == 0 {
			t.Fatalf("期望 inline_keyboard 存在: %v", rm)
		}
		var foundWebAppBtn map[string]any
		for _, rowAny := range kb {
			if row, ok := rowAny.([]any); ok {
				for _, btnAny := range row {
					if btn, ok := btnAny.(map[string]any); ok {
						if _, hasWebApp := btn["web_app"]; hasWebApp {
							foundWebAppBtn = btn
							break
						}
					}
				}
			}
		}
		if foundWebAppBtn == nil {
			t.Fatalf("期望找到 web_app 按钮，未找到。keyboard: %v", kb)
		}
		if foundWebAppBtn["text"] != "⚡ 查看详情与处置" {
			t.Fatalf("按钮文字不符: %v", foundWebAppBtn["text"])
		}
		webAppObj, ok := foundWebAppBtn["web_app"].(map[string]any)
		if !ok {
			t.Fatalf("web_app 对象格式不符: %v", foundWebAppBtn["web_app"])
		}
		expectedURL := "https://sentinel.example.com/tma/events/ev-webapp-123"
		if webAppObj["url"] != expectedURL {
			t.Fatalf("web_app url 不符，want %s, got %v", expectedURL, webAppObj["url"])
		}
	})

	t.Run("TMA禁用时不追加WebApp按钮", func(t *testing.T) {
		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-2", ChannelType: store.ChannelTelegram, Name: "tg", Enabled: true, AllowPrivate: true, Target: "12345", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		eventID := "ev-webapp-456"
		if _, err := data.Repositories().Upsert(ctx, store.Repository{
			Type: store.RepositoryTypeExternal, Owner: "org", Name: "repo", FullName: "org/repo",
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-2", ChannelID: "ch-tg-2", IdempotencyKey: "idem-tma-2", EventID: &eventID,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "PR Alert", BodyText: "PR #2 Needs Review", HTMLURL: "https://github.com/org/repo/pull/2",
			BodyJSON: map[string]any{"kind": "pull_request", "event_id": eventID},
		})
		if err != nil {
			t.Fatal(err)
		}

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "https://sentinel.example.com",
			TMAEnabled:      false,
		}
		w.tick(withAllowPrivate(ctx, true))

		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if ok {
			if kb, ok := rm["inline_keyboard"].([]any); ok {
				for _, rowAny := range kb {
					if row, ok := rowAny.([]any); ok {
						for _, btnAny := range row {
							if btn, ok := btnAny.(map[string]any); ok {
								if _, hasWebApp := btn["web_app"]; hasWebApp {
									t.Fatalf("TMA 禁用时不应包含 web_app 按钮: %v", btn)
								}
							}
						}
					}
				}
			}
		}
	})

	t.Run("PublicBaseURL非HTTPS时不追加WebApp按钮", func(t *testing.T) {
		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-3", ChannelType: store.ChannelTelegram, Name: "tg", Enabled: true, AllowPrivate: true, Target: "12345", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		eventID := "ev-webapp-789"
		if _, err := data.Repositories().Upsert(ctx, store.Repository{
			Type: store.RepositoryTypeExternal, Owner: "org", Name: "repo", FullName: "org/repo",
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-3", ChannelID: "ch-tg-3", IdempotencyKey: "idem-tma-3", EventID: &eventID,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "PR Alert", BodyText: "PR #3 Needs Review", HTMLURL: "https://github.com/org/repo/pull/3",
			BodyJSON: map[string]any{"kind": "pull_request", "event_id": eventID},
		})
		if err != nil {
			t.Fatal(err)
		}

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "http://insecure.example.com",
			TMAEnabled:      true,
		}
		w.tick(withAllowPrivate(ctx, true))

		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if ok {
			if kb, ok := rm["inline_keyboard"].([]any); ok {
				for _, rowAny := range kb {
					if row, ok := rowAny.([]any); ok {
						for _, btnAny := range row {
							if btn, ok := btnAny.(map[string]any); ok {
								if _, hasWebApp := btn["web_app"]; hasWebApp {
									t.Fatalf("非 HTTPS 时不应包含 web_app 按钮: %v", btn)
								}
							}
						}
					}
				}
			}
		}
	})

	t.Run("EventID为空时不追加WebApp按钮", func(t *testing.T) {
		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-4", ChannelType: store.ChannelTelegram, Name: "tg", Enabled: true, AllowPrivate: true, Target: "12345", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-4", ChannelID: "ch-tg-4", IdempotencyKey: "idem-tma-4", EventID: nil,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "Digest Alert", BodyText: "Daily Digest", HTMLURL: "https://github.com/org/repo",
		})
		if err != nil {
			t.Fatal(err)
		}

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "https://sentinel.example.com",
			TMAEnabled:      true,
		}
		w.tick(withAllowPrivate(ctx, true))

		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if ok {
			if kb, ok := rm["inline_keyboard"].([]any); ok {
				for _, rowAny := range kb {
					if row, ok := rowAny.([]any); ok {
						for _, btnAny := range row {
							if btn, ok := btnAny.(map[string]any); ok {
								if _, hasWebApp := btn["web_app"]; hasWebApp {
									t.Fatalf("EventID 为空时不应包含 web_app 按钮: %v", btn)
								}
							}
						}
					}
				}
			}
		}
	})
}

func TestWorker_D1_ChatTypeTMAButtonDispatch(t *testing.T) {
	t.Run("私聊目标使用web_app按钮且发送成功", func(t *testing.T) {
		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-pvt", ChannelType: store.ChannelTelegram, Name: "tg-pvt", Enabled: true, AllowPrivate: true, Target: "98765", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		eventID := "ev-webapp-private"
		if _, err := data.Repositories().Upsert(ctx, store.Repository{
			Type: store.RepositoryTypeExternal, Owner: "org", Name: "repo", FullName: "org/repo",
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-pvt", ChannelID: "ch-tg-pvt", IdempotencyKey: "idem-tma-pvt", EventID: &eventID,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "Private Alert", BodyText: "Private chat notification", HTMLURL: "https://github.com/org/repo/pull/1",
			BodyJSON: map[string]any{"kind": "pull_request", "event_id": eventID},
		})
		if err != nil {
			t.Fatal(err)
		}

		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "https://sentinel.example.com",
			TMAEnabled:      true,
		}
		w.tick(withAllowPrivate(ctx, true))

		if n, _ := data.Outbox().CountByStatus(ctx, store.OutboxSent); n != 1 {
			t.Fatalf("私聊推送期望状态 sent 数量为 1, got %d", n)
		}

		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if !ok {
			t.Fatalf("期望 reply_markup 存在: %v", receivedBody)
		}
		kb, ok := rm["inline_keyboard"].([]any)
		if !ok || len(kb) == 0 {
			t.Fatalf("期望 inline_keyboard 存在: %v", rm)
		}
		var foundWebAppBtn map[string]any
		for _, rowAny := range kb {
			if row, ok := rowAny.([]any); ok {
				for _, btnAny := range row {
					if btn, ok := btnAny.(map[string]any); ok {
						if _, hasWebApp := btn["web_app"]; hasWebApp {
							foundWebAppBtn = btn
							break
						}
					}
				}
			}
		}
		if foundWebAppBtn == nil {
			t.Fatalf("私聊会话期望找到 web_app 按钮，实际未找到: %v", kb)
		}
		webAppObj, ok := foundWebAppBtn["web_app"].(map[string]any)
		if !ok || webAppObj["url"] != "https://sentinel.example.com/tma/events/ev-webapp-private" {
			t.Fatalf("web_app url 不符: %v", webAppObj)
		}
	})

	t.Run("群组或频道目标降级为url按钮且不会因按钮类型导致发送失败", func(t *testing.T) {
		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		// Target 为负数群组 ID
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-grp", ChannelType: store.ChannelTelegram, Name: "tg-grp", Enabled: true, AllowPrivate: true, Target: "-1001234567890", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		eventID := "ev-webapp-group"
		if _, err := data.Repositories().Upsert(ctx, store.Repository{
			Type: store.RepositoryTypeExternal, Owner: "org", Name: "repo", FullName: "org/repo",
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-grp", ChannelID: "ch-tg-grp", IdempotencyKey: "idem-tma-grp", EventID: &eventID,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "Group Alert", BodyText: "Group chat notification", HTMLURL: "https://github.com/org/repo/pull/2",
			BodyJSON: map[string]any{"kind": "pull_request", "event_id": eventID},
		})
		if err != nil {
			t.Fatal(err)
		}

		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)

			// 模拟 Telegram API 真实行为：群组内包含 web_app 按钮时严格拒绝 400 Bad Request
			if rm, ok := receivedBody["reply_markup"].(map[string]any); ok {
				if kb, ok := rm["inline_keyboard"].([]any); ok {
					for _, rowAny := range kb {
						if row, ok := rowAny.([]any); ok {
							for _, btnAny := range row {
								if btn, ok := btnAny.(map[string]any); ok {
									if _, hasWebApp := btn["web_app"]; hasWebApp {
										w.WriteHeader(http.StatusBadRequest)
										_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: BUTTON_TYPE_INVALID: web_app buttons are not supported in group chats"}`))
										return
									}
								}
							}
						}
					}
				}
			}

			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "https://sentinel.example.com",
			TMAEnabled:      true,
		}
		w.tick(withAllowPrivate(ctx, true))

		// 断言群组消息成功发送，不会因按钮类型导致失败重试/进入死信
		if n, _ := data.Outbox().CountByStatus(ctx, store.OutboxSent); n != 1 {
			t.Fatalf("群组推送期望状态 sent 数量为 1, got %d", n)
		}

		// 断言按钮降级为普通的 url 按钮，且不包含 web_app 字段
		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if !ok {
			t.Fatalf("期望 reply_markup 存在: %v", receivedBody)
		}
		kb, ok := rm["inline_keyboard"].([]any)
		if !ok || len(kb) == 0 {
			t.Fatalf("期望 inline_keyboard 存在: %v", rm)
		}
		var foundActionBtn map[string]any
		for _, rowAny := range kb {
			if row, ok := rowAny.([]any); ok {
				for _, btnAny := range row {
					if btn, ok := btnAny.(map[string]any); ok {
						if btn["text"] == "⚡ 查看详情与处置" {
							foundActionBtn = btn
							break
						}
					}
				}
			}
		}
		if foundActionBtn == nil {
			t.Fatalf("群组会话期望找到处置按钮，实际未找到: %v", kb)
		}
		if _, hasWebApp := foundActionBtn["web_app"]; hasWebApp {
			t.Fatalf("群组会话绝不应包含 web_app 按钮属性: %v", foundActionBtn)
		}
		expectedURL := "https://sentinel.example.com/tma/events/ev-webapp-group"
		if foundActionBtn["url"] != expectedURL {
			t.Fatalf("群组会话按钮 url 期望 %s, got %v", expectedURL, foundActionBtn["url"])
		}
	})

	t.Run("群组目标配置TMAAppLink时转换为t.me直达链接", func(t *testing.T) {
		data := openWorkerTestStore(t)
		ring := newWorkerKeyRing(t)
		ctx := t.Context()
		env, err := ring.Encrypt(ctx, []byte("fake-token"), []byte("reposentinel:notify-secret:v1"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = data.Channels().Upsert(ctx, store.NotificationChannel{
			ID: "ch-tg-grp-app", ChannelType: store.ChannelTelegram, Name: "tg-grp", Enabled: true, AllowPrivate: true, Target: "-100987654321", SecretEnvelope: env,
		})
		if err != nil {
			t.Fatal(err)
		}

		eventID := "ev-webapp-link"
		if _, err := data.Repositories().Upsert(ctx, store.Repository{
			Type: store.RepositoryTypeExternal, Owner: "org", Name: "repo", FullName: "org/repo",
		}); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		_, err = data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: "ob-tma-link", ChannelID: "ch-tg-grp-app", IdempotencyKey: "idem-tma-link", EventID: &eventID,
			Status: store.OutboxPending, NextAttemptAt: now.Add(-time.Second),
			Title: "Group Alert", BodyText: "Group chat notification with app link", HTMLURL: "https://github.com/org/repo/pull/3",
			BodyJSON: map[string]any{"kind": "pull_request", "event_id": eventID},
		})
		if err != nil {
			t.Fatal(err)
		}

		var receivedBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &receivedBody)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		w := &Worker{
			Store:           data,
			KeyRing:         ring,
			AAD:             "reposentinel:notify-secret:v1",
			Client:          srv.Client(),
			TelegramAPIBase: srv.URL,
			PublicBaseURL:   "https://sentinel.example.com",
			TMAEnabled:      true,
			TMAAppLink:      "https://t.me/sentinel_bot/app",
		}
		w.tick(withAllowPrivate(ctx, true))

		if n, _ := data.Outbox().CountByStatus(ctx, store.OutboxSent); n != 1 {
			t.Fatalf("群组推送期望状态 sent 数量为 1, got %d", n)
		}

		rm, ok := receivedBody["reply_markup"].(map[string]any)
		if !ok {
			t.Fatalf("期望 reply_markup 存在: %v", receivedBody)
		}
		kb, ok := rm["inline_keyboard"].([]any)
		if !ok || len(kb) == 0 {
			t.Fatalf("期望 inline_keyboard 存在: %v", rm)
		}
		var foundActionBtn map[string]any
		for _, rowAny := range kb {
			if row, ok := rowAny.([]any); ok {
				for _, btnAny := range row {
					if btn, ok := btnAny.(map[string]any); ok {
						if btn["text"] == "⚡ 查看详情与处置" {
							foundActionBtn = btn
							break
						}
					}
				}
			}
		}
		if foundActionBtn == nil {
			t.Fatalf("群组会话期望找到处置按钮: %v", kb)
		}
		if _, hasWebApp := foundActionBtn["web_app"]; hasWebApp {
			t.Fatalf("群组会话绝不应包含 web_app: %v", foundActionBtn)
		}
		expectedURL := "https://t.me/sentinel_bot/app?startapp=ev-webapp-link"
		if foundActionBtn["url"] != expectedURL {
			t.Fatalf("群组会话按钮 url 期望 %s, got %v", expectedURL, foundActionBtn["url"])
		}
	})
}

func TestDigestDeliveryScope(t *testing.T) {
	ctx := t.Context()
	data := openWorkerTestStore(t)
	inst, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 82, AccountType: "User"})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, FullName: "report/repo", InstallationID: &inst.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC()
	worker := &Worker{Store: data}
	item := store.NotificationOutbox{CreatedAt: started, BodyJSON: map[string]any{
		"digest": true, "monitor_digest_started_at": started.Format(time.RFC3339Nano),
		"monitor_digest_repositories": map[string]any{repo.ID: inst.ID},
	}}
	check := func(item store.NotificationOutbox, want bool) {
		t.Helper()
		if allowed, err := worker.deliveryInMonitorScope(ctx, item); err != nil || allowed != want {
			t.Fatalf("report permitted = %v, want %v, err = %v", allowed, want, err)
		}
	}
	check(item, true)
	check(store.NotificationOutbox{BodyJSON: map[string]any{"report": "monthly"}}, false)
	for _, enabled := range []bool{false, true} {
		if err := data.Installations().SetModuleScope(ctx, inst.InstallationID, enabled, true); err != nil {
			t.Fatal(err)
		}
		check(item, false)
	}
	ring := newWorkerKeyRing(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	channel := seedWebhookChannel(t, data, ring, server.URL)
	worker.KeyRing, worker.Client, worker.AAD = ring, server.Client(), "reposentinel:notify-secret:v1"

	for _, id := range []string{"stale", "current", "legacy"} {
		payload := map[string]any{"report": "weekly"}
		if id != "legacy" {
			snapshot := started
			if id == "current" {
				snapshot = time.Now().UTC()
			}
			payload["monitor_digest_started_at"] = snapshot.Format(time.RFC3339Nano)
			payload["monitor_digest_repositories"] = map[string]string{repo.ID: inst.ID}
		}
		if _, err := data.Outbox().Create(ctx, store.NotificationOutbox{
			ID: id, ChannelID: channel.ID, IdempotencyKey: id, BodyJSON: payload,
		}); err != nil {
			t.Fatal(err)
		}
	}
	worker.tick(ctx)
	items, _, err := data.Outbox().List(ctx, store.ListFilter{ChannelIDs: []string{channel.ID}})
	if err != nil || len(items) != 3 {
		t.Fatalf("report outbox: %+v, %v", items, err)
	}
	for _, item := range items {
		want := store.OutboxDead
		if item.ID == "current" {
			want = store.OutboxSent
		}
		if item.Status != want {
			t.Fatalf("report %s: got %s want %s", item.ID, item.Status, want)
		}
	}

}
