package decode

import (
	"os"
	"testing"

	"github.com/vndroid/iXoSS/internal/vips"
)

func TestMain(m *testing.M) {
	c := vips.NewDefaultConfig()
	if err := vips.Init(&c); err != nil {
		panic(err)
	}
	code := m.Run()
	vips.Shutdown()
	os.Exit(code)
}
