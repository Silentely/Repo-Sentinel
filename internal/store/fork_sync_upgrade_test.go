package store

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ariga.io/atlas/sql/migrate"
	"github.com/Silentely/Repo-Sentinel/internal/config"
)

func TestForkSyncUpgrade(t *testing.T) {
	for _, version := range []string{"20261205000100", "20261205000300"} {
		t.Run("SQLite/"+version, func(t *testing.T) {
			testForkSyncUpgrade(t, "sqlite", "file:"+filepath.Join(t.TempDir(), "fork-upgrade.db"), version)
		})
		t.Run("PostgreSQL/"+version, func(t *testing.T) {
			dsn := os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL")
			if dsn == "" {
				t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
			}
			testForkSyncUpgrade(t, "postgres", newForkSyncUpgradeSchema(t, dsn), version)
		})
	}
}

func newForkSyncUpgradeSchema(t *testing.T, dsn string) string {
	t.Helper()
	base, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "fork_upgrade_" + strings.ToLower(newID())
	if _, err := base.ExecContext(t.Context(), `CREATE SCHEMA "`+schema+`"`); err != nil {
		_ = base.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := base.ExecContext(ctx, `DROP SCHEMA "`+schema+`" CASCADE`); err != nil {
			t.Error(err)
		}
		_ = base.Close()
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	params := u.Query()
	params.Set("search_path", schema)
	u.RawQuery = params.Encode()
	return u.String()
}

func testForkSyncUpgrade(t *testing.T, dialect, dsn, version string) {
	t.Helper()
	ctx := t.Context()
	cfg := config.DatabaseConfig{Driver: dialect, URL: dsn, MaxOpenConns: 4, MaxIdleConns: 2}
	db, _, _, err := openDatabase(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir, err := embeddedMigrationDir(dialect)
	if err != nil {
		t.Fatal(err)
	}
	driver, err := atlasDriver(db, dialect)
	if err != nil {
		t.Fatal(err)
	}
	if dialect == "postgres" {
		driver = skipCleanCheckDriver{Driver: driver}
	}
	revisions := &revisionStore{db: db, dialect: dialect}
	if err := revisions.init(ctx); err != nil {
		t.Fatal(err)
	}
	executor, err := migrate.NewExecutor(driver, dir, revisions, migrate.WithAllowDirty(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := executor.ExecuteTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO system_settings (id, key, value_json, updated_at, updated_by)
		VALUES ('test-upgrade', 'test.upgrade', '{"preserved":true}', CURRENT_TIMESTAMP, 'test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO fork_sync_states (github_repo_id, installation_id, updated_at)
		VALUES (42, 1, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO fork_sync_runs (id, trigger, mode, status, config, created_at, updated_at)
		VALUES ('legacy-run', 'manual', 'check', 'completed', '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO fork_sync_run_items (id, run_id, github_repo_id, created_at, updated_at)
		VALUES ('legacy-item', 'legacy-run', 42, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO repositories
		(id, type, github_repo_id, owner, name, full_name, installation_id, created_at, updated_at)
		VALUES ('orphaned-fork', 'github_installation', 42, 'former', 'fork', 'former/fork', 'deleted-local-id', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO webhook_deliveries
		(id, delivery_id, event_type, status, payload, received_at)
		VALUES ('historic-lifecycle', 'historic-lifecycle', 'installation_repositories', 'processed',
		'{"installation":{"id":1,"account":{"id":10,"type":"Organization","login":"former"}},"repositories_added":[{"id":42,"full_name":"former/fork"}]}', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	history, _, err := opened.ForkSyncRuns().ListItems(ctx, "legacy-run", ListFilter{})
	if err != nil || len(history) != 1 || history[0].ID != "legacy-item" || history[0].MappingID != "" {
		t.Fatalf("legacy history: %+v, %v", history, err)
	}
	mappings := opened.ForkSyncBranchMappings()
	first := ForkSyncBranchMapping{SourceBranch: "dev", TargetBranch: "dev", Enabled: true}
	second := ForkSyncBranchMapping{SourceBranch: "unstable", TargetBranch: "upstream-unstable", Enabled: true}
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{first, second}); err != nil {
		t.Fatal(err)
	}
	second.TargetBranch = first.TargetBranch
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{first, second}); err == nil {
		t.Fatal("duplicate enabled target was saved")
	}
	saved, err := mappings.List(ctx, 42)
	if err != nil || len(saved) != 2 || saved[1].TargetBranch != "upstream-unstable" {
		t.Fatalf("mapping replacement did not roll back: %+v, %v", saved, err)
	}
	setting, err := opened.Settings().Get(ctx, "test.upgrade")
	if err != nil || setting.ID != "test-upgrade" {
		t.Fatalf("previous setting returned %+v, %v", setting, err)
	}
	if _, err := opened.ForkSyncStates().Get(ctx, 123); !errors.Is(err, ErrNotFound) {
		t.Fatalf("new fork sync state table returned %v", err)
	}
	state, err := opened.ForkSyncStates().Get(ctx, 42)
	if err != nil || state.InstallationID != 1 || state.ContentsRead || state.ContentsWrite {
		t.Fatalf("prior state returned %+v, %v", state, err)
	}
	preview, err := opened.Repositories().PreviewMonitorCleanup(ctx, 1, MonitorCleanupAll)
	if err != nil || len(preview.Repositories) != 1 || preview.Repositories[0].ID != "orphaned-fork" {
		t.Fatalf("legacy repository preview: %+v %v", preview, err)
	}
	if err := opened.Repositories().ApplyMonitorCleanup(ctx, 1, MonitorCleanupAll, preview.Confirmation); err != nil {
		t.Fatal(err)
	}
	if _, err := opened.Repositories().Get(ctx, "orphaned-fork"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy monitoring repository remains: %v", err)
	}
	if _, err := opened.ForkSyncStates().Get(ctx, 42); err != nil {
		t.Fatalf("legacy Fork Sync state lost: %v", err)
	}
	installation, err := opened.Installations().Upsert(ctx, GitHubInstallation{InstallationID: state.InstallationID})
	if err != nil {
		t.Fatal(err)
	}
	state.Authorized = true
	state.ContentsRead, state.ContentsWrite, state.PullRequestsRead, state.WorkflowsRead = true, true, true, true
	if _, err := opened.ForkSyncStates().UpsertObserved(ctx, state, ForkSyncObservation{StateUpdatedAt: state.UpdatedAt, InstallationUpdatedAt: installation.UpdatedAt}); err != nil {
		t.Fatal(err)
	}
	state, err = opened.ForkSyncStates().Get(ctx, 42)
	if err != nil || !state.ContentsRead || !state.ContentsWrite || !state.PullRequestsRead || !state.WorkflowsRead || state.PullRequestsWrite || state.WorkflowsWrite {
		t.Fatalf("permissions round-trip returned %+v, %v", state, err)
	}
	for _, lifecycle := range []struct{ authorized, archived, disabled bool }{
		{false, false, false}, {true, true, false}, {true, false, true},
	} {
		changed := state
		changed.Authorized, changed.Archived, changed.Disabled = lifecycle.authorized, lifecycle.archived, lifecycle.disabled
		changed.ContentsRead, changed.ContentsWrite = true, true
		changed.PullRequestsRead, changed.PullRequestsWrite = true, true
		changed.WorkflowsRead, changed.WorkflowsWrite = true, true
		if _, err := opened.ForkSyncStates().Upsert(ctx, changed); err != nil {
			t.Fatal(err)
		}
		got, err := opened.ForkSyncStates().Get(ctx, 42)
		if err != nil || got.ContentsRead || got.ContentsWrite || got.PullRequestsRead || got.PullRequestsWrite || got.WorkflowsRead || got.WorkflowsWrite {
			t.Fatalf("lifecycle %+v retained permissions: %+v (%v)", lifecycle, got, err)
		}
	}
}
