package processing

import (
	"fmt"
	"math"

	"github.com/vndroid/iXoSS/internal/imath"
)

// OSS's bounds on what a resize may produce: a side, and the pixels in all.
// They are what keeps a small source from being turned into a result that
// takes gigabytes to encode.
const (
	MaxResizedDimension  = 16384
	MaxResizedResolution = 16_777_216
)

// maxRotatedResolution bounds a resize result once a free rotation has grown
// its canvas. OSS rotates nothing over 4096 pixels a side, so the most it can
// produce is 4096x4096 at 45 degrees: twice the area. Without a bound of its
// own, a 16384x1024 strip turned by 45 degrees comes to 151 megapixels.
const maxRotatedResolution = 2 * MaxResizedResolution

// madeKey marks a pass whose image an earlier one has resized or rotated.
const madeKey = "made_by_request"

// ResizeLimitError reports a resize whose result is over the bounds above. The
// size asked for is the caller's to change, so the message says what it was.
type ResizeLimitError struct{ msg string }

func (e ResizeLimitError) Error() string { return e.msg }

// checkResizeLimit refuses an oversized resize before anything is scaled.
//
// It works on the sizes the pipeline computed rather than on the source header,
// because the shape being resized is known only here: a crop, a trim or an EXIF
// rotation changes it, and with it how much of its box an aspect-preserving
// resize fills. It therefore runs right after applyGeometry, the last step to
// recalculate those sizes.
func (p *Processor) checkResizeLimit(c *Context) error {
	r := resizeResult{
		srcW:  imath.MinNonZero(c.CropWidth, c.SrcWidth),
		srcH:  imath.MinNonZero(c.CropHeight, c.SrcHeight),
		angle: c.PO.RotateFree(),
		made:  c.PO.GetBool(madeKey, false),
	}
	r.w, r.h = r.srcW, r.srcH
	if c.PO.Width() > 0 || c.PO.Height() > 0 {
		r.w = imath.MinNonZero(c.ScaledWidth, c.ResultCropWidth)
		r.h = imath.MinNonZero(c.ScaledHeight, c.ResultCropHeight)
		if c.PO.ExtendEnabled() {
			r.padW, r.padH = c.TargetWidth, c.TargetHeight
		}
	}
	if err := r.check(); err != nil {
		return err
	}
	if next := c.PO.Child(); next != nil && (r.made || r.resized() || r.angle != 0) {
		next.Set(madeKey, true)
	}
	return nil
}

// resizeResult is the geometry of one pass: what goes into the resize, what
// comes out, the canvas it is padded to if any, and the free rotation that
// follows.
type resizeResult struct {
	srcW, srcH int
	w, h       int
	padW, padH int
	angle      float64
	made       bool // an earlier pass made what goes in
}

func (r resizeResult) resized() bool {
	return max(r.w, r.padW) != r.srcW || max(r.h, r.padH) != r.srcH
}

func (r resizeResult) check() error {
	if r.resized() {
		w, h := max(r.w, r.padW), max(r.h, r.padH)
		if w > MaxResizedDimension || h > MaxResizedDimension || w*h > MaxResizedResolution {
			return ResizeLimitError{fmt.Sprintf(
				"\"resize\" to %dx%d is over the limit of %d pixels a side and %d in all",
				w, h, MaxResizedDimension, MaxResizedResolution)}
		}
	} else if !r.made {
		// The source as it is may be rotated, once, up to the pixel budget. A
		// request that rotates again would otherwise double the canvas each time.
		return nil
	}
	if r.angle == 0 {
		return nil
	}

	// The canvas grows to the bounding box of the rotated image, and padding
	// is applied after that.
	sin, cos := math.Sincos(r.angle * math.Pi / 180)
	sin, cos = math.Abs(sin), math.Abs(cos)
	rw := max(float64(r.w)*cos+float64(r.h)*sin, float64(r.padW))
	rh := max(float64(r.w)*sin+float64(r.h)*cos, float64(r.padH))
	// One pixel of tolerance: 4096x4096 at 45 degrees lands exactly on the
	// bound, give or take the last bit.
	if rw*rh > maxRotatedResolution+1 {
		return ResizeLimitError{fmt.Sprintf(
			"\"rotate\" would turn a %dx%d result into %.0fx%.0f, over the limit of %d pixels",
			r.w, r.h, rw, rh, maxRotatedResolution)}
	}
	return nil
}
