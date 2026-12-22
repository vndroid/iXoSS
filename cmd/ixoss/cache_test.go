package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/httpserver"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/vips"
)

func TestEncoderSettingsInvalidateCache(t *testing.T) {
	pc := processing.NewDefaultConfig()
	baseline, err := cacheVariant(pc, vips.NewDefaultConfig(), security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []struct{ name, value string }{
		{"IXOSS_JPEG_PROGRESSIVE", "true"},
		{"IXOSS_PNG_INTERLACED", "true"},
		{"IXOSS_PNG_QUANTIZE", "true"},
		{"IXOSS_PNG_QUANTIZATION_COLORS", "128"},
		{"IXOSS_AVIF_SPEED", "6"},
		{"IXOSS_WEBP_EFFORT", "6"},
		{"IXOSS_WEBP_PRESET", "photo"},
		{"IXOSS_JXL_EFFORT", "6"},
	} {
		t.Run(setting.name, func(t *testing.T) {
			t.Setenv(setting.name, setting.value)
			vc := vips.NewDefaultConfig()
			if _, err := vips.LoadConfigFromEnv(&vc); err != nil {
				t.Fatal(err)
			}
			variant, err := cacheVariant(pc, vc, security.NewDefaultConfig())
			if err != nil {
				t.Fatal(err)
			}
			if variant == baseline {
				t.Fatal("changed encoder setting reused the cache identity")
			}
		})
	}
}

func TestProcessingSettingsInvalidateCache(t *testing.T) {
	pc, vc := processing.NewDefaultConfig(), vips.NewDefaultConfig()
	baseline, err := cacheVariant(pc, vc, security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	pc.Quality--
	changed, err := cacheVariant(pc, vc, security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if changed == baseline {
		t.Fatal("changed processing quality reused the cache identity")
	}
	pc.Quality++
	restored, err := cacheVariant(pc, vc, security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if restored != baseline {
		t.Fatal("restored settings changed the cache identity")
	}
}

func TestNonOutputSettingsKeepCache(t *testing.T) {
	pc := processing.NewDefaultConfig()
	baseline, err := cacheVariant(pc, vips.NewDefaultConfig(), security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"IXOSS_VIPS_LEAK_CHECK",
		"IXOSS_VIPS_CACHE_TRACE",
		"IXOSS_TIFF_UNLIMITED",
		"IXOSS_SVG_UNLIMITED",
		"IXOSS_PNG_UNLIMITED", // metadata is stripped by default
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "true")
			vc := vips.NewDefaultConfig()
			if _, err := vips.LoadConfigFromEnv(&vc); err != nil {
				t.Fatal(err)
			}
			variant, err := cacheVariant(pc, vc, security.NewDefaultConfig())
			if err != nil {
				t.Fatal(err)
			}
			if variant != baseline {
				t.Fatal("a setting that cannot change output changed the cache identity")
			}
		})
	}
}

// Without the PNG limit every text chunk is read, not only the first 20, and
// kept metadata carries them into PNG output.
func TestPNGLimitKeyedWhenMetadataKept(t *testing.T) {
	pc, vc := processing.NewDefaultConfig(), vips.NewDefaultConfig()
	pc.StripMetadata = false
	limited, err := cacheVariant(pc, vc, security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	vc.PngUnlimited = true
	unlimited, err := cacheVariant(pc, vc, security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if limited == unlimited {
		t.Fatal("IXOSS_PNG_UNLIMITED with kept metadata reused the cache identity")
	}
}

// Clearing settings must not move default deployments to new keys. The shape
// last changed when the band limit joined the limits, deliberately: entries
// written before then may hold results the current limits refuse, and nothing
// marks which.
func TestDefaultCacheIdentityUnchanged(t *testing.T) {
	pc, vc, sc := processing.NewDefaultConfig(), vips.NewDefaultConfig(), security.NewDefaultConfig()
	previous, err := json.Marshal(struct {
		Processing processing.Config
		Vips       vips.Config
		Limits     map[string]int
	}{Processing: pc, Vips: vc, Limits: map[string]int{}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSuffix(string(previous), "{}}") + fmt.Sprintf(
		`{"MaxSrcResolution":%d,"MaxAnimationFrames":%d,"MaxAnimationFrameResolution":0,"MaxResultDimension":0,"MaxSrcBands":%d}}`,
		security.DefaultMaxSrcResolution, security.DefaultMaxAnimationFrames, security.MaxSrcBands)
	variant, err := cacheVariant(pc, vc, sc)
	if err != nil {
		t.Fatal(err)
	}
	if variant != want {
		t.Fatalf("default cache identity changed; existing caches would all miss\n got %s\nwant %s", variant, want)
	}
}

// Every security.Config field either changes the identity or is a signing
// setting, which must not: rotating a key keeps the cache, and no key material
// may enter the identity.
func TestSecurityConfigFieldsClassified(t *testing.T) {
	signing := map[string]bool{
		"Keys": true, "Salts": true, "SignatureSize": true, "TrustedSignatures": true,
	}
	pc, vc := processing.NewDefaultConfig(), vips.NewDefaultConfig()
	baseline, err := cacheVariant(pc, vc, security.NewDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeFor[security.Config]()
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		sc := security.NewDefaultConfig()
		switch field := reflect.ValueOf(&sc).Elem().Field(i); v := field.Addr().Interface().(type) {
		case *int:
			*v++
		case *[][]byte:
			*v = [][]byte{[]byte("secret")}
		case *[]string:
			*v = []string{"secret"}
		default:
			t.Fatalf("security.Config.%s has a type this test cannot change", name)
		}
		variant, err := cacheVariant(pc, vc, sc)
		if err != nil {
			t.Fatal(err)
		}
		if changed := variant != baseline; changed == signing[name] {
			t.Errorf("security.Config.%s: identity changed = %t", name, changed)
		}
	}
}

// A hit is served before the limits are checked, so restarting on the same
// cache directory with other limits must not find the earlier results.
func TestChangedLimitsApplyToAnExistingCache(t *testing.T) {
	vc := vips.NewDefaultConfig()
	if err := vips.Init(&vc); err != nil {
		t.Fatal(err)
	}
	root, cacheDir := t.TempDir(), t.TempDir()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 10, 200))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "strip.png"), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pads a 10x200 strip to 200x200.
	const target = "/strip.png?x-oss-process=image/resize,m_pad,w_200,h_200/format,png"
	serve := func(method string, edit func(*security.Config)) *httptest.ResponseRecorder {
		t.Helper()
		sc := security.NewDefaultConfig()
		edit(&sc)
		checker, err := security.New(&sc)
		if err != nil {
			t.Fatal(err)
		}
		pc := processing.NewDefaultConfig()
		hc := httpserver.NewDefaultConfig()
		hc.Root, hc.CacheDir, hc.HeaderChecker = root, cacheDir, checker
		if hc.CacheVariant, err = cacheVariant(pc, vc, sc); err != nil {
			t.Fatal(err)
		}
		s, err := httpserver.New(hc, func(p auximageprovider.Provider) (*processing.Processor, error) {
			return processing.New(&pc, checker, p)
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, target, nil))
		return w
	}

	defaults := func(*security.Config) {}
	if w := serve(http.MethodGet, defaults); w.Code != http.StatusOK || w.Header().Get("X-IXoSS-Cache") != "MISS" {
		t.Fatalf("first request: %d %v", w.Code, w.Header())
	}
	if w := serve(http.MethodGet, defaults); w.Header().Get("X-IXoSS-Cache") != "HIT" {
		t.Fatalf("unchanged limits lost the cache: %d %v", w.Code, w.Header())
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := serve(method, func(c *security.Config) { c.MaxSrcResolution = 10_000 })
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s over a lowered pixel budget: status %d, want 422", method, w.Code)
		}
	}
	w := serve(http.MethodGet, func(c *security.Config) { c.MaxResultDimension = 50 })
	got, err := png.DecodeConfig(w.Body)
	if err != nil || got.Width != 50 || got.Height != 50 {
		t.Errorf("new result dimension: %dx%d (%v), want 50x50", got.Width, got.Height, err)
	}
}

// Every vips.Config field has to be classified, so a new loader or debug
// option cannot silently start (or stop) splitting the cache.
func TestVipsConfigFieldsClassified(t *testing.T) {
	known := map[string]bool{
		// Output-affecting: always part of the identity.
		"JpegProgressive": true, "PngInterlaced": true, "PngQuantize": true,
		"PngQuantizationColors": true, "WebpPreset": true, "AvifSpeed": true,
		"WebpEffort": true, "JxlEffort": true,
		// Cleared in cacheVariant (PngUnlimited only while metadata is stripped).
		"PngUnlimited": true, "SvgUnlimited": true, "TiffUnlimited": true,
		"LeakCheck": true, "CacheTrace": true,
	}
	typ := reflect.TypeFor[vips.Config]()
	for i := range typ.NumField() {
		if name := typ.Field(i).Name; !known[name] {
			t.Errorf("vips.Config.%s is not classified for the cache identity", name)
		}
	}
}
