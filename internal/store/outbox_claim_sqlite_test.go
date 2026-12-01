package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/Silentely/Repo-Sentinel/internal/config"
)

func TestOutboxClaimOne_SQLiteLeaseTimestampAndIndexPlan(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "outbox-claim.db")
	st, err := Open(ctx, config.DatabaseConfig{
		Driver: "sqlite",
		URL:    dbPath,
	})
	if err != nil {
		t.Fatalf("Open sqlite store: %v", err)
	}
	defer func() { _ = st.Close() }()

	ch, err := st.Channels().Upsert(ctx, NotificationChannel{
		ChannelType: "webhook",
		Name:        "claim-test",
		Enabled:     true,
		Target:      "https://example.com/hook",
	})
	if err != nil {
		t.Fatalf("Upsert channel: %v", err)
	}

	readyAt := time.Now().UTC().Add(-2 * time.Second)
	created, err := st.Outbox().Create(ctx, NotificationOutbox{
		ChannelID:      ch.ID,
		AggregateKey:   "agg-claim-test",
		IdempotencyKey: "idem-claim-test",
		Status:         "pending",
		NextAttemptAt:  readyAt,
		Title:          "Claim Test",
		BodyText:       "body",
	})
	if err != nil {
		t.Fatalf("Create outbox: %v", err)
	}

	// First claim succeeds with a 1s TTL lock stored in Go UTC format.
	claimed1, token1, err := st.Outbox().ClaimOne(ctx, "worker-a", 1*time.Second)
	if err != nil {
		t.Fatalf("ClaimOne #1: %v", err)
	}
	if claimed1 == nil || token1 == "" {
		t.Fatalf("expected claimed1 non-nil and non-empty token, got (%v, %q)", claimed1, token1)
	}
	if claimed1.ID != created.ID || claimed1.AttemptCount != 1 {
		t.Fatalf("unexpected claimed1 = %+v", claimed1)
	}
	if claimed1.LockedUntil == nil || claimed1.LockedUntil.Before(time.Now().UTC().Add(-500*time.Millisecond)) {
		t.Fatalf("expected valid future LockedUntil, got %v", claimed1.LockedUntil)
	}

	// Immediate second claim must NOT steal the active lease.
	claimed2, token2, err := st.Outbox().ClaimOne(ctx, "worker-b", 5*time.Second)
	if err != nil {
		t.Fatalf("ClaimOne immediate #2: %v", err)
	}
	if claimed2 != nil || token2 != "" {
		t.Fatalf("expected no claim while locked_until is active, got (%v, %q)", claimed2, token2)
	}

	// Once lease expires, ClaimOne must reclaim using the same Go time format comparison.
	time.Sleep(1150 * time.Millisecond)
	claimed3, token3, err := st.Outbox().ClaimOne(ctx, "worker-b", 5*time.Second)
	if err != nil {
		t.Fatalf("ClaimOne after expiry: %v", err)
	}
	if claimed3 == nil || token3 == "" || token3 == token1 {
		t.Fatalf("expected reclaim with new token after TTL expiry, got (%v, %q)", claimed3, token3)
	}
	if claimed3.AttemptCount != 2 {
		t.Fatalf("expected AttemptCount=2 after reclaim, got %d", claimed3.AttemptCount)
	}

	// Verify EXPLAIN QUERY PLAN uses an index on notification_outbox rather than scanning everything without index.
	impl := st.(*storeImpl)
	db := impl.driver.(*entsql.Driver).DB()
	now := time.Now().UTC()
	rows, err := db.QueryContext(ctx, `EXPLAIN QUERY PLAN
SELECT id FROM notification_outbox
WHERE status IN ('pending', 'sending')
  AND next_attempt_at <= ?
  AND (locked_until IS NULL OR locked_until <= ?)
ORDER BY next_attempt_at ASC, id ASC
LIMIT 1`, now, now)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var details []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan query plan: %v", err)
		}
		details = append(details, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows query plan: %v", err)
	}
	joined := strings.Join(details, " | ")
	if !strings.Contains(joined, "USING INDEX") && !strings.Contains(joined, "SEARCH notification_outbox") {
		t.Fatalf("expected index usage in SQLite EXPLAIN QUERY PLAN, got: %s", joined)
	}
}
