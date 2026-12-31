package httpserver

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

func observedServer(t *testing.T) (s *Server, root, cacheDir string) {
	t.Helper()
	base := t.TempDir()
	root, cacheDir = filepath.Join(base, "root"), filepath.Join(base, "cache")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), testJPEG(t, 64, 48, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := security.NewDefaultConfig()
	checker, err := security.New(&sc)
	if err != nil {
		t.Fatal(err)
	}
	pc := processing.NewDefaultConfig()
	s, err = New(Config{Root: root, CacheDir: cacheDir, MaxSourceBytes: 1 << 20, AccessLog: true,
		Version: "1.2.3", Revision: "abc", HeaderChecker: checker},
		func(p auximageprovider.Provider) (*processing.Processor, error) {
			return processing.New(&pc, checker, p)
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, root, cacheDir
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

func TestAccessLogOmitsTheSignature(t *testing.T) {
	s, _, _ := observedServer(t)
	log := captureLog(t)

	get(s, "/photo.jpg?x-oss-process=image/resize,w_16&x-ixoss-signature=SECRET&utm=SECRET2")
	get(s, "/healthz")
	get(s, "/missing.jpg")

	out := log.String()
	for _, want := range []string{"msg=request", "path=/photo.jpg", "process=image/resize,w_16",
		"status=200", "cache=MISS", "path=/missing.jpg", "status=404"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %s:\n%s", want, out)
		}
	}
	for _, never := range []string{"SECRET", "/healthz"} {
		if strings.Contains(out, never) {
			t.Errorf("log contains %s:\n%s", never, out)
		}
	}
}

// At debug level the request line also says where the request arrived and what
// the client sent, still without credentials or query values.
func TestAccessLogDetailsAtDebug(t *testing.T) {
	s, _, _ := observedServer(t)
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	r := httptest.NewRequest(http.MethodGet,
		"http://img.example.test/photo.jpg?x-oss-process=image/resize,w_16&x-ixoss-signature=SECRET&utm=SECRET2", nil)
	r.Header.Set("User-Agent", "probe/1.0")
	r.Header.Set("X-Forwarded-Host", "cdn.example.test")
	r.Header.Set("Authorization", "Bearer SECRET3")
	r.Header.Set("Cookie", "session=SECRET4")
	r.Header.Set("Referer", "https://user:SECRET5@shop.example.test/item/7?token=SECRET6#SECRET7")
	s.ServeHTTP(httptest.NewRecorder(), r)

	out := buf.String()
	for _, want := range []string{"host=img.example.test", "proto=HTTP/1.1", "user-agent=probe/1.0",
		"referer=https://shop.example.test/item/7 ",
		"x-forwarded-host=cdn.example.test", "query_keys=utm,x-ixoss-signature", "resp_content-type=image/jpeg"} {
		if !strings.Contains(out, want) {
			t.Errorf("debug log lacks %s:\n%s", want, out)
		}
	}
	for _, never := range []string{"SECRET", "authorization", "cookie"} {
		if strings.Contains(out, never) {
			t.Errorf("debug log contains %s:\n%s", never, out)
		}
	}

	// Without debug the line stays as it was.
	log := captureLog(t)
	s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://img.example.test/photo.jpg", nil))
	if strings.Contains(log.String(), "host=") {
		t.Errorf("info log carries debug details:\n%s", log.String())
	}
}

func TestRedactReferer(t *testing.T) {
	for in, want := range map[string]string{
		"https://a.test/b%2Fc?token=SECRET":   "https://a.test/b%2Fc",
		"https://user:SECRET@a.test:8443/":    "https://a.test:8443/",
		"https://a.test/#access_token=SECRET": "https://a.test/",
		"https://a.test?SECRET":               "https://a.test",
		"/page?SECRET":                        "/page",
		"app:SECRET":                          "app:",
		"https://a.test/%zz?SECRET":           "(invalid)",
		"":                                    "",
	} {
		if got := redactReferer(in); got != want {
			t.Errorf("redactReferer(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMetricsCountRequests(t *testing.T) {
	s, _, _ := observedServer(t)
	for range 2 {
		get(s, "/photo.jpg?x-oss-process=image/resize,w_16")
	}
	get(s, "/missing.jpg")
	get(s, "/healthz")
	get(s, "/readyz")

	w := httptest.NewRecorder()
	s.MetricsHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, MetricsPath, nil))
	out := w.Body.String()
	for _, want := range []string{
		`ixoss_build_info{version="1.2.3",revision="abc",`,
		`ixoss_http_requests_total{method="GET",code="200"} 2`,
		`ixoss_http_requests_total{method="GET",code="404"} 1`,
		`ixoss_cache_responses_total{status="HIT"} 1`,
		`ixoss_cache_responses_total{status="MISS"} 1`,
		`ixoss_http_request_duration_seconds_count 3`,
		`ixoss_processing_duration_seconds_count 1`,
		`ixoss_processing_slots_in_use 0`,
		`ixoss_processing_rejections_total{reason="queue_full"} 0`,
		`ixoss_vips_memory_bytes `,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics lack %s:\n%s", want, out)
		}
	}
	// The image port does not serve them.
	if w := get(s, MetricsPath); w.Code != http.StatusNotFound {
		t.Errorf("/metrics on the image port: %d", w.Code)
	}
}

func TestReadinessFollowsTheDirectories(t *testing.T) {
	s, root, cacheDir := observedServer(t)
	check := func(path string, code int, body string) {
		t.Helper()
		if w := get(s, path); w.Code != code || !strings.Contains(w.Body.String(), body) {
			t.Errorf("%s = %d %q, want %d %q", path, w.Code, w.Body, code, body)
		}
	}
	check("/readyz", http.StatusOK, "ok")

	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatal(err)
	}
	check("/readyz", http.StatusServiceUnavailable, "not ready: cache")
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	check("/readyz", http.StatusServiceUnavailable, "not ready: source")
	// Liveness is not readiness: restarting would not bring the mount back.
	check("/healthz", http.StatusOK, "ok")
}
