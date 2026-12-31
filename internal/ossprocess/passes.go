package ossprocess

import "strings"

// step is where in one run of the pipeline an action is carried out.
type step int

// The steps one run of the pipeline does, in its order.
const (
	noStep        step = iota // not a step: it concerns the request as a whole
	stepTrim                  // trim
	stepTurn                  // rotate, by a multiple of 90
	stepCrop                  // crop, indexcrop
	stepResize                // resize
	stepRotate                // rotate, by any other angle
	stepBlur                  // blur
	stepSharpen               // sharpen
	stepPixelate              // pixelate
	stepAdjust                // contrast, bright
	stepRound                 // circle, rounded-corners
	stepFlatten               // the colour resize,m_pad fills its margin with
	stepWatermark             // watermark
)

// steps returns the first and the last step of the pipeline an action takes.
// They differ only for resize,m_pad, whose margin is added and filled near the
// end of a run: whatever is to be done to the padded image has to wait for that.
func (a Action) steps() (first, last step) {
	switch a.Name {
	case "trim":
		return stepTrim, stepTrim
	case "crop", "indexcrop":
		return stepCrop, stepCrop
	case "resize":
		for _, p := range a.Params {
			if p.Key == "m" && resizeModes[strings.ToLower(p.Value)] == ModePad {
				return stepResize, stepFlatten
			}
		}
		return stepResize, stepResize
	case "rotate":
		if deg, err := parseRotate(a); err == nil && deg%90 == 0 {
			return stepTurn, stepTurn
		}
		return stepRotate, stepRotate
	case "blur":
		return stepBlur, stepBlur
	case "sharpen":
		return stepSharpen, stepSharpen
	case "pixelate":
		return stepPixelate, stepPixelate
	case "contrast", "bright":
		return stepAdjust, stepAdjust
	case "circle", "rounded-corners":
		return stepRound, stepRound
	case "watermark":
		return stepWatermark, stepWatermark
	}
	return noStep, noStep
}

// passes divides the chain into the runs of the pipeline that carry its actions
// out in the order they are written, which is what OSS does.
//
// A run does its steps in a fixed order, so it can take on consecutive actions
// for as long as each belongs to a later step than the one before.
// `crop/resize/watermark` is a single run; `resize/crop` is two, the second
// cropping what the first resized. There is always at least one, if only to
// convert the image. format, quality, interlace and auto-orient concern the
// request as a whole and count wherever they stand.
func (c *Chain) passes() []*Chain {
	all := []*Chain{{}}
	done := noStep
	for _, a := range c.Actions {
		first, last := a.steps()
		if first == noStep {
			continue
		}
		// contrast and bright combine into one step in either order.
		if first < done || first == done && first != stepAdjust {
			all = append(all, &Chain{})
		}
		pass := all[len(all)-1]
		pass.Actions = append(pass.Actions, a)
		done = last
	}
	return all
}

// ChangesScaledSize reports whether the chain has an action that changes the
// size of an image after the pipeline has scaled it: a rotate by any angle but a
// multiple of 90, or a circle.
func (c *Chain) ChangesScaledSize() bool {
	for _, a := range c.Actions {
		if first, _ := a.steps(); first == stepRotate || a.Name == "circle" {
			return true
		}
	}
	return false
}

// MayCutTransparency reports whether the chain has an action that leaves
// transparent parts in an image that had none. A later one may fill them in.
func (c *Chain) MayCutTransparency() bool {
	for _, a := range c.Actions {
		if first, _ := a.steps(); first == stepRotate || first == stepRound {
			return true
		}
	}
	return false
}

// FillsUnderAPixel reports whether the chain has a resize,m_fill with a side
// that comes to less than a pixel once the result is scaled down to bound.
func (c *Chain) FillsUnderAPixel(bound int) bool {
	for _, a := range c.Actions {
		if a.Name != "resize" {
			continue
		}
		r, err := parseResize(a)
		if err == nil && r.Mode == ModeFill && r.W > 0 && r.H > 0 &&
			min(r.W, r.H)*bound < max(r.W, r.H) {
			return true
		}
	}
	return false
}

// Reordered reports whether the chain asks for its actions in another order than
// one run of the pipeline does them. Up to 0.7.0 the pipeline's order was the
// only one, and of two actions of a kind the later one replaced the other.
func (c *Chain) Reordered() bool {
	if len(c.passes()) > 1 {
		return true
	}
	bright, contrast := false, false
	for _, a := range c.Actions {
		switch a.Name {
		case "contrast":
			if bright || contrast {
				return true
			}
			contrast = true
		case "bright":
			if bright {
				return true
			}
			bright = true
		}
	}
	return false
}
