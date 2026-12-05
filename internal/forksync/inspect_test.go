package forksync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

func TestInspect(t *testing.T) {
	forkSHA, parentSHA := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct {
		name                string
		ahead, behind       int
		upstreamUnavailable bool
		want                InspectionStatus
	}{
		{name: "current", want: AlreadyCurrent},
		{name: "can fast forward", ahead: 2, want: Behind},
		{name: "independent fork commits", behind: 1, want: Ahead},
		{name: "both changed", ahead: 2, behind: 1, want: Diverged},
		{name: "parent unauthorized", upstreamUnavailable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected method %s", r.Method)
				}
				switch r.URL.Path {
				case "/repos/fork-owner/repo/branches/fork-main":
					fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":true}`, forkSHA)
				case "/repos/parent/repo/branches/release/main":
					if tc.upstreamUnavailable {
						http.NotFound(w, r)
						return
					}
					sha := parentSHA
					if tc.want == AlreadyCurrent {
						sha = forkSHA
					}
					fmt.Fprintf(w, `{"commit":{"sha":%q}}`, sha)
				case "/repos/fork-owner/repo/compare/" + forkSHA + "...parent:" + parentSHA:
					if tc.want == AlreadyCurrent {
						t.Error("identical heads must skip compare")
					}
					fmt.Fprintf(w, `{"status":%q,"ahead_by":%d,"behind_by":%d}`,
						map[InspectionStatus]string{Behind: "ahead", Ahead: "behind", Diverged: "diverged"}[tc.want], tc.ahead, tc.behind)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client := &githubx.AppClient{HTTP: server.Client(), BaseURL: server.URL}
			got, err := Inspect(context.Background(), client, "fixture", githubx.ForkDetails{
				Fork:               true,
				RepositoryIdentity: githubx.RepositoryIdentity{ID: 1, FullName: "fork-owner/repo", DefaultBranch: "fork-main"},
				Parent:             &githubx.RepositoryIdentity{ID: 2, FullName: "parent/repo", DefaultBranch: "release/main"},
			})
			if tc.upstreamUnavailable {
				if err == nil {
					t.Fatal("expected parent access error")
				}
				return
			}
			if err != nil || got.Status != tc.want || got.Ahead != tc.behind || got.Behind != tc.ahead || !got.Protected {
				t.Fatalf("inspection: %+v, %v", got, err)
			}
		})
	}
}
