package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
)

func TestForkSyncBranchMappingPersistence(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			dsn := "file:" + filepath.Join(t.TempDir(), "mapping.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
			if driver == "postgres" {
				if os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL") == "" {
					t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
				}
				dsn = newForkSyncUpgradeSchema(t, os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL"))
			}
			data, err := Open(t.Context(), config.DatabaseConfig{Driver: driver, URL: dsn, MaxOpenConns: 4})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = data.Close() })
			testMappingPersistence(t, data)
		})
	}
}

func testMappingPersistence(t *testing.T, data Store) {
	ctx := t.Context()
	if _, err := data.ForkSyncStates().Upsert(ctx, ForkSyncState{GitHubRepoID: 42, InstallationID: 1}); err != nil {
		t.Fatal(err)
	}
	mappings := data.ForkSyncBranchMappings()
	input := ForkSyncBranchMapping{SourceBranch: "dev", TargetBranch: "dev", Enabled: true}
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{input}); err != nil {
		t.Fatal(err)
	}
	read := func() ForkSyncBranchMapping {
		t.Helper()
		rows, err := mappings.List(ctx, 42)
		if err != nil || len(rows) != 1 {
			t.Fatalf("list mappings: %+v %v", rows, err)
		}
		return rows[0]
	}
	original := read()
	now := time.Now().UTC().Truncate(time.Microsecond)
	result := ForkSyncRunItem{ID: "result", MappingID: original.ID, GitHubRepoID: 42, SourceBranch: "dev", TargetBranch: "dev", Status: "synced", FinishedAt: &now}
	if err := mappings.SaveResult(ctx, original, result); err != nil {
		t.Fatal(err)
	}
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{original}); err != nil {
		t.Fatal(err)
	}
	unchanged := read()
	if unchanged.ID != original.ID || unchanged.ConfigVersion != original.ConfigVersion || unchanged.LastResult == nil {
		t.Fatalf("no-op lost identity or result: %+v", unchanged)
	}
	if unchanged.LastSyncedAt == nil || !unchanged.LastSyncedAt.Equal(now) {
		t.Fatalf("last sync time lost: %+v", unchanged)
	}
	changed := unchanged
	changed.SourceBranch, changed.TargetBranch = "unstable", "upstream-unstable"
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{changed}); err != nil {
		t.Fatal(err)
	}
	saved := read()
	if saved.ID != original.ID || saved.ConfigVersion == original.ConfigVersion || saved.LastResult != nil {
		t.Fatalf("branch edit must preserve identity and clear stale observations: %+v", saved)
	}
	if err := mappings.SaveResult(ctx, original, result); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale result accepted: %v", err)
	}
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{unchanged}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale configuration accepted: %v", err)
	}
	if got := read(); got.ConfigVersion != saved.ConfigVersion {
		t.Fatalf("rejected update altered configuration: %+v", got)
	}
	saved.Enabled = false
	if err := mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{saved}); err != nil {
		t.Fatal(err)
	}
	paused := read()
	if err := data.WithTx(ctx, func(tx Store) error {
		if err := tx.ForkSyncBranchMappings().Replace(ctx, 42, 1, nil); err != nil {
			return err
		}
		return context.Canceled
	}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := read(); got.ID != paused.ID || got.Enabled {
		t.Fatalf("rollback lost disabled mapping: %+v", got)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, strategy := range []string{"pr", "monitor"} {
		go func() {
			<-start
			edit := paused
			edit.Strategy = strategy
			results <- mappings.Replace(ctx, 42, 1, []ForkSyncBranchMapping{edit})
		}()
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrConflict)) || (second == nil && errors.Is(first, ErrConflict))) {
		t.Fatalf("concurrent stale editors: %v, %v", first, second)
	}
}
