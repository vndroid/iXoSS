// Derived from imgproxy (Copyright imgproxy contributors), Apache-2.0.
// Modified by iXoSS, including import paths and/or implementation.
// See LICENSE-imgproxy, NOTICE and third_party/imgproxy/UPSTREAM.json.

// Package timeout carries the deadline check that imgproxy's processing
// pipeline performs between stages.
//
// imgproxy puts CheckTimeout in its `server` package, which also owns the HTTP
// server, request IDs and the monitoring hooks — importing it for one function
// would pull OpenTelemetry, Datadog, New Relic and Prometheus into the graph.
// This is that one function.
package timeout

import (
	"context"
	"errors"
)

// ErrTimeout reports that the request deadline passed mid-processing. It
// matches context.DeadlineExceeded, which is what the HTTP layer turns into a
// 504.
var ErrTimeout error = timeoutError{}

type timeoutError struct{}

func (timeoutError) Error() string        { return "processing timed out" }
func (timeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

// Check returns ErrTimeout if ctx is done, nil otherwise. The pipeline calls it
// between stages so a slow image gives up instead of holding a worker.
func Check(ctx context.Context) error {
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ErrTimeout
		}
		return ctx.Err()
	default:
		return nil
	}
}
