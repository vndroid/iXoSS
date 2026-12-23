package httpserver

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

func newPolicyServer(t *testing.T, policy string) *Server {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), testJPEG(t, 64, 48, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := security.NewDefaultConfig()
	checker, err := security.New(&sc)
	if err != nil {
		t.Fatal(err)
	}
	pc := processing.NewDefaultConfig()
	s, err := New(Config{Root: root, CacheDir: t.TempDir(), CacheControl: policy,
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

var successfulURLs = []string{
	"/photo.jpg",
	"/photo.jpg?x-oss-process=image/resize,w_16/format,png", // a miss
	"/photo.jpg?x-oss-process=image/resize,w_16/format,png", // and a hit
	"/photo.jpg?x-oss-process=image/info",
	"/photo.jpg?x-oss-process=image/average-hue",
}

// An empty IXOSS_CACHE_CONTROL leaves the policy to the caches in front: a
// successful response carries no Cache-Control at all, not an empty one and
// not the no-store every response starts with. Errors keep no-store.
func TestEmptyCachePolicySendsNoCacheControl(t *testing.T) {
	for _, policy := range []string{"", "   "} {
		s := newPolicyServer(t, policy)
		for _, url := range successfulURLs {
			w := get(s, url)
			if w.Code != http.StatusOK {
				t.Fatalf("%q %s: %d %s", policy, url, w.Code, w.Body)
			}
			if got := w.Header().Values("Cache-Control"); len(got) != 0 {
				t.Errorf("policy %q, %s: Cache-Control %q, want none", policy, url, got)
			}
		}
		if w := get(s, "/missing.jpg"); w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("policy %q, an error: %d with Cache-Control %q, want 404 no-store",
				policy, w.Code, w.Header().Get("Cache-Control"))
		}
	}
}

func TestCachePolicyIsSentAsConfigured(t *testing.T) {
	s := newPolicyServer(t, "public, max-age=60")
	for _, url := range successfulURLs {
		w := get(s, url)
		if got := w.Header().Values("Cache-Control"); w.Code != http.StatusOK || len(got) != 1 || got[0] != "public, max-age=60" {
			t.Errorf("%s: %d with Cache-Control %q, want the policy", url, w.Code, got)
		}
	}
}
