package imagetype

import (
	"bytes"
	"testing"
)

// Detection decides what iXoSS serves: the Content-Type of an original, and
// whether a file that is not a registered image gets 415. These are the
// signatures each format is recognised by, padded the way a real file
// continues after them.
func TestDetect(t *testing.T) {
	pad := func(b string) []byte { return append([]byte(b), make([]byte, 64)...) }
	for _, c := range []struct {
		name string
		head []byte
		want Type
		mime string
	}{
		{"jpeg", pad("\xff\xd8\xff\xe0"), JPEG, "image/jpeg"},
		{"png", pad("\x89PNG\r\n\x1a\n"), PNG, "image/png"},
		{"gif87a", pad("GIF87a"), GIF, "image/gif"},
		{"gif89a", pad("GIF89a"), GIF, "image/gif"},
		{"webp", pad("RIFF\x10\x00\x00\x00WEBPVP8 "), WEBP, "image/webp"},
		{"jxl codestream", pad("\xff\x0a"), JXL, "image/jxl"},
		{"jxl container", pad("\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a"), JXL, "image/jxl"},
		{"heic", pad("\x00\x00\x00\x18ftypheic"), HEIC, "image/heif"},
		{"heif mif1", pad("\x00\x00\x00\x18ftypmif1"), HEIC, "image/heif"},
		{"avif", pad("\x00\x00\x00\x1cftypavif"), AVIF, "image/avif"},
		{"bmp", pad("BM"), BMP, "image/bmp"},
		{"ico", pad("\x00\x00\x01\x00"), ICO, "image/x-icon"},
		{"tiff little-endian", pad("II*\x00"), TIFF, "image/tiff"},
		{"tiff big-endian", pad("MM\x00*"), TIFF, "image/tiff"},
	} {
		got, err := Detect(bytes.NewReader(c.head), "", "")
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, %v; want %v", c.name, got, err, c.want)
			continue
		}
		if got.Mime() != c.mime {
			t.Errorf("%s: mime %q, want %q", c.name, got.Mime(), c.mime)
		}
	}
}

func TestDetectRefusesWhatIsNotARegisteredImage(t *testing.T) {
	for name, head := range map[string][]byte{
		"empty":         {},
		"one byte":      {0xff},
		"text":          []byte("hello, world\n"),
		"html":          []byte("<!doctype html><html></html>"),
		"svg":           []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		"zip":           []byte("PK\x03\x04\x14\x00\x00\x00"),
		"riff not webp": []byte("RIFF\x10\x00\x00\x00WAVEfmt "),
		"ftyp mp4":      []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00"),
	} {
		if got, err := Detect(bytes.NewReader(head), "", ""); err == nil {
			t.Errorf("%s: detected as %v", name, got)
		}
	}
}

// A RAW camera file is a TIFF underneath. Its extension or MIME type keeps it
// from being served as one.
func TestDetectSkipsTIFFShapedRaw(t *testing.T) {
	head := append([]byte("II*\x00"), make([]byte, 64)...)
	for _, hint := range [][2]string{{"", ".cr2"}, {"", ".nef"}, {"image/x-canon-cr2", ""}} {
		if got, err := Detect(bytes.NewReader(head), hint[0], hint[1]); err == nil && got == TIFF {
			t.Errorf("raw hint %q: detected as TIFF", hint)
		}
	}
}
