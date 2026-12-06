package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

type tasksListResponse struct {
	Items    []TaskRunSummary `json:"items"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
	Total    int              `json:"total"`
	Overview taskOverview     `json:"overview"`
}

func TestTasksAPIEmptyStateAndCapabilities(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	srv := &server{dependencies: Dependencies{Store: fixture.store}}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
	rec := httptest.NewRecorder()
	srv.handleListTasks(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tasks status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var resp tasksListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Total != len(allTaskModules) || len(resp.Items) != len(allTaskModules) {
		t.Fatalf("expected %d modules, got total=%d len=%d", len(allTaskModules), resp.Total, len(resp.Items))
	}

	for _, item := range resp.Items {
		if item.Status != taskStatusNeverRun {
			t.Errorf("module %s expected status=%q, got %q", item.Module, taskStatusNeverRun, item.Status)
		}
		if item.StartedAt != nil || item.FinishedAt != nil || item.RunID != "" {
			t.Errorf("module %s should not fabricate run metadata when never run: %+v", item.Module, item)
		}
		wantControl := item.Module == taskModuleForkSync
		if item.Capabilities.Cancel != wantControl || item.Capabilities.Retry != wantControl {
			t.Errorf("module %s capabilities = %+v, want cancel/retry=%v", item.Module, item.Capabilities, wantControl)
		}
		if item.Drilldown.Module != item.Module || item.Drilldown.Path == "" {
			t.Errorf("module %s missing drilldown info: %+v", item.Module, item.Drilldown)
		}
	}
}

func TestTasksAPIAggregationFiltersAndPagination(t *testing.T) {
	ctx := t.Context()
	fixture := newHTTPTestFixture(t, httpTestOptions{})

	// 1. Fork Sync 持久化运行 + 失败项
	run, err := fixture.store.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{
		ID:      "run-fork-1",
		Trigger: "manual",
		Mode:    "sync",
	})
	if err != nil {
		t.Fatalf("enqueue fork sync run: %v", err)
	}
	claimed, err := fixture.store.ForkSyncRuns().ClaimNext(ctx)
	if err != nil {
		t.Fatalf("claim fork sync run: %v", err)
	}
	if err := fixture.store.ForkSyncRuns().AddItems(ctx, claimed.ID, claimed.ClaimToken, []store.ForkSyncRunItem{
		{
			ID:             "item-1",
			RunID:          claimed.ID,
			GitHubRepoID:   1001,
			Repository:     "octo/fork-a",
			ParentFullName: "up/fork-a",
			Strategy:       "direct",
			Status:         "queued",
		},
	}); err != nil {
		t.Fatalf("add fork sync item: %v", err)
	}
	if err := fixture.store.ForkSyncRuns().StartItem(ctx, claimed.ID, claimed.ClaimToken, "item-1"); err != nil {
		t.Fatalf("start fork sync item: %v", err)
	}
	if err := fixture.store.ForkSyncRuns().FinishItem(ctx, claimed.ID, claimed.ClaimToken, store.ForkSyncRunItem{
		ID:           "item-1",
		Status:       "failed",
		ErrorCode:    "upstream_conflict",
		ErrorMessage: "merge conflict on main",
	}); err != nil {
		t.Fatalf("finish fork sync item: %v", err)
	}
	if err := fixture.store.ForkSyncRuns().Finish(ctx, claimed.ID, claimed.ClaimToken, taskStatusFailed); err != nil {
		t.Fatalf("finish fork sync run: %v", err)
	}

	// 2. Reconcile 活跃租约 -> running
	if _, ok, err := fixture.store.Leases().Acquire(ctx, "reconcile", "worker-test", 5*time.Minute); err != nil || !ok {
		t.Fatalf("acquire reconcile lease: ok=%v err=%v", ok, err)
	}

	// 3. Notification Outbox 投递状态（1 sent + 1 dead -> partial_failed）
	ch, err := fixture.store.Channels().Upsert(ctx, store.NotificationChannel{
		ID:          "ch-1",
		ChannelType: "webhook",
		Name:        "test-webhook",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("upsert channel: %v", err)
	}
	if _, err := fixture.store.Outbox().Create(ctx, store.NotificationOutbox{
		ID:             "out-sent",
		ChannelID:      ch.ID,
		AggregateKey:   "agg-1",
		IdempotencyKey: "idem-1",
		Status:         store.OutboxSent,
		Title:          "sent",
	}); err != nil {
		t.Fatalf("create sent outbox: %v", err)
	}
	if _, err := fixture.store.Outbox().Create(ctx, store.NotificationOutbox{
		ID:             "out-dead",
		ChannelID:      ch.ID,
		AggregateKey:   "agg-2",
		IdempotencyKey: "idem-2",
		Status:         store.OutboxDead,
		LastErrorCode:  "webhook_http_500",
		Title:          "dead",
	}); err != nil {
		t.Fatalf("create dead outbox: %v", err)
	}

	srv := &server{dependencies: Dependencies{Store: fixture.store}}

	// 按 module 筛选 fork_sync,reconcile,notification_delivery
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?module=fork_sync,reconcile,notification_delivery", nil)
	rec := httptest.NewRecorder()
	srv.handleListTasks(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET filtered tasks status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp tasksListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Total != 3 || len(resp.Items) != 3 {
		t.Fatalf("expected 3 items, got %+v", resp)
	}

	byMod := make(map[string]TaskRunSummary, len(resp.Items))
	for _, it := range resp.Items {
		byMod[it.Module] = it
	}

	fs := byMod[taskModuleForkSync]
	if fs.RunID != run.ID || fs.Status != taskStatusFailed || fs.Total != 1 || fs.Processed != 1 || fs.Failed != 1 || fs.ErrorCode != "upstream_conflict" || fs.Drilldown.RunID != run.ID {
		t.Errorf("unexpected fork_sync summary: %+v", fs)
	}
	rc := byMod[taskModuleReconcile]
	if rc.Status != taskStatusRunning || rc.StartedAt == nil || rc.Capabilities.Cancel || rc.Capabilities.Retry {
		t.Errorf("unexpected reconcile summary: %+v", rc)
	}
	nd := byMod[taskModuleNotificationDelivery]
	if nd.Status != taskStatusPartialFailed || nd.Total != 2 || nd.Processed != 2 || nd.Failed != 1 || nd.ErrorCode != "webhook_http_500" || nd.Capabilities.Cancel || nd.Capabilities.Retry {
		t.Errorf("unexpected notification_delivery summary: %+v", nd)
	}

	// 按 status 筛选 + 分页
	reqPage := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?status=never_run&page=1&page_size=2", nil)
	recPage := httptest.NewRecorder()
	srv.handleListTasks(recPage, reqPage)
	if recPage.Code != http.StatusOK {
		t.Fatalf("GET paged tasks status = %d", recPage.Code)
	}
	var pageResp tasksListResponse
	if err := json.Unmarshal(recPage.Body.Bytes(), &pageResp); err != nil {
		t.Fatalf("decode paged response: %v", err)
	}
	if pageResp.Total != 3 || len(pageResp.Items) != 2 || pageResp.Page != 1 || pageResp.PageSize != 2 {
		t.Fatalf("unexpected paged result: %+v", pageResp)
	}

	if overview := pageResp.Overview; overview.Total != 6 || overview.Running != 1 || overview.Failed != 2 || overview.NeverRun != 3 {
		t.Errorf("overview should be independent of status and page: %+v", overview)
	}

	// 非法参数返回统一错误体
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?module=unknown_mod", nil)
	badRec := httptest.NewRecorder()
	srv.handleListTasks(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid module, got %d", badRec.Code)
	}
	var errResp apiErrorResponse
	if err := json.Unmarshal(badRec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if errResp.ErrorCode != errorCodeValidationFailed {
		t.Fatalf("expected error_code=%q, got %q", errorCodeValidationFailed, errResp.ErrorCode)
	}
}

func TestTasksStarredLeaseDoesNotReportBothPollsRunning(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	if _, ok, err := fixture.store.Leases().Acquire(t.Context(), "starred_poll", "worker-test", time.Minute); err != nil || !ok {
		t.Fatalf("acquire lease: ok=%v err=%v", ok, err)
	}
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?module=starred_poll,release_poll", nil)
	rec := httptest.NewRecorder()
	srv.handleListTasks(rec, req)
	var resp tasksListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(resp.Items) != 2 || resp.Overview.Running != 0 || resp.Overview.NeverRun != 2 {
		t.Fatalf("shared lease does not identify the running operation: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTasksAPIRequiresAdminSessionAndOpenAPIRegistered(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})

	// 未认证访问 /api/v1/tasks 应返回 401
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
	unauthRec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/v1/tasks, got %d", unauthRec.Code)
	}

	// 验证 OpenAPI 包含 /api/v1/tasks
	openapiReq := httptest.NewRequest(http.MethodGet, "/openapi.json", nil)
	openapiRec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(openapiRec, openapiReq)
	if openapiRec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json status = %d", openapiRec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(openapiRec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode openapi: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	if _, ok := paths["/api/v1/tasks"]; !ok {
		t.Fatalf("expected /api/v1/tasks registered in OpenAPI paths")
	}
}

func TestTasksForkSyncUsesUnifiedStatuses(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	ctx := t.Context()
	runs := fixture.store.ForkSyncRuns()
	for _, tc := range []struct {
		stored string
		filter string
	}{
		{"completed", "succeeded"},
		{"partial_success", "partial_failed"},
		{"skipped", "skipped"},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			run, err := runs.Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "sync"})
			if err != nil {
				t.Fatal(err)
			}
			claimed, err := runs.ClaimNext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			item := store.ForkSyncRunItem{ID: claimed.ID, GitHubRepoID: 1001, Repository: "octo/fork", Status: "queued"}
			if err := runs.AddItems(ctx, claimed.ID, claimed.ClaimToken, []store.ForkSyncRunItem{item}); err != nil {
				t.Fatal(err)
			}
			if err := runs.StartItem(ctx, claimed.ID, claimed.ClaimToken, item.ID); err != nil {
				t.Fatal(err)
			}
			item.Status = "synced"
			if tc.stored == "skipped" {
				item.Status = "skipped"
			}
			if err := runs.FinishItem(ctx, claimed.ID, claimed.ClaimToken, item); err != nil {
				t.Fatal(err)
			}
			if err := runs.Finish(ctx, claimed.ID, claimed.ClaimToken, tc.stored); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?module=fork_sync&status="+tc.filter, nil)
			rec := httptest.NewRecorder()
			srv.handleListTasks(rec, req)
			var result tasksListResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || result.Total != 1 || len(result.Items) != 1 {
				t.Fatalf("expected one %s run, got %d %s", tc.filter, rec.Code, rec.Body.String())
			}
			got := result.Items[0]
			wantSucceeded := 1
			if tc.stored == "skipped" {
				wantSucceeded = 0
			}
			if got.RunID != run.ID || got.Status != tc.filter || got.Processed != 1 || got.Succeeded != wantSucceeded {
				t.Fatalf("unexpected task summary: %+v", got)
			}
		})
	}
}
