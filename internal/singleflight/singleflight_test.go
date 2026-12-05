package singleflight

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitForDuplicates(t *testing.T, g *Group, key string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		g.mu.Lock()
		got := 0
		if c := g.m[key]; c != nil {
			got = c.dups
		}
		g.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("did not observe %d duplicate callers", want)
}

func TestDoCoalescesAndReportsShared(t *testing.T) {
	const n = 12
	var g Group
	var calls atomic.Int32
	release := make(chan struct{})
	type result struct {
		value  any
		err    error
		shared bool
	}
	results := make(chan result, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			v, err, shared := g.Do("same", func() (any, error) {
				calls.Add(1)
				<-release
				return "value", nil
			})
			results <- result{v, err, shared}
		})
	}
	waitForDuplicates(t, &g, "same", n-1)
	close(release)
	wg.Wait()
	close(results)

	shared := 0
	for r := range results {
		if r.err != nil || r.value != "value" {
			t.Fatalf("result = (%v, %v)", r.value, r.err)
		}
		if r.shared {
			shared++
		}
	}
	if calls.Load() != 1 || shared != n-1 {
		t.Fatalf("calls = %d, shared = %d; want 1, %d", calls.Load(), shared, n-1)
	}
}

func TestDoPanicReturnsOneSharedError(t *testing.T) {
	const n = 12
	var g Group
	release := make(chan struct{})
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, err, _ := g.Do("panic", func() (any, error) {
				<-release
				panic("boom")
			})
			errs <- err
		})
	}
	waitForDuplicates(t, &g, "panic", n-1)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		var panicErr PanicError
		if !errors.As(err, &panicErr) || panicErr.Value != "boom" {
			t.Fatalf("error = %#v, want PanicError(boom)", err)
		}
	}
	if v, err, shared := g.Do("panic", func() (any, error) { return 7, nil }); err != nil || v != 7 || shared {
		t.Fatalf("retry = (%v, %v, %v), want (7, nil, false)", v, err, shared)
	}
}

// Recovering the panic is what stops net/http from logging its stack, so the
// error has to carry one or the log line says what panicked but not where.
func TestPanicErrorCarriesTheStack(t *testing.T) {
	var g Group
	_, err, _ := g.Do("k", func() (any, error) { panicsForStackTest(); return nil, nil })
	var panicErr PanicError
	if !errors.As(err, &panicErr) {
		t.Fatalf("error = %#v, want PanicError", err)
	}
	if !strings.Contains(string(panicErr.Stack), "panicsForStackTest") {
		t.Fatalf("stack does not name the panicking function:\n%s", panicErr.Stack)
	}
}

func panicsForStackTest() { panic("where") }

type contextKey struct{}

// startFlight runs a flight whose work reports its context and then blocks
// until release is closed, returning the context's error as its result.
func startFlight(g *Group, ctx context.Context, release <-chan struct{}) (<-chan context.Context, <-chan error) {
	work := make(chan context.Context, 1)
	done := make(chan error, 1)
	go func() {
		_, err, _ := g.DoContext(ctx, "k", func(c context.Context) (any, error) {
			work <- c
			<-release
			return nil, c.Err()
		})
		done <- err
	}()
	return work, done
}

// join adds a waiter to the running flight and returns once it is counted.
func join(t *testing.T, g *Group, ctx context.Context, dups int) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err, shared := g.DoContext(ctx, "k", func(context.Context) (any, error) {
			return nil, errors.New("the follower ran its own work")
		})
		if !shared {
			err = errors.New("the follower was not coalesced")
		}
		done <- err
	}()
	waitForDuplicates(t, g, "k", dups)
	return done
}

func waitForWaiters(t *testing.T, g *Group, key string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		g.mu.Lock()
		got := 0
		if c := g.m[key]; c != nil {
			got = c.waiters
		}
		g.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("did not observe %d live waiters", want)
}

func TestLeaderLeavingDoesNotCancelFollowers(t *testing.T) {
	var g Group
	release := make(chan struct{})
	base := context.WithValue(context.Background(), contextKey{}, "kept")
	leader, cancel := context.WithCancel(base)
	work, leaderDone := startFlight(&g, leader, release)
	ctx := <-work
	follower := join(t, &g, context.Background(), 1)

	cancel()
	waitForWaiters(t, &g, "k", 1)
	if ctx.Err() != nil {
		t.Fatalf("work cancelled with a follower still waiting: %v", ctx.Err())
	}
	if ctx.Value(contextKey{}) != "kept" {
		t.Fatal("the work context lost the caller's values")
	}
	close(release)
	if err := <-follower; err != nil {
		t.Fatalf("follower: %v", err)
	}
	if err := <-leaderDone; err != nil {
		t.Fatalf("leader: %v", err)
	}
}

func TestEveryCallerLeavingCancelsAndForgetsTheFlight(t *testing.T) {
	var g Group
	release := make(chan struct{})
	leader, cancelLeader := context.WithCancel(context.Background())
	follower, cancelFollower := context.WithCancel(context.Background())
	work, leaderDone := startFlight(&g, leader, release)
	ctx := <-work
	followerDone := join(t, &g, follower, 1)

	cancelFollower()
	cancelLeader()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("work not cancelled after every caller left")
	}

	// The abandoned work is still running; a new caller must not join it.
	v, err, shared := g.DoContext(context.Background(), "k",
		func(context.Context) (any, error) { return 7, nil })
	if err != nil || v != 7 || shared {
		t.Fatalf("new caller = (%v, %v, %v), want (7, nil, false)", v, err, shared)
	}

	close(release)
	for _, done := range []<-chan error{leaderDone, followerDone} {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("abandoned caller: %v, want context.Canceled", err)
		}
	}
}
