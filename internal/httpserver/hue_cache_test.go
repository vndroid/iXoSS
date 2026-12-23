package httpserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

func newHueServer(t *testing.T, root, cacheDir, variant string) *Server {
	t.Helper()
	sc := security.NewDefaultConfig()
	checker, err := security.New(&sc)
	if err != nil {
		t.Fatal(err)
	}
	pc := processing.NewDefaultConfig()
	s, err := New(Config{Root: root, CacheDir: cacheDir, CacheVariant: variant,
		MaxSourceBytes: 1 << 20, HeaderChecker: checker},
		func(p auximageprovider.Provider) (*processing.Processor, error) {
			return processing.New(&pc, checker, p)
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

const hueURL = "/photo.jpg?x-oss-process=image/average-hue"

func TestAverageHueIsCached(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	name := filepath.Join(root, "photo.jpg")
	if err := os.WriteFile(name, testJPEG(t, 64, 48, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newHueServer(t, root, cacheDir, "")

	first := get(s, hueURL)
	if first.Code != http.StatusOK || first.Header().Get("X-IXoSS-Cache") != "MISS" {
		t.Fatalf("first: %d %q %s", first.Code, first.Header().Get("X-IXoSS-Cache"), first.Body)
	}
	second := get(s, hueURL)
	if second.Code != http.StatusOK || second.Header().Get("X-IXoSS-Cache") != "HIT" {
		t.Fatalf("second: %d %q %s", second.Code, second.Header().Get("X-IXoSS-Cache"), second.Body)
	}
	if first.Body.String() != second.Body.String() || len(first.Body.String()) != len("0xRRGGBB") {
		t.Errorf("bodies %q and %q", first.Body, second.Body)
	}
	for _, h := range []string{"Content-Type", "Content-Length", "ETag", "Cache-Control"} {
		if first.Header().Get(h) != second.Header().Get(h) {
			t.Errorf("%s: miss %q, hit %q", h, first.Header().Get(h), second.Header().Get(h))
		}
	}
	if got := second.Header().Get("Content-Type"); got != hueMime {
		t.Errorf("Content-Type %q, want %q", got, hueMime)
	}

	r := httptest.NewRequest(http.MethodGet, hueURL, nil)
	r.Header.Set("If-None-Match", first.Header().Get("ETag"))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusNotModified {
		t.Errorf("conditional hit: %d, want 304", w.Code)
	}

	// A different source is a different key.
	if err := os.WriteFile(name, testJPEG(t, 32, 32, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := get(s, hueURL).Header().Get("X-IXoSS-Cache"); got != "MISS" {
		t.Errorf("after replacing the source: %q, want MISS", got)
	}
}

// The processed variant carries the source limits, so an answer cached under
// looser limits is not served once they change.
func TestAverageHueKeyIncludesTheVariant(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), testJPEG(t, 64, 48, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := get(newHueServer(t, root, cacheDir, "a"), hueURL).Header().Get("X-IXoSS-Cache"); got != "MISS" {
		t.Fatalf("first: %q", got)
	}
	if got := get(newHueServer(t, root, cacheDir, "b"), hueURL).Header().Get("X-IXoSS-Cache"); got != "MISS" {
		t.Errorf("another variant: %q, want MISS", got)
	}
	if got := get(newHueServer(t, root, cacheDir, "a"), hueURL).Header().Get("X-IXoSS-Cache"); got != "HIT" {
		t.Errorf("the first variant again: %q, want HIT", got)
	}
}
