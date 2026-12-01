package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Silentely/Repo-Sentinel/internal/githubx"
)

func TestHotReloadPublicBaseURL_PropagatesToDiscoverySecurityHeadersAndTMA(t *testing.T) {
	fixture := newHTTPTestFixture(t, httpTestOptions{
		publicBaseURL: "http://initial.example",
		tmaEnabled:    true,
	})

	// Before runtime reload: HTTP origin -> no upgrade-insecure-requests
	r1 := fixture.request(t, http.MethodGet, "/sitemap.xml", "", "127.0.0.1:41200", nil, nil)
	if !strings.Contains(r1.Body.String(), "http://initial.example/webhooks") {
		t.Fatalf("expected updated /webhooks in initial sitemap, got %s", r1.Body.String())
	}
	if csp := r1.Header().Get("Content-Security-Policy"); strings.Contains(csp, "upgrade-insecure-requests") {
		t.Fatalf("expected no upgrade-insecure-requests on http base URL, got %q", csp)
	}

	// Simulate admin UI hot reload updating PublicBaseURL to HTTPS
	fixture.githubRuntime.Replace(&githubx.RuntimeConfig{
		PublicBaseURL:       "https://reloaded.example",
		PublicBaseURLSource: "settings",
	})

	r2 := fixture.request(t, http.MethodGet, "/sitemap.xml", "", "127.0.0.1:41201", nil, nil)
	if !strings.Contains(r2.Body.String(), "https://reloaded.example/repos") {
		t.Fatalf("expected hot-reloaded PublicBaseURL in sitemap, got %s", r2.Body.String())
	}
	if csp := r2.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "upgrade-insecure-requests") {
		t.Fatalf("expected upgrade-insecure-requests after reload to https, got %q", csp)
	}

	// TMA origin middleware must accept reloaded origin and reject stale initial origin
	rTMAStale := fixture.request(t, http.MethodGet, "/api/v1/tma/dashboard", "", "127.0.0.1:41202", nil,
		map[string]string{"Origin": "http://initial.example"})
	if rTMAStale.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for stale Origin after reload, got %d", rTMAStale.Code)
	}
	rTMAReloaded := fixture.request(t, http.MethodGet, "/api/v1/tma/dashboard", "", "127.0.0.1:41203", nil,
		map[string]string{"Origin": "https://reloaded.example"})
	if rTMAReloaded.Code == http.StatusForbidden {
		t.Fatalf("expected reloaded Origin not forbidden, got 403")
	}
}
