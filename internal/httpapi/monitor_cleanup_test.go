package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestMonitorCleanupRequiresCSRFAndTypedID(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{keyRing: testHTTPKeyRing(t)})
	fixture.bootstrapAdmin(t)
	cookies := fixture.login(t, httpTestPassword)
	csrf := map[string]string{CSRFHeaderName: cookieByName(t, cookies, CSRFCookieName).Value}
	ctx := t.Context()
	org, err := fixture.store.Installations().Upsert(ctx, store.GitHubInstallation{
		InstallationID: 642, AccountID: 643, AccountLogin: "org", AccountType: "Organization",
	})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := fixture.store.Repositories().Upsert(ctx, store.Repository{
		Type: store.RepositoryTypeInstallation, FullName: "org/fork", InstallationID: &org.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/github/monitor-cleanup/642"
	send := func(body string, headers map[string]string) (int, []byte) {
		t.Helper()
		res := fixture.request(t, http.MethodPost, path, body, "127.0.0.1:48001", cookies, headers)
		return res.Code, res.Body.Bytes()
	}
	if status, body := send(`{"mode":"all"}`, nil); status != http.StatusForbidden {
		t.Fatalf("missing CSRF: %d %s", status, body)
	}
	status, body := send(`{"mode":"all"}`, csrf)
	var preview store.MonitorCleanupPreview
	if status != http.StatusOK || json.Unmarshal(body, &preview) != nil || len(preview.Repositories) != 1 {
		t.Fatalf("preview: %d %s", status, body)
	}
	if status, body := send(`{"mode":"all","confirmation":"`+preview.Confirmation+`","confirm_installation":"643"}`, csrf); status != http.StatusBadRequest {
		t.Fatalf("wrong typed ID: %d %s", status, body)
	}
	if _, err := fixture.store.Repositories().Get(ctx, repo.ID); err != nil {
		t.Fatal(err)
	}
	if status, body := send(`{"mode":"all","confirmation":"`+preview.Confirmation+`","confirm_installation":"642"}`, csrf); status != http.StatusNoContent {
		t.Fatalf("apply: %d %s", status, body)
	}
	if _, err := fixture.store.Repositories().Get(ctx, repo.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("repo still present: %v", err)
	}
	audits, err := fixture.store.Audits().List(ctx, 5, 0)
	if err != nil || len(audits) == 0 || audits[0].Action != "installation.monitor_cleanup" ||
		audits[0].TargetID != "642" || audits[0].ActorID == "" {
		t.Fatalf("audit missing: %+v %v", audits, err)
	}
}
