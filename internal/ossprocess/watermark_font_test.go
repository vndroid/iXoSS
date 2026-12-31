package ossprocess

import (
	"strings"
	"testing"
)

// The font size follows the name in one C string. A name that ends the string
// early would choose the size itself, whatever size_ allows.
func TestWatermarkFontCannotSetTheSize(t *testing.T) {
	validate := func(font string) error {
		c, err := Parse("image/watermark,text_" + b64url("hi") + ",type_" + b64url(font))
		if err != nil {
			return err
		}
		return c.Validate()
	}
	for _, font := range []string{"sans 18000\x00", "\x00", "sans\n", "sans\x7f", "sans\u0085", "sans\xff"} {
		if err := validate(font); err == nil || !strings.Contains(err.Error(), "type") {
			t.Errorf("font %q: %v, want an error about type", font, err)
		}
	}
	for _, font := range []string{"sans", "文泉驿正黑", "DejaVu Sans, sans-serif Bold"} {
		if err := validate(font); err != nil {
			t.Errorf("font %q was refused: %v", font, err)
		}
	}
}
