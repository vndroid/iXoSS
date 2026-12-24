package httpserver

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/vndroid/iXoSS/internal/vips"
)

// stuckMargin is how far past IXOSS_PROCESS_TIMEOUT_MS a processing slot may
// stay held, or a health probe stay inside libvips, before the watchdog counts
// it as stuck.
//
// A deadline stops libvips only between the pieces of an image it computes; a
// single call into a codec runs to its end. HEIC is the slowest a request can
// ask for: on a four-core server a 100 MP result ignored a 5 s deadline and
// took 36 s, and four 25 MP ones sharing the cores took 42 s each against 11 s
// alone. Five minutes leaves room for four 100 MP ones at once, so a slot held
// past it is not finishing.
const stuckMargin = 5 * time.Minute

// watchdogEvery is how often the watchdog looks.
const watchdogEvery = 5 * time.Second

// healthProbeAge is a variable so tests can stand in a probe that is stuck.
var healthProbeAge = vips.HealthProbeAge

// stuckAfter is how long a slot may be held before it counts as stuck.
func (s *Server) stuckAfter() time.Duration { return s.cfg.ProcessTimeout + stuckMargin }

// startWatchdog looks for work libvips does not give back. Without a
// processing timeout no work is overdue, so there is nothing to look for.
func (s *Server) startWatchdog(stop <-chan struct{}) {
	if s.cfg.ProcessTimeout <= 0 {
		return
	}
	go func() {
		tick := time.NewTicker(watchdogEvery)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-tick.C:
				if s.checkStuck(now) {
					return
				}
			}
		}
	}()
}

// checkStuck logs each slot as it becomes stuck and reports whether the server
// can no longer do its work: every slot is stuck, so nothing that needs libvips
// can start, or a health probe is, so libvips itself is wedged. A server with
// only some slots stuck keeps serving with the rest.
func (s *Server) checkStuck(now time.Time) bool {
	if s.cfg.ProcessTimeout <= 0 {
		return false
	}
	limit := s.stuckAfter()
	type late struct {
		what string
		held time.Duration
	}
	var newly []late
	n := 0
	s.holdMu.Lock()
	for h := range s.holds {
		held := now.Sub(h.since)
		if held <= limit {
			continue
		}
		n++
		if !h.warned {
			h.warned = true
			newly = append(newly, late{h.what, held})
		}
	}
	s.holdMu.Unlock()
	for _, l := range newly {
		slog.Warn("processing slot stuck inside libvips", "request", l.what,
			"held", l.held.Round(time.Second), "stuck", n, "slots", cap(s.sem))
	}

	var reason string
	switch {
	case n > 0 && n >= cap(s.sem):
		reason = fmt.Sprintf("all %d processing slots held for over %s", cap(s.sem), limit)
	case healthProbeAge() > limit:
		reason = fmt.Sprintf("a health probe has been inside libvips for over %s", limit)
	default:
		return false
	}
	s.markStuck(reason)
	return true
}

func (s *Server) markStuck(reason string) {
	s.stuckOnce.Do(func() {
		s.stuckReason.Store(&reason)
		slog.Error("libvips is stuck; the process has to be restarted", "reason", reason)
		close(s.stuck)
	})
}

// Stuck is closed once the watchdog finds libvips stuck. The process should
// then exit: work inside libvips cannot be stopped, and only a new process gets
// the slots back.
func (s *Server) Stuck() <-chan struct{} { return s.stuck }

// stuckSlots counts the slots held past stuckAfter, for the metrics.
func (s *Server) stuckSlots(now time.Time) int {
	if s.cfg.ProcessTimeout <= 0 {
		return 0
	}
	limit := s.stuckAfter()
	n := 0
	s.holdMu.Lock()
	for h := range s.holds {
		if now.Sub(h.since) > limit {
			n++
		}
	}
	s.holdMu.Unlock()
	return n
}
