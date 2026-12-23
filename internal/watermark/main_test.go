package watermark

import (
	"os"
	"testing"

	"github.com/vndroid/iXoSS/internal/vips"
)

// Text watermarks render through libvips, and object watermarks are decoded
// by it, so the tests need a live libvips.
func TestMain(m *testing.M) {
	c := vips.NewDefaultConfig()
	if err := vips.Init(&c); err != nil {
		panic(err)
	}
	code := m.Run()
	vips.Shutdown()
	os.Exit(code)
}
