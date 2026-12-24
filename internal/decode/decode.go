// Package decode is how iXoSS loads an image outside the processing pipeline.
//
// Every libvips load the server and the watermark provider make goes through
// one of the two functions here. There are two because there are two kinds of
// load, and they need different guards:
//
//   - ReadHeader asks for geometry, page count and EXIF, and keeps nothing.
//     No pixel is ever decoded, so no pixel budget applies.
//   - LoadFrame hands the caller an image whose pixels it will read, and
//     applies every source limit that does not depend on the request first. A
//     limit added later belongs there, where it reaches every caller at once.
//
// Both loads are lazy: libvips reads the header, and decodes pixels only when
// something asks for them. That is what lets LoadFrame refuse an image after
// loading it and before any pixel work.
//
// The pipeline makes its own loads and applies the same limits itself.
package decode

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imageinfo"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/vips"
)

// Header is what a header-only load reports.
type Header struct {
	Width  int
	Height int  // one page
	Pages  int  // the file's page count, not the one page loaded
	Turned bool // an orientation tag shows it with its sides swapped
	EXIF   []byte
}

// ReadHeader loads data's header without decoding any pixels. withEXIF also
// copies out the EXIF block, which only the info endpoint reports.
func ReadHeader(ctx context.Context, data imagedata.ImageData, withEXIF bool) (Header, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer vips.Cleanup()

	img := new(vips.Image)
	defer img.Clear()

	if err := img.LoadContext(ctx, data, 1.0, 0, 1); err != nil {
		return Header{}, err
	}
	h := Header{Width: img.Width(), Height: img.PageHeight(), Pages: img.Pages(),
		Turned: img.Orientation() >= 5 && img.Orientation() <= 8}
	if withEXIF {
		if b, err := img.GetBlob(vips.MetaEXIF); err == nil && len(b) > 0 {
			h.EXIF = b
		}
	}
	return h, nil
}

// ErrUndecodable marks a load libvips refused, as opposed to an image it loaded
// that a limit then refused. Watermarks report the two differently.
var ErrUndecodable = errors.New("image could not be decoded")

// LoadFrame loads data's first frame into img for pixel access.
//
// fits is the caller's pixel budget for one frame. It is applied to the header
// before the native loader runs, when the bounded header parser understands
// the format, and to the geometry the loader reports after it. Then
// security.CheckBands, because only the loader knows the band count.
//
// The caller owns img, and holds the OS thread for as long as it uses it.
func LoadFrame(ctx context.Context, img *vips.Image, data imagedata.ImageData, fits func(width, height int) error) error {
	if size, err := data.Size(); err == nil {
		head, _ := imageinfo.Read(data.Reader(), int64(size))
		if head != nil && head.ImageWidth > 0 && head.ImageHeight > 0 {
			if err := fits(head.ImageWidth, head.ImageHeight); err != nil {
				return err
			}
		}
	}

	if err := img.LoadContext(ctx, data, 1.0, 0, 1); err != nil {
		if ctx.Err() != nil {
			return err
		}
		return fmt.Errorf("%w: %w", ErrUndecodable, err)
	}
	if err := fits(img.Width(), img.PageHeight()); err != nil {
		return err
	}
	return security.CheckBands(img.Bands())
}
