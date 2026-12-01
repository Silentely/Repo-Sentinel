package httpapi

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestServerSafeGoDrain(t *testing.T) {
	t.Run("drains_inflight_and_rejects_new_tasks", func(t *testing.T) {
		s := &server{}
		started := make(chan struct{})
		release := make(chan struct{})
		var completed atomic.Bool

		s.safeGo("inflight", func() {
			close(started)
			<-release
			completed.Store(true)
		})
		<-started

		drainDone := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			drainDone <- s.Drain(ctx)
		}()

		// Give Drain a moment to flip draining=true cleanly
		time.Sleep(20 * time.Millisecond)

		var rejectedExecuted atomic.Bool
		s.safeGo("rejected-after-drain", func() {
			rejectedExecuted.Store(true)
		})
		if rejectedExecuted.Load() {
			t.Fatal("expected safeGo called after Drain to not run")
		}

		close(release)
		if err := <-drainDone; err != nil {
			t.Fatalf("expected clean Drain completion, got %v", err)
		}
		if !completed.Load() {
			t.Fatal("expected in-flight safeGo task to finish before Drain returned")
		}
	})

	t.Run("respects_drain_context_timeout", func(t *testing.T) {
		s := &server{}
		started := make(chan struct{})
		stop := make(chan struct{})
		defer close(stop)

		s.safeGo("slow", func() {
			close(started)
			<-stop
		})
		<-started

		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()
		if err := s.Drain(ctx); err == nil {
			t.Fatal("expected timeout error from Drain when task outlives deadline")
		}
	})
}
