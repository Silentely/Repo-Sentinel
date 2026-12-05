package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
)

func TestForkSyncCompetingInstances(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		exerciseForkSyncCompetingInstances(t, config.DatabaseConfig{
			Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "instances.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)",
			MaxOpenConns: 1,
		})
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		dsn := os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL")
		if dsn == "" {
			t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
		}
		exerciseForkSyncCompetingInstances(t, config.DatabaseConfig{
			Driver: "postgres", URL: newForkSyncUpgradeSchema(t, dsn), MaxOpenConns: 2,
		})
	})
}

func exerciseForkSyncCompetingInstances(t *testing.T, cfg config.DatabaseConfig) {
	ctx := t.Context()
	open := func() Store {
		t.Helper()
		data, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = data.Close() })
		return data
	}
	first, second := open(), open()
	installation, err := first.Installations().Upsert(ctx, GitHubInstallation{InstallationID: 77, AccountType: "User"})
	if err != nil {
		t.Fatal(err)
	}
	race := func(run func(Store, string) error) []error {
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, worker := range []struct {
			data Store
			id   string
		}{{first, "instance-1"}, {second, "instance-2"}} {
			go func() {
				<-start
				results <- run(worker.data, worker.id)
			}()
		}
		close(start)
		return []error{<-results, <-results}
	}
	assertSingleWinner := func(results []error) {
		t.Helper()
		successes, conflicts := 0, 0
		for _, err := range results {
			switch {
			case err == nil:
				successes++
			case errors.Is(err, ErrConflict):
				conflicts++
			default:
				t.Errorf("unexpected contender error: %v", err)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("expected one winner and one conflict: %v", results)
		}
	}
	assertSingleWinner(race(func(data Store, instance string) error {
		_, acquired, err := data.Leases().Acquire(ctx, "fork-sync-test", instance, time.Minute)
		if err == nil && !acquired {
			return ErrConflict
		}
		return err
	}))
	assertSingleWinner(race(func(data Store, instance string) error {
		_, err := data.ForkSyncStates().UpsertObserved(ctx, ForkSyncState{
			GitHubRepoID: 99, InstallationID: 77, DefaultBranch: "main", ForkSHA: instance,
		}, ForkSyncObservation{InstallationUpdatedAt: installation.UpdatedAt})
		return err
	}))
}
