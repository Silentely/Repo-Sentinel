package forksync

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

func TestDiscoverInstallation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/installation/repositories":
			fmt.Fprint(w, `{"repositories":[{"id":1,"full_name":"org/ordinary"},{"id":4294967297,"full_name":"org/fork","fork":true},{"id":3,"full_name":"org/missing","fork":true},{"id":4,"full_name":"org/archived","fork":true,"archived":true}]}`)
		case "/repos/org/fork":
			fmt.Fprint(w, `{"id":4294967297,"full_name":"new-org/renamed","fork":true,"visibility":"private","default_branch":"fork-main","parent":{"id":200,"full_name":"parent/repo","default_branch":"trunk"},"source":{"id":300,"full_name":"original/repo","default_branch":"main"}}`)
		case "/repos/org/missing":
			http.NotFound(w, r)
		case "/repos/org/archived":
			fmt.Fprint(w, `{"id":4,"full_name":"org/archived","fork":true,"archived":true}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := &githubx.AppClient{HTTP: server.Client(), BaseURL: server.URL}
	snapshot, err := discoverInstallation(context.Background(), client, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot) != 3 {
		t.Fatalf("unexpected candidate count: %d", len(snapshot))
	}
	fork := snapshot[4294967297]
	if fork.Err != nil || fork.Repository.FullName != "new-org/renamed" ||
		fork.Repository.DefaultBranch != "fork-main" || fork.Repository.Visibility != "private" ||
		fork.Repository.Parent == nil || fork.Repository.Parent.DefaultBranch != "trunk" ||
		fork.Repository.Source == nil || fork.Repository.Source.ID != 300 {
		t.Fatalf("unexpected fork metadata: %+v", fork)
	}
	if snapshot[3].Err == nil || !snapshot[4].Repository.Archived {
		t.Fatalf("failed or archived repository missing from snapshot: %+v", snapshot)
	}
}

func TestDiscoverIncompleteInstallation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := &githubx.AppClient{HTTP: server.Client(), BaseURL: server.URL}
	if snapshot, err := discoverInstallation(context.Background(), client, "fixture"); err == nil || snapshot != nil {
		t.Fatalf("incomplete listing returned a usable snapshot: %+v, %v", snapshot, err)
	}
}
