package forksync

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestForkSyncModuleCapabilityGatesBlockUpstreamRequests(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork_cap.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	installation, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID:  501,
		AccountID:       601,
		AccountLogin:    "fork-owner",
		AccountType:     "User",
		ForkSyncEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	client := &githubx.AppClient{
		AppID:         1,
		PrivateKeyPEM: string(pemBytes),
		BaseURL:       upstream.URL,
		HTTP:          upstream.Client(),
	}

	svc := &Service{
		Store:  data,
		GitHub: client,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}

	cases := []struct {
		name      string
		policy    store.ModuleCapabilityPolicy
		scheduled bool
		mode      string
	}{
		{
			name: "scheduled blocked when auto_enabled=false",
			policy: store.ModuleCapabilityPolicy{
				AccountID:         installation.AccountID,
				Module:            store.ModuleForkSync,
				Enabled:           true,
				AutoEnabled:       false,
				ManualReadEnabled: true,
				WriteEnabled:      true,
			},
			scheduled: true,
			mode:      "sync",
		},
		{
			name: "manual check blocked when manual_read_enabled=false",
			policy: store.ModuleCapabilityPolicy{
				AccountID:         installation.AccountID,
				Module:            store.ModuleForkSync,
				Enabled:           true,
				AutoEnabled:       true,
				ManualReadEnabled: false,
				WriteEnabled:      true,
			},
			scheduled: false,
			mode:      "check",
		},
		{
			name: "manual sync blocked when write_enabled=false",
			policy: store.ModuleCapabilityPolicy{
				AccountID:         installation.AccountID,
				Module:            store.ModuleForkSync,
				Enabled:           true,
				AutoEnabled:       true,
				ManualReadEnabled: true,
				WriteEnabled:      false,
			},
			scheduled: false,
			mode:      "sync",
		},
		{
			name: "all blocked when enabled=false",
			policy: store.ModuleCapabilityPolicy{
				AccountID:         installation.AccountID,
				Module:            store.ModuleForkSync,
				Enabled:           false,
				AutoEnabled:       true,
				ManualReadEnabled: true,
				WriteEnabled:      true,
			},
			scheduled: false,
			mode:      "dry_run",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstreamCalls.Store(0)
			if _, err := data.ModuleCapabilities().Upsert(ctx, tc.policy); err != nil {
				t.Fatalf("upsert policy: %v", err)
			}
			candidates, failures, err := svc.collect(ctx, []store.GitHubInstallation{installation}, nil, DefaultSettings(), tc.scheduled, tc.mode)
			if err != nil {
				t.Fatalf("collect returned error: %v", err)
			}
			if failures != 0 || len(candidates) != 0 {
				t.Fatalf("expected 0 candidates and 0 failures, got candidates=%d failures=%d", len(candidates), failures)
			}
			if got := upstreamCalls.Load(); got != 0 {
				t.Fatalf("expected 0 upstream GitHub requests, got %d", got)
			}
		})
	}

	// 验证写前复核 checkForkSyncModuleScope 在策略关闭后拒绝写入
	if _, err := data.ModuleCapabilities().Upsert(ctx, store.ModuleCapabilityPolicy{
		AccountID:         installation.AccountID,
		Module:            store.ModuleForkSync,
		Enabled:           true,
		AutoEnabled:       true,
		ManualReadEnabled: true,
		WriteEnabled:      false,
	}); err != nil {
		t.Fatalf("upsert write-disabled policy: %v", err)
	}
	if err := checkForkSyncModuleScope(ctx, data, installation, 0, false, "sync"); err != errInstallationScopeDisabled {
		t.Fatalf("expected errInstallationScopeDisabled for write-disabled policy, got %v", err)
	}
}

func TestForkSyncModuleScopeUsesExecutionInstallation(t *testing.T) {
	ctx := t.Context()
	data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "fork_scope.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close() })
	actual, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 101, AccountID: 201, AccountLogin: "actual", AccountType: "User",
	})
	if err != nil {
		t.Fatal(err)
	}
	monitor, err := data.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 102, AccountID: 202, AccountLogin: "monitor", AccountType: "User",
	})
	if err != nil {
		t.Fatal(err)
	}
	repoID := int64(123)
	repo, err := data.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, InstallationID: &monitor.ID,
		GitHubRepoID: &repoID, FullName: "actual/fork", MonitorEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	policy := store.ModuleCapabilityPolicy{
		AccountID: actual.AccountID, Module: store.ModuleForkSync, Enabled: true,
		AutoEnabled: true, ManualReadEnabled: true, WriteEnabled: false,
	}
	if _, err := data.ModuleCapabilities().Upsert(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if err := checkForkSyncModuleScope(ctx, data, actual, repoID, false, "sync"); err != errInstallationScopeDisabled {
		t.Errorf("disabled execution account must reject sync despite alternate binding, got %v", err)
	}
	if err := checkForkSyncModuleScope(ctx, data, actual, repoID, false, "check"); err != nil {
		t.Errorf("permitted execution account must allow manual check, got %v", err)
	}
	policy.WriteEnabled = true
	if _, err := data.ModuleCapabilities().Upsert(ctx, policy); err != nil {
		t.Fatal(err)
	}
	policy.RepositoryID, policy.WriteEnabled = repo.ID, false
	if _, err := data.ModuleCapabilities().Upsert(ctx, policy); err != nil {
		t.Fatal(err)
	}
	if err := checkForkSyncModuleScope(ctx, data, actual, repoID, false, "sync"); err != errInstallationScopeDisabled {
		t.Errorf("execution account repository override must reject sync, got %v", err)
	}
}
