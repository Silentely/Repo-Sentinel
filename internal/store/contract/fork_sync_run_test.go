package contract_test

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestSQLiteForkSyncRunCancellation(t *testing.T) {
	testForkSyncRunCancellation(t, sqliteFactory{})
}

func TestPostgreSQLForkSyncRunCancellation(t *testing.T) {
	url := os.Getenv("REPOSENTINEL_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("REPOSENTINEL_TEST_POSTGRES_URL is unset")
	}
	testForkSyncRunCancellation(t, postgresFactory{url: url})
}

func testForkSyncRunCancellation(t *testing.T, factory ContractFactory) {
	runs := factory.Open(t).ForkSyncRuns()
	ctx := t.Context()
	run, err := runs.Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "check"})
	if err != nil {
		t.Fatal(err)
	}
	active, err := runs.ClaimNext(ctx)
	if err != nil || active.ID != run.ID || active.ClaimToken == "" {
		t.Fatalf("claim returned %+v, %v", active, err)
	}
	if _, err := runs.ClaimNext(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("duplicate claim returned %v", err)
	}
	if err := runs.AddItems(ctx, active.ID, "other-claim", []store.ForkSyncRunItem{{GitHubRepoID: 42}}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("foreign claim added items: %v", err)
	}
	if err := runs.AddItems(ctx, active.ID, active.ClaimToken, []store.ForkSyncRunItem{{GitHubRepoID: 42}, {GitHubRepoID: 43}}); err != nil {
		t.Fatal(err)
	}
	items, _, err := runs.ListItems(ctx, active.ID, store.ListFilter{})
	if err != nil || len(items) != 2 {
		t.Fatalf("list returned %+v, %v", items, err)
	}
	if err := runs.StartItem(ctx, active.ID, active.ClaimToken, items[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.RequestCancel(ctx, active.ID); err != nil {
		t.Fatal(err)
	}
	if err := runs.StartItem(ctx, active.ID, active.ClaimToken, items[1].ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("started queued item after cancellation: %v", err)
	}
	attempt := store.ForkSyncAttempt{
		Number: 1, StartedAt: time.Now().UTC().Truncate(time.Second),
		FinishedAt: time.Now().UTC().Truncate(time.Second), ErrorCode: "cancelled",
	}
	activeItem := items[0]
	activeItem.Status = "cancelled"
	activeItem.Attempts = 1
	activeItem.AttemptHistory = []store.ForkSyncAttempt{attempt}
	if err := runs.FinishItem(ctx, active.ID, active.ClaimToken, activeItem); err != nil {
		t.Fatal(err)
	}
	if err := runs.Finish(ctx, active.ID, active.ClaimToken, "completed"); err != nil {
		t.Fatal(err)
	}
	done, err := runs.Get(ctx, active.ID)
	if err != nil || done.Status != "cancelled" || done.FinishedAt == nil {
		t.Fatalf("cancelled run returned %+v, %v", done, err)
	}
	items, _, err = runs.ListItems(ctx, active.ID, store.ListFilter{Status: "cancelled"})
	if err != nil || len(items) != 2 {
		t.Fatalf("cancelled items returned %+v, %v", items, err)
	}

	history := items[0].AttemptHistory
	if len(history) != 1 || history[0].Number != 1 || history[0].ErrorCode != "cancelled" ||
		!history[0].StartedAt.Equal(attempt.StartedAt) || !history[0].FinishedAt.Equal(attempt.FinishedAt) {
		t.Fatalf("attempt history returned %+v", history)
	}
	counts, err := runs.ItemCounts(ctx, active.ID)
	if err != nil || counts["cancelled"] != 2 {
		t.Fatalf("cancelled counts returned %+v, %v", counts, err)
	}
	if count, err := runs.Prune(ctx, time.Now().UTC().Add(time.Second)); err != nil || count == 0 {
		t.Fatalf("prune returned %d, %v", count, err)
	}
	if _, err := runs.Get(ctx, done.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("pruned run returned %v", err)
	}
	items, _, err = runs.ListItems(ctx, done.ID, store.ListFilter{})
	if err != nil || len(items) != 0 {
		t.Fatalf("pruned items returned %+v, %v", items, err)
	}
}

func TestSQLiteForkSyncRunExclusiveClaimAndRecovery(t *testing.T) {
	runs := sqliteFactory{}.Open(t).ForkSyncRuns()
	ctx := t.Context()
	for range 2 {
		if _, err := runs.Enqueue(ctx, store.ForkSyncRun{Trigger: "manual", Mode: "sync"}); err != nil {
			t.Fatal(err)
		}
	}
	type claim struct {
		run store.ForkSyncRun
		err error
	}
	results := make(chan claim, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			run, err := runs.ClaimNext(ctx)
			results <- claim{run: run, err: err}
		}()
	}
	close(start)
	var running store.ForkSyncRun
	count := 0
	for range 2 {
		got := <-results
		if errors.Is(got.err, store.ErrNotFound) {
			continue
		}
		if got.err != nil {
			t.Fatal(got.err)
		}
		running = got.run
		count++
	}
	if count != 1 {
		t.Fatalf("claimed %d runs, expected 1", count)
	}
	if count, err := runs.InterruptRunning(ctx); err != nil || count != 1 {
		t.Fatalf("interrupt returned %d, %v", count, err)
	}
	if err := runs.Finish(ctx, running.ID, running.ClaimToken, "completed"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale claim finished an interrupted run: %v", err)
	}
	next, err := runs.ClaimNext(ctx)
	if err != nil || next.ID == running.ID {
		t.Fatalf("next run returned %+v, %v", next, err)
	}
}
