package httpserver

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/testimage"
)

// A cached result is served before its watermark is built, so restarting on the
// same cache directory with tighter watermark limits must not find results the
// limits now refuse. Requests a limit does not govern keep their entries.
func TestChangedWatermarkLimitsApplyToAnExistingCache(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	for name, b := range map[string][]byte{"photo.jpg": testJPEG(t, 64, 64, 0), "mark.png": testimage.SolidPNG(t, 40)} {
		if err := os.WriteFile(filepath.Join(root, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b64 := base64.RawURLEncoding.EncodeToString
	requests := map[string]string{
		"image": "image/watermark,image_" + b64([]byte("mark.png")) + "/format,png",
		"text":  "image/watermark,size_40,text_" + b64([]byte("hello")) + "/format,png",
		"plain": "image/resize,w_32/format,png",
	}
	sc := security.NewDefaultConfig()
	checker, err := security.New(&sc)
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		name string
		edit func(*Config)
		want map[string]string // cache status, or "413"
	}{
		{"fill", func(*Config) {}, map[string]string{"image": "MISS", "text": "MISS", "plain": "MISS"}},
		{"unchanged", func(*Config) {}, map[string]string{"image": "HIT", "text": "HIT", "plain": "HIT"}},
		{"resolution", func(c *Config) { c.MaxWatermarkResolution = 100 },
			map[string]string{"image": "413", "text": "413", "plain": "HIT"}},
		{"bytes", func(c *Config) { c.MaxWatermarkBytes = 10 },
			map[string]string{"image": "413", "text": "HIT", "plain": "HIT"}},
		{"cache bytes", func(c *Config) { c.WatermarkCacheBytes = 10 },
			map[string]string{"image": "413", "text": "HIT", "plain": "HIT"}},
	} {
		cfg := NewDefaultConfig()
		cfg.Root, cfg.CacheDir = root, cacheDir
		step.edit(&cfg)
		s, err := New(cfg, func(p auximageprovider.Provider) (*processing.Processor, error) {
			pc := processing.NewDefaultConfig()
			return processing.New(&pc, checker, p)
		})
		if err != nil {
			t.Fatal(err)
		}
		for kind, chain := range requests {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				w := httptest.NewRecorder()
				s.ServeHTTP(w, httptest.NewRequest(method, "/photo.jpg?x-oss-process="+chain, nil))
				got := w.Header().Get("X-IXoSS-Cache")
				if w.Code != http.StatusOK {
					got = strconv.Itoa(w.Code)
				}
				want := step.want[kind]
				if want == "MISS" && method == http.MethodHead {
					want = "HIT" // the GET before it filled the cache
				}
				if got != want {
					t.Errorf("%s: %s %s = %s, want %s", step.name, method, kind, got, want)
				}
			}
		}
		s.Close()
	}
}
