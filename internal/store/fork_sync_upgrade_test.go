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
	t.Run("SQLite", func(t *testing.T) {
		testForkSyncUpgrade(t, "sqlite", "file:"+filepath.Join(t.TempDir(), "fork-upgrade.db"))
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		dsn := os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL")
		if dsn == "" {
			t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
		}
		testForkSyncUpgrade(t, "postgres", newForkSyncUpgradeSchema(t, dsn))
	})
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

func testForkSyncUpgrade(t *testing.T, dialect, dsn string) {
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
	if err := executor.ExecuteTo(ctx, "20261205000100"); err != nil {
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
	opened, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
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
