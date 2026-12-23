package decode

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/testimage"
	"github.com/vndroid/iXoSS/internal/vips"
)

// TestLibvipsLoadsStayInDecode keeps the rule this package states: outside
// the pipeline, images are loaded only here, so a limit added to LoadFrame
// reaches every pixel load. A call with arguments is a libvips load; the
// argument-free Load() of the atomic counters is not.
func TestLibvipsLoadsStayInDecode(t *testing.T) {
	var files []string
	for _, dir := range []string{"../httpserver", "../watermark"} {
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		if len(names) == 0 {
			t.Fatalf("no Go files in %s", dir)
		}
		files = append(files, names...)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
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
				t.Errorf("%s: %s outside package decode; use ReadHeader or LoadFrame",
					fset.Position(call.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}

// sizes records every geometry LoadFrame asks about, refusing those over max.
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
	return LoadFrame(context.Background(), img, data, s.fits)
}

func TestLoadFrameRefusesByHeaderBeforeLoading(t *testing.T) {
	// fits sees one geometry, the header's: the refusal came before the loader
	// ran, which would have reported its own geometry or failed.
	s := &sizes{max: 1_000_000}
	err := loadFrameOf(t, testimage.PNGHeader(100_000, 100_000), s)
	if !errors.Is(err, errTooBig) {
		t.Fatalf("got %v, want the size refusal", err)
	}
	if len(s.seen) != 1 || s.seen[0] != [2]int{100_000, 100_000} {
		t.Fatalf("fits saw %v, want only the header geometry", s.seen)
	}
}

func TestLoadFrameReportsAFailedLoadAsUndecodable(t *testing.T) {
	// A PNG signature followed by something that is not a chunk.
	b := append(testimage.PNGHeader(10, 10)[:8], "not a chunk at all"...)
	err := loadFrameOf(t, b, &sizes{max: 1_000_000})
	if !errors.Is(err, ErrUndecodable) {
		t.Fatalf("got %v, want ErrUndecodable", err)
	}
	var refused security.ImageResolutionError
	if errors.As(err, &refused) {
		t.Fatalf("a failed load reported as a limit: %v", err)
	}
}

func TestLoadFrameChecksLoadedGeometryAndBands(t *testing.T) {
	testimage.RequireTIFF(t)

	// The header parser has no TIFF walk, so the budget sees only the
	// geometry libvips loaded.
	s := &sizes{max: 15}
	if err := loadFrameOf(t, testimage.BandsTIFF(t, 5), s); !errors.Is(err, errTooBig) {
		t.Fatalf("4x4 over a 15-pixel budget: %v, want the size refusal", err)
	}
	if len(s.seen) != 1 || s.seen[0] != [2]int{4, 4} {
		t.Fatalf("fits saw %v, want only the loaded 4x4", s.seen)
	}

	if err := loadFrameOf(t, testimage.BandsTIFF(t, 5), &sizes{max: 16}); err != nil {
		t.Fatalf("5 bands: %v", err)
	}
	err := loadFrameOf(t, testimage.BandsTIFF(t, 6), &sizes{max: 16})
	var refused security.ImageResolutionError
	if !errors.As(err, &refused) {
		t.Fatalf("6 bands: %v, want a resolution error", err)
	}
}

func TestReadHeader(t *testing.T) {
	testimage.RequireTIFF(t)
	data, err := imagedata.NewFromBytes(testimage.BandsTIFF(t, 6))
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()

	// A header load reports geometry whatever the band count: no pixel is
	// decoded, so the band limit does not apply.
	h, err := ReadHeader(context.Background(), data, true)
	if err != nil {
		t.Fatal(err)
	}
	if h.Width != 4 || h.Height != 4 || h.Pages != 1 {
		t.Fatalf("got %dx%d over %d pages, want 4x4 over 1", h.Width, h.Height, h.Pages)
	}
	if h.EXIF != nil {
		t.Fatalf("got %d bytes of EXIF from a file without any", len(h.EXIF))
	}
}
