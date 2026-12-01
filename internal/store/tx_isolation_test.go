package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	entclient "github.com/Silentely/Repo-Sentinel/internal/store/ent"
)

func TestWithTx_CacheIsolationAndDeferredInvalidation(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "tx-iso.db")
	st, err := Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: dbPath})
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	if _, err := st.Settings().Upsert(ctx, SystemSetting{Key: "tx.cache.key", ValueJSON: json.RawMessage(`"v1"`)}); err != nil {
		t.Fatalf("seed setting: %v", err)
	}
	// Warm settingsCache with "v1"
	got, err := st.Settings().Get(ctx, "tx.cache.key")
	if err != nil || string(got.ValueJSON) != `"v1"` {
		t.Fatalf("warm cache get = (%+v, %v)", got, err)
	}

	// Warm channelsCache
	if _, err := st.Channels().Upsert(ctx, NotificationChannel{
		ChannelType: "webhook",
		Name:        "initial",
		Enabled:     true,
		Target:      "https://example.com/1",
	}); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	chs, err := st.Channels().List(ctx)
	if err != nil || len(chs) != 1 {
		t.Fatalf("warm channel list = (%d, %v)", len(chs), err)
	}

	// Rolled back tx: mutate inside tx, read inside tx (must see uncommitted "v2"), then return error.
	sentinel := errors.New("abort tx")
	err = st.WithTx(ctx, func(tx Store) error {
		if _, err := tx.Settings().Upsert(ctx, SystemSetting{Key: "tx.cache.key", ValueJSON: json.RawMessage(`"v2"`)}); err != nil {
			return err
		}
		inside, err := tx.Settings().Get(ctx, "tx.cache.key")
		if err != nil || string(inside.ValueJSON) != `"v2"` {
			t.Fatalf("expected uncommitted read inside tx to see v2, got (%+v, %v)", inside, err)
		}
		if _, err := tx.Channels().Upsert(ctx, NotificationChannel{
			ChannelType: "slack",
			Name:        "rolledback",
			Enabled:     true,
			Target:      "https://example.com/slack",
		}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel rollback error, got %v", err)
	}

	// Parent caches must STILL hold "v1" and 1 channel, never polluted with "v2" or rolled-back channel.
	afterRB, err := st.Settings().Get(ctx, "tx.cache.key")
	if err != nil || string(afterRB.ValueJSON) != `"v1"` {
		t.Fatalf("expected parent setting after rollback = v1, got (%+v, %v)", afterRB, err)
	}
	chsAfterRB, err := st.Channels().List(ctx)
	if err != nil || len(chsAfterRB) != 1 {
		t.Fatalf("expected 1 channel after rollback, got %d (%v)", len(chsAfterRB), err)
	}

	// Committed tx must invalidate parent caches cleanly post-commit.
	err = st.WithTx(ctx, func(tx Store) error {
		if _, err := tx.Settings().Upsert(ctx, SystemSetting{Key: "tx.cache.key", ValueJSON: json.RawMessage(`"v3"`)}); err != nil {
			return err
		}
		if _, err := tx.Channels().Upsert(ctx, NotificationChannel{
			ChannelType: "slack",
			Name:        "committed",
			Enabled:     true,
			Target:      "https://example.com/slack2",
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	afterCommit, err := st.Settings().Get(ctx, "tx.cache.key")
	if err != nil || string(afterCommit.ValueJSON) != `"v3"` {
		t.Fatalf("expected setting after commit = v3, got (%+v, %v)", afterCommit, err)
	}
	chsAfterCommit, err := st.Channels().List(ctx)
	if err != nil || len(chsAfterCommit) != 2 {
		t.Fatalf("expected 2 channels after commit, got %d (%v)", len(chsAfterCommit), err)
	}
}

func TestWithTx_BlocksNestedTxAndRawDBEscapes(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "tx-guard.db")
	st, err := Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: dbPath})
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	err = st.WithTx(ctx, func(tx Store) error {
		if err := tx.WithTx(ctx, func(Store) error { return nil }); !errors.Is(err, entclient.ErrTxStarted) {
			t.Fatalf("expected ErrTxStarted for nested WithTx, got %v", err)
		}
		if _, _, err := tx.Leases().Acquire(ctx, "task", "holder", 0); err == nil {
			t.Fatal("expected error for Leases().Acquire inside WithTx")
		}
		if _, _, err := tx.Outbox().ClaimOne(ctx, "worker", 0); err == nil {
			t.Fatal("expected error for Outbox().ClaimOne inside WithTx")
		}
		if _, err := tx.Settings().UpdateAIBudgetUsageAtomic(ctx, "2026-12-01", 10, 1, 100); err == nil {
			t.Fatal("expected error for UpdateAIBudgetUsageAtomic inside WithTx")
		}
		if _, err := tx.Diagnostics().GetStorageDiagnostics(ctx); err == nil {
			t.Fatal("expected error for GetStorageDiagnostics inside WithTx")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx guard check failed: %v", err)
	}
}
