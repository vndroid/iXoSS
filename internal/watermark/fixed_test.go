package watermark

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/ossprocess"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/source"
	"github.com/vndroid/iXoSS/internal/testimage"
)

func TestFixedWatermarkSources(t *testing.T) {
	data := testimage.SolidPNG(t, 4)
	path := filepath.Join(t.TempDir(), "mark.png")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/mark", http.StatusFound)
			return
		}
		w.Write(data)
	}))
	defer remote.Close()
	cfg := NewDefaultConfig()
	var digest string
	for name, c := range map[string]auximageprovider.StaticConfig{
		"data": {Base64Data: base64.StdEncoding.EncodeToString(data)},
		"path": {Path: path},
		"url":  {URL: remote.URL},
	} {
		t.Run(name, func(t *testing.T) {
			p := New(nil, cfg)
			defer p.Close()
			got, err := p.LoadFixed(c)
			if err != nil || got == "" || (digest != "" && got != digest) {
				t.Fatalf("fixed watermark digest %q: %v", got, err)
			}
			digest = got
			for range 2 {
				d, _, err := p.Get(t.Context(), options.New())
				if err != nil || d == nil {
					t.Fatalf("watermark lookup: %v", err)
				}
				d.Close()
			}
		})
	}
	for _, c := range []auximageprovider.StaticConfig{
		{Path: path, URL: remote.URL},
		{URL: remote.URL + "/redirect"},
		{Path: filepath.Dir(path)},
		{Base64Data: "%%%"},
	} {
		if _, err := New(nil, cfg).LoadFixed(c); err == nil {
			t.Errorf("accepted invalid fixed watermark: %+v", c)
		}
	}
	cfg.MaxBytes = int64(len(data) - 1)
	if _, err := New(nil, cfg).LoadFixed(auximageprovider.StaticConfig{URL: remote.URL}); err == nil {
		t.Fatal("accepted an oversized remote watermark")
	}
}

// The object-key watermark joined to text is decoded by the provider, before
// the processor sees it, so it needs its own check.
func TestTooManyBandsInMixedWatermark(t *testing.T) {
	testimage.RequireTIFF(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "six.tif"), testimage.BandsTIFF(t, 6), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := source.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	p := New(src, NewDefaultConfig())
	defer p.Close()

	o := imageOptions("six.tif")
	o.Set(ossprocess.KeyWatermarkText, "mark")
	d, _, err := p.Get(t.Context(), o)
	if d != nil {
		d.Close()
	}
	var refused security.ImageResolutionError
	if !errors.As(err, &refused) {
		t.Fatalf("mixed watermark with 6 bands: %v, want a resolution error", err)
	}
}

func TestTooManyBandsInFixedWatermark(t *testing.T) {
	testimage.RequireTIFF(t)
	p := New(nil, NewDefaultConfig())
	defer p.Close()
	_, err := p.LoadFixed(auximageprovider.StaticConfig{
		Base64Data: base64.StdEncoding.EncodeToString(testimage.BandsTIFF(t, 6)),
	})
	var refused security.ImageResolutionError
	if !errors.As(err, &refused) {
		t.Fatalf("fixed watermark with 6 bands: %v, want a resolution error", err)
	}
}
