package httpserver

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vndroid/iXoSS/internal/cache"
	"github.com/vndroid/iXoSS/internal/source"
)

func TestAdminPurgeAuthenticationAndCache(t *testing.T) {
	s := cachedAdminServer(t)
	token := "test-admin-token"
	handler := s.AdminHandler(sha256.Sum256([]byte(token)))

	const image = "/photo.jpg?x-oss-process=image/resize,w_16"
	for _, status := range []string{"MISS", "HIT"} {
		checkCacheStatus(t, get(s, image), status)
	}

	for _, tc := range []struct {
		method, path, bearer, body string
		handler                    http.Handler
		status                     int
	}{
		{http.MethodPost, cachePurgePath, "", "", handler, 401},
		{http.MethodPost, cachePurgePath, "wrong", "", handler, 401},
		{http.MethodGet, cachePurgePath, token, "", handler, 405},
		{http.MethodPost, cachePurgePath + "?path=photo.jpg", token, "", handler, 400},
		{http.MethodPost, cachePurgePath, token, "unexpected", handler, 400},
		{http.MethodPost, cachePurgePath, token, "", s, 405},
		{http.MethodPost, cachePurgePath, token, "", s.MetricsHandler(), 404},
	} {
		w := adminRequest(tc.handler, tc.method, tc.path, tc.bearer, tc.body)
		if w.Code != tc.status || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
		if tc.status == 401 && (w.Header().Get("WWW-Authenticate") != "Bearer" || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("unauthorized response headers: %v", w.Header())
		}
	}
	checkCacheStatus(t, get(s, image), "HIT")

	w := adminRequest(handler, http.MethodPost, cachePurgePath, token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cleanup":"scheduled"`) ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("purge: %d %s", w.Code, w.Body)
	}
	for _, status := range []string{"MISS", "HIT"} {
		checkCacheStatus(t, get(s, image), status)
	}
}

func TestAdminPurgeSeparatesInflightTransforms(t *testing.T) {
	s := cachedAdminServer(t)
	s.sem = make(chan struct{}, 2)
	blocked := &blockFirstCacheOpen{Source: s.src, entered: make(chan struct{}), release: make(chan struct{})}
	defer close(blocked.release)
	s.src = blocked

	const image = "/photo.jpg?x-oss-process=image/resize,w_16"
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- get(s, image) }()
	select {
	case <-blocked.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first transform did not reach the source")
	}

	token := "test-admin-token"
	handler := s.AdminHandler(sha256.Sum256([]byte(token)))
	if w := adminRequest(handler, http.MethodPost, cachePurgePath, token, ""); w.Code != 200 {
		t.Fatalf("purge while transforming: %d %s", w.Code, w.Body)
	}

	after := make(chan *httptest.ResponseRecorder, 1)
	go func() { after <- get(s, image) }()
	select {
	case w := <-after:
		checkCacheStatus(t, w, "MISS")
	case <-time.After(5 * time.Second):
		t.Fatal("post-purge transform joined a retiring flight")
	}
	// Release the first request and wait before the server is cleaned up.
	blocked.release <- struct{}{}
	select {
	case w := <-first:
		checkCacheStatus(t, w, "MISS")
	case <-time.After(5 * time.Second):
		t.Fatal("pre-purge transform did not finish")
	}
	checkCacheStatus(t, get(s, image), "HIT")
}

type blockFirstCacheOpen struct {
	source.Source
	entered, release chan struct{}
	opened           atomic.Bool
}

func (s *blockFirstCacheOpen) Open(ctx context.Context, path string) (*source.Object, error) {
	if s.opened.CompareAndSwap(false, true) {
		close(s.entered)
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.Source.Open(ctx, path)
}

func adminRequest(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Origin", "https://example.org")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func cachedAdminServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), testJPEG(t, 64, 48, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newFullServer(t, root, nil)
	disk, err := cache.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.cache = disk
	return s
}

func checkCacheStatus(t *testing.T, w *httptest.ResponseRecorder, status string) {
	t.Helper()
	if w.Code != 200 || w.Header().Get("X-IXoSS-Cache") != status {
		t.Fatalf("want %s, got %d %v", status, w.Code, w.Header())
	}
}
