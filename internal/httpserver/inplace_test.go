package httpserver

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

// info reads the file's size when it opens it and the rest afterwards, so a
// rewrite in between would answer with one version's size and the other's
// geometry.
func TestInfoOfASourceRewrittenWhileReadIsNotServed(t *testing.T) {
	const url = "/photo.jpg?x-oss-process=image/info"
	root := t.TempDir()
	name := filepath.Join(root, "photo.jpg")
	if err := os.WriteFile(name, testJPEG(t, 80, 60, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newHueServer(t, root, "", "")
	src := &rewriteOnOpen{Source: s.src, name: name, data: testJPEG(t, 24, 20, 4096)}
	s.src = src

	w := get(s, url)
	if src.err != nil {
		t.Fatal(src.err)
	}
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Errorf("rewritten while read: %d %q %s; want 503 with Retry-After",
			w.Code, w.Header().Get("Retry-After"), w.Body)
	}
	w = get(s, url)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ImageWidth":{"value":"24"}`) {
		t.Errorf("next request: %d %s; want 200 for the new version", w.Code, w.Body)
	}
}

// What a rewrite leaves behind may not look like an image, or not within the
// window the header is read from. That is not the image's fault either.
func TestUnreadableSourceRewrittenWhileRead(t *testing.T) {
	late := jpegWithLeadingComments(t, 2)
	for _, tc := range []struct {
		query    string
		next     []byte
		nextCode int
	}{
		{"image/info", late, http.StatusOK},
		{"image/info", []byte("not an image"), http.StatusUnprocessableEntity},
		{"image/info", nil, http.StatusUnprocessableEntity},
		{"image/average-hue", []byte("not an image"), http.StatusUnprocessableEntity},
		{"image/format,png", []byte("not an image"), http.StatusUnprocessableEntity},
		{"image/resize,w_16", []byte("not an image"), http.StatusUnprocessableEntity},
	} {
		root := t.TempDir()
		name := filepath.Join(root, "photo.jpg")
		if err := os.WriteFile(name, testJPEG(t, 64, 48, 0), 0o644); err != nil {
			t.Fatal(err)
		}
		s := newHueServer(t, root, "", "")
		src := &rewriteOnOpen{Source: s.src, name: name, data: tc.next}
		s.src = src

		url := "/photo.jpg?x-oss-process=" + tc.query
		w := get(s, url)
		if src.err != nil {
			t.Fatal(src.err)
		}
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s, rewritten to %d bytes: %d %q %s; want 503 with Retry-After",
				tc.query, len(tc.next), w.Code, w.Header().Get("Retry-After"), w.Body)
		}
		if w := get(s, url); w.Code != tc.nextCode {
			t.Errorf("%s, next request: %d %s; want %d", tc.query, w.Code, w.Body, tc.nextCode)
		}
	}
}
