// Derived from imgproxy (Copyright imgproxy contributors), Apache-2.0.
// Modified by iXoSS, including import paths and/or implementation.
// See LICENSE-imgproxy, NOTICE and third_party/imgproxy/UPSTREAM.json.

package processing

func (p *Processor) trim(c *Context) error {
	if !c.PO.TrimEnabled() {
		return nil
	}

	// We need to import color profile before trim
	if err := p.colorspaceToProcessing(c); err != nil {
		return err
	}

	// The image is not turned upright yet, so on one stored on its side the
	// caller's left and right are its top and bottom.
	equalHor, equalVer := c.PO.TrimEqualHor(), c.PO.TrimEqualVer()
	if c.Angle%180 != 0 {
		equalHor, equalVer = equalVer, equalHor
	}

	if err := c.Img.Trim(
		c.PO.TrimThreshold(),
		c.PO.TrimSmart(),
		c.PO.TrimColor(),
		equalHor,
		equalVer,
	); err != nil {
		return err
	}
	if err := c.Img.CopyMemory(); err != nil {
		return err
	}

	c.ImgData = nil
	c.CalcParams()

	return nil
}
