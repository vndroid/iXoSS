package httpserver

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/testimage"
	"github.com/vndroid/iXoSS/internal/vips"
)

func TestBandsTIFFDecodesWithItsBandCount(t *testing.T) {
	testimage.RequireTIFF(t)
	for _, bands := range []int{5, 6} {
		d, err := imagedata.NewFromBytes(testimage.BandsTIFF(t, bands))
		if err != nil {
			t.Fatal(err)
		}
		img := new(vips.Image)
		if err := img.Load(d, 1, 0, 1); err != nil {
			t.Fatalf("%d bands: %v", bands, err)
		}
		if got := img.Bands(); got != bands {
			t.Errorf("fixture with %d bands loads as %d", bands, got)
		}
		img.Clear()
		d.Close()
	}
}

// imgproxy v4.0.28 (a44923bb): a source with more than CMYK plus alpha is
// refused before its pixels are decoded, on every path that decodes them.
func TestTooManyBandsIsRefused(t *testing.T) {
	testimage.RequireTIFF(t)
	dir := t.TempDir()
	for name, bands := range map[string]int{"five.tif": 5, "six.tif": 6} {
		if err := os.WriteFile(filepath.Join(dir, name), testimage.BandsTIFF(t, bands), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := newFullServer(t, dir, nil)
	mark := base64.RawURLEncoding.EncodeToString([]byte("six.tif"))
	for _, tc := range []struct {
		url  string
		want int
	}{
		{"/five.tif?x-oss-process=image/format,png", http.StatusOK},
		{"/five.tif?x-oss-process=image/average-hue", http.StatusOK},
		{"/six.tif?x-oss-process=image/format,png", http.StatusUnprocessableEntity},
		{"/six.tif?x-oss-process=image/resize,w_2", http.StatusUnprocessableEntity},
		{"/six.tif?x-oss-process=image/average-hue", http.StatusUnprocessableEntity},
		{"/five.tif?x-oss-process=image/watermark,image_" + mark + "/format,png", http.StatusUnprocessableEntity},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if got := status(s, method, tc.url, ""); got != tc.want {
				t.Errorf("%s %s: status %d, want %d", method, tc.url, got, tc.want)
			}
		}
	}
}
