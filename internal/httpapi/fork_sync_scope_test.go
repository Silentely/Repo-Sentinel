package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/forksync"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
	"github.com/go-chi/chi/v5"
)

func TestForkSyncRetryQueuesOnlyEligibleRepositories(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	for _, id := range []int64{41, 42} {
		if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: id}); err != nil {
			t.Fatal(err)
		}
	}
	for _, state := range []store.ForkSyncState{
		{GitHubRepoID: 1, InstallationID: 41, Authorized: true},
		{GitHubRepoID: 2, InstallationID: 42, Authorized: true},
		{GitHubRepoID: 3, InstallationID: 41, Authorized: true, Disabled: true},
		{GitHubRepoID: 4, InstallationID: 41, Authorized: true, ErrorCode: "github_http_404"},
	} {
		if _, err := fixture.store.ForkSyncStates().Upsert(ctx, state); err != nil {
			t.Fatal(err)
		}
	}
	if err := fixture.store.Installations().SetModuleScope(ctx, 42, true, false); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/fork-sync/runs/retry", strings.NewReader("{}")).WithContext(ctx)
	response := httptest.NewRecorder()
	srv := &server{dependencies: Dependencies{Store: fixture.store}}
	srv.writeQueuedForkSyncRun(response, request, forksync.RunRequest{Mode: "check", RepositoryIDs: []int64{1, 2, 3, 4, 5}}, "retry")
	if response.Code != http.StatusAccepted {
		t.Fatalf("retry status=%d body=%s", response.Code, response.Body.String())
	}
	run, err := fixture.store.ForkSyncRuns().ClaimNext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var payload forksync.RunRequest
	if err := json.Unmarshal(run.Config, &payload); err != nil || !reflect.DeepEqual(payload.RepositoryIDs, []int64{1}) {
		t.Fatalf("queued repositories=%v err=%v", payload.RepositoryIDs, err)
	}
}

func TestSaveInstallationScopeBackfillsVerifiedAccountID(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{})
	ctx := t.Context()
	if _, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 42, AccountLogin: "old"}); err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/app/installations" {
			t.Errorf("unexpected GitHub request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`[{"id":42,"account":{"id":84,"login":"renamed","type":"Organization"}}]`))
	}))
	defer mock.Close()
	client := githubx.NewAppClient(42, "")
	client.Configure(42, "", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))
	client.BaseURL, client.HTTP = mock.URL, mock.Client()
	route := chi.NewRouteContext()
	route.URLParams.Add("id", "42")
	request := httptest.NewRequest(http.MethodPut, "/api/v1/github/installations/42/scope",
		strings.NewReader(`{"monitor_enabled":false,"fork_sync_enabled":true}`)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, route))
	response := httptest.NewRecorder()
	srv := &server{dependencies: Dependencies{Store: fixture.store, AppClient: client}}
	srv.handleInstallationScope(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("save scope status=%d body=%s", response.Code, response.Body.String())
	}
	installation, err := fixture.store.Installations().GetByInstallationID(ctx, 42)
	if err != nil || installation.AccountID != 84 || installation.AccountLogin != "renamed" ||
		installation.MonitorEnabled || !installation.ForkSyncEnabled {
		t.Fatalf("unexpected installation: %+v (%v)", installation, err)
	}
}
