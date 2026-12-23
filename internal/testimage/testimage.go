// Package testimage builds the small images tests across packages decode,
// so that each fixture has one definition. It is imported only by tests.
package testimage

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"sort"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/vips"
)

// BandsTIFF encodes an uncompressed 4x4 CMYK TIFF with bands channels: CMYK,
// then an alpha, then unspecified extra samples. imgproxy v4.0.28 tests the
// band limit with 5- and 6-band TIFFs of the same shape.
func BandsTIFF(t testing.TB, bands int) []byte {
	t.Helper()
	if bands < 5 {
		t.Fatalf("BandsTIFF needs CMYK plus alpha, got %d bands", bands)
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

// RequireTIFF fails rather than skips: every supported build loads TIFF, and a
// skipped band test would let the regression pass without exercising the limit.
func RequireTIFF(t testing.TB) {
	t.Helper()
	if !vips.SupportsLoad(imagetype.TIFF) {
		t.Fatal("this build cannot load TIFF")
	}
}

// SolidPNG encodes a side x side PNG of one colour.
func SolidPNG(t testing.TB, side int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.Set(x, y, color.RGBA{10, 20, 30, 255})
		}
	}
	return encodePNG(t, img)
}

// NoisePNG encodes a square of pseudo-random pixels, which PNG cannot
// compress, at roughly approxBytes on the wire.
func NoisePNG(t testing.TB, approxBytes int) []byte {
	t.Helper()
	side := 1
	for side*side*3 < approxBytes {
		side++
	}
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	seed := uint32(1)
	for y := range side {
		for x := range side {
			seed = seed*1664525 + 1013904223
			img.Set(x, y, color.RGBA{uint8(seed >> 16), uint8(seed >> 8), uint8(seed), 255})
		}
	}
	return encodePNG(t, img)
}

func encodePNG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// PNGHeader is a PNG signature and an IHDR chunk claiming w x h, with no image
// data after it. A header parser reads its geometry from that alone; libvips
// cannot decode it.
func PNGHeader(w, h uint32) []byte {
	b := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	ihdr := make([]byte, 25)
	binary.BigEndian.PutUint32(ihdr[0:], 13)
	copy(ihdr[4:], "IHDR")
	binary.BigEndian.PutUint32(ihdr[8:], w)
	binary.BigEndian.PutUint32(ihdr[12:], h)
	ihdr[16] = 8
	ihdr[17] = 6
	return append(b, ihdr...)
}
