package httpserver

import (
	"context"
	"encoding/binary"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/vips"
)

// TestLibvipsLoadsStayInDecode keeps the rule decode.go states: outside the
// pipeline the server loads images only there, so a limit added to loadFrame
// reaches every pixel load. A call with arguments is a libvips load; the
// argument-free Load() of the atomic counters is not.
func TestLibvipsLoadsStayInDecode(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "decode.go" {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			switch sel.Sel.Name {
			case "Load", "LoadContext", "LoadThumbnail":
				t.Errorf("%s: %s outside decode.go; use readHeader or loadFrame",
					fset.Position(call.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}

// pngIHDR is a PNG signature and an IHDR chunk claiming w x h, with no image
// data after it. The header parser reads its geometry from that alone.
func pngIHDR(w, h uint32) []byte {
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

// sizes records every geometry loadFrame asks about, refusing those over max.
type sizes struct {
	max  int
	seen [][2]int
}

var errTooBig = errors.New("too big")

func (s *sizes) fits(w, h int) error {
	s.seen = append(s.seen, [2]int{w, h})
	if w*h > s.max {
		return errTooBig
	}
	return nil
}

func loadFrameOf(t *testing.T, b []byte, s *sizes) error {
	t.Helper()
	data, err := imagedata.NewFromBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	img := new(vips.Image)
	defer img.Clear()
	return loadFrame(context.Background(), img, data, s.fits)
}

func TestLoadFrameRefusesByHeaderBeforeLoading(t *testing.T) {
	// fits sees one geometry, the header's: the refusal came before the loader
	// ran, which would have reported its own geometry or failed.
	s := &sizes{max: 1_000_000}
	err := loadFrameOf(t, pngIHDR(100_000, 100_000), s)
	if !errors.Is(err, errTooBig) {
		t.Fatalf("got %v, want the size refusal", err)
	}
	if len(s.seen) != 1 || s.seen[0] != [2]int{100_000, 100_000} {
		t.Fatalf("fits saw %v, want only the header geometry", s.seen)
	}
}

func TestLoadFrameReportsAFailedLoadAsUndecodable(t *testing.T) {
	// A PNG signature followed by something that is not a chunk.
	b := append(pngIHDR(10, 10)[:8], "not a chunk at all"...)
	err := loadFrameOf(t, b, &sizes{max: 1_000_000})
	if !errors.Is(err, errUndecodable) {
		t.Fatalf("got %v, want errUndecodable", err)
	}
	var refused security.ImageResolutionError
	if errors.As(err, &refused) {
		t.Fatalf("a failed load reported as a limit: %v", err)
	}
}

func TestLoadFrameChecksLoadedGeometryAndBands(t *testing.T) {
	requireTIFF(t)

	// The header parser has no TIFF walk, so the budget sees only the
	// geometry libvips loaded.
	s := &sizes{max: 15}
	if err := loadFrameOf(t, bandsTIFF(t, 5), s); !errors.Is(err, errTooBig) {
		t.Fatalf("4x4 over a 15-pixel budget: %v, want the size refusal", err)
	}
	if len(s.seen) != 1 || s.seen[0] != [2]int{4, 4} {
		t.Fatalf("fits saw %v, want only the loaded 4x4", s.seen)
	}

	if err := loadFrameOf(t, bandsTIFF(t, 5), &sizes{max: 16}); err != nil {
		t.Fatalf("5 bands: %v", err)
	}
	err := loadFrameOf(t, bandsTIFF(t, 6), &sizes{max: 16})
	var refused security.ImageResolutionError
	if !errors.As(err, &refused) {
		t.Fatalf("6 bands: %v, want a resolution error", err)
	}
}

func TestReadHeader(t *testing.T) {
	requireTIFF(t)
	data, err := imagedata.NewFromBytes(bandsTIFF(t, 6))
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()

	// A header load reports geometry whatever the band count: no pixel is
	// decoded, so the band limit does not apply.
	h, err := readHeader(context.Background(), data, true)
	if err != nil {
		t.Fatal(err)
	}
	if h.width != 4 || h.height != 4 || h.pages != 1 {
		t.Fatalf("got %dx%d over %d pages, want 4x4 over 1", h.width, h.height, h.pages)
	}
	if h.exif != nil {
		t.Fatalf("got %d bytes of EXIF from a file without any", len(h.exif))
	}
}
