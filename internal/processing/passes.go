package processing

import (
	"context"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/options/keys"
	"github.com/vndroid/iXoSS/internal/vips"
)

// One run of the main pipeline does its steps in a fixed order: it crops before
// it resizes, for one. A request that asks for them in another order takes more
// than one run. Each run after the first is a pass with options of its own, held
// as the descendants of the request's options, in order. What concerns the
// request as a whole, such as the output format, stays with the request's.

// AddPass adds one more run of the pipeline to the end of the request and
// returns the options for it.
func AddPass(o *options.Options) *options.Options {
	pass := LastPass(o).AddChild()
	// The first run turns the image upright, but the tag that told it to is
	// still there.
	pass.Set(keys.AutoRotate, false)
	return pass
}

// LastPass returns the options of the request's last run of the pipeline: its
// own when there is only one.
func LastPass(o *options.Options) *options.Options {
	last := o
	for pass := range o.Descendants() {
		last = pass
	}
	return last
}

// passes returns the options of every run of the pipeline, in order.
func (p *Processor) passes(po ProcessingOptions) []ProcessingOptions {
	all := []ProcessingOptions{po}
	for pass := range po.Descendants() {
		all = append(all, p.NewProcessingOptions(pass))
	}
	return all
}

// runPasses runs the main pipeline over a still image, once per pass.
func (p *Processor) runPasses(
	ctx context.Context,
	img *vips.Image,
	po ProcessingOptions,
	imgdata imagedata.ImageData,
) error {
	for _, pass := range p.passes(po) {
		if err := p.mainPipeline().Run(ctx, img, pass, imgdata); err != nil {
			return err
		}
		// From here on the image is no longer what the file holds, so it cannot
		// be loaded again at a smaller scale.
		imgdata = nil
	}
	return nil
}

// mayLeaveTransparency reports whether the result may have transparent parts,
// given whether the source may, as far as can be told before the passes run.
//
// Only a resize fills them in, with the colour of its margin, and whether one
// adds a margin depends on the size the image has by then. So none is counted.
func (p *Processor) mayLeaveTransparency(po ProcessingOptions, before bool) bool {
	for _, pass := range p.passes(po) {
		before = pass.leavesTransparency(before) || before && pass.Has(geometryKey)
	}
	return before
}

// leftTransparency is the same once the passes have run, each having set its
// resize for the size of the image it was given.
func (p *Processor) leftTransparency(po ProcessingOptions, before bool) bool {
	for _, pass := range p.passes(po) {
		before = pass.leavesTransparency(before)
	}
	return before
}

// leavesTransparency reports whether the image may have transparent parts after
// this pass, given whether it may have them before.
//
// circle and rounded-corners punch holes in an otherwise opaque image, so they
// have to count here too: without them a `circle/format,auto` request would be
// answered with JPEG and the corners flattened to the background.
func (po ProcessingOptions) leavesTransparency(before bool) bool {
	return !po.ShouldFlatten() &&
		(before || po.PaddingEnabled() || po.ExtendEnabled() ||
			po.CircleEnabled() || po.RoundedCornersEnabled() ||
			po.RotateFreeEnabled())
}
