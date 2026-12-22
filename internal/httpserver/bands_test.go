package httpserver

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/ossprocess"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/source"
	"github.com/vndroid/iXoSS/internal/vips"
)

// bandsTIFF encodes an uncompressed 4x4 CMYK TIFF with bands channels: CMYK,
// then an alpha, then unspecified extra samples. imgproxy v4.0.28 tests the
// band limit with 5- and 6-band TIFFs of the same shape.
func bandsTIFF(t *testing.T, bands int) []byte {
	t.Helper()
	if bands < 5 {
		t.Fatalf("bandsTIFF needs CMYK plus alpha, got %d bands", bands)
	}
	const side = 4
	type entry struct {
		tag, typ uint16
		values   []uint32
	}
	shorts := func(n int, v uint32) []uint32 {
		s := make([]uint32, n)
		for i := range s {
			s[i] = v
		}
		return s
	}
	extra := shorts(bands-4, 0)
	extra[0] = 2 // unassociated alpha
	pixels := side * side * bands
	entries := []entry{
		{256, 3, []uint32{side}},
		{257, 3, []uint32{side}},
		{258, 3, shorts(bands, 8)},
		{259, 3, []uint32{1}},
		{262, 3, []uint32{5}}, // separated (CMYK)
		{273, 4, []uint32{0}}, // strip offset, filled in below
		{277, 3, []uint32{uint32(bands)}},
		{278, 3, []uint32{side}},
		{279, 4, []uint32{uint32(pixels)}},
		{284, 3, []uint32{1}},
		{338, 3, extra},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].tag < entries[j].tag })

	size := map[uint16]int{3: 2, 4: 4}
	ifdLen := 2 + len(entries)*12 + 4
	overflow := 8 + ifdLen
	var spill []byte
	for _, e := range entries {
		if n := len(e.values) * size[e.typ]; n > 4 {
			spill = append(spill, make([]byte, n)...)
		}
	}
	data := overflow + len(spill)
	for i := range entries {
		if entries[i].tag == 273 {
			entries[i].values[0] = uint32(data)
		}
	}

	le := binary.LittleEndian
	out := make([]byte, data+pixels)
	copy(out, "II*\x00")
	le.PutUint32(out[4:], 8)
	le.PutUint16(out[8:], uint16(len(entries)))
	at, next := 10, overflow
	for _, e := range entries {
		le.PutUint16(out[at:], e.tag)
		le.PutUint16(out[at+2:], e.typ)
		le.PutUint32(out[at+4:], uint32(len(e.values)))
		dst := at + 8
		if n := len(e.values) * size[e.typ]; n > 4 {
			le.PutUint32(out[dst:], uint32(next))
			dst, next = next, next+n
		}
		for i, v := range e.values {
			if e.typ == 3 {
				le.PutUint16(out[dst+2*i:], uint16(v))
			} else {
				le.PutUint32(out[dst+4*i:], v)
			}
		}
		at += 12
	}
	for i := data; i < len(out); i++ {
		out[i] = byte(i * 37)
	}
	return out
}

// requireTIFF fails rather than skips: every supported build loads TIFF, and a
// skipped band test would let the regression pass without exercising the limit.
func requireTIFF(t *testing.T) {
	t.Helper()
	if !vips.SupportsLoad(imagetype.TIFF) {
		t.Fatal("this build cannot load TIFF")
	}
}

func TestBandsTIFFDecodesWithItsBandCount(t *testing.T) {
	requireTIFF(t)
	for _, bands := range []int{5, 6} {
		d, err := imagedata.NewFromBytes(bandsTIFF(t, bands))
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
	requireTIFF(t)
	dir := t.TempDir()
	for name, bands := range map[string]int{"five.tif": 5, "six.tif": 6} {
		if err := os.WriteFile(filepath.Join(dir, name), bandsTIFF(t, bands), 0o600); err != nil {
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

// The object-key watermark joined to text is decoded in this package, before
// the processor sees it, so it needs its own check.
func TestTooManyBandsInMixedWatermark(t *testing.T) {
	requireTIFF(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "six.tif"), bandsTIFF(t, 6), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := source.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	p := newWatermarkProvider(src, NewDefaultConfig())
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
	requireTIFF(t)
	p := newWatermarkProvider(nil, NewDefaultConfig())
	defer p.Close()
	_, err := p.loadFixed(auximageprovider.StaticConfig{
		Base64Data: base64.StdEncoding.EncodeToString(bandsTIFF(t, 6)),
	})
	var refused security.ImageResolutionError
	if !errors.As(err, &refused) {
		t.Fatalf("fixed watermark with 6 bands: %v, want a resolution error", err)
	}
}
