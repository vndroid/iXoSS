package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// DefaultMaxQueue is how many requests may wait for a processing slot.
const DefaultMaxQueue = 256

// errBusy means no processing slot was obtained: the queue was full, or the
// wait ran out. The work never started, so retrying later is the right answer.
var errBusy = errors.New("no processing slot available")

// A hold is one processing slot in use: what it is for and since when, so the
// watchdog can name a slot that libvips has not given back.
type hold struct {
	what   string
	since  time.Time
	warned bool // the watchdog has logged it as stuck
}

// acquire takes a processing slot for what, waiting in a bounded queue until
// ctx ends. The caller passes the hold to release.
//
// A slot bounds more than CPU: every caller that reads a whole source into
// memory takes one first, so waiting requests hold no image data.
func (s *Server) acquire(ctx context.Context, what string) (*hold, error) {
	select {
	case s.sem <- struct{}{}:
		return s.track(what), nil
	default:
	}
	defer s.queued.Add(-1)
	if n := s.queued.Add(1); s.cfg.MaxQueue > 0 && n > int64(s.cfg.MaxQueue) {
		s.metrics.rejectedFull.Add(1)
		return nil, errBusy
	}
	select {
	case s.sem <- struct{}{}:
		return s.track(what), nil
	case <-ctx.Done():
		// A client that simply left was not turned away.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			s.metrics.rejectedTimeout.Add(1)
		}
		return nil, errBusy
	}
}

func (s *Server) track(what string) *hold {
	h := &hold{what: what, since: time.Now()}
	s.holdMu.Lock()
	if s.holds == nil {
		s.holds = make(map[*hold]struct{})
	}
	s.holds[h] = struct{}{}
	s.holdMu.Unlock()
	return h
}

func (s *Server) release(h *hold) {
	s.holdMu.Lock()
	delete(s.holds, h)
	s.holdMu.Unlock()
	<-s.sem
}

// Use the same deadline for queueing, source reads and processing.
func (s *Server) processingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.cfg.ProcessTimeout > 0 {
		return context.WithTimeout(ctx, s.cfg.ProcessTimeout)
	}
	return ctx, func() {}
}

func (s *Server) failBusy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "1")
	s.fail(w, r, http.StatusServiceUnavailable, "ServiceUnavailable",
		"the server is busy, try again later")
}
