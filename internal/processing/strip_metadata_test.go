package processing

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imagemeta/photoshop"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/vips"
)

// From imgproxy v4.0.25: stripPS3 drops IPTC that is only partly valid, rather
// than keeping a copyright notice plus whatever a bad length happened to cover.
// The 8-byte length with the high bit set is the one that used to panic.
func TestStripPS3InvalidIPTCLength(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	const copyright = "\x1c\x02\x74\x00\x03abc"

	for name, tc := range map[string]struct {
		iptc string
		kept bool
	}{
		"valid":              {copyright, true},
		"truncated caption":  {copyright + "\x1c\x02\x78\x00\x0adef", false},
		"negative as an int": {copyright + "\x1c\x02\x78\x80\x08\x80\x00\x00\x00\x00\x00\x00\x00pad", false},
	} {
		t.Run(name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			defer vips.Cleanup()
			data := imagedata.NewFromBytesWithFormat(imagetype.PNG, encoded.Bytes())
			defer data.Close()
			img := new(vips.Image)
			defer img.Clear()
			if err := img.Load(data, 1, 0, 1); err != nil {
				t.Fatal(err)
			}
			img.SetBlob("iptc-data", photoshop.PhotoshopMap{photoshop.IptcKey: []byte(tc.iptc)}.Dump())

			got := stripPS3(img)
			if tc.kept != bytes.Contains(got, []byte("abc")) {
				t.Fatalf("copyright kept = %v, want %v (%q)", !tc.kept, tc.kept, got)
			}
		})
	}
}
