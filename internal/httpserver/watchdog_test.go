package httpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// occupy takes n processing slots, as requests stuck in libvips would, and
// returns what gives them back.
func occupy(t *testing.T, s *Server, n int) func() {
	t.Helper()
	holds := make([]*hold, n)
	for i := range holds {
		h, err := s.acquire(context.Background(), fmt.Sprintf("transform /stuck-%d.jpg", i))
		if err != nil {
			t.Fatal(err)
		}
		holds[i] = h
	}
	return func() {
		for _, h := range holds {
			s.release(h)
		}
	}
}

// overdue makes every slot in use look as if libvips had held it past the
// stuck limit.
func overdue(s *Server) {
	s.holdMu.Lock()
	defer s.holdMu.Unlock()
	for h := range s.holds {
		h.since = time.Now().Add(-s.stuckAfter() - time.Second)
	}
}

func watchdogServer(t *testing.T, slots int, timeout time.Duration) *Server {
	t.Helper()
	s, err := New(Config{Root: t.TempDir(), Concurrency: slots, ProcessTimeout: timeout}, nilProcessor)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func stuckGauge(t *testing.T, s *Server) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.MetricsHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, MetricsPath, nil))
	for line := range strings.Lines(w.Body.String()) {
		if strings.HasPrefix(line, "ixoss_processing_slots_stuck ") {
			return strings.TrimSpace(line)
		}
	}
	t.Fatalf("no stuck gauge in:\n%s", w.Body)
	return ""
}

func isStuck(s *Server) bool {
	select {
	case <-s.Stuck():
		return true
	default:
		return false
	}
}

// One slot libvips does not give back leaves the server working with the rest;
// once every slot is gone, nothing that needs libvips can run, and the server
// says so and asks to be stopped.
func TestWatchdogNeedsEverySlotStuck(t *testing.T) {
	s := watchdogServer(t, 2, time.Second)

	defer occupy(t, s, 1)()
	overdue(s)
	if s.checkStuck(time.Now()) {
		t.Fatal("one stuck slot of two stopped the server")
	}
	if got := stuckGauge(t, s); got != "ixoss_processing_slots_stuck 1" {
		t.Errorf("gauge with one stuck slot: %q", got)
	}
	if w := get(s, "/healthz"); w.Code != http.StatusOK {
		t.Errorf("/healthz with one stuck slot: %d %s", w.Code, w.Body)
	}
	if isStuck(s) {
		t.Fatal("Stuck closed with a slot still free")
	}

	defer occupy(t, s, 1)()
	if s.checkStuck(time.Now()) {
		t.Fatal("a slot taken just now counted as stuck")
	}
	overdue(s)
	if !s.checkStuck(time.Now()) {
		t.Fatal("every slot stuck, and the watchdog did not notice")
	}
	if !isStuck(s) {
		t.Fatal("Stuck not closed")
	}
	if w := get(s, "/healthz"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "libvips is stuck") {
		t.Errorf("/healthz: %d %s", w.Code, w.Body)
	}
	if w := get(s, readyPath); w.Code != http.StatusServiceUnavailable || w.Body.String() != "not ready: libvips\n" {
		t.Errorf("/readyz: %d %q", w.Code, w.Body)
	}
	// Marking it again changes nothing, and closing twice would panic.
	if !s.checkStuck(time.Now()) {
		t.Error("the second look forgot the stuck slots")
	}
}

// A health probe that never comes back means libvips itself is wedged, even
// with every slot free.
func TestWatchdogStuckHealthProbe(t *testing.T) {
	s := watchdogServer(t, 2, time.Second)
	age := s.stuckAfter() - time.Second
	defer func(old func() time.Duration) { healthProbeAge = old }(healthProbeAge)
	healthProbeAge = func() time.Duration { return age }

	if s.checkStuck(time.Now()) {
		t.Fatal("a probe within the limit counted as stuck")
	}
	age = s.stuckAfter() + time.Second
	if !s.checkStuck(time.Now()) || !isStuck(s) {
		t.Fatal("a probe past the limit was not noticed")
	}
}

// With no processing timeout no work is overdue, however long it runs.
func TestWatchdogOffWithoutTimeout(t *testing.T) {
	s := watchdogServer(t, 1, 0)
	defer occupy(t, s, 1)()
	s.holdMu.Lock()
	for h := range s.holds {
		h.since = time.Now().Add(-24 * time.Hour)
	}
	s.holdMu.Unlock()
	if s.checkStuck(time.Now()) || isStuck(s) {
		t.Fatal("stuck without a processing timeout")
	}
	if got := stuckGauge(t, s); got != "ixoss_processing_slots_stuck 0" {
		t.Errorf("gauge without a timeout: %q", got)
	}
}

// A slot taken and given back leaves nothing behind for the watchdog.
func TestReleasedSlotIsForgotten(t *testing.T) {
	s := watchdogServer(t, 1, time.Second)
	occupy(t, s, 1)()
	s.holdMu.Lock()
	n := len(s.holds)
	s.holdMu.Unlock()
	if n != 0 || len(s.sem) != 0 {
		t.Fatalf("after release: %d holds, %d slots in use", n, len(s.sem))
	}
}
