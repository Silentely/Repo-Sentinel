package httpapi

import (
	"fmt"
	"testing"
	"time"
)

func TestTMARateLimiter_BoundedAndSweepsExpired(t *testing.T) {
	lim := newTMARateLimiter()
	now := time.Now()
	window := time.Minute

	for i := 0; i < maxTMALimiterKeys+500; i++ {
		lim.Allow(fmt.Sprintf("actor-%d", i), 5, window, now.Add(time.Duration(i)*time.Millisecond))
	}
	lim.mu.Lock()
	sizeAtPeak := len(lim.history)
	lim.mu.Unlock()
	if sizeAtPeak > maxTMALimiterKeys {
		t.Fatalf("expected limiter map bounded <= %d, got %d", maxTMALimiterKeys, sizeAtPeak)
	}

	// Once window expires, new activity sweeps stale entries cleanly.
	later := now.Add(2 * window)
	for i := 0; i < 256; i++ {
		lim.Allow(fmt.Sprintf("fresh-%d", i), 5, window, later)
	}
	lim.mu.Lock()
	sizeAfterSweep := len(lim.history)
	lim.mu.Unlock()
	if sizeAfterSweep > 256 {
		t.Fatalf("expected expired keys swept down to <= 256, got %d", sizeAfterSweep)
	}
}
