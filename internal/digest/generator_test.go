package digest

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/jev"
	"github.com/Silentely/Repo-Sentinel/internal/rules"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

func openDigestStore(t *testing.T) store.Store {
	t.Helper()
	data, err := store.Open(t.Context(), config.DatabaseConfig{
		Driver: "sqlite",
		URL:    "file:" + filepath.Join(t.TempDir(), "digest.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })
	return data
}

func seedTelegram(t *testing.T, data store.Store) {
	t.Helper()
	_, err := data.Channels().Upsert(t.Context(), store.NotificationChannel{
		ID: ulid.Make().String(), ChannelType: store.ChannelTelegram, Name: "tg",
		Enabled: true, Target: "1", DigestEnabled: true,
		ReceiveDailyDigest: true, ReceiveWeeklyReport: true, ReceiveMonthlyReport: true,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAppendReportFooterZeroTime(t *testing.T) {
	var b strings.Builder
	appendReportFooter(&b, time.Time{})
	if b.Len() != 0 {
		t.Fatalf("零值时间不应输出页脚，got %q", b.String())
	}

	appendReportFooter(&b, time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC))
	if !strings.Contains(b.String(), "2026-09-03 12:00 UTC") {
		t.Fatalf("有效时间应正常输出格式化页脚，got %q", b.String())
	}
}

func TestRunOnceSkipsBeforeLocalSendWindow(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	// 固定 UTC 时区 09:00，当前 08:00 应跳过
	rawTZ, _ := json.Marshal("UTC")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})

	g := &Generator{Store: data}
	now := time.Date(2026, 7, 28, 8, 0, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("窗口前不应发送，got %d", len(items))
	}
}

func TestRunOnceSendsWhenEventsExist(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	rawTZ, _ := json.Marshal("UTC")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})

	// 写入一条近 24h 事件
	_, err := data.Events().Create(t.Context(), store.Event{
		ID: ulid.Make().String(), Source: "test", Kind: store.WorkItemKindIssue, Action: "opened",
		Title: "hello", OccurredAt: time.Now().UTC(), DedupeFingerprint: ulid.Make().String(),
	})
	if err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: data}
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("应发送 1 条摘要，got %d", len(items))
	}

	// 同日再次调用应幂等跳过
	if err := g.RunOnce(t.Context(), now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items2, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items2) != 1 {
		t.Fatalf("同日不应重复发送，got %d", len(items2))
	}
}

// 全局功能关闭后，对应 kind 的存量事件不进入每日摘要。
func TestRunOnceFiltersDisabledFeatureEvents(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	rawTZ, _ := json.Marshal("UTC")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})
	rawOff, _ := json.Marshal(false)
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: store.SettingFeatureActions, ValueJSON: rawOff, UpdatedBy: "test",
	})

	// 仅有 workflow_run 事件：全局 Actions 关闭后应视为无事件、不发送。
	_, err := data.Events().Create(t.Context(), store.Event{
		ID: ulid.Make().String(), Source: "test", Kind: "workflow_run", Action: "completed",
		Title: "质量守卫", WorkflowConclusion: "cancelled", OccurredAt: time.Now().UTC(),
		DedupeFingerprint: ulid.Make().String(),
	})
	if err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: data}
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("全局 Actions 关闭后仅有 workflow 事件不应发摘要，got %d", len(items))
	}
}

func TestRunOnceEmptyDefaultNoSend(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	rawTZ, _ := json.Marshal("UTC")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})
	g := &Generator{Store: data}
	now := time.Date(2026, 7, 28, 9, 10, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("无事件默认不发送，got %d", len(items))
	}
}

// reportGeneratedAt 页脚断言用固定生成时刻，保证测试确定性。
var reportGeneratedAt = time.Date(2026, 8, 8, 9, 5, 0, 0, time.UTC)

func TestBuildDigestBody_WithEvents(t *testing.T) {
	num1 := int64(8)
	num2 := int64(42)
	events := []store.Event{
		{Kind: store.WorkItemKindIssue, Action: "opened", Title: "[BUG] 脚本不停", SubjectNumber: &num1},
		{Kind: store.WorkItemKindPR, Action: "merged", Title: "feat: 新功能", SubjectNumber: &num2},
		{Kind: store.WorkItemKindIssue, Action: "closed", Title: "修复完成"},
		{Kind: store.AlertKindDependabot, Action: "opened", Title: "bump lodash"},
		{Kind: "workflow_run", Action: "completed", Title: "CI"},
	}
	body := buildReportBody("📊 每日摘要 2026-07-30", events, "过去 24 小时", nil, reportGeneratedAt)

	if !strings.Contains(body, "共 5 条事件") {
		t.Errorf("期望包含事件总数，实际: %s", body)
	}
	if !strings.Contains(body, "Issue × 2") {
		t.Errorf("期望 Issue × 2，实际: %s", body)
	}
	if !strings.Contains(body, "PR × 1") {
		t.Errorf("期望 PR × 1，实际: %s", body)
	}
	if !strings.Contains(body, "Dependabot 依赖告警 × 1") {
		t.Errorf("期望 Dependabot 依赖告警 × 1（复用 store.KindDisplayName），实际: %s", body)
	}
	if !strings.Contains(body, "#8") {
		t.Errorf("期望包含 #8，实际: %s", body)
	}
	if !strings.Contains(body, "#42") {
		t.Errorf("期望包含 #42，实际: %s", body)
	}
	if !strings.Contains(body, "[已打开]") {
		t.Errorf("期望预览含中文状态「已打开」，实际: %s", body)
	}
	if !strings.Contains(body, "[已打开] #8") {
		t.Errorf("预览行状态与编号间应有空格，实际: %s", body)
	}
	if !strings.Contains(body, "[已合并]") {
		t.Errorf("期望预览含中文状态「已合并」，实际: %s", body)
	}
	if !strings.Contains(body, "[已关闭]") {
		t.Errorf("期望预览含中文状态「已关闭」，实际: %s", body)
	}
}

func TestBuildDigestBody_Empty(t *testing.T) {
	body := buildReportBody("📊 每日摘要 2026-07-30", nil, "过去 24 小时", nil, reportGeneratedAt)

	if !strings.Contains(body, "无新事件") {
		t.Errorf("期望无事件提示，实际: %s", body)
	}
	if !strings.Contains(body, "⏰ 生成时间：2026-08-08 09:05 UTC") {
		t.Errorf("空报告也应带生成时间页脚，实际: %s", body)
	}
}

func TestBuildDigestBody_ManyEvents(t *testing.T) {
	events := make([]store.Event, 10)
	for i := range events {
		events[i] = store.Event{Kind: store.WorkItemKindIssue, Action: "opened", Title: "test"}
	}
	body := buildReportBody("test", events, "过去 24 小时", nil, reportGeneratedAt)

	if !strings.Contains(body, "共 10 条事件") {
		t.Errorf("期望包含总数，实际: %s", body)
	}
	previewCount := strings.Count(body, "• ")
	if previewCount != 5 {
		t.Errorf("期望 5 条预览，实际: %d", previewCount)
	}
}

func TestBuildDigestBody_SortedByCount(t *testing.T) {
	events := []store.Event{
		{Kind: "workflow_run", Title: "a"},
		{Kind: "workflow_run", Title: "b"},
		{Kind: "workflow_run", Title: "c"},
		{Kind: store.WorkItemKindIssue, Title: "d"},
	}
	body := buildReportBody("test", events, "过去 24 小时", nil, reportGeneratedAt)

	idxWorkflow := strings.Index(body, "Actions")
	idxIssue := strings.Index(body, "Issue")
	if idxWorkflow > idxIssue {
		t.Error("Actions 应排在 Issue 前面")
	}
}

func TestKindEmoji(t *testing.T) {
	cases := []struct {
		kind, want string
	}{
		{store.WorkItemKindIssue, "🐛"},
		{store.WorkItemKindPR, "🔀"},
		{store.AlertKindDependabot, "📦"},
		{store.AlertKindCodeScanning, "🔎"},
		{store.AlertKindSecretScanning, "🔑"},
		{"workflow_run", "⚙️"},
		{"unknown", "📋"},
	}
	for _, tc := range cases {
		if got := rules.KindEmoji(tc.kind); got != tc.want {
			t.Errorf("kind=%q: 期望 %s，实际 %s", tc.kind, tc.want, got)
		}
	}
}

// TestKindDisplayName 已由 internal/store/domain_test.go 守护（digest 直接复用
// store.KindDisplayName，不再维护本地副本，避免两处映射漂移）。

func TestRunOnce渠道关闭汇总时不投递(t *testing.T) {
	data := openDigestStore(t)
	// 渠道关闭每日汇总。
	_, err := data.Channels().Upsert(t.Context(), store.NotificationChannel{
		ID: ulid.Make().String(), ChannelType: store.ChannelTelegram, Name: "tg",
		Enabled: true, Target: "1", DigestEnabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	rawTZ, _ := json.Marshal("UTC")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})
	_, err = data.Events().Create(t.Context(), store.Event{
		ID: ulid.Make().String(), Source: "test", Kind: store.WorkItemKindIssue, Action: "opened",
		Title: "hello", OccurredAt: time.Now().UTC(), DedupeFingerprint: ulid.Make().String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	g := &Generator{Store: data}
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("digest_enabled=false 的渠道不应收到汇总，got %d", len(items))
	}
	// 发送日期仍应落账，避免之后开启订阅时当日补发。
	if _, err := data.Settings().Get(t.Context(), settingLastDigest); err != nil {
		t.Fatalf("last_sent_date 应已落账: %v", err)
	}
}

// aiStub 返回指向桩服务器的 AI 客户端，reply 为完整 HTTP 响应体。
func aiStub(t *testing.T, reply string) *ai.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return &ai.Client{BaseURL: srv.URL, APIKey: "sk-test", Enabled: true, DigestEnabled: true, TriageEnabled: true}
}

// seedDigestChannel 建一个启用每日汇总的渠道；ignoreBots 控制机器人免打扰开关。
func seedDigestChannel(t *testing.T, data store.Store, id string, ignoreBots bool) {
	t.Helper()
	_, err := data.Channels().Upsert(t.Context(), store.NotificationChannel{
		ID: id, ChannelType: store.ChannelTelegram, Name: id,
		Enabled: true, Target: "1", DigestEnabled: true, IgnoreBots: ignoreBots,
		ReceiveDailyDigest: true, ReceiveWeeklyReport: true, ReceiveMonthlyReport: true,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// 机器人免打扰渠道的报告正文必须剔除机器人 Issue/PR 动态，未开启的渠道保持完整。
func TestRunOnceDigestHonorsIgnoreBots(t *testing.T) {
	data := openDigestStore(t)
	seedDigestChannel(t, data, "ch-ignore", true)
	seedDigestChannel(t, data, "ch-keep", false)
	seedUTCSettings(t, data)

	repo, err := data.Repositories().Upsert(t.Context(), store.Repository{
		Type: store.RepositoryTypeExternal, FullName: "example/digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	repoID := repo.ID
	for _, ev := range []store.Event{
		{ID: ulid.Make().String(), Source: "test", Kind: store.WorkItemKindPR, Action: "opened",
			Title: "bot-bump", RepositoryID: &repoID, SenderIsBot: true,
			OccurredAt: time.Now().UTC(), DedupeFingerprint: ulid.Make().String()},
		{ID: ulid.Make().String(), Source: "test", Kind: store.WorkItemKindIssue, Action: "opened",
			Title: "human-fix", RepositoryID: &repoID, SenderIsBot: false,
			OccurredAt: time.Now().UTC(), DedupeFingerprint: ulid.Make().String()},
	} {
		if _, err := data.Events().Create(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}

	g := &Generator{Store: data}
	if err := g.RunOnce(t.Context(), time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		scope, ok := item.BodyJSON["monitor_digest_repositories"].(map[string]any)
		if !ok || len(scope) != 1 || scope[repoID] != "" {
			t.Fatalf("report scope missing: %+v", item.BodyJSON)
		}
	}
	byChannel := map[string]store.NotificationOutbox{}
	for _, it := range items {
		byChannel[it.ChannelID] = it
	}
	if len(byChannel) != 2 {
		t.Fatalf("两个渠道都应收到报告，got %d", len(byChannel))
	}
	if body := byChannel["ch-ignore"].BodyText; strings.Contains(body, "bot-bump") {
		t.Errorf("开启免打扰的渠道正文不应包含机器人动态，got %q", body)
	} else if !strings.Contains(body, "human-fix") {
		t.Errorf("开启免打扰的渠道仍应包含真人动态，got %q", body)
	}
	if body := byChannel["ch-keep"].BodyText; !strings.Contains(body, "bot-bump") || !strings.Contains(body, "human-fix") {
		t.Errorf("未开启免打扰的渠道正文应完整，got %q", body)
	}
	// count 按渠道各自的有效事件数记账。
	if got, _ := byChannel["ch-ignore"].BodyJSON["count"].(float64); got != 1 {
		t.Errorf("免打扰渠道 count 应为 1，got %v", byChannel["ch-ignore"].BodyJSON["count"])
	}
	if got, _ := byChannel["ch-keep"].BodyJSON["count"].(float64); got != 2 {
		t.Errorf("完整渠道 count 应为 2，got %v", byChannel["ch-keep"].BodyJSON["count"])
	}
}

// 报告内容全部为机器人动态时，开启免打扰的渠道不应收到空报告（未开启的照常收到）。
func TestRunOnceDigestSkipsAllBotReport(t *testing.T) {
	data := openDigestStore(t)
	seedDigestChannel(t, data, "ch-ignore", true)
	seedDigestChannel(t, data, "ch-keep", false)
	seedUTCSettings(t, data)

	repo, err := data.Repositories().Upsert(t.Context(), store.Repository{
		Type: store.RepositoryTypeExternal, FullName: "example/digest",
	})
	if err != nil {
		t.Fatal(err)
	}
	repoID := repo.ID
	if _, err := data.Events().Create(t.Context(), store.Event{
		ID: ulid.Make().String(), Source: "test", Kind: store.WorkItemKindPR, Action: "opened",
		Title: "bot-only", RepositoryID: &repoID, SenderIsBot: true,
		OccurredAt: time.Now().UTC(), DedupeFingerprint: ulid.Make().String(),
	}); err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: data}
	if err := g.RunOnce(t.Context(), time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ChannelID != "ch-keep" {
		t.Fatalf("仅未开启免打扰的渠道应收到全机器人报告，got %+v", items)
	}
}

func seedUTCSettings(t *testing.T, data store.Store) {
	t.Helper()
	rawTZ, _ := json.Marshal("UTC")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})
}

func createIssueEvent(t *testing.T, data store.Store, title string) {
	t.Helper()
	_, err := data.Events().Create(t.Context(), store.Event{
		ID: ulid.Make().String(), Source: "test", Kind: store.WorkItemKindIssue, Action: "opened",
		Title: title, OccurredAt: time.Now().UTC(), DedupeFingerprint: ulid.Make().String(),
	})
	if err != nil {
		t.Fatal(err)
	}
}

// AI 摘要成功时正文替换为 AI 总结，且 BodyJSON 标记 ai=true。
func TestRunOnceAISummary(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "hello")

	g := &Generator{Store: data, AI: aiStub(t, `{"choices":[{"message":{"content":"今日共 1 条事件：- 新 Issue hello"}}]}`)}
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("应发送 1 条摘要，got %d", len(items))
	}
	if !strings.Contains(items[0].BodyText, "今日共 1 条事件") {
		t.Fatalf("正文应为 AI 总结，实际: %s", items[0].BodyText)
	}
	if items[0].BodyJSON["ai"] != true {
		t.Fatalf("BodyJSON.ai 应为 true，实际: %v", items[0].BodyJSON["ai"])
	}
}

// AI 失败时回退模板正文，BodyJSON 标记 ai=false。
func TestRunOnceAIFallback(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "hello")

	g := &Generator{Store: data, AI: aiStub(t, `internal error`)}
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("应发送 1 条摘要，got %d", len(items))
	}
	if !strings.Contains(items[0].BodyText, "共 1 条事件") {
		t.Fatalf("AI 失败应回退模板，实际: %s", items[0].BodyText)
	}
	if items[0].BodyJSON["ai"] != false {
		t.Fatalf("BodyJSON.ai 应为 false，实际: %v", items[0].BodyJSON["ai"])
	}
}

// AI 输出含 HTML 特殊字符时必须被转义，避免破坏 Telegram HTML 解析。
func TestRunOnceAIEscapesHTML(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "hello")

	g := &Generator{Store: data, AI: aiStub(t, `{"choices":[{"message":{"content":"<b>bold</b> & <i>italic</i>"}}]}`)}
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("应发送 1 条摘要，got %d", len(items))
	}
	if strings.Contains(items[0].BodyText, "<b>bold</b>") {
		t.Fatalf("AI 输出必须转义，实际: %s", items[0].BodyText)
	}
	if !strings.Contains(items[0].BodyText, "&lt;b&gt;bold&lt;/b&gt;") {
		t.Fatalf("期望转义后的 HTML，实际: %s", items[0].BodyText)
	}
}

// 周报：周一发送、幂等、AI 回退。
func TestRunWeekly(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "weekly item")
	rawOn, _ := json.Marshal(true)
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingWeeklyEnabled, ValueJSON: rawOn, UpdatedBy: "test",
	})

	g := &Generator{Store: data, AI: aiStub(t, `{"choices":[{"message":{"content":"本周共 1 条事件：- weekly item"}}]}`)}
	// 2026-07-27 是周一。
	now := time.Date(2026, 7, 27, 9, 15, 0, 0, time.UTC)
	if err := g.RunWeekly(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("周一应发送周报，got %d", len(items))
	}
	if !strings.HasPrefix(items[0].IdempotencyKey, "report|weekly|") {
		t.Fatalf("幂等键前缀应为 report|weekly，实际: %s", items[0].IdempotencyKey)
	}
	if !strings.Contains(items[0].BodyText, "本周共 1 条事件") {
		t.Fatalf("正文应为 AI 总结，实际: %s", items[0].BodyText)
	}

	// 同日再次调用幂等跳过。
	if err := g.RunWeekly(t.Context(), now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items2, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items2) != 1 {
		t.Fatalf("同日不应重复发送周报，got %d", len(items2))
	}
}

// 周报：非发送日不发送；未启用不发送。
func TestRunWeeklySkips(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "weekly item")
	rawOn, _ := json.Marshal(true)
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingWeeklyEnabled, ValueJSON: rawOn, UpdatedBy: "test",
	})

	g := &Generator{Store: data}
	// 2026-07-28 是周二，不应发送。
	now := time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC)
	if err := g.RunWeekly(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("非发送日不应发送周报，got %d", len(items))
	}

	// 未启用时同样不发送。
	rawOff, _ := json.Marshal(false)
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingWeeklyEnabled, ValueJSON: rawOff, UpdatedBy: "test",
	})
	monday := time.Date(2026, 7, 27, 9, 15, 0, 0, time.UTC)
	if err := g.RunWeekly(t.Context(), monday); err != nil {
		t.Fatal(err)
	}
	items2, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items2) != 0 {
		t.Fatalf("未启用时不应发送周报，got %d", len(items2))
	}
}

// 月报：每月 1 日发送且幂等。
func TestRunMonthly(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "monthly item")
	rawOn, _ := json.Marshal(true)
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingMonthlyEnabled, ValueJSON: rawOn, UpdatedBy: "test",
	})

	g := &Generator{Store: data}
	// 2026-08-01 是每月发送日。
	now := time.Date(2026, 8, 1, 9, 15, 0, 0, time.UTC)
	if err := g.RunMonthly(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("每月 1 日应发送月报，got %d", len(items))
	}
	if !strings.HasPrefix(items[0].IdempotencyKey, "report|monthly|") {
		t.Fatalf("幂等键前缀应为 report|monthly，实际: %s", items[0].IdempotencyKey)
	}

	if err := g.RunMonthly(t.Context(), now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	items2, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items2) != 1 {
		t.Fatalf("同月不应重复发送月报，got %d", len(items2))
	}
}

// 月报：非发送日不发送。
func TestRunMonthlySkipsWrongDay(t *testing.T) {
	data := openDigestStore(t)
	seedTelegram(t, data)
	seedUTCSettings(t, data)
	createIssueEvent(t, data, "monthly item")
	rawOn, _ := json.Marshal(true)
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingMonthlyEnabled, ValueJSON: rawOn, UpdatedBy: "test",
	})

	g := &Generator{Store: data}
	now := time.Date(2026, 8, 2, 9, 15, 0, 0, time.UTC)
	if err := g.RunMonthly(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	items, _, err := data.Outbox().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("非发送日不应发送月报，got %d", len(items))
	}
}

// 周报自定义发送日解析。
func TestParseWeekday(t *testing.T) {
	cases := []struct {
		in   string
		want time.Weekday
		ok   bool
	}{
		{"monday", time.Monday, true},
		{"sunday", time.Sunday, true},
		{"friday", time.Friday, true},
		{"MONDAY", 0, false}, // 调用方已统一转小写
		{"funday", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseWeekday(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("parseWeekday(%q) = (%v,%v), want (%v,%v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// buildReportBody 时段文案参数化。
func TestBuildReportBody_PeriodLabel(t *testing.T) {
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "t", SubjectNumber: &num}}
	body := buildReportBody("📊 每周报告", events, "过去 7 天", nil, reportGeneratedAt)
	if !strings.Contains(body, "过去 7 天共 1 条事件") {
		t.Errorf("期望时段文案参数化，实际: %s", body)
	}
	if !strings.Contains(body, "⏰ 生成时间：2026-08-08 09:05 UTC") {
		t.Errorf("非空报告应带生成时间页脚，实际: %s", body)
	}
}

// buildReportBody 预览行必须转义用户输入标题：ParseMode=HTML 下 <、& 会破坏消息或注入。
func TestBuildReportBody_EscapesEventTitle(t *testing.T) {
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: `修复 <b>加粗</b> & "引号" 问题`}}
	body := buildReportBody("📊 每日摘要 2026-08-07", events, "过去 24 小时", nil, reportGeneratedAt)
	if strings.Contains(body, "<b>加粗</b>") {
		t.Fatalf("标题不应原样输出 HTML，实际: %s", body)
	}
	if !strings.Contains(body, "&lt;b&gt;加粗&lt;/b&gt; &amp;") {
		t.Fatalf("标题应按 HTML 转义，实际: %s", body)
	}
}

// buildReportBody 空事件文案应带上周期，避免日/周/月报共用含糊的「期间」。
func TestBuildReportBody_EmptyUsesPeriod(t *testing.T) {
	body := buildReportBody("📊 每月报告 2026-08", nil, "过去 30 天", nil, reportGeneratedAt)
	if !strings.Contains(body, "📭 过去 30 天无新事件") {
		t.Fatalf("空事件文案应包含周期，实际: %s", body)
	}
}

// buildReportBody 预览行带仓库名：多仓用户靠 full_name 区分事件归属；
// 无 RepositoryID 的事件保持原格式（不带仓库前缀）。
func TestBuildReportBody_ShowsRepoName(t *testing.T) {
	repoID := "repo-1"
	num := int64(42)
	events := []store.Event{
		{Kind: store.WorkItemKindIssue, Action: "opened", Title: "修复登录 Bug", SubjectNumber: &num, RepositoryID: &repoID},
		{Kind: store.WorkItemKindIssue, Action: "closed", Title: "无仓库事件"},
	}
	body := buildReportBody("📊 每日摘要 2026-08-08", events, "过去 24 小时", map[string]string{"repo-1": "acme/demo"}, reportGeneratedAt)
	if !strings.Contains(body, "acme/demo#42 修复登录 Bug") {
		t.Fatalf("预览行应带仓库名 acme/demo#42，实际: %s", body)
	}
	if !strings.Contains(body, "• [已关闭] 无仓库事件") {
		t.Fatalf("无仓库事件应保持原格式（不带仓库前缀），实际: %s", body)
	}
}

// TestBuildReportBody_ReleaseRepoFallback 验证 star 追踪的 release 事件（无 RepositoryID）
// 经 PayloadSummary 回退补仓库名，与 AI 总结输入同源修复。
func TestBuildReportBody_ReleaseRepoFallback(t *testing.T) {
	num := int64(369624730)
	events := []store.Event{
		{Kind: store.ReleaseKind, Action: "published", Title: "v0.4.24 - xAI SuperGrok plan_type hotfix",
			SubjectNumber: &num,
			PayloadSummary: map[string]any{
				"tag_name": "v0.4.24", "repository": "kittors/CliRelay",
			}},
	}
	body := buildReportBody("📊 每日摘要 2026-08-08", events, "过去 24 小时", nil, reportGeneratedAt)
	if !strings.Contains(body, "kittors/CliRelay#369624730") {
		t.Fatalf("release 预览行应回退补仓库名，实际: %s", body)
	}
}

// TestBuildReportBody_StarTitleDedup 验证 star/watch 事件标题即仓库名时不再重复前缀，
// 避免「Silentely/eSIM-Tools（Silentely/eSIM-Tools）」式噪声行。
func TestBuildReportBody_StarTitleDedup(t *testing.T) {
	repoID := "repo-1"
	events := []store.Event{
		{Kind: store.StarKind, Action: "created", Title: "acme/demo", RepositoryID: &repoID},
	}
	body := buildReportBody("📊 每日摘要 2026-08-08", events, "过去 24 小时", map[string]string{"repo-1": "acme/demo"}, reportGeneratedAt)
	if !strings.Contains(body, "• [已收藏] acme/demo") {
		t.Fatalf("预览行应为「已收藏」+ 仓库名（不重复），实际: %s", body)
	}
	if strings.Count(body, "acme/demo") != 1 {
		t.Fatalf("仓库名应只出现一次，实际: %s", body)
	}
}

// 非法时区应回退 UTC 而非报错，且窗口判定不受影响。
func TestSendWindowInvalidTimezoneFallsBackToUTC(t *testing.T) {
	data := openDigestStore(t)
	rawTZ, _ := json.Marshal("Mars/Olympus")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingTimezone, ValueJSON: rawTZ, UpdatedBy: "test",
	})
	rawTime, _ := json.Marshal("09:00")
	_, _ = data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: ulid.Make().String(), Key: settingLocalTime, ValueJSON: rawTime, UpdatedBy: "test",
	})
	g := &Generator{Store: data}
	loc, ok := g.sendWindow(t.Context(), time.Date(2026, 7, 28, 9, 15, 0, 0, time.UTC))
	if !ok {
		t.Fatal("09:15 应在 09:00 发送窗口内")
	}
	if loc != time.UTC {
		t.Fatalf("非法时区应回退 UTC，实际: %v", loc)
	}
	// 窗口为发送时刻起一小时 [09:00, 10:00)：09:30 仍在窗口内，10:30 超出。
	if _, ok := g.sendWindow(t.Context(), time.Date(2026, 7, 28, 9, 30, 0, 0, time.UTC)); !ok {
		t.Fatal("09:30 应在发送窗口内")
	}
	if _, ok := g.sendWindow(t.Context(), time.Date(2026, 7, 28, 10, 30, 0, 0, time.UTC)); ok {
		t.Fatal("10:30 超出发送窗口")
	}
}

// newTestSlog 返回写入内存缓冲的 DEBUG 级 slog 记录器，供 AI 参与度日志断言。
func newTestSlog(t *testing.T) (*bytes.Buffer, *slog.Logger) {
	t.Helper()
	var buf bytes.Buffer
	lv := new(slog.LevelVar)
	lv.Set(slog.LevelDebug)
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: lv}))
	return &buf, logger
}

// reportBody 日志：AI 启用且总结成功 → digest ai used，正文为 AI 总结。
func TestReportBodyLogsAIUsed(t *testing.T) {
	buf, logger := newTestSlog(t)
	g := &Generator{Logger: logger, AI: aiStub(t, `{"choices":[{"message":{"content":"今日共 1 条事件：- 新 Issue hello"}}]}`)}
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "hello", SubjectNumber: &num}}
	body, aiUsed := g.reportBody(t.Context(), "📊 每日摘要 2026-08-06", events, "过去 24 小时", reportGeneratedAt)
	if !aiUsed {
		t.Fatal("AI 总结成功应标记参与")
	}
	if !strings.Contains(body, "今日共 1 条事件") {
		t.Fatalf("期望 AI 总结正文，实际: %s", body)
	}
	if !strings.Contains(buf.String(), `msg="digest ai used"`) {
		t.Fatalf("期望 digest ai used 日志，实际: %s", buf.String())
	}
}

// reportBody 日志：AI 调用失败 → digest ai fallback（reason=ai_error），正文回退模板。
func TestReportBodyLogsAIFallback(t *testing.T) {
	buf, logger := newTestSlog(t)
	g := &Generator{Logger: logger, AI: aiStub(t, `not-json`)}
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "hello", SubjectNumber: &num}}
	body, aiUsed := g.reportBody(t.Context(), "📊 每日摘要 2026-08-06", events, "过去 24 小时", reportGeneratedAt)
	if aiUsed {
		t.Fatal("AI 失败不应标记参与")
	}
	if !strings.Contains(body, "共 1 条事件") {
		t.Fatalf("期望回退模板正文，实际: %s", body)
	}
	out := buf.String()
	if !strings.Contains(out, `msg="digest ai fallback"`) || !strings.Contains(out, "reason=ai_error") {
		t.Fatalf("期望 digest ai fallback 日志，实际: %s", out)
	}
}

// reportBody 日志：AI 未启用 → digest ai skipped（reason=ai_not_enabled）。
func TestReportBodyLogsAISkipped(t *testing.T) {
	buf, logger := newTestSlog(t)
	g := &Generator{Logger: logger}
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "hello", SubjectNumber: &num}}
	_, aiUsed := g.reportBody(t.Context(), "📊 每日摘要 2026-08-06", events, "过去 24 小时", reportGeneratedAt)
	if aiUsed {
		t.Fatal("AI 未启用不应标记参与")
	}
	out := buf.String()
	if !strings.Contains(out, `msg="digest ai skipped"`) || !strings.Contains(out, "reason=ai_not_enabled") {
		t.Fatalf("期望 digest ai skipped 日志，实际: %s", out)
	}
}

// reportBody 质量护栏：AI 输出过短 → digest ai fallback（reason=low_quality），正文回退模板。
func TestReportBodyLogsLowQuality(t *testing.T) {
	buf, logger := newTestSlog(t)
	g := &Generator{Logger: logger, AI: aiStub(t, `{"choices":[{"message":{"content":"一切正常"}}]}`)}
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "hello", SubjectNumber: &num}}
	body, aiUsed := g.reportBody(t.Context(), "📊 每日摘要 2026-08-06", events, "过去 24 小时", reportGeneratedAt)
	if aiUsed {
		t.Fatal("低质输出不应标记参与")
	}
	if !strings.Contains(body, "共 1 条事件") {
		t.Fatalf("期望回退模板正文，实际: %s", body)
	}
	out := buf.String()
	if !strings.Contains(out, `msg="digest ai fallback"`) || !strings.Contains(out, "reason=low_quality") {
		t.Fatalf("期望 low_quality 回退日志，实际: %s", out)
	}
}

// reportBody 质量护栏：AI 输出复读模板预览头（「最近活动：」）→ 低质回退。
func TestReportBodyLogsLowQualityTemplateEcho(t *testing.T) {
	buf, logger := newTestSlog(t)
	g := &Generator{Logger: logger, AI: aiStub(t, `{"choices":[{"message":{"content":"共 1 条事件\n最近活动：\n• [已打开] hello"}}]}`)}
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "hello", SubjectNumber: &num}}
	_, aiUsed := g.reportBody(t.Context(), "📊 每日摘要 2026-08-06", events, "过去 24 小时", reportGeneratedAt)
	if aiUsed {
		t.Fatal("复读模板的输出不应标记参与")
	}
	out := buf.String()
	if !strings.Contains(out, "reason=low_quality") {
		t.Fatalf("期望 low_quality 回退日志，实际: %s", out)
	}
}

// reportBody 与 ai 层日志携带同一 req_id：参与度日志与调用日志可按单次决策串联。
func TestReportBodyReqIDConsistent(t *testing.T) {
	buf, logger := newTestSlog(t)
	aiClient := aiStub(t, `{"choices":[{"message":{"content":"今日共 1 条事件：- 新 Issue hello，问题已定位正在修复"}}]}`)
	// 同一 Logger 注入 AI 客户端，使参与度日志与 ai 层调用日志写入同一缓冲。
	aiClient.Logger = logger
	g := &Generator{Logger: logger, AI: aiClient}
	num := int64(1)
	events := []store.Event{{Kind: store.WorkItemKindIssue, Action: "opened", Title: "hello", SubjectNumber: &num}}
	if _, aiUsed := g.reportBody(t.Context(), "📊 每日摘要 2026-08-06", events, "过去 24 小时", reportGeneratedAt); !aiUsed {
		t.Fatal("AI 总结成功应标记参与")
	}
	re := regexp.MustCompile(`req_id=([0-9a-f]+)`)
	ids := re.FindAllStringSubmatch(buf.String(), -1)
	if len(ids) < 2 {
		t.Fatalf("期望 digest 与 ai 层日志均携带 req_id，实际: %s", buf.String())
	}
	if ids[0][1] != ids[1][1] {
		t.Fatalf("digest 与 ai 层 req_id 应一致，实际: %s", buf.String())
	}
}

func TestBuildReportBody_EscapesRepoPrefixAndTitle(t *testing.T) {
	repoID := "repo-1"
	num := int64(10)
	events := []store.Event{
		{
			Kind:          store.WorkItemKindIssue,
			Action:        "opened",
			Title:         "Crash <script>alert(1)</script> & bug",
			SubjectNumber: &num,
			RepositoryID:  &repoID,
		},
	}
	body := buildReportBody("每日摘要 <2026-08-08> & more", events, "过去 24 小时", map[string]string{"repo-1": "org/repo<test>&demo"}, reportGeneratedAt)
	if !strings.Contains(body, "org/repo&lt;test&gt;&amp;demo#10") {
		t.Fatalf("repoPrefix 必须完成 HTML 转义，got: %s", body)
	}
	if !strings.Contains(body, "Crash &lt;script&gt;alert(1)&lt;/script&gt; &amp; bug") {
		t.Fatalf("event.Title 必须完成 HTML 转义，got: %s", body)
	}
	if !strings.Contains(body, "<b>每日摘要 &lt;2026-08-08&gt; &amp; more</b>") {
		t.Fatalf("title 必须完成 HTML 转义，got: %s", body)
	}
}

func TestPeriodicReportGranularSubscriptions(t *testing.T) {
	ctx := t.Context()
	data := openDigestStore(t)

	// Channel 1: Daily only
	ch1, err := data.Channels().Upsert(ctx, store.NotificationChannel{
		ID:                   ulid.Make().String(),
		ChannelType:          store.ChannelTelegram,
		Name:                 "daily-only",
		Enabled:              true,
		Target:               "1",
		DigestEnabled:        true,
		ReceiveDailyDigest:   true,
		ReceiveWeeklyReport:  false,
		ReceiveMonthlyReport: false,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Channel 2: Weekly only
	ch2, err := data.Channels().Upsert(ctx, store.NotificationChannel{
		ID:                   ulid.Make().String(),
		ChannelType:          store.ChannelTelegram,
		Name:                 "weekly-only",
		Enabled:              true,
		Target:               "2",
		DigestEnabled:        true,
		ReceiveDailyDigest:   false,
		ReceiveWeeklyReport:  true,
		ReceiveMonthlyReport: false,
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 8, 3, 9, 15, 0, 0, time.UTC) // Monday
	if _, err := data.Events().Create(ctx, store.Event{
		ID:                ulid.Make().String(),
		Source:            "github",
		Kind:              store.WorkItemKindIssue,
		Action:            "opened",
		Title:             "Issue 1",
		OccurredAt:        now.Add(-2 * time.Hour),
		DedupeFingerprint: "fp-1",
		CreatedAt:         now.Add(-2 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: data}
	// Run daily digest
	if err := g.RunOnce(ctx, now); err != nil {
		t.Fatal(err)
	}

	outbox, _, err := data.Outbox().List(ctx, store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 || outbox[0].ChannelID != ch1.ID {
		t.Fatalf("expected 1 daily outbox for ch1, got %d items", len(outbox))
	}

	// Enable weekly in settings
	if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: settingWeeklyEnabled, ValueJSON: json.RawMessage("true")}); err != nil {
		t.Fatal(err)
	}
	if err := g.RunWeekly(ctx, now); err != nil {
		t.Fatal(err)
	}

	outbox, _, err = data.Outbox().List(ctx, store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	// Total 2 outbox entries: 1 daily (ch1), 1 weekly (ch2)
	if len(outbox) != 2 {
		t.Fatalf("expected 2 outbox items total, got %d", len(outbox))
	}
	foundWeeklyCh2 := false
	for _, item := range outbox {
		if item.ChannelID == ch2.ID && strings.Contains(item.Title, "每周报告") {
			foundWeeklyCh2 = true
		}
	}
	if !foundWeeklyCh2 {
		t.Fatalf("expected weekly outbox for ch2")
	}
}

func TestBuildReportBody_TopActiveRepos(t *testing.T) {
	repo1ID := "repo_1"
	repo2ID := "repo_2"
	names := map[string]string{
		repo1ID: "owner/heavy-repo",
		repo2ID: "owner/light-repo",
	}

	events := []store.Event{
		{Kind: store.WorkItemKindPR, Title: "PR 1", RepositoryID: &repo1ID},
		{Kind: store.WorkItemKindPR, Title: "PR 2", RepositoryID: &repo1ID},
		{Kind: store.WorkItemKindPR, Title: "PR 3", RepositoryID: &repo1ID},
		{Kind: store.WorkItemKindIssue, Title: "Issue 1", RepositoryID: &repo2ID},
	}

	body := buildReportBody("每日摘要", events, "过去 24 小时", names, reportGeneratedAt)
	if !strings.Contains(body, "🔥 活跃仓库：owner/heavy-repo (3) · owner/light-repo (1)") {
		t.Fatalf("多仓摘要应渲染活跃仓库排行，实际:\n%s", body)
	}
}

func TestEnrichEventStates(t *testing.T) {
	data := openDigestStore(t)
	repoID := "repo-test-1"
	_, err := data.Repositories().Upsert(t.Context(), store.Repository{
		ID: repoID, Owner: "Silentely", Name: "demo", FullName: "Silentely/demo",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 在 SecurityAlerts 表中写入一个已修复的告警 #10
	_, _, err = data.SecurityAlerts().UpsertIfNewer(t.Context(), store.SecurityAlert{
		RepositoryID: repoID, AlertKind: store.AlertKindDependabot, AlertNumber: 10,
		State: "fixed", Severity: "high",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. 在 WorkItems 表中写入一个已关闭的 Issue #5
	_, _, err = data.WorkItems().UpsertIfNewer(t.Context(), store.WorkItem{
		RepositoryID: repoID, Kind: store.WorkItemKindIssue, Number: 5,
		State: "closed", Title: "bug 5",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: data}

	n10, n5, n20 := int64(10), int64(5), int64(20)
	events := []store.Event{
		// 事件 1：数据库中该告警已修复，但事件中是 created
		{Kind: store.AlertKindDependabot, RepositoryID: &repoID, SubjectNumber: &n10, Action: "created", Severity: "high"},
		// 事件 2：数据库中该 issue 已关闭，但事件中是 opened
		{Kind: store.WorkItemKindIssue, RepositoryID: &repoID, SubjectNumber: &n5, Action: "opened", Title: "bug 5"},
		// 事件 3 & 4：同批次内先 created 后 fixed
		{Kind: store.AlertKindDependabot, RepositoryID: &repoID, SubjectNumber: &n20, Action: "created", Severity: "high"},
		{Kind: store.AlertKindDependabot, RepositoryID: &repoID, SubjectNumber: &n20, Action: "fixed", Severity: "high"},
	}

	enriched := g.enrichEventStates(t.Context(), events)

	if enriched[0].Action != "fixed" {
		t.Fatalf("事件 1 应根据数据库最新状态富集为 fixed，实际: %s", enriched[0].Action)
	}
	if enriched[1].Action != "closed" {
		t.Fatalf("事件 2 应根据数据库最新状态富集为 closed，实际: %s", enriched[1].Action)
	}
	if enriched[2].Action != "fixed" {
		t.Fatalf("事件 3 应根据同批次内的修复事件收敛为 fixed，实际: %s", enriched[2].Action)
	}
}

func TestCollectJevSummary_ActiveAndReportBody(t *testing.T) {
	ctx := t.Context()
	data := openDigestStore(t)
	seedTelegram(t, data)

	now := time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)

	// 1. 种子仓库
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		ID:       "repo-jev-1",
		FullName: "acme/jev-demo",
		Owner:    "acme",
		Name:     "jev-demo",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}

	// 2. 写入一条 Jev 降噪审计日志 (时段内)
	metaJSON, _ := json.Marshal(map[string]any{
		"event_id": "ev-suppressed-1",
		"repo":     repo.FullName,
		"title":    "Dependabot: bump actions/checkout",
		"plane":    "notification",
		"mode":     "active",
		"reason":   "jev_noise",
	})
	_, err = data.Audits().Append(ctx, store.AuditLog{
		ID:           ulid.Make().String(),
		Action:       "jev.notification.suppressed",
		ActorType:    "system",
		ActorID:      "jev",
		TargetType:   "event",
		TargetID:     "ev-suppressed-1",
		MetadataJSON: metaJSON,
		CreatedAt:    now.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("append audit: %v", err)
	}

	// 3. 写入一条 Jev 门控跳过的 PR
	prNum := int64(103)
	wi, _, err := data.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID:           "wi-pr-103",
		RepositoryID: repo.ID,
		Kind:         store.WorkItemKindPR,
		Number:       int(prNum),
		Title:        "docs: update architecture guide",
		State:        "open",
	}, nil)
	if err != nil {
		t.Fatalf("upsert work item: %v", err)
	}
	reviewJSON, _ := json.Marshal(ai.CodeReviewResult{
		ReviewStatus:  "skipped",
		SkipReason:    "jev_documentation_only",
		DecisionModel: "jev",
		Score:         100,
	})
	_, err = data.Settings().Upsert(ctx, store.SystemSetting{
		ID:        ulid.Make().String(),
		Key:       "ai.pr_review." + wi.ID,
		ValueJSON: reviewJSON,
		UpdatedBy: "system",
	})
	if err != nil {
		t.Fatalf("upsert pr review setting: %v", err)
	}

	// 4. PR 事件
	events := []store.Event{
		{
			ID:            "ev-pr-103",
			Kind:          store.WorkItemKindPR,
			Action:        "opened",
			RepositoryID:  &repo.ID,
			SubjectNumber: &prNum,
			Title:         "docs: update architecture guide",
			OccurredAt:    now.Add(-1 * time.Hour),
		},
	}

	// 5. 初始化 JevRuntime (Active 模式)
	jevCfg := config.JevConfig{
		Enabled:            true,
		Mode:               "active",
		Model:              "jev-1.14.0",
		NoiseFilterEnabled: true,
		CascadeGateEnabled: true,
	}
	rt := jev.RuntimeFromEnv(jevCfg)
	jev.GlobalMetrics().RecordCall("notification")
	jev.GlobalMetrics().RecordSuccess("notification")

	g := &Generator{
		Store:      data,
		JevRuntime: rt,
	}

	// 6. 验证 collectJevSummary
	names := map[string]string{repo.ID: repo.FullName}
	sum := g.collectJevSummary(ctx, since, events, names)
	if sum == nil {
		t.Fatal("collectJevSummary 应返回有效摘要")
	}
	if sum.Mode != "active" {
		t.Fatalf("期望 active 模式，实际: %s", sum.Mode)
	}
	if sum.PeriodSuppressed != 1 {
		t.Fatalf("期望拦截 1 条通知，实际: %d", sum.PeriodSuppressed)
	}
	if len(sum.SuppressedItems) != 1 || !strings.Contains(sum.SuppressedItems[0], "Dependabot") {
		t.Fatalf("期望包含拦截条目详情，实际: %+v", sum.SuppressedItems)
	}
	if sum.PeriodSkippedPRs != 1 {
		t.Fatalf("期望门控跳过 1 个 PR，实际: %d", sum.PeriodSkippedPRs)
	}
	if len(sum.SkippedPRItems) != 1 || !strings.Contains(sum.SkippedPRItems[0], "#103") {
		t.Fatalf("期望包含 PR #103 跳过详情，实际: %+v", sum.SkippedPRItems)
	}

	// 7. 验证模板回退报文包含 Jev 报告块
	body, aiUsed := g.reportBody(ctx, "📊 每日摘要 2026-11-01", events, "过去 24 小时", now)
	if aiUsed {
		t.Fatal("未配置 AI 客户端应走模板")
	}
	if !strings.Contains(body, "🤖 Jev 决策引擎运行态势（生产模式接管中）") {
		t.Fatalf("报文应包含 Jev 生产接管块，实际:\n%s", body)
	}
	if !strings.Contains(body, "时段内拦截 1 条") || !strings.Contains(body, "时段内跳过 1 个") {
		t.Fatalf("报文应包含时段内拦截与跳过详情，实际:\n%s", body)
	}

	// 8. 验证 AI 总结报文同样追加 Jev 报告块
	gAI := &Generator{
		Store:      data,
		JevRuntime: rt,
		AI:         aiStub(t, `{"choices":[{"message":{"content":"今日共 1 条事件：- acme/jev-demo #103 更新文档"}}]}`),
	}
	bodyAI, aiUsedAI := gAI.reportBody(ctx, "📊 每日摘要 2026-11-01", events, "过去 24 小时", now)
	if !aiUsedAI {
		t.Fatal("AI 客户端正常应标记使用 AI")
	}
	if !strings.Contains(bodyAI, "🤖 Jev 决策引擎运行态势（生产模式接管中）") {
		t.Fatalf("AI 报文应追加 Jev 运行概览折叠块，实际:\n%s", bodyAI)
	}
	if !strings.Contains(bodyAI, "🤖 Jev接管: 拦截 1条 | 跳过 1次") {
		t.Fatalf("顶部指标卡应呈现 Jev 速览，实际:\n%s", bodyAI)
	}
}

func TestCollectJevSummary_Disabled(t *testing.T) {
	ctx := t.Context()
	data := openDigestStore(t)
	now := time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)
	since := now.Add(-24 * time.Hour)

	jevCfg := config.JevConfig{
		Enabled: false,
	}
	rt := jev.RuntimeFromEnv(jevCfg)

	g := &Generator{
		Store:      data,
		JevRuntime: rt,
	}

	sum := g.collectJevSummary(ctx, since, nil, nil)
	if sum != nil {
		t.Fatalf("Jev 未启用时应返回 nil，实际: %+v", sum)
	}

	body, _ := g.reportBody(ctx, "📊 每日摘要 2026-11-01", nil, "过去 24 小时", now)
	if strings.Contains(body, "Jev") {
		t.Fatalf("未启用 Jev 时报告不得包含任何 Jev 块，实际:\n%s", body)
	}
}
