package processing

import "math"

// rotateFree applies a rotation by an angle that is not a multiple of 90.
//
// It is a separate step from rotateAndFlip, and runs after cropToResult, for one
// reason: a free rotation changes the canvas size, and every size the pipeline
// computed up front — ScaledWidth, ResultCropWidth and the rest — describes the
// image *before* it. Rotating earlier would leave cropToResult cutting the
// rotated frame back to the requested box and shearing off the corners the
// rotation just created, which is not what `resize,m_fill,w_100,h_100/rotate,45`
// asks for.
//
// This step is an iXoSS addition; imgproxy only rotates by multiples of 90.
func (p *Processor) rotateFree(c *Context) error {
	angle := c.PO.RotateFree()
	if angle == 0 {
		return nil
	}

	// The rotation reads the whole frame in random order.
	if err := c.Img.CopyMemory(); err != nil {
		return err
	}

	if err := c.Img.RotateAny(angle); err != nil {
		return err
	}
	if next := c.PO.Child(); next != nil {
		next.Set(rotatedKey, true)
	}
	return nil
}

// rotatedBox returns the canvas that holds an image of w x h turned by angle
// degrees. libvips rounds it to whole pixels.
func rotatedBox(w, h int, angle float64) (float64, float64) {
	sin, cos := math.Sincos(angle * math.Pi / 180)
	sin, cos = math.Abs(sin), math.Abs(cos)
	return float64(w)*cos + float64(h)*sin, float64(w)*sin + float64(h)*cos
}

// rotatedKey marks a pass whose image an earlier one rotated by a free angle,
// and which is not in memory yet.
const rotatedKey = "rotated_by_request"

// settleRotated copies an image that an earlier pass rotated to memory before
// it is scaled.
//
// libvips computes on demand, and a scale asks for its input a few full-width
// lines at a time. Across a rotation each of those is a diagonal through the
// whole source, which is gone over again for every one: `rotate,45/resize,w_400`
// took 35 seconds on a 24 megapixel photo, and ran past its deadline, which is
// checked between the pieces of the result and not within one. A copy asks for
// small tiles instead, and takes 1.6. It comes after the crop, so it holds no
// more than what is scaled.
func (p *Processor) settleRotated(c *Context) error {
	if !c.PO.GetBool(rotatedKey, false) || c.PO.TrimEnabled() {
		return nil // trim has left it in memory
	}
	if c.WScale != 1 || c.HScale != 1 {
		return c.Img.CopyMemory()
	}
	if next := c.PO.Child(); next != nil {
		next.Set(rotatedKey, true)
	}
	return nil
}
