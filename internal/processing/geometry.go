package processing

import (
	"github.com/vndroid/iXoSS/internal/imath"
	"github.com/vndroid/iXoSS/internal/options"
)

// geometryKey holds the request's Geometry among the options.
const geometryKey = "geometry"

// Geometry works out the options that depend on the size of the image being
// worked on: which part an indexed crop keeps, and what a resize that keeps the
// aspect ratio, or refuses to enlarge, comes to.
//
// The size in the source header is not the one to work with. An EXIF tag or a
// rotation by 90 degrees swaps its sides, and a trim or a crop changes them, so
// the pipeline asks once it has the image in the shape each step sees.
type Geometry interface {
	// ApplyCrop sets the crop for an image of w x h.
	ApplyCrop(o *options.Options, w, h int) error
	// ApplyResize sets the resize for an image that is w x h once cropped. It
	// replaces whatever an earlier call set.
	ApplyResize(o *options.Options, w, h int) error
}

// SetGeometry makes the pipeline ask g for the options that depend on the size
// of the image.
func SetGeometry(o *options.Options, g Geometry) { o.Set(geometryKey, g) }

// applyGeometry asks the request's Geometry about the image as it now is,
// upright and trimmed, and recalculates the sizes from the answer. It runs
// after trim and before anything is cropped or scaled.
func (p *Processor) applyGeometry(c *Context) error {
	if !c.PO.Has(geometryKey) {
		return nil
	}
	g := options.Get[Geometry](c.PO.Options, geometryKey, nil)

	if err := g.ApplyCrop(c.PO.Options, c.SrcWidth, c.SrcHeight); err != nil {
		return err
	}
	if gravity := c.PO.CropGravity(); gravity.Type != GravityUnknown {
		c.CropGravity = gravity
	}

	w := imath.MinNonZero(CalcCropSize(c.SrcWidth, c.PO.CropWidth()), c.SrcWidth)
	h := imath.MinNonZero(CalcCropSize(c.SrcHeight, c.PO.CropHeight()), c.SrcHeight)
	if err := g.ApplyResize(c.PO.Options, w, h); err != nil {
		return err
	}
	c.CalcParams()
	return nil
}
