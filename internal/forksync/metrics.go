package forksync

import (
	"fmt"
	"io"
	"strconv"
	"sync/atomic"
	"time"
)

var durationBounds = [...]float64{0.1, 0.5, 1, 3, 10, 30, 60, 180, 600, 1800}

type durationMetrics struct {
	buckets [len(durationBounds)]atomic.Uint64
	sumNS   atomic.Uint64
	count   atomic.Uint64
}

func (m *durationMetrics) observe(elapsed time.Duration) {
	for i, bound := range durationBounds {
		if elapsed.Seconds() <= bound {
			m.buckets[i].Add(1)
		}
	}
	m.sumNS.Add(uint64(elapsed))
	m.count.Add(1)
}

func (m *durationMetrics) write(w io.Writer, name string) {
	fmt.Fprintf(w, "# TYPE %s histogram\n", name)
	count := m.count.Load()
	for i, bound := range durationBounds {
		fmt.Fprintf(w, "%s_bucket{le=%q} %d\n", name, strconv.FormatFloat(bound, 'g', -1, 64), m.buckets[i].Load())
	}
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n%s_sum %f\n%s_count %d\n", name, count, name,
		float64(m.sumNS.Load())/float64(time.Second), name, count)
}

var metrics struct {
	runs       atomic.Uint64
	activeRuns atomic.Int64
	synced     atomic.Uint64
	failed     atomic.Uint64
	pendingPR  atomic.Uint64
	retries    atomic.Uint64
	rateLimits atomic.Uint64
	lastSync   atomic.Int64
	batch      durationMetrics
	repository durationMetrics
}

func observeLastSync(unix int64) {
	for prev := metrics.lastSync.Load(); unix > prev; prev = metrics.lastSync.Load() {
		if metrics.lastSync.CompareAndSwap(prev, unix) {
			return
		}
	}
}

// WriteMetrics emits metrics without repository, error text or PR labels.
func WriteMetrics(w io.Writer) {
	counter := func(name string, value uint64) {
		fmt.Fprintf(w, "# TYPE reposentinel_fork_sync_%s counter\nreposentinel_fork_sync_%s %d\n", name, name, value)
	}
	counter("runs_total", metrics.runs.Load())
	counter("synced_total", metrics.synced.Load())
	counter("failed_total", metrics.failed.Load())
	counter("pending_pr_total", metrics.pendingPR.Load())
	counter("retries_total", metrics.retries.Load())
	counter("rate_limits_total", metrics.rateLimits.Load())
	fmt.Fprintf(w, "# TYPE reposentinel_fork_sync_active_runs gauge\nreposentinel_fork_sync_active_runs %d\n", metrics.activeRuns.Load())
	if lastSync := metrics.lastSync.Load(); lastSync > 0 {
		fmt.Fprintf(w, "# TYPE reposentinel_fork_sync_last_success_age_seconds gauge\nreposentinel_fork_sync_last_success_age_seconds %d\n",
			max(0, time.Now().Unix()-lastSync))
	}
	metrics.batch.write(w, "reposentinel_fork_sync_run_duration_seconds")
	metrics.repository.write(w, "reposentinel_fork_sync_repository_duration_seconds")
}
