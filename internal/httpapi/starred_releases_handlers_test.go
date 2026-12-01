package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/syncx"
	"github.com/oklog/ulid/v2"
)

// TestStarredReleasesConfigAPI 覆盖配置读取、保存（含用户名归一化）与校验。
func TestStarredReleasesConfigAPI(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)

	// 未认证拒绝。
	unauthorized := fixture.request(t, http.MethodGet, "/api/v1/starred-releases/config", "", "127.0.0.1:45001", nil, nil)
	assertAPIError(t, unauthorized, http.StatusUnauthorized, "unauthorized")

	// 默认值视图。
	getOK := fixture.request(t, http.MethodGet, "/api/v1/starred-releases/config", "", "127.0.0.1:45002", cookies, nil)
	if getOK.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", getOK.Code, getOK.Body.String())
	}
	var view starredReleasesConfigResponse
	if err := json.Unmarshal(getOK.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Username != "" || view.MaxTrackers != 500 || !view.Enabled {
		t.Fatalf("默认视图不正确: %+v", view)
	}
	if view.StarSyncInterval == "" || view.ReleasePollInterval == "" {
		t.Fatalf("默认周期不应为空: %+v", view)
	}

	// 缺少 CSRF 的 PUT 拒绝。
	putMissingCSRF := fixture.request(t, http.MethodPut, "/api/v1/starred-releases/config",
		`{"username":"octocat"}`, "127.0.0.1:45003", cookies, nil)
	assertAPIError(t, putMissingCSRF, http.StatusForbidden, "csrf_failed")

	// 保存：用户名粘贴完整 URL 应归一化，周期/上限/预发布开关一并写入。
	putOK := fixture.request(t, http.MethodPut, "/api/v1/starred-releases/config",
		`{"username":"https://github.com/octocat/","star_sync_interval":"12h","release_poll_interval":"5m","max_trackers":200,"notify_prerelease":true,"enabled":false}`,
		"127.0.0.1:45004", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if putOK.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", putOK.Code, putOK.Body.String())
	}
	if err := json.Unmarshal(putOK.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Username != "octocat" || view.MaxTrackers != 200 || !view.NotifyPrerelease || view.Enabled {
		t.Fatalf("PUT 后视图应反映保存值（用户名归一化、enabled=false）: %+v", view)
	}
	if view.StarSyncInterval != "12h0m0s" || view.ReleasePollInterval != "5m0s" {
		t.Fatalf("周期未生效: %+v", view)
	}

	// 清空用户名应恢复“未配置”状态，供用户退出 Star Release 追踪配置。
	clearUsername := fixture.request(t, http.MethodPut, "/api/v1/starred-releases/config",
		`{"username":""}`, "127.0.0.1:450041", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if clearUsername.Code != http.StatusOK {
		t.Fatalf("清空用户名应成功，status=%d body=%s", clearUsername.Code, clearUsername.Body.String())
	}
	if err := json.Unmarshal(clearUsername.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Username != "" {
		t.Fatalf("清空后用户名应为空: %+v", view)
	}

	// 恢复合法用户名，后续非法输入测试验证不会覆盖它。
	restoreUsername := fixture.request(t, http.MethodPut, "/api/v1/starred-releases/config",
		`{"username":"octocat"}`, "127.0.0.1:450042", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if restoreUsername.Code != http.StatusOK {
		t.Fatalf("恢复用户名应成功，status=%d body=%s", restoreUsername.Code, restoreUsername.Body.String())
	}

	// 非法周期拒绝。
	putBad := fixture.request(t, http.MethodPut, "/api/v1/starred-releases/config",
		`{"release_poll_interval":"25h"}`, "127.0.0.1:45005", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	assertAPIError(t, putBad, http.StatusBadRequest, "validation_failed")

	// 非法用户名字符集拒绝：否则会拼出错误 API 路径，star 同步每轮失败且用户侧无反馈。
	for i, bad := range []string{`"octo cat"`, `"octo/cat"`, `"-octocat"`, `"octocat-"`} {
		rejected := fixture.request(t, http.MethodPut, "/api/v1/starred-releases/config",
			`{"username":`+bad+`}`, "127.0.0.1:45006", cookies, map[string]string{CSRFHeaderName: csrf.Value})
		assertAPIError(t, rejected, http.StatusBadRequest, "validation_failed")
		if !strings.Contains(rejected.Body.String(), `"field":"username"`) {
			t.Fatalf("第 %d 个非法用户名应指明 field=username: %s", i, rejected.Body.String())
		}
	}
	// 拒绝后已保存的合法用户名不被覆盖。
	getAfterBad := fixture.request(t, http.MethodGet, "/api/v1/starred-releases/config", "", "127.0.0.1:45007", cookies, nil)
	if err := json.Unmarshal(getAfterBad.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Username != "octocat" {
		t.Fatalf("非法用户名不应覆盖已保存值: %+v", view)
	}
}

// TestStarredReleasesConfigLastSyncAt缺省 覆盖配置视图的 last_star_sync_at：
// 未装配轮询器（或尚未同步）时字段缺省，装配后由 HTTP 层向管理台暴露同步进度。
func TestStarredReleasesConfigLastSyncAt缺省(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)

	getOK := fixture.request(t, http.MethodGet, "/api/v1/starred-releases/config", "", "127.0.0.1:45011", cookies, nil)
	if getOK.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", getOK.Code, getOK.Body.String())
	}
	var view starredReleasesConfigResponse
	if err := json.Unmarshal(getOK.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.LastStarSyncAt != "" {
		t.Fatalf("未同步时应缺省 last_star_sync_at: %q", view.LastStarSyncAt)
	}

	// 装配轮询器（尚未同步）同样缺省，且不得因 nil 装配（未注入）崩溃。
	withPoller := newHTTPTestFixture(t, httpTestOptions{starPoller: &syncx.StarredReleasePoller{}})
	withPoller.bootstrapAdmin(t)
	pollerCookies := withPoller.login(t, httpTestPassword)
	pollerGet := withPoller.request(t, http.MethodGet, "/api/v1/starred-releases/config", "", "127.0.0.1:45012", pollerCookies, nil)
	if pollerGet.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", pollerGet.Code, pollerGet.Body.String())
	}
	var pollerView starredReleasesConfigResponse
	if err := json.Unmarshal(pollerGet.Body.Bytes(), &pollerView); err != nil {
		t.Fatal(err)
	}
	if pollerView.LastStarSyncAt != "" {
		t.Fatalf("已装配但未同步时应缺省 last_star_sync_at: %q", pollerView.LastStarSyncAt)
	}
}

// TestStarredReleasesSync 覆盖立即同步端点。
func TestStarredReleasesSync(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)

	// 未配置用户名 → started:false。
	syncEmpty := fixture.request(t, http.MethodPost, "/api/v1/starred-releases/sync",
		"", "127.0.0.1:45006", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if syncEmpty.Code != http.StatusOK {
		t.Fatalf("POST status=%d body=%s", syncEmpty.Code, syncEmpty.Body.String())
	}
	var resp struct {
		Started bool `json:"started"`
	}
	if err := json.Unmarshal(syncEmpty.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Started {
		t.Fatal("无用户名时应 started=false")
	}
}

// TestStarredReleasesTrackers 覆盖追踪列表与单仓状态变更。
func TestStarredReleasesTrackers(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()

	now := time.Now().UTC()
	tk := store.StarredRepoTracker{
		ID: ulid.Make().String(), FullName: "octocat/Hello-World", State: store.TrackerStateTracking,
		LastReleaseTag: "v1.0", FirstSeenAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if err := fixture.store.StarredTrackers().Upsert(ctx, tk); err != nil {
		t.Fatal(err)
	}

	// 列表（含分页与 state 筛选）。
	list := fixture.request(t, http.MethodGet, "/api/v1/starred-releases/trackers?page=1&per_page=10", "", "127.0.0.1:45007", cookies, nil)
	if list.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", list.Code, list.Body.String())
	}
	var listResp struct {
		Items []starredTrackerItem `json:"items"`
		Total int                  `json:"total"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].FullName != "octocat/Hello-World" {
		t.Fatalf("列表不正确: %+v", listResp)
	}
	// state 筛选不匹配 → 空。
	filtered := fixture.request(t, http.MethodGet, "/api/v1/starred-releases/trackers?state=disabled", "", "127.0.0.1:45008", cookies, nil)
	var filteredResp struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(filtered.Body.Bytes(), &filteredResp); err != nil {
		t.Fatal(err)
	}
	if filteredResp.Total != 0 {
		t.Fatalf("disabled 筛选应无结果: %+v", filteredResp)
	}

	// 非法状态拒绝。
	badState := fixture.request(t, http.MethodPost, "/api/v1/starred-releases/trackers/"+tk.ID+"/state",
		`{"state":"bogus"}`, "127.0.0.1:45009", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	assertAPIError(t, badState, http.StatusBadRequest, "validation_failed")

	// 停用成功。
	okState := fixture.request(t, http.MethodPost, "/api/v1/starred-releases/trackers/"+tk.ID+"/state",
		`{"state":"disabled"}`, "127.0.0.1:45010", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if okState.Code != http.StatusOK {
		t.Fatalf("POST state status=%d body=%s", okState.Code, okState.Body.String())
	}
	got, err := fixture.store.StarredTrackers().GetByFullName(ctx, "octocat/Hello-World")
	if err != nil || got.State != store.TrackerStateDisabled {
		t.Fatalf("状态应变为 disabled: %+v %v", got, err)
	}
}

// TestStarredReleasesDeleteTracker 覆盖单条追踪记录删除：仅限不可用/停用终态，
// tracking 拒删，删除后记录彻底移除（重新 star 触发同步才会再次注册）。
func TestStarredReleasesDeleteTracker(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := cookieByName(t, cookies, CSRFCookieName)
	ctx := t.Context()
	now := time.Now().UTC()

	up := func(id, fullName, state string) store.StarredRepoTracker {
		tk := store.StarredRepoTracker{
			ID: id, FullName: fullName, State: state,
			FirstSeenAt: now, CreatedAt: now, UpdatedAt: now,
		}
		if err := fixture.store.StarredTrackers().Upsert(ctx, tk); err != nil {
			t.Fatal(err)
		}
		return tk
	}

	tkOk := up("tk-ok", "octocat/unavailable", store.TrackerStateUnavailable)
	tkTracking := up("tk-tracking", "octocat/live", store.TrackerStateTracking)

	// 删除 unavailable 终态记录成功。
	delOK := fixture.request(t, http.MethodDelete, "/api/v1/starred-releases/trackers/"+tkOk.ID,
		"", "127.0.0.1:45020", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	if delOK.Code != http.StatusOK {
		t.Fatalf("DELETE status=%d body=%s", delOK.Code, delOK.Body.String())
	}
	if _, err := fixture.store.StarredTrackers().GetByFullName(ctx, "octocat/unavailable"); err != store.ErrNotFound {
		t.Fatalf("不可用记录应已删除, got %v", err)
	}

	// tracking（正常轮询）记录拒绝删除，防止误删仍在值守的仓库。
	delTracking := fixture.request(t, http.MethodDelete, "/api/v1/starred-releases/trackers/"+tkTracking.ID,
		"", "127.0.0.1:45021", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	assertAPIError(t, delTracking, http.StatusBadRequest, "validation_failed")
	if _, err := fixture.store.StarredTrackers().GetByFullName(ctx, "octocat/live"); err != nil {
		t.Fatalf("tracking 记录不应被删: %v", err)
	}

	// 删除不存在的记录 → 404。
	delMissing := fixture.request(t, http.MethodDelete, "/api/v1/starred-releases/trackers/nope",
		"", "127.0.0.1:45022", cookies, map[string]string{CSRFHeaderName: csrf.Value})
	assertAPIError(t, delMissing, http.StatusNotFound, "not_found")
}
