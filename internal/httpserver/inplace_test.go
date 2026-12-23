package httpserver

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/vndroid/iXoSS/internal/source"
)

// rewriteOnOpen writes data over name, in place, right after the first Open:
// the open file then reads the new version under the identity of the old one,
// which is what a rewrite racing a read looks like.
type rewriteOnOpen struct {
	source.Source
	name string
	data []byte
	once sync.Once
	err  error
}

func (s *rewriteOnOpen) Open(ctx context.Context, path string) (*source.Object, error) {
	obj, err := s.Source.Open(ctx, path)
	if err == nil {
		s.once.Do(func() { s.err = os.WriteFile(s.name, s.data, 0o644) })
	}
	return obj, err
}

// Sources are read in place while they are processed, so a rewrite in place
// can reach the decode. The result is refused rather than served, or cached
// under the identity of the version the request was keyed by, and the next
// request reads the new version.
func TestSourceRewrittenWhileReadIsNotServed(t *testing.T) {
	for _, url := range []string{
		"/photo.jpg?x-oss-process=image/resize,w_16/format,png",
		hueURL,
	} {
		t.Run(url, func(t *testing.T) {
			root, cacheDir := t.TempDir(), t.TempDir()
			name := filepath.Join(root, "photo.jpg")
			if err := os.WriteFile(name, testJPEG(t, 64, 48, 0), 0o644); err != nil {
				t.Fatal(err)
			}
			s := newHueServer(t, root, cacheDir, "")
			src := &rewriteOnOpen{Source: s.src, name: name, data: testJPEG(t, 32, 32, 0)}
			s.src = src

			w := get(s, url)
			if src.err != nil {
				t.Fatal(src.err)
			}
			if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
				t.Fatalf("rewritten while read: %d %q %s; want 503 with Retry-After",
					w.Code, w.Header().Get("Retry-After"), w.Body)
			}

			w = get(s, url)
			if w.Code != http.StatusOK || w.Header().Get("X-IXoSS-Cache") != "MISS" {
				t.Fatalf("next request: %d %q %s; want 200 MISS for the new version",
					w.Code, w.Header().Get("X-IXoSS-Cache"), w.Body)
			}
		})
	}
}
