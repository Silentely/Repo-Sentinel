package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestListInstallationsCountsVisibleRepositoriesWithBothBindingFormats(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)

	active, err := fixture.store.Installations().Upsert(t.Context(), store.GitHubInstallation{
		InstallationID: 7001, AccountID: 8001, AccountLogin: "acme", AccountType: "User",
	})
	if err != nil {
		t.Fatalf("upsert active installation: %v", err)
	}
	disabled, err := fixture.store.Installations().Upsert(t.Context(), store.GitHubInstallation{
		InstallationID: 7002, AccountID: 8002, AccountLogin: "other", AccountType: "Organization",
	})
	if err != nil {
		t.Fatalf("upsert disabled installation: %v", err)
	}
	legacyBinding := strconv.FormatInt(active.InstallationID, 10)
	disabledLegacyBinding := strconv.FormatInt(disabled.InstallationID, 10)
	for _, repo := range []store.Repository{
		{Type: store.RepositoryTypeInstallation, InstallationID: &active.ID, Owner: "acme", Name: "local", FullName: "acme/local"},
		{Type: store.RepositoryTypeInstallation, InstallationID: &legacyBinding, Owner: "acme", Name: "legacy", FullName: "acme/legacy"},
		{Type: store.RepositoryTypeExternal, InstallationID: &disabledLegacyBinding, Owner: "other", Name: "external", FullName: "other/external"},
		{Type: store.RepositoryTypeInstallation, InstallationID: &disabled.ID, Owner: "other", Name: "disabled", FullName: "other/disabled"},
	} {
		if _, err := fixture.store.Repositories().Upsert(t.Context(), repo); err != nil {
			t.Fatalf("upsert repository %s: %v", repo.FullName, err)
		}
	}

	rec := fixture.request(t, http.MethodGet, "/api/v1/github/installations", "", "127.0.0.1:45001", cookies, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list installations status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response struct {
		Items []struct {
			InstallationID  int64 `json:"installation_id"`
			RepositoryCount *int  `json:"repository_count"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	counts := make(map[int64]*int, len(response.Items))
	for _, item := range response.Items {
		counts[item.InstallationID] = item.RepositoryCount
	}
	for id, want := range map[int64]int{active.InstallationID: 2, disabled.InstallationID: 0} {
		if got := counts[id]; got == nil || *got != want {
			t.Errorf("installation %d: want %d visible repositories, response=%s", id, want, rec.Body.String())
		}
	}
}

// TestActivateRepositoryWritesBaselineFinishedAt 验证基线仓库激活后状态与
// 基线结束时间一次写回（Upsert 单次更新，非 UpdateSyncStatus + Get + Upsert 三步）。
func TestActivateRepositoryWritesBaselineFinishedAt(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	now := time.Now().UTC()

	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-activate-1", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusBaseline,
		Owner: "acme", Name: "app", FullName: "acme/app", BaselineStartedAt: &now,
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}

	// 未登录应拒绝。
	unauth := fixture.request(t, http.MethodPost, "/api/v1/repositories/"+repo.ID+"/activate",
		"", "127.0.0.1:45001", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	ok := fixture.request(
		t, http.MethodPost, "/api/v1/repositories/"+repo.ID+"/activate",
		"", "127.0.0.1:45002", cookies,
		map[string]string{CSRFHeaderName: csrf.Value},
	)
	if ok.Code != http.StatusOK {
		t.Fatalf("activate status=%d body=%s", ok.Code, ok.Body.String())
	}
	var activated store.Repository
	if err := json.Unmarshal(ok.Body.Bytes(), &activated); err != nil {
		t.Fatal(err)
	}
	if activated.SyncStatus != store.SyncStatusActive {
		t.Fatalf("激活后 sync_status=%q, want active", activated.SyncStatus)
	}
	if activated.BaselineFinishedAt == nil {
		t.Fatal("激活后应写 BaselineFinishedAt")
	}

	// 持久化核对：回读确认状态与时间均已落库（Upsert 覆盖 SyncStatus 字段）。
	stored, err := fixture.store.Repositories().Get(ctx, repo.ID)
	if err != nil {
		t.Fatalf("get repo: %v", err)
	}
	if stored.SyncStatus != store.SyncStatusActive {
		t.Fatalf("落库 sync_status=%q, want active", stored.SyncStatus)
	}
	if stored.BaselineFinishedAt == nil {
		t.Fatal("落库应含 BaselineFinishedAt")
	}
}

func Test工作项忽略API需要认证与CSRF并支持列表筛选(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	installationRef := seedHTTPInstallation(t, fixture.store)
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	now := time.Now().UTC()

	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-http-1", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		InstallationID: installationRef,
		Owner:          "acme", Name: "app", FullName: "acme/app",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	item, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-http-1", RepositoryID: repo.ID, Number: 7, Kind: store.WorkItemKindIssue,
		State: "open", Title: "long-lived issue", SourceUpdatedAt: now, StateHash: "h1",
	}, nil)
	if err != nil {
		t.Fatalf("upsert work item: %v", err)
	}

	// 未登录应拒绝。
	unauth := fixture.request(t, http.MethodPatch, "/api/v1/work-items/"+item.ID+"/ignored",
		`{"ignored":true}`, "127.0.0.1:45001", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	// 缺 CSRF 应拒绝。
	noCSRF := fixture.request(t, http.MethodPatch, "/api/v1/work-items/"+item.ID+"/ignored",
		`{"ignored":true}`, "127.0.0.1:45002", cookies, nil)
	assertAPIError(t, noCSRF, http.StatusForbidden, "csrf_failed")

	// 正常忽略。
	ok := fixture.request(
		t, http.MethodPatch, "/api/v1/work-items/"+item.ID+"/ignored",
		`{"ignored":true}`, "127.0.0.1:45003", cookies,
		map[string]string{CSRFHeaderName: csrf.Value},
	)
	if ok.Code != http.StatusOK {
		t.Fatalf("ignore status=%d body=%s", ok.Code, ok.Body.String())
	}
	var ignored store.WorkItem
	if err := json.Unmarshal(ok.Body.Bytes(), &ignored); err != nil {
		t.Fatal(err)
	}
	if !ignored.Ignored {
		t.Fatalf("期望 ignored=true，got %+v", ignored)
	}

	// 默认列表不含已忽略项。
	listActive := fixture.request(t, http.MethodGet, "/api/v1/work-items?kind=issue&state=open&per_page=20",
		"", "127.0.0.1:45004", cookies, nil)
	if listActive.Code != http.StatusOK {
		t.Fatalf("list active status=%d body=%s", listActive.Code, listActive.Body.String())
	}
	var activePage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(listActive.Body.Bytes(), &activePage); err != nil {
		t.Fatal(err)
	}
	if activePage.Total != 0 {
		t.Fatalf("默认列表应排除已忽略，got total=%d", activePage.Total)
	}

	// ignored=true 仅返回已忽略。
	listIgnored := fixture.request(t, http.MethodGet, "/api/v1/work-items?kind=issue&ignored=true&per_page=20",
		"", "127.0.0.1:45005", cookies, nil)
	if listIgnored.Code != http.StatusOK {
		t.Fatalf("list ignored status=%d body=%s", listIgnored.Code, listIgnored.Body.String())
	}
	var ignoredPage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(listIgnored.Body.Bytes(), &ignoredPage); err != nil {
		t.Fatal(err)
	}
	if ignoredPage.Total != 1 || len(ignoredPage.Items) != 1 || ignoredPage.Items[0].ID != item.ID {
		t.Fatalf("ignored 列表应含 wi-http-1，got %+v", ignoredPage)
	}

	// 取消忽略。
	restore := fixture.request(
		t, http.MethodPatch, "/api/v1/work-items/"+item.ID+"/ignored",
		`{"ignored":false}`, "127.0.0.1:45006", cookies,
		map[string]string{CSRFHeaderName: csrf.Value},
	)
	if restore.Code != http.StatusOK {
		t.Fatalf("unignore status=%d body=%s", restore.Code, restore.Body.String())
	}

	// 不存在的 ID。
	missing := fixture.request(
		t, http.MethodPatch, "/api/v1/work-items/does-not-exist/ignored",
		`{"ignored":true}`, "127.0.0.1:45007", cookies,
		map[string]string{CSRFHeaderName: csrf.Value},
	)
	if missing.Code == http.StatusOK {
		t.Fatalf("不存在的资源不应成功: %s", missing.Body.String())
	}
}

func Test系统设置保留天数校验与回读(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)

	// 默认值应包含保留天数。
	get := fixture.request(t, http.MethodGet, "/api/v1/system/settings", "", "127.0.0.1:45201", cookies, nil)
	if get.Code != http.StatusOK {
		t.Fatalf("get settings status=%d body=%s", get.Code, get.Body.String())
	}
	var defaults map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &defaults); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]float64{
		"retention.events_days":             90,
		"retention.outbox_days":             30,
		"retention.webhook_deliveries_days": 30,
	} {
		if got, ok := defaults[key].(float64); !ok || got != want {
			t.Fatalf("默认 %s=%v，期望 %v；完整响应=%v", key, defaults[key], want, defaults)
		}
	}

	// 非法值应拒绝且返回 validation_failed。
	for _, body := range []string{
		`{"retention.events_days":-1}`,
		`{"retention.outbox_days":3651}`,
		`{"retention.events_days":1.5}`,
		`{"retention.webhook_deliveries_days":"90"}`,
	} {
		resp := fixture.request(t, http.MethodPut, "/api/v1/system/settings", body,
			"127.0.0.1:45202", cookies, map[string]string{CSRFHeaderName: csrf.Value})
		assertAPIError(t, resp, http.StatusBadRequest, "validation_failed")
	}

	// 合法值（含 0=禁用清理）应写入并回读。
	put := fixture.request(t, http.MethodPut, "/api/v1/system/settings",
		`{"retention.events_days":0,"retention.outbox_days":45,"retention.webhook_deliveries_days":7}`,
		"127.0.0.1:45203", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if put.Code != http.StatusOK {
		t.Fatalf("put settings status=%d body=%s", put.Code, put.Body.String())
	}
	var updated map[string]any
	if err := json.Unmarshal(put.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]float64{
		"retention.events_days":             0,
		"retention.outbox_days":             45,
		"retention.webhook_deliveries_days": 7,
	} {
		if got, ok := updated[key].(float64); !ok || got != want {
			t.Fatalf("更新后 %s=%v，期望 %v；完整响应=%v", key, updated[key], want, updated)
		}
	}

	// 未认证与缺 CSRF 仍应拒绝。
	unauth := fixture.request(t, http.MethodPut, "/api/v1/system/settings",
		`{"retention.events_days":30}`, "127.0.0.1:45204", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")
	noCSRF := fixture.request(t, http.MethodPut, "/api/v1/system/settings",
		`{"retention.events_days":30}`, "127.0.0.1:45205", cookies, nil)
	assertAPIError(t, noCSRF, http.StatusForbidden, "csrf_failed")
}

func TestDashboard统计排除归档仓与已忽略项(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	installationRef := seedHTTPInstallation(t, fixture.store)
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	ctx := t.Context()
	now := time.Now().UTC()

	active, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-dash-a", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		InstallationID: installationRef,
		Owner:          "o", Name: "a", FullName: "o/a",
	})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-dash-b", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusArchived,
		InstallationID: installationRef,
		Owner:          "o", Name: "b", FullName: "o/b", IsArchived: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []store.WorkItem{
		{ID: "di-1", RepositoryID: active.ID, Number: 1, Kind: store.WorkItemKindIssue, State: "open", Title: "i1", SourceUpdatedAt: now, StateHash: "1"},
		{ID: "di-2", RepositoryID: active.ID, Number: 2, Kind: store.WorkItemKindIssue, State: "open", Title: "i2", SourceUpdatedAt: now, StateHash: "2"},
		{ID: "di-3", RepositoryID: archived.ID, Number: 3, Kind: store.WorkItemKindIssue, State: "open", Title: "i3", SourceUpdatedAt: now, StateHash: "3"},
		{ID: "dp-1", RepositoryID: active.ID, Number: 4, Kind: store.WorkItemKindPR, State: "open", Title: "p1", SourceUpdatedAt: now, StateHash: "4"},
	} {
		if _, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, item, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.store.WorkItems().SetIgnored(ctx, "di-2", true); err != nil {
		t.Fatal(err)
	}

	resp := fixture.request(t, http.MethodGet, "/api/v1/dashboard", "", "127.0.0.1:45101", cookies, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("dashboard status=%d body=%s", resp.Code, resp.Body.String())
	}
	var stats store.DashboardStats
	if err := json.Unmarshal(resp.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.OpenIssues != 1 {
		t.Fatalf("open_issues want 1 got %d", stats.OpenIssues)
	}
	if stats.OpenPulls != 1 {
		t.Fatalf("open_pulls want 1 got %d", stats.OpenPulls)
	}
}

func Test渠道订阅配置API(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	csrfHeader := map[string]string{CSRFHeaderName: csrf.Value}

	// 创建时携带订阅配置。
	created := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram",
		`{"name":"Telegram","enabled":true,"target":"-1001","event_kinds":["issue","workflow_run"],"digest_enabled":false}`,
		"127.0.0.1:46001", cookies, csrfHeader)
	if created.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}

	// 列表应回读新字段。
	list := fixture.request(t, http.MethodGet, "/api/v1/notifications/channels",
		"", "127.0.0.1:46002", cookies, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list status=%d", list.Code)
	}
	var page struct {
		Items []struct {
			ID            string   `json:"id"`
			EventKinds    []string `json:"event_kinds"`
			DigestEnabled bool     `json:"digest_enabled"`
		} `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("期望 1 条渠道，got %d", len(page.Items))
	}
	if len(page.Items[0].EventKinds) != 2 || page.Items[0].EventKinds[0] != "issue" {
		t.Fatalf("event_kinds 回读失败: %+v", page.Items[0].EventKinds)
	}
	if page.Items[0].DigestEnabled {
		t.Fatal("digest_enabled 应为 false")
	}

	// 省略新字段时应保留现值。
	updated := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram",
		`{"name":"Telegram","enabled":true,"target":"-1001"}`,
		"127.0.0.1:46003", cookies, csrfHeader)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", updated.Code, updated.Body.String())
	}
	relists := fixture.request(t, http.MethodGet, "/api/v1/notifications/channels",
		"", "127.0.0.1:46004", cookies, nil)
	var page2 struct {
		Items []struct {
			EventKinds    []string `json:"event_kinds"`
			DigestEnabled bool     `json:"digest_enabled"`
		} `json:"items"`
	}
	if err := json.Unmarshal(relists.Body.Bytes(), &page2); err != nil {
		t.Fatal(err)
	}
	if len(page2.Items) != 1 || len(page2.Items[0].EventKinds) != 2 || page2.Items[0].DigestEnabled {
		t.Fatalf("省略字段应保留现值，got kinds=%v digest=%v", page2.Items[0].EventKinds, page2.Items[0].DigestEnabled)
	}

	// 非法 kind 应 400。
	bad := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram",
		`{"name":"Telegram","enabled":true,"target":"-1001","event_kinds":["issue","nope"]}`,
		"127.0.0.1:46005", cookies, csrfHeader)
	assertAPIError(t, bad, http.StatusBadRequest, errorCodeValidationFailed)

	// 新渠道省略订阅字段时：event_kinds 为 null（订阅全部）且每日汇总默认开。
	createdDefault := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/http_webhook",
		`{"name":"hook","enabled":true,"target":"https://example.com/hook"}`,
		"127.0.0.1:46006", cookies, csrfHeader)
	if createdDefault.Code != http.StatusOK {
		t.Fatalf("create default status=%d body=%s", createdDefault.Code, createdDefault.Body.String())
	}
	listDefault := fixture.request(t, http.MethodGet, "/api/v1/notifications/channels",
		"", "127.0.0.1:46007", cookies, nil)
	var page3 struct {
		Items []struct {
			ChannelType   string   `json:"channel_type"`
			EventKinds    []string `json:"event_kinds"`
			DigestEnabled bool     `json:"digest_enabled"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listDefault.Body.Bytes(), &page3); err != nil {
		t.Fatal(err)
	}
	if len(page3.Items) != 2 {
		t.Fatalf("期望 2 条渠道，got %d", len(page3.Items))
	}
	foundHook := false
	var hookKinds []string
	hookDigest := false
	for _, item := range page3.Items {
		if item.ChannelType == "http_webhook" {
			foundHook, hookKinds, hookDigest = true, item.EventKinds, item.DigestEnabled
		}
	}
	if !foundHook {
		t.Fatal("缺少 http_webhook 渠道")
	}
	if hookKinds != nil {
		t.Fatalf("省略 event_kinds 应保持 null=订阅全部: %v", hookKinds)
	}
	if !hookDigest {
		t.Fatal("省略 digest_enabled 应默认 true")
	}
}

// 设置批量写入必须先全量校验：任何一个键非法时整批拒绝，不得出现"部分落库"。
func TestSettingsPutValidatesAllBeforeWriting(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	headers := map[string]string{CSRFHeaderName: csrf.Value}

	bad := fixture.request(t, http.MethodPut, "/api/v1/system/settings",
		`{"digest.local_time":"25:99","retention.events_days":45}`, "127.0.0.1:45100", cookies, headers)
	assertAPIError(t, bad, http.StatusBadRequest, errorCodeValidationFailed)

	if _, err := fixture.store.Settings().Get(t.Context(), "retention.events_days"); err != store.ErrNotFound {
		t.Fatalf("校验失败的批量写入不应部分落库，err=%v", err)
	}

	ok := fixture.request(t, http.MethodPut, "/api/v1/system/settings",
		`{"digest.local_time":"9:5","retention.events_days":45,"notify.burst_threshold":30,"feature.issues":false}`,
		"127.0.0.1:45101", cookies, headers)
	if ok.Code != http.StatusOK {
		t.Fatalf("PUT settings status=%d body=%s", ok.Code, ok.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(ok.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["digest.local_time"] != "09:05" {
		t.Fatalf("local_time 应归一化为 09:05，got %v", out["digest.local_time"])
	}
	if out["retention.events_days"] != float64(45) {
		t.Fatalf("retention 应为 45，got %v", out["retention.events_days"])
	}
	// GET 必须返回 burst_window_sec（此前 PUT 白名单接受但 GET 不返回）。
	if out["notify.burst_window_sec"] != float64(300) {
		t.Fatalf("GET 应返回 burst_window_sec 默认 300，got %v", out["notify.burst_window_sec"])
	}
	// 新增 report.* 定期报告键必须有默认值返回，且不随 PUT 丢失。
	for key, want := range map[string]any{
		"report.weekly_enabled":  false,
		"report.weekly_day":      "monday",
		"report.monthly_enabled": false,
		"report.monthly_day":     float64(1),
	} {
		if out[key] != want {
			t.Fatalf("GET 应返回 %s 默认 %v，got %v", key, want, out[key])
		}
	}
}

func TestValidateSettingValueRules(t *testing.T) {
	cases := []struct {
		key   string
		value any
		ok    bool
		want  any
	}{
		{"digest.local_time", "23:59", true, "23:59"},
		{"digest.local_time", "9:05", true, "09:05"},
		{"digest.local_time", "25:99", false, nil},
		{"digest.local_time", "12:30junk", false, nil},
		{"digest.local_time", 123, false, nil},
		{"admin.timezone", "Asia/Shanghai", true, "Asia/Shanghai"},
		{"admin.timezone", "Mars/Olympus", false, nil},
		{"notify.aggregate_window_sec", float64(120), true, 120},
		{"notify.aggregate_window_sec", float64(0), false, nil},
		{"notify.aggregate_window_sec", float64(1.5), false, nil},
		{"notify.burst_threshold", float64(10001), false, nil},
		{"display.closed_limit", float64(0), false, nil},
		{"feature.issues", true, true, true},
		{"feature.issues", "yes", false, nil},
		{"retention.events_days", float64(0), true, 0},
		{"retention.events_days", float64(3651), false, nil},
		{"report.weekly_enabled", true, true, true},
		{"report.weekly_enabled", "yes", false, nil},
		{"report.weekly_day", "Friday", true, "friday"},
		{"report.weekly_day", "funday", false, nil},
		{"report.weekly_day", 3, false, nil},
		{"report.monthly_enabled", true, true, true},
		{"report.monthly_day", float64(28), true, 28},
		{"report.monthly_day", float64(29), false, nil},
		{"report.monthly_day", float64(0), false, nil},
		{"chatops.telegram.allowed_user_ids", "12345, 67890, 12345", true, "12345,67890"},
		{"chatops.telegram.allowed_user_ids", "-123", false, nil},
		{"chatops.telegram.allowed_user_ids", "abc", false, nil},
		{"chatops.feishu.allowed_user_ids", "ou_123, ou_456, ou_123", true, "ou_123,ou_456"},
		{"chatops.feishu.allowed_user_ids", "ou_bad\nuser", false, nil},
		{"chatops.slack.allowed_user_ids", "U1234, W5678, U1234", true, "U1234,W5678"},
		{"chatops.slack.allowed_user_ids", "U_bad user", false, nil},
	}
	for _, tc := range cases {
		got, _, ok := validateSettingValue(tc.key, tc.value)
		if ok != tc.ok {
			t.Fatalf("%s=%v 校验结果 want %v got %v", tc.key, tc.value, tc.ok, ok)
		}
		if ok && got != tc.want {
			t.Fatalf("%s=%v 归一化 want %v got %v", tc.key, tc.value, tc.want, got)
		}
	}
}

// toggleableChannelFailure 包装真实 Store：broken 置位后仅 Channels() 返回
// GetEnabledByType 必失败的实现，其余子存储原样透传（登录态与 CSRF 依赖它们保持可用）。
// 经 httpTestOptions.decorateStore 注入 handler 装配，认证/会话路径不受影响。
type toggleableChannelFailure struct {
	store.Store
	broken *atomic.Bool
	err    error
}

func (s *toggleableChannelFailure) Channels() store.ChannelStore {
	if s.broken.Load() {
		return failingChannelStore{ChannelStore: s.Store.Channels(), err: s.err}
	}
	return s.Store.Channels()
}

// failingChannelStore 让 GetEnabledByType 与 GetByType 失败，其余方法透传真实实现。
type failingChannelStore struct {
	store.ChannelStore
	err error
}

func (f failingChannelStore) GetEnabledByType(context.Context, string) (store.NotificationChannel, error) {
	return store.NotificationChannel{}, f.err
}

func (f failingChannelStore) GetByType(context.Context, string) (store.NotificationChannel, error) {
	return store.NotificationChannel{}, f.err
}

// failingAuditStore 仅让审计写入失败，其余方法透传真实实现。
type failingAuditStore struct {
	store.AuditStore
	err error
}

func (a failingAuditStore) Append(context.Context, store.AuditLog) (store.AuditLog, error) {
	return store.AuditLog{}, a.err
}

type failingAuditWrapper struct {
	store.Store
	err error
}

func (w failingAuditWrapper) Audits() store.AuditStore {
	return failingAuditStore{AuditStore: w.Store.Audits(), err: w.err}
}

// TestDeleteRepository审计写入失败仍完成删除并留痕 审计写入失败不得影响主流程结论
// （仓库已删除，事务外再回滚只会把数据留在中间态），但也绝不能静默丢弃：
// 否则「谁在何时删了哪个仓库」在审计表里凭空消失且线上无从排查。
func TestDeleteRepository审计写入失败仍完成删除并留痕(t *testing.T) {
	logBuffer := &lockedBuffer{}
	fixture := newHTTPTestFixture(t, httpTestOptions{
		logger: slog.New(slog.NewJSONHandler(logBuffer, nil)),
		decorateStore: func(inner store.Store) store.Store {
			return failingAuditWrapper{Store: inner, err: errors.New("fixture: 注入的审计存储故障")}
		},
	})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	if _, err := fixture.store.Repositories().Upsert(t.Context(), store.Repository{
		ID: "repo-audit-fail-1", Type: store.RepositoryTypeInstallation,
		Owner: "acme", Name: "audited", FullName: "acme/audited",
	}); err != nil {
		t.Fatalf("upsert repo: %v", err)
	}

	resp := fixture.request(t, http.MethodDelete, "/api/v1/repositories/repo-audit-fail-1",
		"", "127.0.0.1:45201", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if resp.Code != http.StatusOK {
		t.Fatalf("审计写入失败不应影响删除结果，status=%d body=%s", resp.Code, resp.Body.String())
	}
	if _, err := fixture.store.Repositories().Get(t.Context(), "repo-audit-fail-1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("仓库应已被删除，Get err=%v", err)
	}

	logs := logBuffer.String()
	for _, want := range []string{
		`"msg":"audit log append failed"`,
		`"error_code":"audit_append_failed"`,
		`"action":"repository.delete"`,
		`"target_id":"repo-audit-fail-1"`,
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("审计写入失败必须 Warn 留痕且包含 %s，实际: %s", want, logs)
		}
	}
}

func Test渠道Upsert在渠道存储故障时返回500而非静默创建(t *testing.T) {
	// 保护行为：handleUpsertChannel 中 GetByType 返回 DB 故障（非 ErrNotFound）时，
	// 必须向上返回 500 internal_error；历史 bug 把故障当作"无既有渠道"继续静默创建，
	// 会生成重复渠道并丢失原配置。这里只让渠道子存储按开关失败，认证与 CSRF 不受影响，
	// 因此 500 必然来自 handler 的错误分支本身。
	broken := &atomic.Bool{}
	fixture := newHTTPTestFixture(t, httpTestOptions{
		decorateStore: func(inner store.Store) store.Store {
			return &toggleableChannelFailure{
				Store:  inner,
				broken: broken,
				err:    errors.New("fixture: 注入的渠道存储故障"),
			}
		},
	})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	headers := map[string]string{CSRFHeaderName: csrf.Value}

	body := `{"name":"Telegram","enabled":true,"target":"-1001"}`
	created := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram",
		body, "127.0.0.1:46301", cookies, headers)
	if created.Code != http.StatusOK {
		t.Fatalf("首次创建 status=%d body=%s", created.Code, created.Body.String())
	}

	broken.Store(true)
	failed := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram",
		body, "127.0.0.1:46302", cookies, headers)
	assertAPIError(t, failed, http.StatusInternalServerError, errorCodeInternal)

	// 恢复存储后回读：失败请求不得静默创建出第二条同类型渠道。
	broken.Store(false)
	list := fixture.request(t, http.MethodGet, "/api/v1/notifications/channels",
		"", "127.0.0.1:46303", cookies, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("回读渠道列表 status=%d body=%s", list.Code, list.Body.String())
	}
	var page struct {
		Items []struct {
			ChannelType string `json:"channel_type"`
		} `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	telegramCount := 0
	for _, item := range page.Items {
		if item.ChannelType == "telegram" {
			telegramCount++
		}
	}
	if telegramCount != 1 {
		t.Fatalf("存储故障期间不应静默创建渠道，telegram 渠道数=%d，期望 1", telegramCount)
	}
}

func Test渠道Upsert在底层存储关闭后绝不静默成功(t *testing.T) {
	// 保护行为（行为契约级）：底层存储整体不可用（连接已关闭）时，渠道写接口无论故障
	// 暴露在认证、会话还是渠道读写路径，都必须返回内部错误而非 2xx 静默成功——
	// 与上一个测试互补：那个测试精确锁定 handler 分支，这个测试覆盖端到端契约。
	// 注意：database/sql 的 Close 幂等，fixture 清理阶段再次 Close 不会报错。
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	headers := map[string]string{CSRFHeaderName: csrf.Value}

	body := `{"name":"hook","enabled":true,"target":"https://example.com/hook"}`
	created := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/http_webhook",
		body, "127.0.0.1:46311", cookies, headers)
	if created.Code != http.StatusOK {
		t.Fatalf("首次创建 status=%d body=%s", created.Code, created.Body.String())
	}

	if err := fixture.store.Close(); err != nil {
		t.Fatalf("关闭测试存储失败: %v", err)
	}
	afterClose := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/http_webhook",
		body, "127.0.0.1:46312", cookies, headers)
	if afterClose.Code >= 200 && afterClose.Code < 300 {
		t.Fatalf("存储已关闭仍返回 2xx（疑似静默成功）: %s", afterClose.Body.String())
	}
	assertAPIError(t, afterClose, http.StatusInternalServerError, errorCodeInternal)
}

func TestOutbox空渠道匹配置退分支归一化分页参数(t *testing.T) {
	// 保护行为：按 channel_type 过滤且渠道表无任何匹配时，handleListOutbox 的置退响应
	// 必须与其他列表端点一致地归一化分页参数（page=1、per_page=20），items 为 [],
	// 而非回显请求中的 0/0（历史 bug 直接把未归一化的 f.Page/f.PerPage 写进响应）。
	// 路由以 server.go 为准：GET /api/v1/notifications/outbox。
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)

	const path = "/api/v1/notifications/outbox?channel_type=does-not-exist&page=0&per_page=0"
	unauth := fixture.request(t, http.MethodGet, path, "", "127.0.0.1:46321", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	resp := fixture.request(t, http.MethodGet, path, "", "127.0.0.1:46322", cookies, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("outbox 列表 status=%d body=%s", resp.Code, resp.Body.String())
	}
	var page struct {
		Items   []any `json:"items"`
		Page    int   `json:"page"`
		PerPage int   `json:"per_page"`
		Total   int   `json:"total"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &page); err != nil {
		t.Fatalf("outbox 响应不是合法 JSON: %v", err)
	}
	if page.Page != 1 || page.PerPage != 20 || page.Total != 0 {
		t.Fatalf("置退分页=(page=%d,per_page=%d,total=%d)，期望 (1,20,0)", page.Page, page.PerPage, page.Total)
	}
	if page.Items == nil {
		t.Fatal("空匹配时 items 必须是空数组 []，不得为 null")
	}
}

func TestHandleStarTrend(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	ctx := t.Context()

	// 造一个活跃仓 + 两条快照（08-02 缺，聚合应向前补值）。
	binding := createMonitoringTestInstallation(t, fixture.store)
	if _, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-trend-1", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		InstallationID: &binding, Owner: "o", Name: "a", FullName: "o/a", StarsEnabled: true, WatchesEnabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []store.RepoStatSnapshot{
		{RepositoryID: "repo-trend-1", Metric: store.MetricStargazers, Value: 10, SampleDate: "2026-08-01"},
		{RepositoryID: "repo-trend-1", Metric: store.MetricStargazers, Value: 15, SampleDate: "2026-08-03"},
	} {
		if _, err := fixture.store.RepoStatSnapshots().Upsert(ctx, in); err != nil {
			t.Fatal(err)
		}
	}

	// 未登录应拒绝。
	unauth := fixture.request(t, http.MethodGet, "/api/v1/stats/star-trend", "", "127.0.0.1:45401", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	// days=0 全量：首点为最早快照日 08-01，total=10。
	resp := fixture.request(t, http.MethodGet, "/api/v1/stats/star-trend?days=0", "", "127.0.0.1:45402", cookies, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	var body struct {
		Items []store.StarTrendPoint `json:"items"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) == 0 || body.Items[0].Date != "2026-08-01" || body.Items[0].Total != 10 {
		t.Fatalf("unexpected trend: %+v", body.Items)
	}

	// 非法 days 回退 30，仍应 200。
	bad := fixture.request(t, http.MethodGet, "/api/v1/stats/star-trend?days=abc", "", "127.0.0.1:45403", cookies, nil)
	if bad.Code != http.StatusOK {
		t.Fatalf("invalid days status = %d, body = %s", bad.Code, bad.Body.String())
	}
}

// TestDeleteRepositoryCascadeViaAPI 手动彻底删除：DELETE /api/v1/repositories/{id}
// 需认证 + CSRF，成功后仓库与关联数据（PR/事件）全部消失，重复删除返回 not_found。
func TestDeleteRepositoryCascadeViaAPI(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	now := time.Now().UTC()

	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-del-1", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusUnavailable,
		Owner: "acme", Name: "ternssh", FullName: "acme/ternssh",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	if _, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-del-1", RepositoryID: repo.ID, Number: 1, Kind: store.WorkItemKindPR,
		State: "open", Title: "stale pr", SourceUpdatedAt: now, StateHash: "h1",
	}, nil); err != nil {
		t.Fatalf("upsert work item: %v", err)
	}
	repoID := repo.ID
	if _, err := fixture.store.Events().Create(ctx, store.Event{
		ID: "ev-del-1", Source: "webhook", Kind: store.WorkItemKindPR, Action: "opened",
		RepositoryID: &repoID, Title: "stale pr", OccurredAt: now, DedupeFingerprint: "fp-del-1",
	}); err != nil {
		t.Fatalf("create event: %v", err)
	}

	// 未登录拒绝。
	unauth := fixture.request(t, http.MethodDelete, "/api/v1/repositories/"+repo.ID,
		"", "127.0.0.1:45101", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	// 缺 CSRF 拒绝。
	noCSRF := fixture.request(t, http.MethodDelete, "/api/v1/repositories/"+repo.ID,
		"", "127.0.0.1:45102", cookies, nil)
	assertAPIError(t, noCSRF, http.StatusForbidden, "csrf_failed")

	// 正常删除。
	ok := fixture.request(t, http.MethodDelete, "/api/v1/repositories/"+repo.ID,
		"", "127.0.0.1:45103", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if ok.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", ok.Code, ok.Body.String())
	}
	if _, err := fixture.store.Repositories().Get(ctx, repo.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("仓库应已删除，got err=%v", err)
	}
	if _, err := fixture.store.WorkItems().GetByRepoNumber(ctx, repo.ID, 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("关联 PR 应已删除，got err=%v", err)
	}
	if _, err := fixture.store.Events().GetByFingerprint(ctx, "fp-del-1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("关联事件应已删除，got err=%v", err)
	}

	// 重复删除返回 not_found。
	again := fixture.request(t, http.MethodDelete, "/api/v1/repositories/"+repo.ID,
		"", "127.0.0.1:45104", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	assertAPIError(t, again, http.StatusNotFound, "not_found")
}

// TestTestChannelCreatesDatedOutbox 测试通知必须写入 outbox 且正文带发送时刻：
// 多条测试通知内容相同会让人无法确认收到的是哪一条。
func TestDeleteWorkItem(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	now := time.Now().UTC()

	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-del-wi", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "acme", Name: "demo", FullName: "acme/demo",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	item, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-delete-1", RepositoryID: repo.ID, Number: 59, Kind: store.WorkItemKindIssue,
		State: "open", Title: "Dependency Dashboard", Author: "renovate[bot]",
		SourceUpdatedAt: now, StateHash: "h1",
	}, nil)
	if err != nil {
		t.Fatalf("upsert item: %v", err)
	}
	_, _ = fixture.store.Settings().Upsert(ctx, store.SystemSetting{
		ID: "set-triage-wi", Key: "ai.issue_triage." + item.ID, ValueJSON: []byte(`{"category":"bug"}`),
	})

	// 1. 未认证拒绝
	unauth := fixture.request(t, http.MethodDelete, "/api/v1/work-items/"+item.ID, "", "127.0.0.1:45120", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	// 2. 正常删除
	ok := fixture.request(t, http.MethodDelete, "/api/v1/work-items/"+item.ID, "", "127.0.0.1:45121", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if ok.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", ok.Code, ok.Body.String())
	}
	if _, err := fixture.store.WorkItems().GetByRepoNumber(ctx, repo.ID, 59); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("工作项应已删除，got err=%v", err)
	}
	if _, err := fixture.store.Settings().Get(ctx, "ai.issue_triage."+item.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("关联分诊设置应已删除，got err=%v", err)
	}

	// 3. 重复删除返回 404
	again := fixture.request(t, http.MethodDelete, "/api/v1/work-items/"+item.ID, "", "127.0.0.1:45122", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	assertAPIError(t, again, http.StatusNotFound, "not_found")
}

func TestTestChannelCreatesDatedOutbox(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	csrfHeader := map[string]string{CSRFHeaderName: csrf.Value}

	created := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram",
		`{"name":"Telegram","enabled":true,"target":"-1001"}`,
		"127.0.0.1:45110", cookies, csrfHeader)
	if created.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}

	resp := fixture.request(t, http.MethodPost, "/api/v1/notifications/channels/telegram/test",
		`{}`, "127.0.0.1:45111", cookies, csrfHeader)
	if resp.Code != http.StatusOK {
		t.Fatalf("test status=%d body=%s", resp.Code, resp.Body.String())
	}

	items, _, err := fixture.store.Outbox().List(t.Context(), store.ListFilter{PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("期望 1 条测试通知，got %d", len(items))
	}
	if items[0].Title != "🔔 渠道连通性与渲染能力验证" {
		t.Fatalf("标题不符: %q", items[0].Title)
	}
	if !strings.Contains(items[0].BodyText, "验证时刻：") || !strings.Contains(items[0].BodyText, " UTC") {
		t.Fatalf("测试通知正文应带发送时刻（UTC），实际: %q", items[0].BodyText)
	}
}

// TestRetryAllOutboxDeadHandler 守护批量重试端点：单次 UPDATE 语义 + 渠道过滤 + 认证/CSRF。
func TestRetryAllOutboxDeadHandler(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	if _, err := fixture.store.Channels().Upsert(ctx, store.NotificationChannel{
		ID: "ch-bt", ChannelType: "telegram", Name: "tg", Enabled: true, Target: "1",
	}); err != nil {
		t.Fatal(err)
	}
	mkDead := func(id, ch string) {
		if _, err := fixture.store.Outbox().Create(ctx, store.NotificationOutbox{
			ID: id, ChannelID: ch, IdempotencyKey: "idem|" + id, Status: store.OutboxDead,
			Title: "t", BodyText: "b", LastErrorCode: "http_webhook_status_500",
		}); err != nil {
			t.Fatal(err)
		}
	}
	mkDead("ob-h1", "ch-bt")
	mkDead("ob-h2", "ch-other")

	post := func(path, addr string) *httptest.ResponseRecorder {
		return fixture.request(t, http.MethodPost, path, `{}`, addr, cookies, map[string]string{CSRFHeaderName: csrf.Value})
	}
	// 未认证拒绝。
	unauth := fixture.request(t, http.MethodPost, "/api/v1/notifications/outbox/retry-dead", `{}`, "127.0.0.1:46330", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	// 渠道过滤：只重新排队该渠道的 dead。
	resp := post("/api/v1/notifications/outbox/retry-dead?channel_type=telegram", "127.0.0.1:46331")
	if resp.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
	}
	var first struct {
		Retried int `json:"retried"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &first); err != nil || first.Retried != 1 {
		t.Fatalf("渠道过滤应重新排队 1 条: %+v err=%v", first, err)
	}
	// 不过滤：剩余全部。
	resp = post("/api/v1/notifications/outbox/retry-dead", "127.0.0.1:46332")
	if resp.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.Code, resp.Body.String())
	}
	var second struct {
		Retried int `json:"retried"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &second); err != nil || second.Retried != 1 {
		t.Fatalf("全量应重新排队 1 条: %+v err=%v", second, err)
	}
	// 再点一次：没有 dead 了。
	resp = post("/api/v1/notifications/outbox/retry-dead", "127.0.0.1:46333")
	var third struct {
		Retried int `json:"retried"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &third); err != nil || third.Retried != 0 {
		t.Fatalf("无 dead 应返回 0: %+v err=%v", third, err)
	}
}

func TestDeleteRepositoryRequiresAuthAndHandlesErrors(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)

	// 未授权应拒绝
	unauth := fixture.request(t, http.MethodDelete, "/api/v1/repositories/any-id", "", "127.0.0.1:45001", nil, nil)
	assertAPIError(t, unauth, http.StatusUnauthorized, "unauthorized")

	// 不存在的仓库返回 404
	resp404 := fixture.request(t, http.MethodDelete, "/api/v1/repositories/non-existent-repo", "", "127.0.0.1:45001", cookies, map[string]string{
		CSRFHeaderName: csrf.Value,
	})
	assertAPIError(t, resp404, http.StatusNotFound, "not_found")
}

func TestUpsertChannelInputTrimmingAndRetryOutboxBlankID(t *testing.T) {
	ring := testHTTPKeyRing(t)
	fixture := newHTTPTestFixture(t, httpTestOptions{keyRing: ring})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)

	// 空白 ID 重试返回 404 或 400
	blankRetry := fixture.request(t, http.MethodPost, "/api/v1/notifications/outbox/%20/retry", "", "127.0.0.1:45001", cookies, map[string]string{
		CSRFHeaderName: csrf.Value,
	})
	if blankRetry.Code != http.StatusBadRequest && blankRetry.Code != http.StatusNotFound {
		t.Fatalf("空白 ID 重试应返回 400 或 404，实际状态码: %d", blankRetry.Code)
	}

	// 创建包含多余空白的 Telegram 渠道，应自动清洗
	upsertPayload := `{"name":"  My TG Channel  ","enabled":true,"target":"  123456  ","secret":"  bot_secret  ","event_kinds":["  issue  ", "  star  "]}`
	resp := fixture.request(t, http.MethodPut, "/api/v1/notifications/channels/telegram", upsertPayload, "127.0.0.1:45001", cookies, map[string]string{
		CSRFHeaderName: csrf.Value,
	})
	if resp.Code != http.StatusOK {
		t.Fatalf("保存 Telegram 渠道失败: code=%d body=%s", resp.Code, resp.Body.String())
	}
}

func TestGetWorkItemAIReview(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	ctx := t.Context()

	// 1. 未生成审查报告时返回 404
	resp404 := fixture.request(t, http.MethodGet, "/api/v1/work-items/pr-not-found/ai-review", "", "127.0.0.1:45001", cookies, nil)
	if resp404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp404.Code)
	}

	// 2. 存入审查结果后返回 200 及详细数据
	reviewPayload := `{"summary":"代码质量优秀","score":95,"security_risks":[],"breaking_risks":[],"code_smells":[],"reviewed_at":"2026-09-10T12:00:00Z","commented_on_pr":true}`
	_, err := fixture.store.Settings().Upsert(ctx, store.SystemSetting{
		ID:        "s-review-1",
		Key:       "ai.pr_review.pr-101",
		ValueJSON: []byte(reviewPayload),
		UpdatedAt: time.Now().UTC(),
		UpdatedBy: "test",
	})
	if err != nil {
		t.Fatalf("upsert setting: %v", err)
	}

	resp200 := fixture.request(t, http.MethodGet, "/api/v1/work-items/pr-101/ai-review", "", "127.0.0.1:45002", cookies, nil)
	if resp200.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp200.Code, resp200.Body.String())
	}
	if !strings.Contains(resp200.Body.String(), "代码质量优秀") || !strings.Contains(resp200.Body.String(), "95") {
		t.Fatalf("unexpected body: %s", resp200.Body.String())
	}
}

func TestTriggerWorkItemAIReview(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	extraHeaders := map[string]string{CSRFHeaderName: csrf.Value}
	ctx := t.Context()
	now := time.Now().UTC()

	// 1. 工作项不存在时返回 404
	resp404 := fixture.request(t, http.MethodPost, "/api/v1/work-items/pr-not-found/ai-review", "{}", "127.0.0.1:45003", cookies, extraHeaders)
	if resp404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing work item, got %d: %s", resp404.Code, resp404.Body.String())
	}

	// 2. 非 PR 工作项（Issue）返回 400
	issue, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-issue-http", RepositoryID: "repo-none", Number: 7, Kind: store.WorkItemKindIssue,
		State: "open", Title: "issue", Author: "alice", SourceUpdatedAt: now, StateHash: "h1",
	}, nil)
	if err != nil {
		t.Fatalf("upsert issue: %v", err)
	}
	resp400 := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+issue.ID+"/ai-review", "{}", "127.0.0.1:45004", cookies, extraHeaders)
	if resp400.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for issue work item, got %d: %s", resp400.Code, resp400.Body.String())
	}

	// 3. AI 能力未启用返回 503（语义化错误码，便于前端区分提示）
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-review-http", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "acme", Name: "demo", FullName: "acme/demo",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	pr, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-pr-http", RepositoryID: repo.ID, Number: 42, Kind: store.WorkItemKindPR,
		State: "open", Title: "feat: http trigger", Author: "bob", SourceUpdatedAt: now, StateHash: "h2",
	}, nil)
	if err != nil {
		t.Fatalf("upsert pr: %v", err)
	}
	resp503 := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+pr.ID+"/ai-review", "{}", "127.0.0.1:45005", cookies, extraHeaders)
	if resp503.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when ai review disabled, got %d: %s", resp503.Code, resp503.Body.String())
	}
	if !strings.Contains(resp503.Body.String(), "ai_review_not_enabled") {
		t.Fatalf("expected ai_review_not_enabled error code, got: %s", resp503.Body.String())
	}
}

// TestTriggerWorkItemAIReviewQueued 覆盖成功路径：AI 与 GitHub 均指向桩服务器时，
// 触发返回 202 排队回执（含 head SHA），后台审查完成后报告落库且 head_sha 一致。
func TestTriggerWorkItemAIReviewQueued(t *testing.T) {
	var reviewCalls atomic.Int64
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/42") && strings.HasPrefix(r.Header.Get("Accept"), "application/vnd.github.v3.diff"):
			w.Header().Set("Content-Type", "application/vnd.github.v3.diff")
			_, _ = w.Write([]byte("diff --git a/main.go b/main.go\n+func ok() {}\n"))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/42"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"head":{"sha":"sha-http-queued"}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions"):
			reviewCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"summary\":\"质量良好\",\"score\":90,\"security_risks\":[],\"breaking_risks\":[],\"code_smells\":[]}"}}]}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(stub.Close)

	ghClient := githubx.NewAppClient(1234, "")
	ghClient.BaseURL = stub.URL
	aiClient := &ai.Client{
		Enabled: true, BaseURL: stub.URL, Model: "mock-model", APIKey: "mock-key",
		CodeReviewEnabled: true,
	}
	fixture := newHTTPTestFixture(t, httpTestOptions{aiClient: aiClient, githubClient: ghClient})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	now := time.Now().UTC()

	installation, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1234, AccountType: "User"})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-review-queued", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive, InstallationID: &installation.ID,
		Owner: "acme", Name: "demo", FullName: "acme/demo",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	pr, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-pr-queued", RepositoryID: repo.ID, Number: 42, Kind: store.WorkItemKindPR,
		State: "open", Title: "feat: queued review", Author: "bob", SourceUpdatedAt: now, StateHash: "h3",
	}, nil)
	if err != nil {
		t.Fatalf("upsert pr: %v", err)
	}

	resp := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+pr.ID+"/ai-review", "{}", "127.0.0.1:45006",
		cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if resp.Code != http.StatusAccepted {
		t.Fatalf("expected 202 queued, got %d: %s", resp.Code, resp.Body.String())
	}
	var receipt struct {
		Status     string `json:"status"`
		WorkItemID string `json:"work_item_id"`
		HeadSHA    string `json:"head_sha"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &receipt); err != nil {
		t.Fatalf("decode receipt: %v body=%s", err, resp.Body.String())
	}
	if receipt.Status != "queued" || receipt.WorkItemID != pr.ID || receipt.HeadSHA != "sha-http-queued" {
		t.Fatalf("unexpected receipt: %+v", receipt)
	}

	// 轮询等待后台审查落库并经 GET 端点可读取（head_sha 一致）。
	deadline := time.Now().Add(4 * time.Second)
	var fetched bool
	for time.Now().Before(deadline) {
		getResp := fixture.request(t, http.MethodGet, "/api/v1/work-items/"+pr.ID+"/ai-review", "", "127.0.0.1:45007", cookies, nil)
		if getResp.Code == http.StatusOK && strings.Contains(getResp.Body.String(), receipt.HeadSHA) {
			fetched = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !fetched {
		t.Fatalf("queued review did not complete in time")
	}
	if reviewCalls.Load() == 0 {
		t.Fatal("expected LLM review to be invoked")
	}
}

func TestTriggerWorkItemAIReviewForceOption(t *testing.T) {
	fakeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/99") && strings.HasPrefix(r.Header.Get("Accept"), "application/vnd.github.v3.diff"):
			w.Header().Set("Content-Type", "application/vnd.github.v3.diff")
			_, _ = w.Write([]byte("diff --git a/docs/a.md b/docs/a.md\n+new doc\n"))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls/99"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"number":99,"head":{"sha":"sha-http-force"}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"summary\":\"ok\",\"score\":95,\"security_risks\":[],\"breaking_risks\":[],\"code_smells\":[]}"}}]}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer fakeServer.Close()

	ghClient := githubx.NewAppClient(1234, "")
	ghClient.BaseURL = fakeServer.URL
	aiClient := &ai.Client{
		Enabled:           true,
		BaseURL:           fakeServer.URL,
		Model:             "mock",
		APIKey:            "k",
		CodeReviewEnabled: true,
	}

	fixture := newHTTPTestFixture(t, httpTestOptions{aiClient: aiClient, githubClient: ghClient})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()

	installation, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1234, AccountType: "User"})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-review-force", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive, InstallationID: &installation.ID,
		Owner: "acme", Name: "demo", FullName: "acme/demo",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	pr, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-pr-force", RepositoryID: repo.ID, Number: 99, Kind: store.WorkItemKindPR,
		State: "open", Title: "feat: force review", Author: "alice", SourceUpdatedAt: time.Now().UTC(), StateHash: "hforce",
	}, nil)
	if err != nil {
		t.Fatalf("upsert pr: %v", err)
	}

	// 1. POST 带 force_deep_review = true 正常排队返回 202
	respForce := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+pr.ID+"/ai-review", `{"force_deep_review":true}`, "127.0.0.1:45008",
		cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if respForce.Code != http.StatusAccepted {
		t.Fatalf("expected 202 with force_deep_review, got %d: %s", respForce.Code, respForce.Body.String())
	}

	// 2. 空 body 请求兼容旧客户端，正常排队返回 202
	// 先解除在途 key 锁定模拟不同 head SHA 或完成后的再次请求
	pr2, _, _ := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-pr-emptybody", RepositoryID: repo.ID, Number: 99, Kind: store.WorkItemKindPR,
		State: "open", Title: "feat: empty body", Author: "alice", SourceUpdatedAt: time.Now().UTC(), StateHash: "hempty",
	}, nil)
	respEmpty := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+pr2.ID+"/ai-review", "", "127.0.0.1:45009",
		cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if respEmpty.Code != http.StatusAccepted && respEmpty.Code != http.StatusConflict {
		t.Fatalf("expected 202 or 409, got %d: %s", respEmpty.Code, respEmpty.Body.String())
	}
}

func TestGetWorkItemAITriage(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	ctx := t.Context()

	// 1. 未生成分诊时返回 404
	resp404 := fixture.request(t, http.MethodGet, "/api/v1/work-items/issue-not-found/ai-triage", "", "127.0.0.1:45011", cookies, nil)
	if resp404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp404.Code)
	}

	// 2. 存入分诊结果后返回 200
	triagePayload := `{"category":"Bug Report","priority":"P1 High","summary":"登录失效","missing_details":["复现步骤"],"suggested_reply":"请补充复现环境","confidence":4}`
	_, err := fixture.store.Settings().Upsert(ctx, store.SystemSetting{
		ID:        "s-triage-1",
		Key:       "ai.issue_triage.issue-101",
		ValueJSON: []byte(triagePayload),
		UpdatedAt: time.Now().UTC(),
		UpdatedBy: "test",
	})
	if err != nil {
		t.Fatalf("upsert setting: %v", err)
	}

	resp200 := fixture.request(t, http.MethodGet, "/api/v1/work-items/issue-101/ai-triage", "", "127.0.0.1:45012", cookies, nil)
	if resp200.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp200.Code, resp200.Body.String())
	}
	if !strings.Contains(resp200.Body.String(), "Bug Report") || !strings.Contains(resp200.Body.String(), "P1 High") {
		t.Fatalf("unexpected body: %s", resp200.Body.String())
	}
}

func TestTriggerWorkItemAITriage(t *testing.T) {
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"category\":\"Bug Report\",\"priority\":\"P0 Blocker\",\"summary\":\"服务无法启动\",\"missing_details\":[],\"suggested_reply\":\"建议查看端口占用\",\"confidence\":5}"}}]}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(stub.Close)

	aiClient := &ai.Client{
		Enabled: true, BaseURL: stub.URL, Model: "mock-model", APIKey: "mock-key",
		TriageEnabled: true,
	}
	fixture := newHTTPTestFixture(t, httpTestOptions{aiClient: aiClient})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	extraHeaders := map[string]string{CSRFHeaderName: csrf.Value}
	ctx := t.Context()
	now := time.Now().UTC()

	// 1. 目标不存在 -> 404
	resp404 := fixture.request(t, http.MethodPost, "/api/v1/work-items/issue-not-found/ai-triage", "{}", "127.0.0.1:45013", cookies, extraHeaders)
	if resp404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp404.Code)
	}

	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-triage-test", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		InstallationID: seedHTTPInstallation(t, fixture.store), MonitorEnabled: true,
		Owner: "owner", Name: "repo", FullName: "owner/repo",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}

	// 2. 目标不是 Issue（如 PR） -> 400
	pr, _, _ := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-pr-for-triage", RepositoryID: repo.ID, Number: 1, Kind: store.WorkItemKindPR, State: "open",
		Title: "pr", Author: "alice", SourceUpdatedAt: now, StateHash: "h1",
	}, nil)
	resp400 := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+pr.ID+"/ai-triage", "{}", "127.0.0.1:45014", cookies, extraHeaders)
	if resp400.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", resp400.Code, resp400.Body.String())
	}

	// 3. 正常触发 Issue 分诊 -> 202 异步入队
	issue, _, _ := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-issue-for-triage", RepositoryID: repo.ID, Number: 2, Kind: store.WorkItemKindIssue, State: "open",
		Title: "启动闪退", Author: "bob", SourceUpdatedAt: now, StateHash: "h2",
	}, nil)
	resp202 := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+issue.ID+"/ai-triage", "{}", "127.0.0.1:45015", cookies, extraHeaders)
	if resp202.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", resp202.Code, resp202.Body.String())
	}
	if !strings.Contains(resp202.Body.String(), "queued") {
		t.Fatalf("unexpected response: %s", resp202.Body.String())
	}

	// 4. 后台完成后 GET 可以拿到刚才存入的分诊数据
	var getResp *httptest.ResponseRecorder
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		getResp = fixture.request(t, http.MethodGet, "/api/v1/work-items/"+issue.ID+"/ai-triage", "", "127.0.0.1:45016", cookies, nil)
		if getResp.Code == http.StatusOK {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if getResp == nil || getResp.Code != http.StatusOK || !strings.Contains(getResp.Body.String(), "P0 Blocker") {
		t.Fatalf("expected stored triage to be retrievable, got %v", getResp)
	}
}

func TestListWorkItemsFiltersByAuthorAndIsBot(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	installationRef := seedHTTPInstallation(t, fixture.store)
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	ctx := t.Context()
	now := time.Now().UTC()

	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		ID: "repo-author-filter-1", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		InstallationID: installationRef,
		Owner:          "acme", Name: "app", FullName: "acme/app",
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}

	for _, item := range []store.WorkItem{
		{
			ID: "wi-alice-1", RepositoryID: repo.ID, Number: 101, Kind: store.WorkItemKindIssue,
			State: "open", Title: "Issue by Alice", Author: "Alice", AuthorIsBot: false,
			SourceUpdatedAt: now, StateHash: "ha1",
		},
		{
			ID: "wi-renovate-1", RepositoryID: repo.ID, Number: 102, Kind: store.WorkItemKindPR,
			State: "open", Title: "PR by Renovate Bot", Author: "renovate[bot]", AuthorIsBot: true,
			SourceUpdatedAt: now, StateHash: "hb1",
		},
		{
			ID: "wi-bob-1", RepositoryID: repo.ID, Number: 103, Kind: store.WorkItemKindIssue,
			State: "open", Title: "Issue by Bob", Author: "Bob", AuthorIsBot: false,
			SourceUpdatedAt: now, StateHash: "hc1",
		},
	} {
		if _, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, item, nil); err != nil {
			t.Fatalf("upsert work item %s: %v", item.ID, err)
		}
	}

	// 1. Filter by author (case-insensitive)
	respAlice := fixture.request(t, http.MethodGet, "/api/v1/work-items?author=alice", "", "127.0.0.1:45020", cookies, nil)
	if respAlice.Code != http.StatusOK {
		t.Fatalf("author=alice status=%d body=%s", respAlice.Code, respAlice.Body.String())
	}
	var alicePage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(respAlice.Body.Bytes(), &alicePage); err != nil {
		t.Fatal(err)
	}
	if alicePage.Total != 1 || len(alicePage.Items) != 1 || alicePage.Items[0].ID != "wi-alice-1" {
		t.Fatalf("expected only wi-alice-1, got total=%d items=%+v", alicePage.Total, alicePage.Items)
	}

	// 2. Filter by is_bot=true
	respBot := fixture.request(t, http.MethodGet, "/api/v1/work-items?is_bot=true", "", "127.0.0.1:45021", cookies, nil)
	if respBot.Code != http.StatusOK {
		t.Fatalf("is_bot=true status=%d body=%s", respBot.Code, respBot.Body.String())
	}
	var botPage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(respBot.Body.Bytes(), &botPage); err != nil {
		t.Fatal(err)
	}
	if botPage.Total != 1 || len(botPage.Items) != 1 || botPage.Items[0].ID != "wi-renovate-1" {
		t.Fatalf("expected only wi-renovate-1, got total=%d items=%+v", botPage.Total, botPage.Items)
	}

	// 3. Filter by is_bot=false
	respHuman := fixture.request(t, http.MethodGet, "/api/v1/work-items?is_bot=false", "", "127.0.0.1:45022", cookies, nil)
	if respHuman.Code != http.StatusOK {
		t.Fatalf("is_bot=false status=%d body=%s", respHuman.Code, respHuman.Body.String())
	}
	var humanPage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(respHuman.Body.Bytes(), &humanPage); err != nil {
		t.Fatal(err)
	}
	if humanPage.Total != 2 || len(humanPage.Items) != 2 {
		t.Fatalf("expected 2 human items, got total=%d items=%+v", humanPage.Total, humanPage.Items)
	}

	// 4. Combined author and is_bot
	respBobHuman := fixture.request(t, http.MethodGet, "/api/v1/work-items?author=Bob&is_bot=false", "", "127.0.0.1:45023", cookies, nil)
	if respBobHuman.Code != http.StatusOK {
		t.Fatalf("author=Bob&is_bot=false status=%d body=%s", respBobHuman.Code, respBobHuman.Body.String())
	}
	var bobHumanPage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(respBobHuman.Body.Bytes(), &bobHumanPage); err != nil {
		t.Fatal(err)
	}
	if bobHumanPage.Total != 1 || len(bobHumanPage.Items) != 1 || bobHumanPage.Items[0].ID != "wi-bob-1" {
		t.Fatalf("expected only wi-bob-1, got total=%d items=%+v", bobHumanPage.Total, bobHumanPage.Items)
	}

	// 5. Contradictory author and is_bot -> empty
	respBobBot := fixture.request(t, http.MethodGet, "/api/v1/work-items?author=Bob&is_bot=true", "", "127.0.0.1:45024", cookies, nil)
	if respBobBot.Code != http.StatusOK {
		t.Fatalf("author=Bob&is_bot=true status=%d body=%s", respBobBot.Code, respBobBot.Body.String())
	}
	var bobBotPage struct {
		Items []store.WorkItem `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(respBobBot.Body.Bytes(), &bobBotPage); err != nil {
		t.Fatal(err)
	}
	if bobBotPage.Total != 0 || len(bobBotPage.Items) != 0 {
		t.Fatalf("expected 0 items, got total=%d items=%+v", bobBotPage.Total, bobBotPage.Items)
	}
}

func TestManualIssueTriageRespectsMonitorCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	aiStarted, aiRelease := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(aiStarted)
		}
		select {
		case <-aiRelease:
		case <-ctx.Done():
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"category\":\"Bug Report\",\"priority\":\"P1 High\",\"summary\":\"Issue summary\",\"suggested_reply\":\"Please provide logs\",\"confidence\":4}"}}]}`))
	}))
	defer stub.Close()
	defer cancel()
	client := &ai.Client{Enabled: true, BaseURL: stub.URL, Model: "mock-model", APIKey: "mock-key", TriageEnabled: true}
	fixture := newHTTPTestFixture(t, httpTestOptions{aiClient: client})
	org, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 2001, AccountID: 2002, AccountType: "Organization",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.store.Installations().SetModuleScope(ctx, org.InstallationID, true, true); err != nil {
		t.Fatal(err)
	}
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, InstallationID: &org.ID, FullName: "org/repo",
		Owner: "org", Name: "repo", MonitorEnabled: true, SyncStatus: store.SyncStatusActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		RepositoryID: repo.ID, Kind: store.WorkItemKindIssue, Number: 1,
		Title: "queued issue", State: "open", SourceUpdatedAt: time.Now(),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)

	s := &server{dependencies: Dependencies{Store: fixture.store, AI: client, Background: ctx}}
	result := make(chan error, 1)
	started := time.Now().UTC()
	go func() { result <- s.runWorkItemAITriage(item, repo, started) }()
	select {
	case <-aiStarted:
	case err := <-result:
		t.Fatalf("triage ended before calling AI: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if err := fixture.store.Installations().SetModuleScope(ctx, org.InstallationID, false, true); err != nil {
		t.Fatal(err)
	}
	rec := fixture.request(t, http.MethodPost, "/api/v1/work-items/"+item.ID+"/ai-triage", "{}", "127.0.0.1:45017",
		cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if rec.Code != http.StatusForbidden {
		t.Errorf("disabled scope queued triage: %d %s", rec.Code, rec.Body)
	}
	if err := s.runWorkItemAITriage(item, repo, started); !errors.Is(err, errRepositoryMonitorScope) {
		t.Fatalf("queued triage did not recheck scope before calling AI: %v", err)
	}

	preview, err := fixture.store.Repositories().PreviewMonitorCleanup(ctx, org.InstallationID, store.MonitorCleanupAll)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.store.Repositories().ApplyMonitorCleanup(ctx, org.InstallationID, store.MonitorCleanupAll, preview.Confirmation); err != nil {
		t.Fatal(err)
	}
	close(aiRelease)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if calls.Load() != 1 {
		t.Fatalf("AI received %d calls, want 1", calls.Load())
	}
	if _, err := fixture.store.Settings().Get(ctx, "ai.issue_triage."+item.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("late AI result recreated cleaned setting: %v", err)
	}
}
