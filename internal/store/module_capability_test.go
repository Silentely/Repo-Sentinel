package store_test

import (
	"path/filepath"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestModuleCapabilityHierarchyAndFiveLayerSemantics(t *testing.T) {
	ctx := t.Context()
	cfg := config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "cap.db")}
	data, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer data.Close()

	// 1. 组织安装默认 MonitorEnabled=false, ForkSyncEnabled=false（不可被下级配置绕过）
	org, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 2001,
		AccountID:      9001,
		AccountLogin:   "acme-org",
		AccountType:    "Organization",
	})
	if err != nil {
		t.Fatalf("upsert org: %v", err)
	}

	// 即使为该组织显式写入 issues=true，上层 MonitorEnabled=false 仍必须拦截。
	if _, err := data.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         org.AccountID,
		Module:            store.ModuleIssues,
		Enabled:           true,
		AutoEnabled:       true,
		ManualReadEnabled: true,
		WriteEnabled:      true,
	}); err != nil {
		t.Fatalf("upsert policy: %v", err)
	}
	resolved, err := store.ResolveAccountModuleScope(ctx, data, org, store.ModuleIssues)
	if err != nil {
		t.Fatalf("resolve issues: %v", err)
	}
	if resolved.Allowed || resolved.AutoEnabled || resolved.ManualReadAllowed || resolved.WriteAllowed || resolved.Authorized {
		t.Fatalf("expected monitor_disabled gate to block all five layers, got %+v", resolved)
	}
	if resolved.Source != store.CapabilitySourceInstallationGate || resolved.GateReason != "monitor_disabled" {
		t.Fatalf("unexpected gate source/reason: %+v", resolved)
	}

	// 2. 仅开启 Fork Sync（MonitorEnabled 保持 false）：普通值守仍被拦截，Fork Sync 放行。
	if err := data.Installations().SetModuleScope(ctx, org.InstallationID, false, true); err != nil {
		t.Fatalf("set module scope: %v", err)
	}
	org, err = data.Installations().GetByInstallationID(ctx, org.InstallationID)
	if err != nil {
		t.Fatalf("reload org: %v", err)
	}
	// 关闭 Fork Sync 自动同步，但保留手动只读与授权写操作。
	if _, err := data.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         org.AccountID,
		Module:            store.ModuleForkSync,
		Enabled:           true,
		AutoEnabled:       false,
		ManualReadEnabled: true,
		WriteEnabled:      true,
	}); err != nil {
		t.Fatalf("upsert fork_sync policy: %v", err)
	}
	forkScope, err := store.ResolveAccountModuleScope(ctx, data, org, store.ModuleForkSync)
	if err != nil {
		t.Fatalf("resolve fork_sync: %v", err)
	}
	if !forkScope.Allowed || forkScope.AutoEnabled || !forkScope.ManualReadAllowed || !forkScope.WriteAllowed || !forkScope.Authorized {
		t.Fatalf("expected fork_sync manual/write allowed with auto disabled, got %+v", forkScope)
	}
	if forkScope.Source != store.CapabilitySourceAccount || !forkScope.Explicit {
		t.Fatalf("expected account source, got %+v", forkScope)
	}

	// 3. 开启 MonitorEnabled 后，测试 Global -> Account -> Repository 三层继承。
	if err := data.Installations().SetModuleScope(ctx, org.InstallationID, true, true); err != nil {
		t.Fatalf("enable monitor: %v", err)
	}
	instID := org.ID
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		Type:           store.RepositoryTypeInstallation,
		Owner:          "acme-org",
		Name:           "app",
		FullName:       "acme-org/app",
		InstallationID: &instID,
		MonitorEnabled: true,
		IssuesEnabled:  true,
		PrEnabled:      true,
		ActionsEnabled: true,
		AlertsEnabled:  true,
	})
	if err != nil {
		t.Fatalf("upsert repo: %v", err)
	}

	// 未显式配置 actions -> 继承 global 默认放行
	actionsScope, err := store.ResolveRepositoryModuleScope(ctx, data, repo, store.ModuleActions)
	if err != nil {
		t.Fatalf("resolve actions: %v", err)
	}
	if !actionsScope.Allowed || actionsScope.Source != store.CapabilitySourceGlobal {
		t.Fatalf("expected global inheritance for actions, got %+v", actionsScope)
	}

	// 仓库级覆盖禁用 issues 写操作，但保留只读与自动同步
	if _, err := data.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         org.AccountID,
		RepositoryID:      repo.ID,
		Module:            store.ModuleIssues,
		Enabled:           true,
		AutoEnabled:       true,
		ManualReadEnabled: true,
		WriteEnabled:      false,
	}); err != nil {
		t.Fatalf("upsert repo override: %v", err)
	}
	repoIssues, err := store.ResolveRepositoryModuleScope(ctx, data, repo, store.ModuleIssues)
	if err != nil {
		t.Fatalf("resolve repo issues: %v", err)
	}
	if !repoIssues.Allowed || !repoIssues.ManualReadAllowed || repoIssues.WriteAllowed || repoIssues.Source != store.CapabilitySourceRepository {
		t.Fatalf("expected repository override to disable write only, got %+v", repoIssues)
	}

	// 4. 撤权后所有模块强制拦截
	if err := data.Installations().Uninstall(ctx, org.InstallationID); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if store.RepositoryAllowsModule(ctx, data, repo, store.ModuleIssues) {
		t.Fatal("expected revoked installation to deny module access")
	}
}
