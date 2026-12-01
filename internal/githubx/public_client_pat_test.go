package githubx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestPublicClient_PATProviderHotReload(t *testing.T) {
	var currentPAT atomic.Value
	currentPAT.Store("pat-v1")

	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		w.Write([]byte(`{"full_name":"acme/demo"}`))
	}))
	defer srv.Close()

	client := &PublicClient{
		PAT:         "pat-v1",
		PATProvider: func() string { return currentPAT.Load().(string) },
		HTTP:        srv.Client(),
		BaseURL:     srv.URL,
	}

	if _, _, err := client.GetRepository(context.Background(), "acme", "demo"); err != nil {
		t.Fatalf("call 1: %v", err)
	}
	currentPAT.Store("pat-v2")
	if _, _, err := client.GetRepository(context.Background(), "acme", "demo"); err != nil {
		t.Fatalf("call 2: %v", err)
	}

	if len(seen) != 2 || seen[0] != "Bearer pat-v1" || seen[1] != "Bearer pat-v2" {
		t.Fatalf("expected hot-reloaded PAT headers [Bearer pat-v1, Bearer pat-v2], got %v", seen)
	}
}
