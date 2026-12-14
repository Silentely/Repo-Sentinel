package normalizer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

func TestProcessEmptyPayloadReturnsError(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "empty.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	proc := &normalizer.Processor{Store: data}
	_, err = proc.Process(t.Context(), "issues", "d-empty", nil)
	if err == nil || !strings.Contains(err.Error(), "empty payload") {
		t.Fatalf("期望 empty payload 错误，实际: %v", err)
	}
}

func TestProcessIssueOpenedCreatesEvent(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "n.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	payload, _ := json.Marshal(map[string]any{
		"action": "opened",
		"issue": map[string]any{
			"number":     7,
			"title":      "hello",
			"state":      "open",
			"html_url":   "https://github.com/acme/demo/issues/7",
			"user":       map[string]any{"login": "alice"},
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"labels":     []any{},
			"assignees":  []any{},
		},
		"repository": map[string]any{
			"id":             99,
			"name":           "demo",
			"full_name":      "acme/demo",
			"private":        false,
			"html_url":       "https://github.com/acme/demo",
			"default_branch": "main",
			"owner":          map[string]any{"login": "acme"},
		},
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "issues", "delivery-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event == nil {
		t.Fatal("期望产生事件")
	}
	if res.Repository == nil || res.Repository.FullName != "acme/demo" {
		t.Fatalf("仓库不正确: %+v", res.Repository)
	}
	// 基线中应抑制通知
	if !res.SuppressNotify {
		t.Fatal("新仓库应处于基线抑制")
	}
}

func TestIssueOpenedAfterOtherEvents(t *testing.T) {
	for _, prior := range []struct {
		name, action, updatedAt, state, title string
	}{
		{"status changed", "status_changed", "2026-12-13T17:54:15Z", "open", "original"},
		{"labeled", "labeled", "2026-12-13T17:54:15Z", "open", "original"},
		{"newer closed", "closed", "2026-12-13T18:00:00Z", "closed", "newer"},
	} {
		t.Run(prior.name, func(t *testing.T) {
			data := openProcessStore(t)
			repo := seedActiveDemoRepo(t, data)
			proc := &normalizer.Processor{Store: data}
			payload := func(action, updatedAt, state, title string) []byte {
				t.Helper()
				raw, err := json.Marshal(map[string]any{
					"action": action, "repository": demoRepoPayload(false),
					"sender": map[string]any{"login": "alice", "type": "User"},
					"issue": map[string]any{
						"number": 21, "title": title, "state": state, "updated_at": updatedAt,
						"user": map[string]any{"login": "alice", "type": "User"},
						"body": "original body", "html_url": "https://github.com/acme/demo/issues/21",
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				return raw
			}
			_, err := proc.Process(t.Context(), "issues", "prior", payload(prior.action, prior.updatedAt, prior.state, prior.title))
			if err != nil {
				t.Fatal(err)
			}
			opened := payload("opened", "2026-12-13T17:54:15Z", "open", "original")
			result, err := proc.Process(t.Context(), "issues", "opened", opened)
			if err != nil {
				t.Fatal(err)
			}
			if result.Event == nil || result.Event.Action != "opened" || result.Event.Title != "original" || result.Event.PayloadSummary["body"] != "original body" || result.SuppressNotify {
				t.Fatalf("乱序后应生成带原始正文的新 Issue 事件: %+v", result)
			}
			item, err := data.WorkItems().GetByRepoNumber(t.Context(), repo.ID, 21)
			if err != nil {
				t.Fatal(err)
			}
			if item.State != prior.state || item.Title != prior.title {
				t.Fatalf("工作项快照发生回退: %+v", item)
			}
			replay, err := proc.Process(t.Context(), "issues", "opened-retry", opened)
			if err != nil {
				t.Fatal(err)
			}
			if replay.Event != nil {
				t.Fatalf("重复投递不应生成新事件: %+v", replay.Event)
			}
		})
	}
}

func TestPullRequestLifecycleAfterSnapshot(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	p := &normalizer.Processor{Store: data}
	for i, tc := range []struct {
		action, sha string
		newEvent    bool
	}{
		{"labeled", "first", true},
		{"opened", "first", true},
		{"synchronize", "second", true},
		{"synchronize", "third", true},
		{"synchronize", "second", false},
	} {
		raw, err := json.Marshal(map[string]any{
			"action": tc.action, "repository": demoRepoPayload(false),
			"pull_request": map[string]any{
				"number": 21, "title": "original", "state": "open", "updated_at": "2026-12-13T17:54:15Z",
				"head": map[string]any{"sha": tc.sha}, "user": map[string]any{"login": "alice"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Process(t.Context(), "pull_request", fmt.Sprint(i), raw)
		if err != nil {
			t.Fatal(err)
		}
		if (res.Event != nil) != tc.newEvent || (res.Event != nil && res.Event.Action != tc.action) {
			t.Fatalf("事件 %s / %s: %+v", tc.action, tc.sha, res)
		}
	}
	if _, err := data.WorkItems().GetByRepoNumber(t.Context(), repo.ID, 21); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowCompletedAfterNewerAttempt(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	p := &normalizer.Processor{Store: data}
	for i, tc := range []struct {
		attempt                               int
		action, status, conclusion, updatedAt string
		newEvent                              bool
	}{
		{2, "in_progress", "in_progress", "", "2026-12-13T17:54:16Z", false},
		{1, "completed", "completed", "failure", "2026-12-13T17:54:15Z", true},
		{1, "completed", "completed", "failure", "2026-12-13T17:54:15Z", false},
		{2, "completed", "completed", "failure", "2026-12-13T17:54:17Z", true},
	} {
		raw, err := json.Marshal(map[string]any{
			"action": tc.action, "repository": demoRepoPayload(false),
			"workflow_run": map[string]any{
				"id": 21, "workflow_id": 7, "name": "CI", "status": tc.status, "conclusion": tc.conclusion,
				"run_attempt": tc.attempt, "updated_at": tc.updatedAt, "head_branch": "main",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := p.Process(t.Context(), "workflow_run", fmt.Sprint(i), raw)
		if err != nil {
			t.Fatal(err)
		}
		if (res.Event != nil) != tc.newEvent || (res.Event != nil && res.Event.WorkflowConclusion != "failure") {
			t.Fatalf("Actions 事件 %s / %d: %+v", tc.action, tc.attempt, res)
		}
		snapshot, err := data.WorkflowRuns().GetByRepoRunID(t.Context(), repo.ID, 21)
		if err != nil || snapshot.RunAttempt != 2 {
			t.Fatalf("运行快照发生回退: %+v, %v", snapshot, err)
		}
	}
}

func TestSecurityAlertCreatedAfterReconciledSnapshot(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	p := &normalizer.Processor{Store: data}
	updatedAt := time.Date(2026, 12, 13, 17, 54, 15, 0, time.UTC)
	if _, _, err := data.SecurityAlerts().UpsertIfNewer(t.Context(), store.SecurityAlert{
		RepositoryID: repo.ID, AlertKind: store.AlertKindCodeScanning, AlertNumber: 21, State: "open",
		Severity: "high", RuleOrDependency: "rule", SourceUpdatedAt: updatedAt,
		StateHash: normalizer.StateHash(store.AlertKindCodeScanning, "open", "high", "rule", ""),
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"action": "created", "repository": demoRepoPayload(false),
		"alert": map[string]any{
			"number": 21, "state": "open", "updated_at": updatedAt, "severity": "high", "rule": map[string]any{"id": "rule"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		res, err := p.Process(t.Context(), "code_scanning_alert", fmt.Sprint(i), raw)
		if err != nil {
			t.Fatal(err)
		}
		if (res.Event != nil) != (i == 0) || (res.Event != nil && res.Event.Action != "created") {
			t.Fatalf("安全告警第 %d 次处理: %+v", i+1, res)
		}
	}
}

// demoRepoPayload 构造 acme/demo 的 repository 载荷；archived 控制 GitHub 侧归档标记。
func demoRepoPayload(archived bool) map[string]any {
	return map[string]any{
		"id":             99,
		"name":           "demo",
		"full_name":      "acme/demo",
		"private":        false,
		"archived":       archived,
		"html_url":       "https://github.com/acme/demo",
		"default_branch": "main",
		"owner":          map[string]any{"login": "acme"},
	}
}

// seedActiveDemoRepo 预置 acme/demo 为 active 状态（能力开关取 schema 默认值 true）。
func seedActiveDemoRepo(t *testing.T, data store.Store) store.Repository {
	t.Helper()
	repo, err := data.Repositories().Upsert(t.Context(), store.Repository{
		ID: "repo-demo", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "acme", Name: "demo", FullName: "acme/demo",
		HTMLURL: "https://github.com/acme/demo",
	})
	if err != nil {
		t.Fatalf("seed repo: %v", err)
	}
	return repo
}

func openProcessStore(t *testing.T) store.Store {
	t.Helper()
	dbURL := "file:" + filepath.Join(t.TempDir(), "n.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })
	return data
}

// 关闭 Actions 开关的仓库收到 workflow_run：不写 WorkflowRun、不建事件。
func TestProcessWorkflowRunRespectsActionsToggle(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	off := false
	if err := data.Repositories().UpdateSettings(t.Context(), repo.ID, store.RepositorySettings{ActionsEnabled: &off}); err != nil {
		t.Fatal(err)
	}

	conclusion := "failure"
	payload, _ := json.Marshal(map[string]any{
		"action": "completed",
		"workflow_run": map[string]any{
			"id": 12345, "name": "ci", "workflow_id": 77, "run_number": 9,
			"event": "push", "status": "completed", "conclusion": conclusion,
			"html_url":    "https://github.com/acme/demo/actions/runs/12345",
			"head_branch": "main", "head_sha": "abc1234", "run_attempt": 1,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"actor":      map[string]any{"login": "alice"},
		},
		"repository": demoRepoPayload(false),
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "workflow_run", "delivery-actions-off", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event != nil {
		t.Fatalf("Actions 关闭不应产生事件: %+v", res.Event)
	}
	if !res.SuppressNotify {
		t.Fatal("关闭的开关必须抑制通知")
	}
	_, page, err := data.WorkflowRuns().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10, RepositoryID: repo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 {
		t.Fatalf("Actions 关闭不应落库 WorkflowRun，got total=%d", page.Total)
	}
}

// 全局 feature.actions 关闭时：即使仓库级 Actions 仍开启，也不落库、不建事件。
func TestProcessWorkflowRunRespectsGlobalFeatureActions(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	raw, _ := json.Marshal(false)
	if _, err := data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: "set-actions-off", Key: store.SettingFeatureActions, ValueJSON: raw,
		UpdatedAt: time.Now().UTC(), UpdatedBy: "test",
	}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"action": "completed",
		"workflow_run": map[string]any{
			"id": 99901, "name": "质量守卫", "workflow_id": 88, "run_number": 3,
			"event": "push", "status": "completed", "conclusion": "cancelled",
			"html_url":    "https://github.com/acme/demo/actions/runs/99901",
			"head_branch": "main", "head_sha": "def5678", "run_attempt": 1,
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"actor":      map[string]any{"login": "alice"},
		},
		"repository": demoRepoPayload(false),
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "workflow_run", "delivery-global-actions-off", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event != nil {
		t.Fatalf("全局 Actions 关闭不应产生事件: %+v", res.Event)
	}
	if !res.SuppressNotify {
		t.Fatal("全局关闭必须抑制通知")
	}
	// 仓库级开关仍为 true，证明拦截来自全局而非仓级。
	got, err := data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ActionsEnabled {
		t.Fatal("本用例要求仓库级 Actions 仍开启")
	}
	_, page, err := data.WorkflowRuns().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10, RepositoryID: repo.ID})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 {
		t.Fatalf("全局 Actions 关闭不应落库 WorkflowRun，got total=%d", page.Total)
	}
}

// TestProcessIngestSkipLogsReason 采集跳过是"收到事件但没写数据"的静默路径：
// 注入 Logger 后必须输出 Debug 留痕并带具体原因（feature_disabled/capability_off 等），
// 否则用户开关与仓库状态变化无法从日志反推。
func TestProcessIngestSkipLogsReason(t *testing.T) {
	data := openProcessStore(t)
	// 预置仓库使载荷能解析到 acme/demo（全局开关关闭才是跳过原因）。
	seedActiveDemoRepo(t, data)
	raw, _ := json.Marshal(false)
	if _, err := data.Settings().Upsert(t.Context(), store.SystemSetting{
		ID: "set-issues-off", Key: store.SettingFeatureIssues, ValueJSON: raw,
		UpdatedAt: time.Now().UTC(), UpdatedBy: "test",
	}); err != nil {
		t.Fatal(err)
	}

	var logBuffer bytes.Buffer
	proc := &normalizer.Processor{
		Store:  data,
		Logger: slog.New(slog.NewJSONHandler(&logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	payload, _ := json.Marshal(map[string]any{
		"action": "opened",
		"issue": map[string]any{
			"number": 3, "title": "hello", "state": "open",
			"html_url":   "https://github.com/acme/demo/issues/3",
			"user":       map[string]any{"login": "alice"},
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"labels":     []any{}, "assignees": []any{},
		},
		"repository": demoRepoPayload(false),
	})
	if _, err := proc.Process(t.Context(), "issues", "delivery-skip-log", payload); err != nil {
		t.Fatal(err)
	}

	logs := logBuffer.String()
	for _, want := range []string{`"msg":"webhook ingest skipped"`, `"repo":"acme/demo"`, `"kind":"issue"`, `"reason":"feature_disabled"`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("跳过留痕应包含 %s，实际: %s", want, logs)
		}
	}
}

// 已归档仓库的 PR 事件：不更新数据、不建事件。
func TestProcessSkipsArchivedRepo(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	archived := true
	if err := data.Repositories().UpdateSettings(t.Context(), repo.ID, store.RepositorySettings{IsArchived: &archived}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"action": "opened",
		"pull_request": map[string]any{
			"number": 11, "title": "archived pr", "state": "open",
			"html_url":   "https://github.com/acme/demo/pull/11",
			"user":       map[string]any{"login": "alice"},
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"labels":     []any{}, "assignees": []any{},
		},
		"repository": demoRepoPayload(false),
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "pull_request", "delivery-archived-pr", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event != nil {
		t.Fatalf("已归档仓库不应产生事件: %+v", res.Event)
	}
	if _, err := data.WorkItems().GetByRepoNumber(t.Context(), repo.ID, 11); err == nil {
		t.Fatal("已归档仓库不应落库 WorkItem")
	}
}

// GitHub 侧归档（payload.repository.archived=true）必须联动收口：
// sync_status=archived、开关全关，且该事件自身不再被采集。
func TestProcessLinksGitHubSideArchive(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)

	payload, _ := json.Marshal(map[string]any{
		"action": "opened",
		"issue": map[string]any{
			"number": 21, "title": "late issue", "state": "open",
			"html_url":   "https://github.com/acme/demo/issues/21",
			"user":       map[string]any{"login": "alice"},
			"updated_at": time.Now().UTC().Format(time.RFC3339),
			"labels":     []any{}, "assignees": []any{},
		},
		"repository": demoRepoPayload(true),
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "issues", "delivery-gh-archive", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event != nil {
		t.Fatalf("GitHub 已归档仓库不应产生事件: %+v", res.Event)
	}
	got, err := data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusArchived || !got.IsArchived {
		t.Fatalf("归档联动失败: status=%s archived=%v", got.SyncStatus, got.IsArchived)
	}
	if got.MonitorEnabled || got.IssuesEnabled || got.PrEnabled || got.ActionsEnabled || got.AlertsEnabled {
		t.Fatalf("归档应联动关闭全部开关: %+v", got)
	}
}

// repository archived/unarchived 事件：归档与取消归档都必须联动开关。
func TestProcessRepositoryEventArchiveLinkage(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	proc := &normalizer.Processor{Store: data}

	archivedPayload, _ := json.Marshal(map[string]any{
		"action":     "archived",
		"repository": demoRepoPayload(true),
	})
	if _, err := proc.Process(t.Context(), "repository", "delivery-arch-1", archivedPayload); err != nil {
		t.Fatal(err)
	}
	got, err := data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusArchived || !got.IsArchived || got.MonitorEnabled {
		t.Fatalf("archived 事件应联动归档并关监控: %+v", got)
	}

	unarchivedPayload, _ := json.Marshal(map[string]any{
		"action":     "unarchived",
		"repository": demoRepoPayload(false),
	})
	if _, err := proc.Process(t.Context(), "repository", "delivery-arch-2", unarchivedPayload); err != nil {
		t.Fatal(err)
	}
	got, err = data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusActive || got.IsArchived || !got.MonitorEnabled {
		t.Fatalf("unarchived 事件应恢复监控: %+v", got)
	}
}

func TestForkSyncOnlyOrganizationDoesNotImportOrdinaryRepositories(t *testing.T) {
	data := openProcessStore(t)
	ctx := t.Context()
	for _, installation := range []store.GitHubInstallation{
		{InstallationID: 41, AccountID: 410, AccountLogin: "personal", AccountType: "User"},
		{InstallationID: 42, AccountID: 420, AccountLogin: "acme", AccountType: "Organization"},
	} {
		if _, err := data.Installations().Upsert(ctx, installation); err != nil {
			t.Fatal(err)
		}
	}
	if err := data.Installations().SetModuleScope(ctx, 42, false, true); err != nil {
		t.Fatal(err)
	}
	proc := &normalizer.Processor{Store: data}
	orgRepository := demoRepoPayload(false)
	orgAccount := map[string]any{"id": 42, "account": map[string]any{"id": 420, "type": "Organization", "login": "acme"}}
	added, _ := json.Marshal(map[string]any{
		"action": "added", "installation": orgAccount, "repositories_added": []any{orgRepository},
	})
	if _, err := proc.Process(ctx, "installation_repositories", "org-grant", added); err != nil {
		t.Fatal(err)
	}
	issue := func(install int64, repo map[string]any) normalizer.Result {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"action": "opened", "installation": map[string]any{"id": install}, "repository": repo,
			"issue": map[string]any{"number": 1, "title": "issue", "state": "open", "updated_at": time.Now().UTC(), "user": map[string]any{"login": "alice"}},
		})
		result, err := proc.Process(ctx, "issues", fmt.Sprintf("scope-issue-%d", install), payload)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := issue(42, orgRepository); result.Event != nil || !result.SuppressNotify {
		t.Fatalf("Fork Sync only installation entered ordinary monitoring: %+v", result)
	}
	personalRepository := demoRepoPayload(false)
	personalRepository["id"], personalRepository["full_name"], personalRepository["owner"] = 2001, "personal/demo", map[string]any{"login": "personal"}
	if result := issue(41, personalRepository); result.Event == nil {
		t.Fatalf("personal issues stopped processing: %+v", result)
	}
	rows, _, err := data.Repositories().List(ctx, store.ListFilter{})
	if err != nil || len(rows) != 1 || rows[0].FullName != "personal/demo" {
		t.Fatalf("unexpected ordinary repository inventory: %+v, %v", rows, err)
	}
}

func TestRepositoryLifecycleStillAppliesWhenMonitorScopeDisabled(t *testing.T) {
	data := openProcessStore(t)
	installation, err := data.Installations().Upsert(t.Context(), store.GitHubInstallation{
		InstallationID: 42, AccountID: 420, AccountLogin: "acme", AccountType: "Organization",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := data.Installations().SetModuleScope(t.Context(), 42, false, true); err != nil {
		t.Fatal(err)
	}
	installationID := installation.ID
	githubRepoID := int64(1001)
	repo, err := data.Repositories().Upsert(t.Context(), store.Repository{
		ID: "repo-lifecycle-disabled", Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "acme", Name: "demo", FullName: "acme/demo", InstallationID: &installationID, GitHubRepoID: &githubRepoID,
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{
		"action":       "deleted",
		"installation": map[string]any{"id": 42},
		"repository":   map[string]any{"id": 1001, "name": "demo", "full_name": "acme/demo", "owner": map[string]any{"login": "acme"}},
	})
	result, err := (&normalizer.Processor{Store: data}).Process(t.Context(), "repository", "lifecycle-scope-off", payload)
	if err != nil || !result.Updated {
		t.Fatalf("delete lifecycle event was skipped with monitor scope disabled: result=%+v err=%v", result, err)
	}
	if _, err := data.Repositories().Get(t.Context(), repo.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted repository remains after lifecycle event: err=%v", err)
	}
}

// 合并事件必须持久化 Merged：StateHash 不含 merged，若沿用 UpsertIfNewer 会恒早退。
func TestProcessPullRequestMergedPersistsFlag(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "n.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	repo := map[string]any{
		"id":             99,
		"name":           "demo",
		"full_name":      "acme/demo",
		"private":        false,
		"html_url":       "https://github.com/acme/demo",
		"default_branch": "main",
		"owner":          map[string]any{"login": "acme"},
	}
	now := time.Now().UTC().Format(time.RFC3339)
	payload, _ := json.Marshal(map[string]any{
		"action": "closed",
		"pull_request": map[string]any{
			"number":     7,
			"title":      "feat",
			"state":      "closed",
			"merged":     true,
			"html_url":   "https://github.com/acme/demo/pull/7",
			"user":       map[string]any{"login": "alice"},
			"updated_at": now,
			"labels":     []any{},
			"assignees":  []any{},
		},
		"repository": repo,
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "pull_request", "delivery-m1", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event == nil {
		t.Fatal("期望产生事件")
	}
	item, err := data.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !item.Merged {
		t.Fatal("合并事件应持久化 Merged=true")
	}

	// 后续未合并语义的更新不得回退 merged。
	payload2, _ := json.Marshal(map[string]any{
		"action": "closed",
		"pull_request": map[string]any{
			"number":     7,
			"title":      "feat v2",
			"state":      "closed",
			"merged":     false,
			"html_url":   "https://github.com/acme/demo/pull/7",
			"user":       map[string]any{"login": "alice"},
			"updated_at": time.Now().UTC().Add(time.Minute).Format(time.RFC3339),
			"labels":     []any{},
			"assignees":  []any{},
		},
		"repository": repo,
	})
	if _, err := proc.Process(t.Context(), "pull_request", "delivery-m2", payload2); err != nil {
		t.Fatal(err)
	}
	item, err = data.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !item.Merged {
		t.Fatal("后续事件不应回退已合并标记")
	}
}

// noRepoIDEventStore 让事件落库返回不带仓库关联的行（模拟事件行缺少 repository_id 的场景）。
type noRepoIDEventStore struct {
	store.Store
}

func (s noRepoIDEventStore) Events() store.EventStore {
	return noRepoIDEvents{s.Store.Events()}
}

type noRepoIDEvents struct{ store.EventStore }

func (noRepoIDEvents) Create(ctx context.Context, ev store.Event) (store.Event, error) {
	ev.RepositoryID = nil
	return store.Event{}, nil
}

// TestProcessPullRequestMergedWithoutEventRepoID 守护：合并置位依据本次解析出的仓库 ID，
// 不得解引用事件行的 RepositoryID 指针——事件行缺少仓库关联时会直接 panic，
// 让一条正常的 PR 合并 webhook 整个处理失败。
func TestProcessPullRequestMergedWithoutEventRepoID(t *testing.T) {
	st := noRepoIDEventStore{Store: openProcessStore(t)}
	proc := &normalizer.Processor{Store: st}
	now := time.Now().UTC().Format(time.RFC3339)
	payload, _ := json.Marshal(map[string]any{
		"action": "closed",
		"pull_request": map[string]any{
			"number":     11,
			"title":      "feat",
			"state":      "closed",
			"merged":     true,
			"html_url":   "https://github.com/acme/demo/pull/11",
			"user":       map[string]any{"login": "alice"},
			"updated_at": now,
			"labels":     []any{},
			"assignees":  []any{},
		},
		"repository": map[string]any{
			"id":             99,
			"name":           "demo",
			"full_name":      "acme/demo",
			"private":        false,
			"html_url":       "https://github.com/acme/demo",
			"default_branch": "main",
			"owner":          map[string]any{"login": "acme"},
		},
	})

	res, err := proc.Process(t.Context(), "pull_request", "delivery-norepoid", payload)
	if err != nil {
		t.Fatalf("事件行缺 repository_id 不应让处理失败: %v", err)
	}
	if res.Repository == nil {
		t.Fatal("应解析出仓库")
	}
	item, err := st.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 11)
	if err != nil {
		t.Fatalf("查询工作项: %v", err)
	}
	if !item.Merged {
		t.Fatal("合并标记应依据解析出的仓库 ID 落定")
	}
}

func TestProcessInstallationCreatedImportsTopLevelRepositories(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "install.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	// 对齐 GitHub installation.created 真实载荷：仓库在 top-level repositories，
	// 条目常只有 id/name/full_name/private（无 html_url、无 owner 对象）。
	payload, _ := json.Marshal(map[string]any{
		"action": "created",
		"installation": map[string]any{
			"id": 149631800,
			"account": map[string]any{
				"login": "Silentely",
				"type":  "User",
			},
		},
		"repositories": []any{
			map[string]any{
				"id":        1312928715,
				"name":      "Repo-Sentinel",
				"full_name": "Silentely/Repo-Sentinel",
				"private":   false,
			},
			map[string]any{
				"id":        239923774,
				"name":      "Demo",
				"full_name": "Silentely/Demo",
				"private":   false,
			},
		},
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "installation", "delivery-install-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated {
		t.Fatal("期望 Updated")
	}
	if !res.SuppressNotify {
		t.Fatal("安装导入应抑制通知洪流")
	}

	insts, err := data.Installations().List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 1 || insts[0].InstallationID != 149631800 {
		t.Fatalf("installation 未写入: %+v", insts)
	}
	if insts[0].AccountLogin != "Silentely" {
		t.Fatalf("account=%q", insts[0].AccountLogin)
	}

	page, _, err := data.Repositories().List(t.Context(), store.ListFilter{Page: 1, PerPage: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 {
		t.Fatalf("期望导入 2 个仓库，实际 %d: %+v", len(page), page)
	}
	names := map[string]string{}
	for _, r := range page {
		names[r.FullName] = r.SyncStatus
		if r.HTMLURL == "" {
			t.Fatalf("html_url 应被补全: %+v", r)
		}
		if r.SyncStatus != store.SyncStatusBaseline {
			t.Fatalf("新仓应为 baseline_sync: %+v", r)
		}
		if r.Owner == "" || r.Name == "" {
			t.Fatalf("owner/name 应从 full_name 解析: %+v", r)
		}
	}
	if _, ok := names["Silentely/Repo-Sentinel"]; !ok {
		t.Fatal("缺少 Silentely/Repo-Sentinel")
	}
	if _, ok := names["Silentely/Demo"]; !ok {
		t.Fatal("缺少 Silentely/Demo")
	}
}

func TestProcessInstallationRepositoriesAdded(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "install-added.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	if _, err := data.Installations().Upsert(t.Context(), store.GitHubInstallation{
		InstallationID: 42, AccountID: 420, AccountLogin: "acme", AccountType: "Organization",
	}); err != nil {
		t.Fatal(err)
	}
	if err := data.Installations().SetModuleScope(t.Context(), 42, true, false); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"action": "added",
		"installation": map[string]any{
			"id": 42,
			"account": map[string]any{
				"login": "acme",
				"type":  "Organization",
			},
		},
		"repositories_added": []any{
			map[string]any{
				"id":        1,
				"name":      "one",
				"full_name": "acme/one",
				"private":   true,
			},
		},
	})

	proc := &normalizer.Processor{Store: data}
	if _, err := proc.Process(t.Context(), "installation_repositories", "delivery-added-1", payload); err != nil {
		t.Fatal(err)
	}
	page, _, err := data.Repositories().List(t.Context(), store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].FullName != "acme/one" || !page[0].IsPrivate {
		t.Fatalf("repositories_added 未导入: %+v", page)
	}
}

// TestProcessWorkflowRunWithMissingFields 验证 GitHub 偶发缺字段时 workflow_run 仍能安全入库。
func TestProcessWorkflowRunWithMissingFields(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "wf.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	// 模拟 GitHub 偶发缺 actor、head_branch、head_sha、html_url 等字段。
	payload, _ := json.Marshal(map[string]any{
		"workflow_run": map[string]any{
			"id":             999001,
			"name":           "",
			"workflow_id":    10,
			"run_number":     5,
			"event":          "push",
			"status":         "completed",
			"conclusion":     "success",
			"run_attempt":    0,
			"head_branch":    "",
			"head_sha":       "",
			"html_url":       "",
			"run_started_at": time.Now().UTC().Format(time.RFC3339),
			"updated_at":     time.Now().UTC().Format(time.RFC3339),
		},
		"repository": map[string]any{
			"id":             200,
			"name":           "test-repo",
			"full_name":      "acme/test-repo",
			"private":        false,
			"html_url":       "https://github.com/acme/test-repo",
			"default_branch": "main",
			"owner":          map[string]any{"login": "acme"},
		},
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "workflow_run", "delivery-wf-1", payload)
	if err != nil {
		t.Fatalf("缺字段 workflow_run 应安全处理，但报错: %v", err)
	}
	if res.Repository == nil {
		t.Fatal("期望返回仓库")
	}

	// 验证入库的 workflow_run 使用了默认值。
	run, err := data.WorkflowRuns().GetByRepoRunID(t.Context(), res.Repository.ID, 999001)
	if err != nil {
		t.Fatalf("workflow_run 未入库: %v", err)
	}
	if run.Actor == "" {
		t.Fatal("actor 应有默认值")
	}
	if run.HeadBranch == "" {
		t.Fatal("head_branch 应有默认值")
	}
	if run.HeadSHA == "" {
		t.Fatal("head_sha 应有默认值")
	}
	if run.HTMLURL == "" {
		t.Fatal("html_url 应有默认值")
	}
	if run.RunAttempt < 1 {
		t.Fatalf("run_attempt 应 >=1，实际 %d", run.RunAttempt)
	}
	if run.WorkflowName == "" {
		t.Fatal("workflow_name 应有默认值")
	}
}

// 上一次 completed 运行为失败、本次成功：应触发恢复事件。
// 回归：LatestCompleted 查询曾位于 UpsertIfNewer 之后，命中刚写入的当前运行，
// 导致 prevRun.GitHubRunID != run.ID 恒为 false，恢复事件永不触发。
func TestProcessWorkflowRunRecoveryDetected(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)

	// 预置上一次失败的 completed 运行（时间早于本次 webhook）。
	failure := "failure"
	prevTime := time.Now().UTC().Add(-time.Hour)
	prevCompleted := prevTime.Add(-time.Minute)
	if _, _, err := data.WorkflowRuns().UpsertIfNewer(t.Context(), store.WorkflowRun{
		RepositoryID:     repo.ID,
		GitHubRunID:      1001,
		GitHubWorkflowID: 77,
		WorkflowName:     "ci",
		RunNumber:        8,
		Event:            "push",
		HeadBranch:       "main",
		HeadSHA:          "abc1111",
		Status:           "completed",
		Conclusion:       &failure,
		Actor:            "alice",
		RunAttempt:       1,
		HTMLURL:          "https://github.com/acme/demo/actions/runs/1001",
		RunStartedAt:     &prevTime,
		RunUpdatedAt:     prevTime,
		RunCompletedAt:   &prevCompleted,
		StateHash:        "seed-state-1001",
	}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"action": "completed",
		"workflow_run": map[string]any{
			"id": 1002, "name": "ci", "workflow_id": 77, "run_number": 9,
			"event": "push", "status": "completed", "conclusion": "success",
			"html_url":    "https://github.com/acme/demo/actions/runs/1002",
			"head_branch": "main", "head_sha": "abc2222", "run_attempt": 1,
			"run_started_at": prevTime.Add(30 * time.Minute).Format(time.RFC3339),
			"updated_at":     time.Now().UTC().Format(time.RFC3339),
			"actor":          map[string]any{"login": "alice"},
		},
		"repository": demoRepoPayload(false),
	})

	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(t.Context(), "workflow_run", "delivery-recovery-1", payload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event == nil {
		t.Fatal("期望产生事件")
	}
	if res.Event.Action != "recovered" {
		t.Fatalf("期望 Action=recovered，实际 %q", res.Event.Action)
	}
	if got, ok := res.Event.PayloadSummary["previous_conclusion"]; !ok || got != "failure" {
		t.Fatalf("期望 previous_conclusion=failure，实际 %v", res.Event.PayloadSummary["previous_conclusion"])
	}
}

// TestUpsertPreservesCapabilitySettings 验证 Upsert 不会覆盖用户配置的能力开关。
func TestUpsertPreservesCapabilitySettings(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "cap.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	// 创建仓库（能力开关由 DB 默认值 true）。
	repo, err := data.Repositories().Upsert(t.Context(), store.Repository{
		ID:       "repo-1",
		Type:     store.RepositoryTypeInstallation,
		Owner:    "acme",
		Name:     "demo",
		FullName: "acme/demo",
		HTMLURL:  "https://github.com/acme/demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !repo.MonitorEnabled {
		t.Fatal("新仓库 monitor_enabled 应默认 true")
	}

	// 用户关闭 Issues 开关。
	falseVal := false
	if err := data.Repositories().UpdateSettings(t.Context(), repo.ID, store.RepositorySettings{
		IssuesEnabled: &falseVal,
	}); err != nil {
		t.Fatal(err)
	}

	// Upsert 同步元数据不应覆盖能力开关。
	_, err = data.Repositories().Upsert(t.Context(), store.Repository{
		Type:      store.RepositoryTypeInstallation,
		Owner:     "acme",
		Name:      "demo",
		FullName:  "acme/demo",
		HTMLURL:   "https://github.com/acme/demo",
		IsPrivate: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	saved, err := data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.IssuesEnabled {
		t.Fatal("Upsert 不应覆盖用户关闭的 issues_enabled")
	}
	if !saved.MonitorEnabled {
		t.Fatal("Upsert 不应覆盖 monitor_enabled")
	}
	if !saved.IsPrivate {
		t.Fatal("Upsert 应更新 is_private 元数据")
	}
}

// TestUpdateSettingsAndArchive 验证 UpdateSettings 的归档联动。
func TestUpdateSettingsAndArchive(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "arch.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	repo, err := data.Repositories().Upsert(t.Context(), store.Repository{
		ID:       "repo-2",
		Type:     store.RepositoryTypeInstallation,
		Owner:    "acme",
		Name:     "demo",
		FullName: "acme/demo",
		HTMLURL:  "https://github.com/acme/demo",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 归档仓库。
	archiveVal := true
	if err := data.Repositories().UpdateSettings(t.Context(), repo.ID, store.RepositorySettings{
		IsArchived: &archiveVal,
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.IsArchived {
		t.Fatal("归档应设置 is_archived=true")
	}
	if saved.SyncStatus != store.SyncStatusArchived {
		t.Fatalf("归档应联动 sync_status=archived，实际 %q", saved.SyncStatus)
	}
	// 归档时应联动关闭所有能力开关。
	if saved.MonitorEnabled || saved.IssuesEnabled || saved.PrEnabled || saved.ActionsEnabled || saved.AlertsEnabled {
		t.Fatal("归档应联动关闭所有能力开关")
	}

	// 取消归档。
	unarchiveVal := false
	if err := data.Repositories().UpdateSettings(t.Context(), repo.ID, store.RepositorySettings{
		IsArchived: &unarchiveVal,
	}); err != nil {
		t.Fatal(err)
	}
	saved, err = data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.IsArchived {
		t.Fatal("取消归档应设置 is_archived=false")
	}
	if saved.SyncStatus != store.SyncStatusActive {
		t.Fatalf("取消归档应联动 sync_status=active，实际 %q", saved.SyncStatus)
	}
	// 取消归档时应恢复所有能力开关。
	if !saved.MonitorEnabled || !saved.IssuesEnabled || !saved.PrEnabled || !saved.ActionsEnabled || !saved.AlertsEnabled {
		t.Fatal("取消归档应恢复所有能力开关为 true")
	}
}

// --- star / watch ---

// starPayload 构造 GitHub star 事件载荷（含 stargazers_count 实时值）。
func starPayload(action, login, starredAt string, stargazers int64) []byte {
	return []byte(fmt.Sprintf(`{
		"action": %q,
		"starred_at": %q,
		"sender": {"login": %q},
		"repository": {"id": 1001, "name": "r", "full_name": "o/r", "html_url": "https://github.com/o/r", "stargazers_count": %d, "owner": {"login": "o"}}
	}`, action, starredAt, login, stargazers))
}

// watchPayload 构造 GitHub watch 事件载荷。
func watchPayload(action, login string) []byte {
	return []byte(fmt.Sprintf(`{
		"action": %q,
		"sender": {"login": %q},
		"repository": {"id": 1001, "name": "r", "full_name": "o/r", "html_url": "https://github.com/o/r", "owner": {"login": "o"}}
	}`, action, login))
}

func newID() string { return ulid.Make().String() }

func TestProcessStarCreated(t *testing.T) {
	st := openProcessStore(t)
	p := &normalizer.Processor{Store: st}
	res, err := p.Process(context.Background(), "star", "dlv-1", starPayload("created", "alice", "2026-08-01T10:00:00Z", 42))
	if err != nil {
		t.Fatal(err)
	}
	if res.Event == nil || res.Event.Kind != store.StarKind || res.Event.Action != "created" || res.Event.Actor != "alice" {
		t.Fatalf("unexpected event: %+v", res.Event)
	}
	if res.Event.OccurredAt.UTC().Format(time.RFC3339) != "2026-08-01T10:00:00Z" {
		t.Fatalf("occurred_at = %v", res.Event.OccurredAt)
	}
	// 快照已顺带写入当日。
	rows, err := st.RepoStatSnapshots().ListInRange(context.Background(), nil, "stargazers", "2026-08-01", "2026-08-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Value != 42 {
		t.Fatalf("want snapshot 42, got %+v", rows)
	}
}

// TestProcessStarDuplicateLogsDebug 相同 star 载荷二次送达（同指纹）触发事件唯一索引冲突，
// 属预期去重：Debug 留痕便于与「逻辑异常没写库」区分。
func TestProcessStarDuplicateLogsDebug(t *testing.T) {
	st := openProcessStore(t)
	var logBuffer bytes.Buffer
	p := &normalizer.Processor{
		Store:  st,
		Logger: slog.New(slog.NewJSONHandler(&logBuffer, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	payload := starPayload("created", "alice", "2026-08-01T10:00:00Z", 42)
	if _, err := p.Process(context.Background(), "star", "dlv-dup-1", payload); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Process(context.Background(), "star", "dlv-dup-2", payload); err != nil {
		t.Fatal(err)
	}
	logs := logBuffer.String()
	for _, want := range []string{`"msg":"webhook event duplicate skipped"`, `"kind":"star"`, `"action":"created"`, `"repo":`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("去重留痕应包含 %s，实际: %s", want, logs)
		}
	}
}

func TestProcessStarSameSecondDifferentUsers(t *testing.T) {
	st := openProcessStore(t)
	installation, err := st.Installations().Upsert(t.Context(), store.GitHubInstallation{InstallationID: 100, AccountType: "User"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Repositories().Upsert(t.Context(), store.Repository{
		Type: store.RepositoryTypeInstallation, Owner: "o", Name: "r", FullName: "o/r", InstallationID: &installation.ID,
	}); err != nil {
		t.Fatal(err)
	}
	p := &normalizer.Processor{Store: st}
	payloadA := starPayload("created", "alice", "2026-08-01T10:00:00Z", 42)
	payloadB := starPayload("created", "bob", "2026-08-01T10:00:00Z", 43)
	if _, err := p.Process(context.Background(), "star", "dlv-1", payloadA); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Process(context.Background(), "star", "dlv-2", payloadB); err != nil {
		t.Fatal(err)
	}
	total, _, err := st.Events().List(context.Background(), store.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	starEvents := 0
	for _, ev := range total {
		if ev.Kind == store.StarKind {
			starEvents++
		}
	}
	if starEvents != 2 {
		t.Fatalf("want 2 star events, got %d", starEvents)
	}
}

func TestProcessWatchStarted(t *testing.T) {
	st := openProcessStore(t)
	p := &normalizer.Processor{Store: st}
	res, err := p.Process(context.Background(), "watch", "dlv-1", watchPayload("started", "carol"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Event == nil || res.Event.Kind != store.WatchKind || res.Event.Action != "started" || res.Event.Actor != "carol" {
		t.Fatalf("unexpected event: %+v", res.Event)
	}
}

func TestProcessStarGatedByCapability(t *testing.T) {
	st := openProcessStore(t)
	repo := store.Repository{ID: newID(), Type: store.RepositoryTypeInstallation, SyncStatus: store.SyncStatusActive,
		Owner: "o", Name: "r", FullName: "o/r"}
	if _, err := st.Repositories().Upsert(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	// 能力开关由 UpdateSettings 单独管理：Upsert 创建路径走 DB 默认值（true），
	// 直接在 struct 里给 StarsEnabled:false 不会落库。
	starsOff, watchesOn := false, true
	if err := st.Repositories().UpdateSettings(context.Background(), repo.ID, store.RepositorySettings{StarsEnabled: &starsOff, WatchesEnabled: &watchesOn}); err != nil {
		t.Fatal(err)
	}
	p := &normalizer.Processor{Store: st}
	res, err := p.Process(context.Background(), "star", "dlv-1", starPayload("created", "alice", "2026-08-01T10:00:00Z", 42))
	if err != nil {
		t.Fatal(err)
	}
	if res.Event != nil || !res.SuppressNotify {
		t.Fatalf("star event should be gated: %+v", res)
	}
	// 也不写快照。
	rows, _ := st.RepoStatSnapshots().ListInRange(context.Background(), nil, "stargazers", "2026-08-01", "2026-08-01")
	if len(rows) != 0 {
		t.Fatalf("gated repo should not write snapshot, got %+v", rows)
	}
}

// repository.deleted 事件：GitHub 侧仓库已删除，本地必须级联删除仓库与全部关联数据，
// 已打开的 PR/Issue、事件、告警与待投递通知不得残留。
func TestProcessRepositoryDeletedCascadeRemovesData(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	ctx := t.Context()

	// 预置该仓库的打开 PR 与对应事件。
	if _, _, err := data.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-del", RepositoryID: repo.ID, Number: 9, Kind: store.WorkItemKindPR,
		State: "open", Title: "删除前打开的 PR", Author: "alice",
		HTMLURL: "https://github.com/acme/demo/pull/9", SourceUpdatedAt: time.Now().UTC(), StateHash: "h-del",
	}, nil); err != nil {
		t.Fatal(err)
	}
	repoID := repo.ID
	if _, err := data.Events().Create(ctx, store.Event{
		ID: "ev-del", Source: "webhook", Kind: store.WorkItemKindPR, Action: "opened",
		RepositoryID: &repoID, Title: "删除前打开的 PR", Actor: "alice",
		OccurredAt: time.Now().UTC(), DedupeFingerprint: "fp-del", StateHash: "h-del",
	}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"action":     "deleted",
		"repository": demoRepoPayload(false),
	})
	proc := &normalizer.Processor{Store: data}
	if _, err := proc.Process(ctx, "repository", "delivery-deleted", payload); err != nil {
		t.Fatal(err)
	}
	if _, err := data.Repositories().Get(ctx, repo.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("仓库应已级联删除，got err=%v", err)
	}
	if _, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 9); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("关联 WorkItem 应已删除，got err=%v", err)
	}
	if _, err := data.Events().GetByFingerprint(ctx, "fp-del"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("关联 Event 应已删除，got err=%v", err)
	}
}

// installation_repositories 的 removed 载荷：仓库被移出安装（授权收回）。
// GitHub 侧仓库仍存在，本地保留数据但必须暂停采集（unavailable）。
// issues.deleted 事件：GitHub 侧 Issue 被硬删除，本地必须级联删除对应 WorkItem 及系统设置。
func TestProcessIssueDeletedRemovesWorkItem(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)
	ctx := t.Context()

	// 预置该仓库的打开 Issue 与分诊设置。
	item, _, err := data.WorkItems().UpsertIfNewer(ctx, store.WorkItem{
		ID: "wi-issue-del", RepositoryID: repo.ID, Number: 59, Kind: store.WorkItemKindIssue,
		State: "open", Title: "Dependency Dashboard", Author: "renovate[bot]",
		HTMLURL: "https://github.com/acme/demo/issues/59", SourceUpdatedAt: time.Now().UTC(), StateHash: "h-del-59",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = data.Settings().Upsert(ctx, store.SystemSetting{
		ID: "set-triage-59", Key: "ai.issue_triage." + item.ID, ValueJSON: []byte(`{"category":"bug"}`),
	})

	payload, _ := json.Marshal(map[string]any{
		"action": "deleted",
		"issue": map[string]any{
			"number": 59,
			"state":  "open",
			"title":  "Dependency Dashboard",
			"user":   map[string]any{"login": "renovate[bot]", "type": "Bot"},
		},
		"repository": demoRepoPayload(false),
	})
	proc := &normalizer.Processor{Store: data}
	res, err := proc.Process(ctx, "issues", "delivery-issue-deleted", payload)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || !res.SuppressNotify {
		t.Fatalf("expected updated=true, suppressNotify=true, got %+v", res)
	}
	if _, err := data.WorkItems().GetByRepoNumber(ctx, repo.ID, 59); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Issue 59 应已删除，got err=%v", err)
	}
	if _, err := data.Settings().Get(ctx, "ai.issue_triage."+item.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("关联的分诊设置应已删除，got err=%v", err)
	}
}

func TestProcessInstallationRepositoriesRemovedMarksUnavailable(t *testing.T) {
	data := openProcessStore(t)
	repo := seedActiveDemoRepo(t, data)

	if _, err := data.Installations().Upsert(t.Context(), store.GitHubInstallation{InstallationID: 4242}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(t.Context(), store.ForkSyncState{
		GitHubRepoID: 99, InstallationID: 4242, Authorized: true, ContentsRead: true, ContentsWrite: true,
		PullRequestsRead: true, PullRequestsWrite: true, WorkflowsRead: true, WorkflowsWrite: true,
	}); err != nil {
		t.Fatal(err)
	}

	payload, _ := json.Marshal(map[string]any{
		"action": "removed",
		"installation": map[string]any{
			"id":      4242,
			"account": map[string]any{"login": "acme", "type": "Organization"},
		},
		"repositories_removed": []map[string]any{{
			"id": 99, "name": "demo", "full_name": "acme/demo",
			"owner": map[string]any{"login": "acme"},
		}},
	})
	proc := &normalizer.Processor{Store: data}
	if _, err := proc.Process(t.Context(), "installation_repositories", "delivery-removed", payload); err != nil {
		t.Fatal(err)
	}
	got, err := data.Repositories().Get(t.Context(), repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SyncStatus != store.SyncStatusUnavailable {
		t.Fatalf("removed 后应标记 unavailable，got %q", got.SyncStatus)
	}
	state, err := data.ForkSyncStates().Get(t.Context(), 99)
	if err != nil || state.Authorized || state.Status != "unauthorized" || state.ContentsRead || state.ContentsWrite ||
		state.PullRequestsRead || state.PullRequestsWrite || state.WorkflowsRead || state.WorkflowsWrite {
		t.Fatalf("removed 后应立即收回 Fork Sync 权限，got %+v (%v)", state, err)
	}

}

// TestProcessInstallationSuspendedPropagates 验证安装载荷的挂起状态透传：
// GitHub 可挂起安装（计费等问题），此前硬编码 "false" 导致管理台「已挂起」永不生效。
func TestProcessInstallationSuspendedPropagates(t *testing.T) {
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "susp.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	payload, _ := json.Marshal(map[string]any{
		"action": "created",
		"installation": map[string]any{
			"id": 77,
			"account": map[string]any{
				"login": "acme",
				"type":  "Organization",
			},
			"suspended": "true",
		},
	})
	proc := &normalizer.Processor{Store: data}
	if _, err := proc.Process(t.Context(), "installation", "delivery-susp-1", payload); err != nil {
		t.Fatal(err)
	}
	insts, err := data.Installations().List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 1 || insts[0].Suspended != "true" {
		t.Fatalf("应透传 suspended=true，got %+v", insts)
	}
}

// failSnapshotStore 仅让快照 Upsert 注入失败的存储包装。
type failSnapshotStore struct {
	store.Store
}

func (s failSnapshotStore) RepoStatSnapshots() store.RepoStatSnapshotStore {
	return failingSnapshots{s.Store.RepoStatSnapshots()}
}

type failingSnapshots struct{ store.RepoStatSnapshotStore }

func (failingSnapshots) Upsert(context.Context, store.RepoStatSnapshot) (store.RepoStatSnapshot, error) {
	return store.RepoStatSnapshot{}, errors.New("injected snapshot failure")
}

// TestProcessStarSnapshotFailureDegrades 守护：star 计数快照写失败只降级留痕，
// 不阻断 star 事件落库（failed 行不参与重放，返回错误会让 star 事件永久丢失）。
func TestProcessStarSnapshotFailureDegrades(t *testing.T) {
	st := failSnapshotStore{Store: openProcessStore(t)}
	p := &normalizer.Processor{Store: st}
	res, err := p.Process(context.Background(), "star", "dlv-1", starPayload("created", "alice", "2026-08-01T10:00:00Z", 42))
	if err != nil {
		t.Fatalf("快照写失败不应阻断 star 事件: %v", err)
	}
	if res.Event == nil || res.Event.Kind != store.StarKind {
		t.Fatalf("star 事件应创建: %+v", res.Event)
	}
}

// TestProcessWatchReplayIdempotent 守护：accepted 行重放同一 watch 载荷（同 deliveryID）
// 事件级幂等——载荷无时间戳，指纹以 deliveryID 为幂等键；不同 delivery 仍各建事件。
func TestProcessWatchReplayIdempotent(t *testing.T) {
	st := openProcessStore(t)
	installation, err := st.Installations().Upsert(t.Context(), store.GitHubInstallation{InstallationID: 100, AccountType: "User"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Repositories().Upsert(t.Context(), store.Repository{
		Type: store.RepositoryTypeInstallation, Owner: "o", Name: "r", FullName: "o/r", InstallationID: &installation.ID,
	}); err != nil {
		t.Fatal(err)
	}
	p := &normalizer.Processor{Store: st}
	payload := watchPayload("started", "carol")
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := p.Process(ctx, "watch", "dlv-replay", payload); err != nil {
			t.Fatal(err)
		}
	}
	countWatch := func() int {
		items, _, err := st.Events().List(ctx, store.ListFilter{Page: 1, PerPage: 20, Kind: store.WatchKind})
		if err != nil {
			t.Fatal(err)
		}
		return len(items)
	}
	if got := countWatch(); got != 1 {
		t.Fatalf("同一 delivery 重放应幂等为 1 条 watch 事件，got %d", got)
	}
	if _, err := p.Process(ctx, "watch", "dlv-new", payload); err != nil {
		t.Fatal(err)
	}
	if got := countWatch(); got != 2 {
		t.Fatalf("不同 delivery 应各自建事件，got %d", got)
	}
}

func TestProcessBotDetection(t *testing.T) {
	st := openProcessStore(t)
	p := &normalizer.Processor{Store: st}
	ctx := context.Background()

	// 1. Bot PR
	botPayload := []byte(`{
		"action": "opened",
		"pull_request": {
			"number": 1,
			"title": "bump deps",
			"state": "open",
			"user": {"login": "dependabot[bot]", "type": "Bot"},
			"html_url": "https://github.com/o/r/pull/1"
		},
		"sender": {"login": "dependabot[bot]", "type": "Bot"},
		"repository": {"id": 1001, "name": "r", "full_name": "o/r", "html_url": "https://github.com/o/r", "owner": {"login": "o"}}
	}`)
	res, err := p.Process(ctx, "pull_request", "dlv-bot-pr", botPayload)
	if err != nil {
		t.Fatal(err)
	}
	if res.Event == nil {
		t.Fatal("expected event")
	}
	if !res.Event.SenderIsBot {
		t.Errorf("expected Event.SenderIsBot=true, got false")
	}
	wi, err := st.WorkItems().GetByRepoNumber(ctx, *res.Event.RepositoryID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !wi.AuthorIsBot {
		t.Errorf("expected WorkItem.AuthorIsBot=true, got false")
	}

	// 2. Human Issue
	humanPayload := []byte(`{
		"action": "opened",
		"issue": {
			"number": 2,
			"title": "bug report",
			"state": "open",
			"user": {"login": "alice", "type": "User"},
			"html_url": "https://github.com/o/r/issues/2"
		},
		"sender": {"login": "alice", "type": "User"},
		"repository": {"id": 1001, "name": "r", "full_name": "o/r", "html_url": "https://github.com/o/r", "owner": {"login": "o"}}
	}`)
	res2, err := p.Process(ctx, "issues", "dlv-human-issue", humanPayload)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Event == nil {
		t.Fatal("expected event")
	}
	if res2.Event.SenderIsBot {
		t.Errorf("expected Event.SenderIsBot=false, got true")
	}
	wi2, err := st.WorkItems().GetByRepoNumber(ctx, *res2.Event.RepositoryID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if wi2.AuthorIsBot {
		t.Errorf("expected WorkItem.AuthorIsBot=false, got true")
	}
}

func TestGuardedAutoUnarchive(t *testing.T) {
	dbURL := "file:" + filepath.Join(t.TempDir(), "unarchive.db")
	data, err := store.Open(t.Context(), config.DatabaseConfig{Driver: "sqlite", URL: dbURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })

	proc := &normalizer.Processor{Store: data}
	now := time.Now().UTC()

	// 1. 创建 PR #10 并将其归档 (ignored = true)
	prPayload, _ := json.Marshal(map[string]any{
		"action": "opened",
		"pull_request": map[string]any{
			"number":     10,
			"title":      "chore: bump dependencies",
			"state":      "open",
			"html_url":   "https://github.com/acme/demo/pull/10",
			"user":       map[string]any{"login": "dependabot[bot]", "type": "Bot"},
			"updated_at": now.Format(time.RFC3339),
			"labels":     []any{},
			"assignees":  []any{},
		},
		"sender": map[string]any{"login": "dependabot[bot]", "type": "Bot"},
		"repository": map[string]any{
			"id":        1001,
			"name":      "demo",
			"full_name": "acme/demo",
			"owner":     map[string]any{"login": "acme"},
			"html_url":  "https://github.com/acme/demo",
		},
	})
	res, err := proc.Process(t.Context(), "pull_request", "d-pr-1", prPayload)
	if err != nil {
		t.Fatal(err)
	}
	item, err := data.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := data.WorkItems().SetIgnored(t.Context(), item.ID, true); err != nil {
		t.Fatal(err)
	}

	// 2. Dependabot 进行 synchronize（rebase 推送）-> 必须防御唤醒风暴，保持 ignored = true
	botSyncPayload, _ := json.Marshal(map[string]any{
		"action": "synchronize",
		"pull_request": map[string]any{
			"number":     10,
			"title":      "chore: bump dependencies (rebased)",
			"state":      "open",
			"html_url":   "https://github.com/acme/demo/pull/10",
			"user":       map[string]any{"login": "dependabot[bot]", "type": "Bot"},
			"updated_at": now.Add(time.Minute).Format(time.RFC3339),
			"labels":     []any{},
			"assignees":  []any{},
		},
		"sender": map[string]any{"login": "dependabot[bot]", "type": "Bot"},
		"repository": map[string]any{
			"id":        1001,
			"name":      "demo",
			"full_name": "acme/demo",
			"owner":     map[string]any{"login": "acme"},
			"html_url":  "https://github.com/acme/demo",
		},
	})
	if _, err := proc.Process(t.Context(), "pull_request", "d-pr-2", botSyncPayload); err != nil {
		t.Fatal(err)
	}
	item, err = data.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !item.Ignored {
		t.Fatalf("Bot synchronize 绝不能唤醒已归档工作项，实际 ignored=%v", item.Ignored)
	}

	// 3. 真人操作未在白名单的动作 (如 labeled) -> 保持 ignored = true
	humanLabelPayload, _ := json.Marshal(map[string]any{
		"action": "labeled",
		"pull_request": map[string]any{
			"number":     10,
			"title":      "chore: bump dependencies (labeled)",
			"state":      "open",
			"html_url":   "https://github.com/acme/demo/pull/10",
			"user":       map[string]any{"login": "dependabot[bot]", "type": "Bot"},
			"updated_at": now.Add(2 * time.Minute).Format(time.RFC3339),
			"labels":     []any{map[string]any{"name": "dependencies"}},
			"assignees":  []any{},
		},
		"sender": map[string]any{"login": "alice", "type": "User"},
		"repository": map[string]any{
			"id":        1001,
			"name":      "demo",
			"full_name": "acme/demo",
			"owner":     map[string]any{"login": "acme"},
			"html_url":  "https://github.com/acme/demo",
		},
	})
	if _, err := proc.Process(t.Context(), "pull_request", "d-pr-3", humanLabelPayload); err != nil {
		t.Fatal(err)
	}
	item, err = data.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !item.Ignored {
		t.Fatalf("非白名单动作不应唤醒已归档工作项，实际 ignored=%v", item.Ignored)
	}

	// 4. 真人操作重要白名单动作 (如 review_requested) -> 必须受控唤醒，置 ignored = false
	humanReviewPayload, _ := json.Marshal(map[string]any{
		"action": "review_requested",
		"pull_request": map[string]any{
			"number":     10,
			"title":      "chore: bump dependencies (needs review)",
			"state":      "open",
			"html_url":   "https://github.com/acme/demo/pull/10",
			"user":       map[string]any{"login": "dependabot[bot]", "type": "Bot"},
			"updated_at": now.Add(3 * time.Minute).Format(time.RFC3339),
			"labels":     []any{map[string]any{"name": "dependencies"}},
			"assignees":  []any{},
		},
		"sender": map[string]any{"login": "alice", "type": "User"},
		"repository": map[string]any{
			"id":        1001,
			"name":      "demo",
			"full_name": "acme/demo",
			"owner":     map[string]any{"login": "acme"},
			"html_url":  "https://github.com/acme/demo",
		},
	})
	if _, err := proc.Process(t.Context(), "pull_request", "d-pr-4", humanReviewPayload); err != nil {
		t.Fatal(err)
	}
	item, err = data.WorkItems().GetByRepoNumber(t.Context(), res.Repository.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if item.Ignored {
		t.Fatalf("真人重要动作 (review_requested) 必须受控唤醒工作项，实际 ignored=%v", item.Ignored)
	}
}

func TestProcessor_ProcessRelease_PublishedCreatesEvent(t *testing.T) {
	ctx := context.Background()
	st := openProcessStore(t)
	ghID := int64(12345)
	_, _ = st.Repositories().Upsert(ctx, store.Repository{
		GitHubRepoID:   &ghID,
		FullName:       "my-org/my-repo",
		Owner:          "my-org",
		Name:           "my-repo",
		SyncStatus:     store.SyncStatusActive,
		MonitorEnabled: true,
	})
	proc := &normalizer.Processor{Store: st}

	payload := []byte(`{
		"action": "published",
		"release": {
			"id": 998877,
			"tag_name": "v1.5.0",
			"name": "Release 1.5.0",
			"body": "### Features\n- New awesome feature",
			"html_url": "https://github.com/my-org/my-repo/releases/tag/v1.5.0",
			"draft": false,
			"prerelease": false,
			"published_at": "2026-10-25T10:00:00Z",
			"author": {"login": "octocat"}
		},
		"repository": {
			"id": 12345,
			"name": "my-repo",
			"full_name": "my-org/my-repo",
			"owner": {"login": "my-org"}
		}
	}`)

	res, err := proc.Process(ctx, "release", "delivery-rel-1", payload)
	if err != nil {
		t.Fatalf("process release failed: %v", err)
	}
	if res.Event == nil {
		t.Fatalf("expected Event to be created for published release, got nil")
	}
	if res.Event.Kind != store.ReleaseKind || res.Event.Action != "published" {
		t.Errorf("unexpected event kind/action: %s/%s", res.Event.Kind, res.Event.Action)
	}
	if res.SuppressNotify {
		t.Errorf("expected SuppressNotify to be false for release event")
	}
	if res.Event.PayloadSummary["tag_name"] != "v1.5.0" {
		t.Errorf("expected tag_name v1.5.0, got %v", res.Event.PayloadSummary["tag_name"])
	}
}

func TestProcessor_ProcessRelease_DraftAndDuplicate(t *testing.T) {
	ctx := context.Background()
	st := openProcessStore(t)
	ghID := int64(12345)
	_, _ = st.Repositories().Upsert(ctx, store.Repository{
		GitHubRepoID:   &ghID,
		FullName:       "my-org/my-repo",
		Owner:          "my-org",
		Name:           "my-repo",
		SyncStatus:     store.SyncStatusActive,
		MonitorEnabled: true,
	})
	proc := &normalizer.Processor{Store: st}

	draftPayload := []byte(`{
		"action": "published",
		"release": {
			"id": 998878,
			"tag_name": "v1.6.0-draft",
			"draft": true,
			"published_at": "2026-10-25T10:00:00Z"
		},
		"repository": {
			"id": 12345,
			"full_name": "my-org/my-repo"
		}
	}`)
	resDraft, err := proc.Process(ctx, "release", "delivery-rel-draft", draftPayload)
	if err != nil {
		t.Fatalf("draft release failed: %v", err)
	}
	if resDraft.Event != nil {
		t.Errorf("expected no event for draft release")
	}

	pubPayload := []byte(`{
		"action": "published",
		"release": {
			"id": 998879,
			"tag_name": "v1.6.0",
			"draft": false,
			"published_at": "2026-10-25T10:00:00Z"
		},
		"repository": {
			"id": 12345,
			"full_name": "my-org/my-repo"
		}
	}`)
	resPub, err := proc.Process(ctx, "release", "delivery-rel-pub-1", pubPayload)
	if err != nil || resPub.Event == nil {
		t.Fatalf("first publish failed: %v", err)
	}

	resDup, err := proc.Process(ctx, "release", "delivery-rel-pub-2", pubPayload)
	if err != nil {
		t.Fatalf("second publish failed: %v", err)
	}
	if resDup.Updated {
		t.Errorf("expected duplicate release to have Updated=false")
	}
}

func TestProcessor_ProcessPush_DirectPushToDefaultBranchEmitsEvent(t *testing.T) {
	ctx := context.Background()
	st := openProcessStore(t)
	ghID := int64(12345)
	_, _ = st.Repositories().Upsert(ctx, store.Repository{
		GitHubRepoID:   &ghID,
		FullName:       "my-org/my-repo",
		Owner:          "my-org",
		Name:           "my-repo",
		DefaultBranch:  "main",
		SyncStatus:     store.SyncStatusActive,
		MonitorEnabled: true,
	})
	proc := &normalizer.Processor{Store: st}

	payload := []byte(`{
		"ref": "refs/heads/main",
		"before": "0000000000000000000000000000000000000001",
		"after": "0000000000000000000000000000000000000002",
		"forced": false,
		"compare": "https://github.com/my-org/my-repo/compare/0001...0002",
		"commits": [
			{"id": "0002", "message": "hotfix directly on main", "author": {"name": "evil-actor"}}
		],
		"pusher": {"name": "evil-actor"},
		"repository": {
			"id": 12345,
			"name": "my-repo",
			"full_name": "my-org/my-repo",
			"default_branch": "main",
			"owner": {"login": "my-org"}
		}
	}`)

	res, err := proc.Process(ctx, "push", "del-push-1", payload)
	if err != nil {
		t.Fatalf("process push failed: %v", err)
	}
	if res.Event == nil {
		t.Fatalf("expected Event for direct push, got nil")
	}
	if res.Event.Kind != "push" || res.Event.Action != "direct_push" {
		t.Errorf("unexpected event: %s/%s", res.Event.Kind, res.Event.Action)
	}
	if res.Event.Severity != "high" {
		t.Errorf("expected high severity, got %s", res.Event.Severity)
	}
	if res.SuppressNotify {
		t.Errorf("expected SuppressNotify to be false for direct push event")
	}
}

func TestProcessor_ProcessPush_FeatureBranchIgnoredAndForcePushDetected(t *testing.T) {
	ctx := context.Background()
	st := openProcessStore(t)
	ghID := int64(12345)
	_, _ = st.Repositories().Upsert(ctx, store.Repository{
		GitHubRepoID:   &ghID,
		FullName:       "my-org/my-repo",
		Owner:          "my-org",
		Name:           "my-repo",
		DefaultBranch:  "main",
		SyncStatus:     store.SyncStatusActive,
		MonitorEnabled: true,
	})
	proc := &normalizer.Processor{Store: st}

	// 1. Feature branch push - should not emit event
	featPayload := []byte(`{
		"ref": "refs/heads/feature/awesome",
		"commits": [{"id": "0001", "message": "feat"}],
		"repository": {"id": 12345, "full_name": "my-org/my-repo", "default_branch": "main"}
	}`)
	resFeat, err := proc.Process(ctx, "push", "del-feat", featPayload)
	if err != nil {
		t.Fatalf("process feature branch push failed: %v", err)
	}
	if resFeat.Event != nil {
		t.Errorf("expected no event for feature branch push")
	}

	// 2. Force push to main - should emit high-severity warning event
	forcePayload := []byte(`{
		"ref": "refs/heads/main",
		"after": "ffff0000",
		"forced": true,
		"commits": [{"id": "ffff", "message": "force rewrite history"}],
		"pusher": {"name": "admin-user"},
		"repository": {"id": 12345, "full_name": "my-org/my-repo", "default_branch": "main"}
	}`)
	resForce, err := proc.Process(ctx, "push", "del-force", forcePayload)
	if err != nil || resForce.Event == nil {
		t.Fatalf("process force push failed: %v", err)
	}
	if !strings.Contains(resForce.Event.Title, "FORCE PUSH") {
		t.Errorf("expected title to highlight FORCE PUSH, got %s", resForce.Event.Title)
	}
}

func TestProcessor_ProcessPush_PRMergesAndDeduplication(t *testing.T) {
	ctx := context.Background()
	st := openProcessStore(t)
	ghID := int64(98765)
	_, _ = st.Repositories().Upsert(ctx, store.Repository{
		GitHubRepoID:   &ghID,
		FullName:       "my-org/sentinel-repo",
		Owner:          "my-org",
		Name:           "sentinel-repo",
		DefaultBranch:  "main",
		SyncStatus:     store.SyncStatusActive,
		MonitorEnabled: true,
	})
	proc := &normalizer.Processor{Store: st}

	// 1. Regular PR merge commit: should be suppressed
	prMergePayload := []byte(`{
		"ref": "refs/heads/main",
		"before": "11112222",
		"after": "33334444",
		"forced": false,
		"commits": [{"id": "33334444", "message": "Merge pull request #42 from dev/fix-bug\n\nfix bug"}],
		"pusher": {"name": "gh-merger"},
		"repository": {"id": 98765, "full_name": "my-org/sentinel-repo", "default_branch": "main"}
	}`)
	resMerge, err := proc.Process(ctx, "push", "del-merge-1", prMergePayload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resMerge.Event != nil {
		t.Errorf("expected no event for PR merge commit, got %+v", resMerge.Event)
	}

	// 2. Squash merge commit: should be suppressed
	squashPayload := []byte(`{
		"ref": "refs/heads/main",
		"before": "33334444",
		"after": "55556666",
		"forced": false,
		"commits": [{"id": "55556666", "message": "feat: add user login flow (#43)\n\nDetailed description"}],
		"pusher": {"name": "gh-merger"},
		"repository": {"id": 98765, "full_name": "my-org/sentinel-repo", "default_branch": "main"}
	}`)
	resSquash, err := proc.Process(ctx, "push", "del-squash-1", squashPayload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resSquash.Event != nil {
		t.Errorf("expected no event for squash merge commit, got %+v", resSquash.Event)
	}

	// 3. Initial branch creation (before all zeros): should be suppressed
	initPayload := []byte(`{
		"ref": "refs/heads/main",
		"before": "0000000000000000000000000000000000000000",
		"after": "77778888",
		"forced": false,
		"commits": [{"id": "77778888", "message": "initial commit"}],
		"pusher": {"name": "repo-creator"},
		"repository": {"id": 98765, "full_name": "my-org/sentinel-repo", "default_branch": "main"}
	}`)
	resInit, err := proc.Process(ctx, "push", "del-init-1", initPayload)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resInit.Event != nil {
		t.Errorf("expected no event for branch init, got %+v", resInit.Event)
	}

	// 4. Genuine direct push: should create high severity event
	directPayload := []byte(`{
		"ref": "refs/heads/main",
		"before": "55556666",
		"after": "99990000",
		"forced": false,
		"commits": [{"id": "99990000", "message": "direct rogue commit to main", "timestamp": "2026-10-25T12:00:00Z"}],
		"pusher": {"name": "direct-committer"},
		"repository": {"id": 98765, "full_name": "my-org/sentinel-repo", "default_branch": "main"}
	}`)
	resDirect1, err := proc.Process(ctx, "push", "del-direct-1", directPayload)
	if err != nil || resDirect1.Event == nil {
		t.Fatalf("failed to process direct push: %v", err)
	}
	if !resDirect1.Updated || resDirect1.SuppressNotify {
		t.Errorf("expected direct push to trigger notification, got updated=%v suppress=%v", resDirect1.Updated, resDirect1.SuppressNotify)
	}

	time.Sleep(1100 * time.Millisecond)
	// 5. Duplicate delivery replay of the exact same direct push: should deduplicate idempotently
	resDirect2, err := proc.Process(ctx, "push", "del-direct-1-replay", directPayload)
	if err != nil {
		t.Fatalf("unexpected error on replay: %v", err)
	}
	if resDirect2.Updated {
		t.Errorf("expected Updated=false on duplicate push delivery replay, got true")
	}
	if !resDirect2.SuppressNotify {
		t.Errorf("expected SuppressNotify=true on duplicate push delivery replay")
	}
}

func TestProcessInstallationDeletedRevokesForkPermissions(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "uninstall.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	proc := &normalizer.Processor{Store: data}
	if _, err := proc.Process(ctx, "installation", "install", []byte(`{"action":"created","installation":{"id":42}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{
		GitHubRepoID: 2, InstallationID: 42, Authorized: true, Status: "behind",
		ContentsRead: true, ContentsWrite: true, PullRequestsRead: true, PullRequestsWrite: true, WorkflowsRead: true, WorkflowsWrite: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, delivery := range []string{"uninstall", "uninstall-replayed"} {
		res, err := proc.Process(ctx, "installation", delivery, []byte(`{"action":"deleted","installation":{"id":42},"repositories":[]}`))
		if err != nil || !res.Updated || !res.SuppressNotify {
			t.Fatalf("uninstall webhook: %+v (%v)", res, err)
		}
		installations, err := data.Installations().List(ctx)
		if err != nil || len(installations) != 0 {
			t.Fatalf("expected empty installation inventory, got %+v (%v)", installations, err)
		}
		row, err := data.ForkSyncStates().Get(ctx, 2)
		if err != nil || row.Authorized || row.Status != "unauthorized" || row.ContentsRead || row.ContentsWrite ||
			row.PullRequestsRead || row.PullRequestsWrite || row.WorkflowsRead || row.WorkflowsWrite {
			t.Fatalf("expected persisted revoked permissions, got %+v (%v)", row, err)
		}
	}
}
