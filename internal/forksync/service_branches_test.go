package forksync

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func TestMappedServiceExecutesAndRechecksConfiguration(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	for _, change := range []string{"none", "mapping_disabled", "mapping_deleted", "mapping_edited", "repository_disabled", "repository_already_disabled", "installation_disabled", "mapping_disabled_after_write", "mapping_edited_during_pr_create", "mapping_deleted_during_pr_create", "installation_revoked_after_write", "multi_partial", "multi_success"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			isPRCreateRace := change == "mapping_edited_during_pr_create" || change == "mapping_deleted_during_pr_create"
			data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(t.TempDir(), "service.db")})
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			install := store.GitHubInstallation{InstallationID: 1, AccountID: 20, AccountType: "User"}
			if change == "none" || change == "installation_disabled" {
				install.AccountType = "Organization"
			}
			if _, err := data.Installations().Upsert(ctx, install); err != nil {
				t.Fatal(err)
			}
			if install.AccountType == "Organization" {
				if err := data.Installations().SetModuleScope(ctx, 1, false, true); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := data.ForkSyncStates().Upsert(ctx, store.ForkSyncState{GitHubRepoID: 2, InstallationID: 1, FullName: "fork/repo", DefaultBranch: "main", Authorized: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: SettingsKey, ValueJSON: json.RawMessage(`{"default_strategy":"direct","workers":1,"notify_failure":true}`)}); err != nil {
				t.Fatal(err)
			}
			if _, err := data.Channels().Upsert(ctx, store.NotificationChannel{ID: "alerts", ChannelType: "telegram", Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if change == "repository_already_disabled" {
				if _, err := data.Settings().Upsert(ctx, store.SystemSetting{Key: PolicyKey(2), ValueJSON: json.RawMessage(`{"strategy":"disabled"}`)}); err != nil {
					t.Fatal(err)
				}
			}
			mappings := data.ForkSyncBranchMappings()
			input := []store.ForkSyncBranchMapping{{SourceBranch: "dev", TargetBranch: "dev", Enabled: true}}
			if isPRCreateRace {
				input[0].Strategy = string(PR)
			}
			if change == "multi_partial" || change == "multi_success" {
				input = append(input, store.ForkSyncBranchMapping{SourceBranch: "unstable", TargetBranch: "upstream-unstable", Enabled: true})
			}
			if err := mappings.Replace(ctx, 2, 1, input); err != nil {
				t.Fatal(err)
			}
			saved, err := mappings.List(ctx, 2)
			if err != nil {
				t.Fatal(err)
			}
			if change == "multi_partial" {
				for _, mapping := range saved {
					if mapping.TargetBranch == "dev" {
						if err := mappings.SavePullRequest(ctx, 2, store.ForkSyncPullRequest{
							Number: 7, InstallationID: 1, MappingID: mapping.ID, SourceBranch: "dev", TargetBranch: "dev", Open: true,
						}, false); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			oldSHA, newSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
			var once sync.Once
			var mu sync.Mutex
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if change == "repository_already_disabled" && strings.HasPrefix(r.URL.Path, "/repos/") {
					t.Errorf("disabled repository contacted GitHub: %s %s", r.Method, r.URL)
				}
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/app/installations/1/access_tokens":
					var request struct {
						Permissions map[string]string `json:"permissions"`
					}
					_ = json.NewDecoder(r.Body).Decode(&request)
					level := "write"
					if request.Permissions["contents"] == "read" {
						level = "read"
					}
					if isPRCreateRace {
						fmt.Fprintf(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":%q,"pull_requests":"write"}}`, level)
					} else {
						fmt.Fprintf(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":%q}}`, level)
					}
				case r.Method == http.MethodGet && r.URL.Path == "/installation/repositories":
					fmt.Fprint(w, `{"repositories":[{"id":2,"full_name":"fork/repo","default_branch":"main","fork":true}]}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo":
					fmt.Fprint(w, `{"id":2,"full_name":"fork/repo","fork":true,"default_branch":"main","parent":{"id":3,"full_name":"parent/repo","default_branch":"main"}}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/branches/dev":
					fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, oldSHA)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/parent/repo/branches/dev":
					once.Do(func() {
						var err error
						switch change {
						case "mapping_disabled":
							saved[0].Enabled = false
							err = mappings.Replace(ctx, 2, 1, saved)
						case "mapping_deleted":
							err = mappings.Replace(ctx, 2, 1, nil)
						case "mapping_edited":
							saved[0].TargetBranch = "another-target"
							err = mappings.Replace(ctx, 2, 1, saved)
						case "repository_disabled":
							_, err = data.Settings().Upsert(ctx, store.SystemSetting{Key: PolicyKey(2), ValueJSON: json.RawMessage(`{"strategy":"disabled"}`)})
						case "installation_disabled":
							err = data.Installations().SetModuleScope(ctx, 1, false, false)
						}
						if err != nil {
							t.Errorf("change configuration: %v", err)
						}
					})
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, newSHA)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/parent/repo/branches/unstable" && change == "multi_success":
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, newSHA)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/pulls/7" && change == "multi_partial":
					fmt.Fprint(w, `{"number":7,"state":"closed"}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/branches/main":
					fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, oldSHA)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/parent/repo/branches/main":
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, newSHA)
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/compare/"):
					fmt.Fprint(w, `{"status":"ahead","ahead_by":2}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/rules/branches/dev":
					fmt.Fprint(w, `[]`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/rules/branches/upstream-unstable" && change == "multi_success":
					fmt.Fprint(w, `[]`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/branches/upstream-unstable":
					if change == "multi_success" {
						fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, oldSHA)
						return
					}
					http.NotFound(w, r)
				case r.Method == http.MethodGet && r.URL.Path == "/app" && isPRCreateRace:
					fmt.Fprint(w, `{"id":42,"slug":"reposentinel"}`)
				case r.Method == http.MethodGet && r.URL.Path == "/repos/fork/repo/pulls" && isPRCreateRace:
					fmt.Fprint(w, `[]`)
				case r.Method == http.MethodPost && r.URL.Path == "/repos/fork/repo/pulls" && isPRCreateRace:
					mu.Lock()
					writes++
					mu.Unlock()
					saved[0].TargetBranch = "another-target"
					replacement := saved
					if change == "mapping_deleted_during_pr_create" {
						replacement = nil
					}
					if err := mappings.Replace(ctx, 2, 1, replacement); err != nil {
						t.Errorf("edit mapping after submitted PR: %v", err)
					}
					fmt.Fprint(w, `{"number":8,"html_url":"https://github.com/fork/repo/pull/8","mergeable":true}`)
				case r.Method == http.MethodPatch && (r.URL.Path == "/repos/fork/repo/git/refs/heads/dev" ||
					(r.URL.Path == "/repos/fork/repo/git/refs/heads/upstream-unstable" && change == "multi_success")):
					mu.Lock()
					writes++
					mu.Unlock()
					if change == "mapping_disabled_after_write" {
						saved[0].Enabled = false
						if err := mappings.Replace(ctx, 2, 1, saved); err != nil {
							t.Errorf("disable after submitted write: %v", err)
						}
					}
					if change == "installation_revoked_after_write" {
						if err := data.Installations().Uninstall(ctx, 1); err != nil {
							t.Errorf("revoke after submitted write: %v", err)
						}
					}
					fmt.Fprintf(w, `{"object":{"sha":%q}}`, newSHA)
				default:
					t.Errorf("unexpected GitHub operation: %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			service := &Service{Store: data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
				GitHub: &githubx.AppClient{AppID: 42, PrivateKeyPEM: privateKey, HTTP: server.Client(), BaseURL: server.URL}}
			run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Mode: "sync", Trigger: "manual", Config: json.RawMessage(`{"mode":"sync","repository_ids":[2]}`)})
			if err != nil {
				t.Fatal(err)
			}
			if err := service.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			items, _, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{})
			if change == "repository_already_disabled" {
				if err != nil || len(items) != 0 {
					t.Fatalf("disabled repository entered the run: %+v, %v", items, err)
				}
				return
			}
			if err != nil || len(items) != len(input) {
				t.Fatalf("items: %+v, %v", items, err)
			}
			success := change == "none" || change == "multi_partial" || change == "multi_success" || change == "mapping_disabled_after_write" || change == "installation_revoked_after_write" || isPRCreateRace
			mu.Lock()
			gotWrites := writes
			mu.Unlock()
			wantWrites := 0
			if success {
				wantWrites = 1
				if change == "multi_success" {
					wantWrites = 2
				}
			}
			if gotWrites != wantWrites {
				t.Fatalf("unexpected writes after %s: %d", change, gotWrites)
			}
			for _, item := range items {
				wantStatus := "skipped"
				if success {
					wantStatus = "synced"
					if item.TargetBranch == "upstream-unstable" && change == "multi_partial" {
						wantStatus = "failed"
					}
				}
				if isPRCreateRace {
					wantStatus = "pending_pr"
					if item.PRNumber != 8 {
						t.Fatalf("PR missing from run item: %+v", item)
					}
				}
				if change == "repository_disabled" && !IsUserDisabledItem(item) {
					t.Fatalf("run interrupted by repository pause: %+v", item)
				}
				if item.Status != wantStatus || item.MappingID == "" || item.MappingVersion == "" || item.SourceBranch == "main" || item.TargetBranch == "main" {
					t.Fatalf("unexpected mapped history after %s: %+v", change, item)
				}
			}
			if isPRCreateRace {
				prs, err := mappings.PullRequests(ctx, 2)
				if err != nil || !prs[8].Open || prs[8].TargetBranch != "dev" {
					t.Fatalf("PR missing after mapping change: %+v, %v", prs, err)
				}
				rows, err := mappings.List(ctx, 2)
				if change == "mapping_deleted_during_pr_create" {
					if err != nil || len(rows) != 0 || !prs[8].Orphaned || prs[8].MappingID != "" {
						t.Fatalf("PR from deleted mapping must be retained without a current mapping: %+v, %+v, %v", prs[8], rows, err)
					}
				} else if err != nil || len(rows) != 1 || rows[0].TargetBranch != "another-target" || rows[0].LastResult != nil {
					t.Fatalf("old result updated edited mapping: %+v, %v", rows, err)
				}
			}
			if !success {
				alerts, _, err := data.Outbox().List(ctx, store.ListFilter{})
				if err != nil || len(alerts) != 0 {
					t.Fatalf("obsolete task notified: %+v, %v", alerts, err)
				}
			}
			if change == "multi_partial" {
				finished, err := data.ForkSyncRuns().Get(ctx, run.ID)
				if err != nil || finished.Status != "partial_success" {
					t.Fatalf("one mapping blocked its sibling: %+v %v", finished, err)
				}
				state, err := data.ForkSyncStates().Get(ctx, 2)
				if err != nil || state.Status == "failed" || state.ParentRepoID != 3 || state.ForkSHA != "" || state.LastSyncedAt != nil {
					t.Fatalf("mapping results leaked into the default branch snapshot: %+v %v", state, err)
				}
				prs, err := mappings.PullRequests(ctx, 2)
				if err != nil || prs[7].Number != 7 || prs[7].Open {
					t.Fatalf("read-only PR reconciliation: %+v %v", prs, err)
				}
				if err := mappings.Replace(ctx, 2, 1, nil); err != nil {
					t.Fatal(err)
				}
				state, err = data.ForkSyncStates().Get(ctx, 2)
				if err != nil || state.Status != "unchecked" || state.LastCheckedAt != nil || state.ParentRepoID != 3 {
					t.Fatalf("reset default snapshot: %+v %v", state, err)
				}
				checkRun, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Mode: "check", Trigger: "manual", Config: json.RawMessage(`{"mode":"check","repository_ids":[2]}`)})
				if err != nil {
					t.Fatal(err)
				}
				if err := service.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				state, err = data.ForkSyncStates().Get(ctx, 2)
				if err != nil || state.Status != "behind" || state.Behind != 2 || state.ForkSHA != oldSHA || state.UpstreamSHA != newSHA {
					items, _, _ := data.ForkSyncRuns().ListItems(ctx, checkRun.ID, store.ListFilter{})
					t.Fatalf("default inspection after reset: %+v %v, history: %+v", state, err, items)
				}
			}
		})
	}
}
