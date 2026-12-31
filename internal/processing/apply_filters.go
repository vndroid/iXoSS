// Derived from imgproxy (Copyright imgproxy contributors), Apache-2.0.
// Modified by iXoSS, including import paths and/or implementation.
// See LICENSE-imgproxy, NOTICE and third_party/imgproxy/UPSTREAM.json.

package processing

import "math"

func (p *Processor) applyFilters(c *Context) error {
	blur := c.PO.Blur()
	sharpen := c.PO.Sharpen()
	pixelate := c.PO.Pixelate()

	if blur == 0 && sharpen == 0 && pixelate <= 1 {
		return nil
	}

	// iXoSS: DprScale is below 1 where limitScale shrank the image to
	// IXOSS_MAX_RESULT_DIMENSION. Blur and pixelate by as much of the picture as
	// without it, and never by less: pixelate is there to make things unreadable.
	blur *= c.DprScale
	pixelate = int(math.Ceil(float64(pixelate) * c.DprScale))

	if err := c.Img.CopyMemory(); err != nil {
		return err
	}

	if err := c.Img.RgbColourspace(); err != nil {
		return err
	}

	if err := c.Img.ApplyFilters(blur, sharpen, pixelate); err != nil {
		return err
	}

	return c.Img.CopyMemory()
}
