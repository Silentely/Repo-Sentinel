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
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Silentely/Repo-Sentinel/internal/config"
	"github.com/Silentely/Repo-Sentinel/internal/githubx"
	"github.com/Silentely/Repo-Sentinel/internal/store"
)

func BenchmarkMockForkBatch(b *testing.B) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		b.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	for _, count := range []int{22, 100, 500} {
		for _, workers := range []int{1, 3} {
			b.Run(fmt.Sprintf("repositories=%d/workers=%d", count, workers), func(b *testing.B) {
				for range b.N {
					b.StopTimer()
					dir := b.TempDir()
					ctx := b.Context()
					data, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", URL: "file:" + filepath.Join(dir, "bench.db")})
					if err != nil {
						b.Fatal(err)
					}
					if _, err := data.Installations().Upsert(ctx, store.GitHubInstallation{InstallationID: 1}); err != nil {
						b.Fatal(err)
					}
					var requests, active, peak atomic.Int64
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						requests.Add(1)
						now := active.Add(1)
						defer active.Add(-1)
						for prev := peak.Load(); now > prev && !peak.CompareAndSwap(prev, now); prev = peak.Load() {
						}
						time.Sleep(2 * time.Millisecond)
						path := r.URL.Path
						switch {
						case strings.HasSuffix(path, "/access_tokens"):
							fmt.Fprint(w, `{"token":"fixture","expires_at":"2099-01-01T00:00:00Z","permissions":{"contents":"read","pull_requests":"read"}}`)
						case path == "/installation/repositories":
							page, _ := strconv.Atoi(r.URL.Query().Get("page"))
							repos := []map[string]any{}
							for id := (page-1)*100 + 1; id <= min(page*100, count); id++ {
								repos = append(repos, map[string]any{"id": id, "full_name": fmt.Sprintf("fork/r%d", id), "fork": true})
							}
							_ = json.NewEncoder(w).Encode(map[string]any{"repositories": repos})
						case strings.HasSuffix(path, "/branches/main"):
							fmt.Fprintf(w, `{"commit":{"sha":%q},"protected":false}`, strings.Repeat("a", 40))
						case strings.HasPrefix(path, "/repos/fork/r"):
							id, _ := strconv.Atoi(strings.TrimPrefix(path, "/repos/fork/r"))
							fmt.Fprintf(w, `{"id":%d,"full_name":"fork/r%d","fork":true,"default_branch":"main","parent":{"id":9999,"full_name":"parent/repo","default_branch":"main"}}`, id, id)
						default:
							http.NotFound(w, r)
						}
					}))
					client := &githubx.AppClient{AppID: 42, PrivateKeyPEM: pemKey, HTTP: srv.Client(), BaseURL: srv.URL}
					if _, err := client.ReadInstallationToken(ctx, 1); err != nil {
						b.Fatal(err)
					}
					requests.Store(0)
					svc := &Service{Store: data, GitHub: client, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
					opts := DefaultSettings()
					opts.Workers = workers
					run, err := data.ForkSyncRuns().Enqueue(ctx, store.ForkSyncRun{Mode: "check", Config: json.RawMessage("{}")})
					if err != nil {
						b.Fatal(err)
					}
					run, err = data.ForkSyncRuns().ClaimNext(ctx)
					if err != nil {
						b.Fatal(err)
					}
					var before, after runtime.MemStats
					runtime.ReadMemStats(&before)
					b.StartTimer()
					status, err := svc.process(ctx, run, opts)
					b.StopTimer()
					runtime.ReadMemStats(&after)
					if err != nil || status != "completed" {
						b.Fatalf("batch: %s %v", status, err)
					}
					var samples []time.Duration
					var retries, failed int
					for page := 1; ; page++ {
						items, meta, err := data.ForkSyncRuns().ListItems(ctx, run.ID, store.ListFilter{Page: page, PerPage: 100})
						if err != nil {
							b.Fatal(err)
						}
						for _, item := range items {
							if item.Status != "already_current" {
								failed++
							}
							retries += max(0, item.Attempts-1)
							if item.StartedAt == nil || item.FinishedAt == nil {
								b.Fatalf("missing item timings: %s", item.ID)
							}
							samples = append(samples, item.FinishedAt.Sub(*item.StartedAt))
						}
						if page*meta.PerPage >= meta.Total {
							break
						}
					}
					if len(samples) != count || failed != 0 {
						b.Fatalf("items=%d errors=%d", len(samples), failed)
					}
					slices.Sort(samples)
					b.ReportMetric(float64(samples[(len(samples)*50+99)/100-1].Microseconds())/1000, "p50-ms")
					b.ReportMetric(float64(samples[(len(samples)*95+99)/100-1].Microseconds())/1000, "p95-ms")
					b.ReportMetric(float64(requests.Load()), "requests")
					b.ReportMetric(float64(peak.Load()), "peak-http")
					b.ReportMetric(float64(retries), "retries")
					b.ReportMetric(float64(failed), "errors")
					b.ReportMetric(float64(after.TotalAlloc-before.TotalAlloc), "allocated-B")
					srv.Close()
					if err := data.Close(); err != nil {
						b.Fatal(err)
					}
					files, err := filepath.Glob(filepath.Join(dir, "bench.db*"))
					if err != nil {
						b.Fatal(err)
					}
					var bytes int64
					for _, file := range files {
						info, err := os.Stat(file)
						if err != nil {
							b.Fatal(err)
						}
						bytes += info.Size()
					}
					b.ReportMetric(float64(bytes), "sqlite-B")
				}
			})
		}
	}
}
