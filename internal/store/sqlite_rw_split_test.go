package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
)

func TestSQLiteReadWritePoolSplit(t *testing.T) {
	ctx := context.Background()

	t.Run("file_backed_uses_separate_readonly_pool", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "rw-split.db")
		st, err := Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: dbPath})
		if err != nil {
			t.Fatalf("Open sqlite store: %v", err)
		}
		defer func() { _ = st.Close() }()

		impl := st.(*storeImpl)
		if impl.readClient == nil || impl.readClient == impl.client {
			t.Fatal("expected file-backed sqlite to use separate readClient pool")
		}

		// readClient must reject writes due to PRAGMA query_only(1)
		err = impl.readClient.SystemSetting.Create().
			SetID("ro-test-id").
			SetKey("ro.test.key").
			SetValueJSON([]byte(`"x"`)).
			Exec(ctx)
		if err == nil {
			t.Fatal("expected readClient write to fail with query_only(1)")
		}

		// Writes on write client and read-only List/Dashboard queries work together.
		if _, err := st.Settings().Upsert(ctx, SystemSetting{
			Key:       "rw.split.key",
			ValueJSON: []byte(`"ok"`),
		}); err != nil {
			t.Fatalf("write setting failed: %v", err)
		}
		got, err := st.Settings().Get(ctx, "rw.split.key")
		if err != nil || string(got.ValueJSON) != `"ok"` {
			t.Fatalf("Get after Upsert = (%+v, %v)", got, err)
		}
		if _, err := st.Dashboard(ctx); err != nil {
			t.Fatalf("Dashboard on readClient failed: %v", err)
		}
	})

	t.Run("in_memory_keeps_single_pool", func(t *testing.T) {
		for _, dsn := range []string{":memory:", "file::memory:?cache=shared"} {
			st, err := Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: dsn})
			if err != nil {
				t.Fatalf("Open(%q): %v", dsn, err)
			}
			impl := st.(*storeImpl)
			if impl.readClient != nil {
				_ = st.Close()
				t.Fatalf("expected %q to keep readClient nil (single pool)", dsn)
			}
			_ = st.Close()
		}
	})
}
