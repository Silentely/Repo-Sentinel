package rules

import (
	"context"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/normalizer"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/oklog/ulid/v2"
)

func TestAggregatorFlushAll_PersistsOutboxUnderCanceledShutdownCtx(t *testing.T) {
	data := openTestStore(t)
	_ = seedChannel(t, data)
	agg := NewAggregator(data, 10*time.Minute, 100, 10*time.Minute)
	repoID := ulid.Make().String()
	ctx := context.Background()

	ev1 := &store.Event{
		ID: ulid.Make().String(), Kind: store.WorkItemKindIssue, Action: "opened",
		Title: "issue 1", RepositoryID: &repoID,
	}
	ev2 := &store.Event{
		ID: ulid.Make().String(), Kind: store.WorkItemKindIssue, Action: "opened",
		Title: "issue 2", RepositoryID: &repoID,
	}
	if err := agg.Evaluate(ctx, normalizer.Result{Event: ev1}, "acme/demo"); err != nil {
		t.Fatalf("Evaluate ev1: %v", err)
	}
	if err := agg.Evaluate(ctx, normalizer.Result{Event: ev2}, "acme/demo"); err != nil {
		t.Fatalf("Evaluate ev2: %v", err)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := agg.FlushAll(canceledCtx); err != nil {
		t.Fatalf("expected FlushAll to fall back to bounded persist context and succeed, got %v", err)
	}
	items, _, err := data.Outbox().List(ctx, store.ListFilter{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatalf("Outbox.List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 merged outbox notification persisted after FlushAll, got %d", len(items))
	}
}
