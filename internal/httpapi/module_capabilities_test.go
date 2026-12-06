package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/go-chi/chi/v5"
)

func TestInstallationCapabilitiesAPIGetUpdateAndAudit(t *testing.T) {
	ctx := t.Context()
	fixture := newHTTPTestFixture(t, httpTestOptions{})

	inst, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 707,
		AccountID:      808,
		AccountLogin:   "octo-user",
		AccountType:    "User",
	})
	if err != nil {
		t.Fatalf("upsert installation: %v", err)
	}

	srv := &server{dependencies: Dependencies{Store: fixture.store}}

	// 1. GET 默认矩阵（6 个模块）
	route := chi.NewRouteContext()
	route.URLParams.Add("id", "707")
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/github/installations/707/capabilities", nil).
		WithContext(context.WithValue(ctx, chi.RouteCtxKey, route))
	getRec := httptest.NewRecorder()
	srv.handleGetInstallationCapabilities(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET capabilities status = %d, body = %s", getRec.Code, getRec.Body.String())
	}
	var matrixResp struct {
		InstallationID int64                       `json:"installation_id"`
		AccountID      int64                       `json:"account_id"`
		Items          []store.ResolvedModuleScope `json:"items"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &matrixResp); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if matrixResp.AccountID != inst.AccountID || len(matrixResp.Items) != len(store.AllCapabilityModules) {
		t.Fatalf("unexpected matrix response: %+v", matrixResp)
	}

	// 2. PUT 更新 ai_review：关闭自动任务，保留手动只读，禁止写操作
	putRoute := chi.NewRouteContext()
	putRoute.URLParams.Add("id", "707")
	payload := `{"module":"ai_review","enabled":true,"auto_enabled":false,"manual_read_enabled":true,"write_enabled":false}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/github/installations/707/capabilities", bytes.NewBufferString(payload)).
		WithContext(context.WithValue(ctx, chi.RouteCtxKey, putRoute))
	putReq.Header.Set("Content-Type", "application/json")
	putRec := httptest.NewRecorder()
	srv.handleUpdateInstallationCapabilities(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT capabilities status = %d, body = %s", putRec.Code, putRec.Body.String())
	}
	var updated store.ResolvedModuleScope
	if err := json.Unmarshal(putRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if !updated.Allowed || updated.AutoEnabled || !updated.ManualReadAllowed || updated.WriteAllowed || updated.Source != store.CapabilitySourceAccount {
		t.Fatalf("unexpected updated scope: %+v", updated)
	}

	// 3. 验证审计日志已写入
	audits, err := fixture.store.Audits().List(ctx, 10, 0)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	found := false
	for _, a := range audits {
		if a.Action == "installation.module_capability.update" && a.TargetID == "808" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected audit log for installation.module_capability.update, got %+v", audits)
	}
}
