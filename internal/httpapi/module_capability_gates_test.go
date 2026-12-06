package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/ai"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/go-chi/chi/v5"
)

func TestInstallationCapabilitiesRejectsForeignRepository(t *testing.T) {
	ctx := t.Context()
	fixture := newHTTPTestFixture(t, httpTestOptions{})

	inst1, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 7001,
		AccountID:      8001,
		AccountLogin:   "owner-one",
		AccountType:    "User",
	})
	if err != nil {
		t.Fatalf("upsert installation 1: %v", err)
	}
	inst2, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 7002,
		AccountID:      8002,
		AccountLogin:   "owner-two",
		AccountType:    "Organization",
	})
	if err != nil {
		t.Fatalf("upsert installation 2: %v", err)
	}
	foreignRepo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		Type:           store.RepositoryTypeInstallation,
		InstallationID: &inst2.ID,
		FullName:       "owner-two/secret",
		Owner:          "owner-two",
		Name:           "secret",
		MonitorEnabled: true,
	})
	if err != nil {
		t.Fatalf("upsert foreign repo: %v", err)
	}

	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	route := chi.NewRouteContext()
	route.URLParams.Add("id", "7001")
	payload := `{"module":"issues","repository_id":"` + foreignRepo.ID + `","enabled":false}`
	req := httptest.NewRequest(http.MethodPut, "/api/v1/github/installations/7001/capabilities", bytes.NewBufferString(payload)).
		WithContext(context.WithValue(ctx, chi.RouteCtxKey, route))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.handleUpdateInstallationCapabilities(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign repository_id, got %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := fixture.store.ModuleCapabilities().Get(ctx, inst1.AccountID, foreignRepo.ID, store.ModuleIssues); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected no capability policy written for foreign repo, got err=%v", err)
	}
}

func TestTMAActionDeniedWhenModuleWriteDisabled(t *testing.T) {
	ctx := t.Context()
	fixture := newHTTPTestFixture(t, httpTestOptions{})

	inst, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 7101,
		AccountID:      8101,
		AccountLogin:   "tma-owner",
		AccountType:    "User",
		MonitorEnabled: true,
	})
	if err != nil {
		t.Fatalf("upsert installation: %v", err)
	}
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		Type:           store.RepositoryTypeInstallation,
		InstallationID: &inst.ID,
		FullName:       "tma-owner/app",
		Owner:          "tma-owner",
		Name:           "app",
		MonitorEnabled: true,
		ActionsEnabled: true,
		PrEnabled:      true,
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	if _, err := fixture.store.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         inst.AccountID,
		Module:            store.ModuleActions,
		Enabled:           true,
		AutoEnabled:       true,
		ManualReadEnabled: true,
		WriteEnabled:      false,
	}); err != nil {
		t.Fatalf("upsert actions capability: %v", err)
	}
	if _, err := fixture.store.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         inst.AccountID,
		Module:            store.ModulePullRequests,
		Enabled:           true,
		AutoEnabled:       true,
		ManualReadEnabled: true,
		WriteEnabled:      false,
	}); err != nil {
		t.Fatalf("upsert pr capability: %v", err)
	}

	runID := int64(99001)
	prNum := int64(42)
	workflowEvent, err := fixture.store.Events().Create(ctx, store.Event{
		ID:                "ev-tma-gate-workflow-1",
		DedupeFingerprint: "tma-gate-workflow-1",
		RepositoryID:      &repo.ID,
		Kind:              store.WorkflowRunKind,
		WorkflowRunID:     &runID,
		Title:             "CI failed",
		OccurredAt:        time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("insert workflow event: %v", err)
	}
	prEvent, err := fixture.store.Events().Create(ctx, store.Event{
		ID:                "ev-tma-gate-pr-1",
		DedupeFingerprint: "tma-gate-pr-1",
		RepositoryID:      &repo.ID,
		Kind:              store.WorkItemKindPR,
		SubjectNumber:     &prNum,
		Title:             "Update docs",
		OccurredAt:        time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("insert pr event: %v", err)
	}

	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	cases := []struct {
		name    string
		payload map[string]any
		module  string
	}{
		{
			name:    "workflow_rerun denied",
			payload: map[string]any{"event_id": workflowEvent.ID, "action": "workflow_rerun"},
			module:  store.ModuleActions,
		},
		{
			name:    "pr_comment denied",
			payload: map[string]any{"event_id": prEvent.ID, "action": "pr_comment", "comment_body": "LGTM"},
			module:  store.ModulePullRequests,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.payload)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/tma/action", bytes.NewReader(raw))
			req = req.WithContext(context.WithValue(req.Context(), tmaUserCtxKey{}, &TelegramUser{ID: 12345, Username: "tester"}))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.handleTMAAction(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d body=%s", rec.Code, rec.Body.String())
			}
			if !bytes.Contains(rec.Body.Bytes(), []byte("module_write_disabled")) {
				t.Fatalf("expected module_write_disabled in response body, got %s", rec.Body.String())
			}
		})
	}
}

func TestManualIssueTriageDeniedWhenIssuesModuleDisabled(t *testing.T) {
	ctx := t.Context()
	fixture := newHTTPTestFixture(t, httpTestOptions{})

	inst, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 7201,
		AccountID:      8201,
		AccountLogin:   "triage-owner",
		AccountType:    "User",
		MonitorEnabled: true,
	})
	if err != nil {
		t.Fatalf("upsert installation: %v", err)
	}
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		Type:           store.RepositoryTypeInstallation,
		InstallationID: &inst.ID,
		FullName:       "triage-owner/repo",
		Owner:          "triage-owner",
		Name:           "repo",
		MonitorEnabled: true,
		IssuesEnabled:  true,
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}
	if _, err := fixture.store.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         inst.AccountID,
		Module:            store.ModuleIssues,
		Enabled:           false,
		AutoEnabled:       false,
		ManualReadEnabled: false,
		WriteEnabled:      false,
	}); err != nil {
		t.Fatalf("upsert issues capability: %v", err)
	}
	item, _, err := fixture.store.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		RepositoryID:    repo.ID,
		Kind:            store.WorkItemKindIssue,
		Number:          7,
		Title:           "Bug report",
		State:           "open",
		Author:          "alice",
		SourceUpdatedAt: time.Now().UTC(),
	}, nil)
	if err != nil {
		t.Fatalf("upsert work item: %v", err)
	}

	srv := &server{dependencies: Dependencies{
		Store: fixture.store,
		AI:    &ai.Client{Enabled: true, APIKey: "test-key", TriageEnabled: true},
	}}
	route := chi.NewRouteContext()
	route.URLParams.Add("id", item.ID)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/work-items/"+item.ID+"/ai-triage", nil).
		WithContext(context.WithValue(ctx, chi.RouteCtxKey, route))
	rec := httptest.NewRecorder()
	srv.handleTriggerWorkItemAITriage(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected disabled module to reject triage at submission, got %d %s", rec.Code, rec.Body)
	}
	err = srv.runWorkItemAITriage(item, repo, time.Now().UTC())
	if !errors.Is(err, errRepositoryMonitorScope) {
		t.Fatalf("expected errRepositoryMonitorScope, got %v", err)
	}
}
