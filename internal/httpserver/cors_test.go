package httpserver

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
)

const exampleOrigin = "https://example.com"

func TestCORSOriginConfig(t *testing.T) {
	for _, invalid := range []string{"*,https://example.com", "null", "https://example.com/",
		"https://example.com?", "https://example.com#", "https://user@example.com", "https://example.com:99999",
		"https://example.com:", "example.com", "https://example.com,", "ftp://example.com"} {
		if _, err := parseCORSOrigins(invalid); err == nil {
			t.Errorf("accepted invalid CORS origins %q", invalid)
		}
	}
	policy, err := parseCORSOrigins(" https://EXAMPLE.COM:443, http://localhost:8080 ")
	if err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{exampleOrigin, "http://localhost:8080"} {
		if _, allowed := policy.origins[origin]; !allowed {
			t.Errorf("configuration did not include %s", origin)
		}
	}
}

func TestCORSResponses(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), testJPEG(t, 8, 6, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "source.tar.gz")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, origins, method, path, origin, wantedMethod, wantedHeaders string
		status                                                           int
		allowOrigin                                                      string
		vary                                                             []string
	}{
		{name: "disabled", method: "GET", origin: exampleOrigin, status: 200},
		{name: "disabled preflight", method: "OPTIONS", origin: exampleOrigin, wantedMethod: "GET", status: 405},
		{name: "wildcard navigation", origins: "*", method: "GET", status: 200, allowOrigin: "*"},
		{name: "allowed", origins: exampleOrigin, method: "GET", origin: exampleOrigin, status: 200, allowOrigin: exampleOrigin, vary: []string{"Origin"}},
		{name: "no origin", origins: exampleOrigin, method: "GET", status: 200, vary: []string{"Origin"}},
		{name: "unlisted", origins: exampleOrigin, method: "HEAD", origin: "https://example.com.evil.invalid", status: 200, vary: []string{"Origin"}},
		{name: "redirect", origins: exampleOrigin, method: "GET", path: "//photo.jpg", origin: exampleOrigin, status: 308, allowOrigin: exampleOrigin},
		{name: "error", origins: exampleOrigin, method: "GET", path: "/missing.jpg", origin: exampleOrigin, status: 404, allowOrigin: exampleOrigin},
		{name: "preflight", origins: exampleOrigin, method: "OPTIONS", path: "//missing.jpg", origin: exampleOrigin, wantedMethod: "HEAD", wantedHeaders: "Range, if-none-match", status: 204, allowOrigin: exampleOrigin, vary: []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"}},
		{name: "deny method", origins: "*", method: "OPTIONS", origin: exampleOrigin, wantedMethod: "POST", status: 403},
		{name: "deny header", origins: "*", method: "OPTIONS", origin: exampleOrigin, wantedMethod: "GET", wantedHeaders: "Authorization", status: 403},
		{name: "deny origin", origins: exampleOrigin, method: "OPTIONS", origin: "null", wantedMethod: "GET", status: 403},
		{name: "plain options", origins: "*", method: "OPTIONS", origin: exampleOrigin, status: 405},
		{name: "probe excluded", origins: "*", method: "OPTIONS", path: "/readyz", origin: exampleOrigin, wantedMethod: "GET", status: 405},
		{name: "source offer excluded", origins: "*", method: "OPTIONS", path: SourceArchivePath, origin: exampleOrigin, wantedMethod: "GET", status: 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := New(Config{Root: root, SourceArchive: archive, CORSOrigins: tc.origins}, nilProcessor)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			path := tc.path
			if path == "" {
				path = "/photo.jpg"
			}
			r := httptest.NewRequest(tc.method, path, nil)
			for key, value := range map[string]string{"Origin": tc.origin, "Access-Control-Request-Method": tc.wantedMethod, "Access-Control-Request-Headers": tc.wantedHeaders} {
				if value != "" {
					r.Header.Set(key, value)
				}
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			h := w.Header()
			if w.Code != tc.status || h.Get("Access-Control-Allow-Origin") != tc.allowOrigin || h.Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("status %d, headers %v", w.Code, h)
			}
			for _, field := range tc.vary {
				if !slices.Contains(h.Values("Vary"), field) {
					t.Errorf("missing Vary: %s in %v", field, h)
				}
			}
			if tc.status == 204 && (w.Body.Len() != 0 || h.Get("Access-Control-Allow-Methods") != "GET, HEAD" || !strings.Contains(h.Get("Access-Control-Allow-Headers"), "range") || h.Get("Cache-Control") != "no-store") {
				t.Fatalf("incorrect preflight: %q, %v", w.Body, h)
			}
		})
	}
}

func TestCORSKeepsSignaturesAndRangeHeaders(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), testJPEG(t, 8, 6, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	verifier := &recordingVerifier{enabled: true, err: errors.New("bad signature")}
	config := Config{Root: root, CORSOrigins: exampleOrigin, Verifier: verifier, AllowOriginalPassthrough: true}
	s, err := New(config, nilProcessor)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	request := func(method, tag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/photo.jpg?x-oss-process=image/format,auto", nil)
		r.Header.Set("Origin", exampleOrigin)
		r.Header.Set("Access-Control-Request-Method", "GET")
		r.Header.Set("Accept", "image/jpeg")
		r.Header.Set("Range", "bytes=0-4")
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := request("OPTIONS", ""); w.Code != 204 || verifier.calls != 0 {
		t.Fatalf("preflight unexpectedly called signature verifier: %d, %d", w.Code, verifier.calls)
	}
	if w := request("GET", ""); w.Code != 403 || verifier.calls != 1 || w.Header().Get("Access-Control-Allow-Origin") != exampleOrigin {
		t.Fatalf("image request bypassed signing or CORS: %d, %d, %v", w.Code, verifier.calls, w.Header())
	}
	verifier.err = nil
	w := request("GET", "")
	if w.Code != 206 || w.Body.Len() != 5 || !strings.Contains(w.Header().Get("Access-Control-Expose-Headers"), "Content-Range") {
		t.Fatalf("range not available to browser: %d, %v", w.Code, w.Header())
	}
	w = request("GET", w.Header().Get("ETag"))
	if w.Code != 304 || w.Header().Get("Access-Control-Allow-Origin") != exampleOrigin ||
		!slices.Contains(w.Header().Values("Vary"), "Accept") || !slices.Contains(w.Header().Values("Vary"), "Origin") {
		t.Fatalf("304 lost CORS or representation variance: %d, %v", w.Code, w.Header())
	}
}

func nilProcessor(auximageprovider.Provider) (*processing.Processor, error) { return nil, nil }
