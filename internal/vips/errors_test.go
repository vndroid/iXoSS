package vips

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"net/http"
	"runtime"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagedata"
)

// Messages as libvips 8.15.1 actually produced them for truncated or garbled
// sources. Each of these used to come back as a 500.
func TestBrokenSourceErrorsAre422(t *testing.T) {
	for _, msg := range []string{
		"webp: unable to parse image",
		"bad seek to 327\nheif: Invalid input: No 'meta' box (2.104)",
		"bad seek to 1348\nbad seek to 1158\nheif: Invalid input: Unexpected end of file: Extent in iloc box references data outside of file bounds (2.100)",
		"TIFFFillStrip: Read error at scanline 126; got 1730 bytes, expected 7200\ntiff2vips: read error",
		"TIFFReadDirectory: Failed to read directory at offset 8\nvips__tiff_openin_source: unable to open source for input",
		"vips_foreign_load_bmp_header: unsupported BMP image: planes != 1",
		"vips_foreign_load_bmp_24_32_generate_strip: failed to read raw data",
		"vips_foreign_load_ico_header: unable to read ICO image data from the source",
		// The patterns that were already there must keep working.
		"jpegload_source: out of order read at line 48",
		"VipsJpeg: Premature end of JPEG file",
		// libvips 8.19 with fail_on truncated, PNG data cut off mid-IDAT.
		"vipspng: libpng read error",
	} {
		if got := statusOf(t, newVipsError(msg)); got != http.StatusUnprocessableEntity {
			t.Errorf("%q: status %d, want 422", msg, got)
		}
	}
}

// Failures that are not the source's fault must not be laundered into 422.
func TestOwnFailuresStay500(t *testing.T) {
	for _, msg := range []string{
		"heif: Encoder plugin generated an error: Unsupported bit depth (6.1)",
		"vips2webp: unable to encode",
		"vips2png: unable to write to target memory",
		"vips_foreign_save_bmp_build: unable to write BMP pixel data to target",
		"out of memory",
	} {
		if got := statusOf(t, newVipsError(msg)); got != http.StatusInternalServerError {
			t.Errorf("%q: status %d, want 500", msg, got)
		}
	}
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	var coded interface{ StatusCode() int }
	if !errors.As(err, &coded) {
		t.Fatalf("%v carries no status", err)
	}
	return coded.StatusCode()
}

// libvips's PNG loader sends libpng errors to g_warning only, so a PNG that
// ends after its header fails with an empty error buffer. That used to be
// classed as an internal error and answered with 500.
func TestSilentPNGLoadFailureIs422(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer Cleanup()

	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, 64)
	binary.BigEndian.PutUint32(ihdr[4:], 64)
	ihdr[8], ihdr[9] = 8, 2
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	png = append(png, ihdr...)
	png = binary.BigEndian.AppendUint32(png, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...)))

	d, err := imagedata.NewFromBytes(png)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	img := new(Image)
	defer img.Clear()
	err = img.Load(d, 1.0, 0, 1)
	if err == nil {
		t.Fatal("a header-only PNG loaded")
	}
	if err.Error() == "" {
		t.Error("load failure has no message")
	}
	if got := statusOf(t, err); got != http.StatusUnprocessableEntity {
		t.Errorf("%q: status %d, want 422", err, got)
	}
}
