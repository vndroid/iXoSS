package vips

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	if err := Health(); err != nil {
		t.Fatal(err)
	}
	if age := HealthProbeAge(); age != 0 {
		t.Errorf("probe still in flight after it returned: %s", age)
	}
}

// A probe that does not come back is joined, not repeated: each check used to
// leave one more goroutine, and the OS thread it was locked to, inside libvips.
func TestHealthJoinsStuckProbe(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	check, timeout := healthCheck, healthTimeout
	healthCheck = func() error {
		calls.Add(1)
		<-release
		return nil
	}
	healthTimeout = 20 * time.Millisecond
	defer func() { healthCheck, healthTimeout = check, timeout }()

	for i := range 3 {
		if err := Health(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("check %d against a stuck probe: %v", i, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("probes started: %d, want 1", n)
	}
	if HealthProbeAge() < 60*time.Millisecond {
		t.Errorf("probe age %s, want at least the three checks it outlived", HealthProbeAge())
	}

	close(release)
	for start := time.Now(); HealthProbeAge() != 0; time.Sleep(time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("the released probe never finished")
		}
	}
	if err := Health(); err != nil {
		t.Fatalf("check after the probe returned: %v", err)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("probes started: %d, want a new one once the old returned", n)
	}
}
