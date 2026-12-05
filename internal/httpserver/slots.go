package httpserver

import (
	"context"
	"errors"
	"net/http"
)

// DefaultMaxQueue is how many requests may wait for a processing slot.
const DefaultMaxQueue = 256

// errBusy means no processing slot was obtained: the queue was full, or the
// wait ran out. The work never started, so retrying later is the right answer.
var errBusy = errors.New("no processing slot available")

// acquire takes a processing slot, waiting in a bounded queue until ctx ends.
//
// A slot bounds more than CPU: every caller that reads a whole source into
// memory takes one first, so waiting requests hold no image data.
func (s *Server) acquire(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
		return nil
	default:
	}
	defer s.queued.Add(-1)
	if n := s.queued.Add(1); s.cfg.MaxQueue > 0 && n > int64(s.cfg.MaxQueue) {
		s.metrics.rejectedFull.Add(1)
		return errBusy
	}
	select {
	case s.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		// A client that simply left was not turned away.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			s.metrics.rejectedTimeout.Add(1)
		}
		return errBusy
	}
}

func (s *Server) release() { <-s.sem }

// acquireWithin is acquire with the wait bounded by ProcessTimeout, for the
// handlers whose context carries no deadline of its own.
func (s *Server) acquireWithin(ctx context.Context) error {
	if s.cfg.ProcessTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.cfg.ProcessTimeout)
		defer cancel()
	}
	return s.acquire(ctx)
}

func (s *Server) failBusy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "1")
	s.fail(w, r, http.StatusServiceUnavailable, "ServiceUnavailable",
		"the server is busy, try again later")
}
