package normalizer_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/Silentely/Repo-Sentinel/internal/syncx"
)

func TestOrganizationReinstallDoesNotReimportCleanedRepository(t *testing.T) {
	ctx := t.Context()
	cfg := config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "reinstall.db")}
	open := func() store.Store {
		t.Helper()
		data, err := store.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = data.Close() })
		return data
	}
	data := open()
	process := func(event, delivery, payload string) {
		t.Helper()
		result, err := (&normalizer.Processor{Store: data}).Process(ctx, event, delivery, []byte(payload))
		if err != nil || !result.SuppressNotify {
			t.Fatalf("%s: %+v %v", delivery, result, err)
		}
	}
	const repo = `{"id":777,"name":"fork","full_name":"renamed/fork","fork":true,"owner":{"login":"renamed"}}`
	process("installation", "installed", `{"action":"created","installation":{"id":41,"account":{"id":400,"login":"original","type":"Organization"}}}`)
	old, err := data.Installations().GetByInstallationID(ctx, 41)
	if err != nil || old.AllowsMonitor() || old.AllowsForkSync() {
		t.Fatalf("first installation: %+v %v", old, err)
	}
	if err := data.Installations().SetModuleScope(ctx, 41, true, true); err != nil {
		t.Fatal(err)
	}
	repoID := int64(777)
	if _, err := data.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, FullName: "renamed/fork", GitHubRepoID: &repoID, InstallationID: &old.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{
		GitHubRepoID: repoID, InstallationID: 41, Authorized: true, ContentsWrite: true, PRNumber: 12,
	}); err != nil {
		t.Fatal(err)
	}
	const deleted = `{"action":"deleted","installation":{"id":41,"account":{"id":400,"login":"original","type":"Organization"}}}`
	process("installation", "uninstalled", deleted)
	state, err := data.ForkSyncStates().Get(ctx, repoID)
	if err != nil || state.Authorized || state.ContentsWrite || state.PRNumber != 12 {
		t.Fatalf("revoked fork snapshot: %+v %v", state, err)
	}
	preview, err := data.Repositories().PreviewMonitorCleanup(ctx, 41, store.MonitorCleanupAll)
	if err != nil || len(preview.Repositories) != 1 {
		t.Fatalf("historical installation preview: %+v %v", preview, err)
	}
	if err := data.Repositories().ApplyMonitorCleanup(ctx, 41, preview.Mode, preview.Confirmation); err != nil {
		t.Fatal(err)
	}
	const installation = `{"id":42,"account":{"id":400,"login":"renamed","type":"Organization"}}`
	process("installation", "reinstalled", fmt.Sprintf(`{"action":"created","installation":%s,"repository_selection":"all","repositories":[%s]}`, installation, repo))
	current, err := data.Installations().GetByInstallationID(ctx, 42)
	if err != nil || current.AllowsMonitor() || current.AllowsForkSync() || current.AccountID != old.AccountID {
		t.Fatalf("unconfirmed reinstallation: %+v %v", current, err)
	}
	if err := data.Installations().SetModuleScope(ctx, 42, false, true); err != nil {
		t.Fatal(err)
	}
	if err := data.Close(); err != nil {
		t.Fatal(err)
	}
	data = open()
	current, err = data.Installations().GetByInstallationID(ctx, 42)
	if err != nil || current.AllowsMonitor() || !current.AllowsForkSync() || current.AccountLogin != "renamed" {
		t.Fatalf("current grant after restart: %+v %v", current, err)
	}
	state, err = data.ForkSyncStates().Get(ctx, repoID)
	if err != nil || state.Authorized || state.PRNumber != 12 {
		t.Fatalf("historical fork after cleanup and restart: %+v %v", state, err)
	}
	if _, err := data.ForkSyncStates().UpsertObserved(ctx, store.ForkSyncState{
		GitHubRepoID: repoID, InstallationID: 42, Authorized: true, ContentsWrite: true, PRNumber: 12,
	}, store.ForkSyncObservation{
		StateUpdatedAt: state.UpdatedAt, InstallationUpdatedAt: current.UpdatedAt,
	}); err != nil {
		t.Fatal(err)
	}
	process("installation", "late-uninstall", deleted)
	state, err = data.ForkSyncStates().Get(ctx, repoID)
	if err != nil || state.InstallationID != 42 || !state.Authorized || !state.ContentsWrite || state.PRNumber != 12 {
		t.Fatalf("late uninstall affected the rebound fork: %+v %v", state, err)
	}
	process("installation_repositories", "scope-selected", fmt.Sprintf(`{"action":"removed","installation":%s,"repository_selection":"selected","repositories_removed":[%s]}`, installation, repo))
	state, err = data.ForkSyncStates().Get(ctx, repoID)
	if err != nil || state.Authorized || state.ContentsWrite {
		t.Fatalf("removed repository retained write access: %+v %v", state, err)
	}
	process("installation_repositories", "scope-expanded", fmt.Sprintf(`{"action":"added","installation":%s,"repository_selection":"all","repositories_added":[%s]}`, installation, repo))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Fork-only installation made a monitoring request: %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer server.Close()
	client := &githubx.AppClient{AppID: 1, PrivateKeyPath: "unused", BaseURL: server.URL, HTTP: server.Client()}
	syncResult, err := (&syncx.Reconciler{Store: data, GitHub: client}).SyncInstallations(ctx, 1)
	if err != nil || syncResult.Installations != 1 || syncResult.Imported != 0 || syncResult.LastError != "" {
		t.Fatalf("monitoring resynchronization: %+v %v", syncResult, err)
	}
	process("issues", "fork-only-issue", fmt.Sprintf(`{"action":"opened","installation":%s,"repository":%s,"issue":{"id":16,"number":1,"state":"open","title":"issue"}}`, installation, repo))
	if _, err := data.Repositories().GetByFullName(ctx, "renamed/fork"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cleaned repository reimported: %v", err)
	}
	if stats, err := data.Dashboard(ctx); err != nil || stats.ReposBaseline != 0 || stats.OpenIssues != 0 {
		t.Fatalf("fork-only organization entered monitoring: %+v %v", stats, err)
	}
}
