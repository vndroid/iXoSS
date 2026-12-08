package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func overloadServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"photo.jpg", "a%20b.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), testJPEG(t, 64, 48, 0), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newFullServer(t, dir, nil)
}

func get(s *Server, url string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
	return w
}

// Running out of time mid-pipeline is a 504, not a claim that the image is bad.
func TestProcessingTimeoutIsGatewayTimeout(t *testing.T) {
	s := overloadServer(t)
	s.cfg.ProcessTimeout = time.Nanosecond
	w := get(s, "/photo.jpg?x-oss-process=image/resize,w_16")
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504; %s", w.Code, w.Body)
	}
}

// With every slot taken, a request that cannot get one in time, or finds the
// queue full, is told to retry. That includes the endpoints that read the
// source themselves.
func TestNoSlotIsServiceUnavailable(t *testing.T) {
	s := overloadServer(t)
	for range cap(s.sem) {
		s.sem <- struct{}{}
	}
	defer func() {
		for range cap(s.sem) {
			s.release()
		}
	}()

	s.cfg.ProcessTimeout = 20 * time.Millisecond
	for _, url := range []string{
		"/photo.jpg?x-oss-process=image/resize,w_16",
		"/photo.jpg?x-oss-process=image/average-hue",
	} {
		w := get(s, url)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %q %s", url, w.Code, w.Header().Get("Retry-After"), w.Body)
		}
	}

	// A full queue refuses at once instead of waiting out the deadline.
	s.cfg.ProcessTimeout, s.cfg.MaxQueue = time.Minute, 1
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiting := make(chan error, 1)
	go func() { waiting <- s.acquire(ctx) }()
	for s.queued.Load() != 1 {
		time.Sleep(time.Millisecond)
	}
	start := time.Now()
	if w := get(s, "/photo.jpg?x-oss-process=image/resize,w_17"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("full queue: %d %s", w.Code, w.Body)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("a full queue made the request wait")
	}
	cancel()
	if err := <-waiting; err != errBusy {
		t.Errorf("cancelled waiter: %v", err)
	}
	if n := s.queued.Load(); n != 0 {
		t.Errorf("queued = %d after everyone left", n)
	}

	// Work that needs no slot is unaffected.
	for _, url := range []string{"/photo.jpg", "/photo.jpg?x-oss-process=image/info"} {
		if w := get(s, url); w.Code != http.StatusOK {
			t.Errorf("%s: %d while saturated", url, w.Code)
		}
	}
}

func TestPercentInFileNameIsServed(t *testing.T) {
	s := overloadServer(t)
	if w := get(s, "/a%2520b.jpg"); w.Code != http.StatusOK {
		t.Fatalf("literal %%20 in a name: %d %s", w.Code, w.Body)
	}
}

func TestInfoFallbackTimeout(t *testing.T) {
	root := t.TempDir()
	bmpFile(t, root, "sample.bmp", 4096)
	s := newLimitedServer(t, root, 8192)
	s.cfg.ProcessTimeout = time.Nanosecond
	const target = "/sample.bmp?x-oss-process=image/info"
	if w := get(s, target); w.Code != 504 || len(s.sem) != 0 {
		t.Fatalf("after admission: %d, slots %d", w.Code, len(s.sem))
	}
	s.sem <- struct{}{}
	defer s.release()
	if w := get(s, target); w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("queue: %d", w.Code)
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines int
	writes    int
}

func (w *deadlineWriter) SetWriteDeadline(deadline time.Time) error {
	if deadline.After(time.Now()) {
		w.deadlines++
	}
	return nil
}

func (w *deadlineWriter) Write(b []byte) (int, error) {
	w.writes++
	if len(b) > writeChunk || w.deadlines < w.writes {
		return 0, os.ErrDeadlineExceeded
	}
	return w.ResponseRecorder.Write(b)
}

func TestWriteDeadlineRenewedPerChunk(t *testing.T) {
	dst := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	rec := &responseRecorder{ResponseWriter: dst}
	b := make([]byte, 2*writeChunk+1)
	if n, err := rec.Write(b); err != nil || n != len(b) || dst.writes != 3 || rec.bytes != int64(n) {
		t.Fatalf("n=%d writes=%d err=%v", n, dst.writes, err)
	}
}
