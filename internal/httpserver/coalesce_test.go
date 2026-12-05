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

// The first request for a transform may hang up while it is still queued for a
// worker. The requests coalesced behind it must still get the image: they used
// to inherit its cancellation and answer 422.
func TestLeaderDisconnectDoesNotFailCoalescedRequests(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "photo.jpg"), testJPEG(t, 64, 48, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newFullServer(t, dir, nil)

	// Hold every worker, so the flight waits where the disconnect happens.
	for range cap(s.sem) {
		s.sem <- struct{}{}
	}

	serve := func(ctx context.Context) <-chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/photo.jpg?x-oss-process=image/resize,w_16", nil)
			s.ServeHTTP(w, r.WithContext(ctx))
			done <- w
		}()
		// Nothing outside the group says a request has joined it; give it time.
		time.Sleep(200 * time.Millisecond)
		return done
	}
	leader, cancel := context.WithCancel(context.Background())
	first := serve(leader)
	followers := []<-chan *httptest.ResponseRecorder{serve(context.Background()), serve(context.Background())}

	cancel()
	time.Sleep(50 * time.Millisecond)
	for range cap(s.sem) {
		s.release()
	}

	for i, done := range followers {
		w := <-done
		if w.Code != http.StatusOK || w.Header().Get("X-IXoSS-Cache") != "COALESCED" {
			t.Errorf("follower %d: %d %q %s", i, w.Code, w.Header().Get("X-IXoSS-Cache"), w.Body)
		}
	}
	<-first
}
