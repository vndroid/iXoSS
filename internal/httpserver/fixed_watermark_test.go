package httpserver

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/testimage"
)

func TestFixedWatermarkTransformsAndCache(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	photo := testJPEG(t, 64, 64, 0)
	if err := os.WriteFile(filepath.Join(root, "photo.jpg"), photo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mark.png"), testimage.SolidPNG(t, 5), 0o600); err != nil {
		t.Fatal(err)
	}
	newServer := func(mark []byte) *Server {
		t.Helper()
		cfg := NewDefaultConfig()
		cfg.Root, cfg.CacheDir = root, cacheDir
		cfg.AllowOriginalPassthrough = true
		cfg.FixedWatermark.Base64Data = base64.StdEncoding.EncodeToString(mark)
		sc := security.NewDefaultConfig()
		checker, err := security.New(&sc)
		if err != nil {
			t.Fatal(err)
		}
		s, err := New(cfg, func(p auximageprovider.Provider) (*processing.Processor, error) {
			pc := processing.NewDefaultConfig()
			pc.StripMetadata, pc.StripColorProfile = false, false
			return processing.New(&pc, checker, p)
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	const converted = "/photo.jpg?x-oss-process=image/format,png"
	plain := newServer(nil)
	before := get(plain, converted)
	fixed := newServer(testimage.SolidPNG(t, 4))
	first := get(fixed, converted)
	if before.Code != 200 || first.Code != 200 || first.Header().Get("X-IXoSS-Cache") != "MISS" || bytes.Equal(before.Body.Bytes(), first.Body.Bytes()) {
		t.Fatalf("default watermark did not produce new output: before=%d after=%d headers=%v", before.Code, first.Code, first.Header())
	}
	if hit := get(fixed, converted); hit.Header().Get("X-IXoSS-Cache") != "HIT" || !bytes.Equal(hit.Body.Bytes(), first.Body.Bytes()) {
		t.Fatalf("watermarked output was not cached: %d %v", hit.Code, hit.Header())
	}
	replaced := newServer(testimage.SolidPNG(t, 6))
	if w := get(replaced, converted); w.Code != 200 || w.Header().Get("X-IXoSS-Cache") != "MISS" {
		t.Fatalf("different watermark reused old output: %d %v", w.Code, w.Header())
	}
	if w := get(fixed, "/photo.jpg"); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), photo) {
		t.Fatal("fixed watermark altered the original")
	}
	if w := get(fixed, "/photo.jpg?x-oss-process=image/resize,w_64"); w.Code != 200 || w.Header().Get("X-IXoSS-Cache") != "MISS" || bytes.Equal(w.Body.Bytes(), photo) {
		t.Fatalf("identity transform bypassed the fixed watermark: %d %v", w.Code, w.Header())
	}
	explicit := converted + "/watermark,image_" + base64.RawURLEncoding.EncodeToString([]byte("mark.png"))
	if a, b := get(plain, explicit), get(fixed, explicit); a.Code != 200 || b.Code != 200 || !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) {
		t.Fatal("fixed watermark changed an explicit watermark")
	}
}

func TestExplicitWatermarkReplacement(t *testing.T) {
	s, root, _ := observedServer(t)
	path := filepath.Join(root, "mark.png")
	target := "/photo.jpg?x-oss-process=image/format,png/watermark,image_" + base64.RawURLEncoding.EncodeToString([]byte("mark.png"))
	var first []byte
	for _, side := range []int{4, 16} {
		if err := os.WriteFile(path+".new", testimage.SolidPNG(t, side), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
		w := get(s, target)
		if w.Code != 200 || w.Header().Get("X-IXoSS-Cache") != "MISS" {
			t.Fatalf("watermark %d: %d %v", side, w.Code, w.Header())
		}
		if bytes.Equal(first, w.Body.Bytes()) {
			t.Fatal("reused old in-memory watermark")
		}
		first = w.Body.Bytes()
		if hit := get(s, target); hit.Header().Get("X-IXoSS-Cache") != "HIT" {
			t.Fatal("unchanged watermark missed cache")
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if w := get(s, target); w.Code != 400 {
		t.Fatalf("removed watermark: %d", w.Code)
	}
}
