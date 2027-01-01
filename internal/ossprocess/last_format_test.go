package ossprocess

import (
	"testing"

	"github.com/vndroid/iXoSS/internal/imagetype"
)

// The shortcut that sends the original goes by the format that counts, the last.
func TestPreservesOriginalFormatGoesByTheLast(t *testing.T) {
	for _, tc := range []struct {
		chain  string
		source imagetype.Type
		auto   imagetype.Type
		want   bool
	}{
		{"image/format,jpg", imagetype.JPEG, imagetype.Unknown, true},
		{"image/format,png/format,jpg", imagetype.JPEG, imagetype.Unknown, true},
		{"image/format,jpg/format,png", imagetype.JPEG, imagetype.Unknown, false},
		{"image/format,png/format,auto", imagetype.JPEG, imagetype.Unknown, true},
		{"image/format,jpg/format,auto", imagetype.JPEG, imagetype.AVIF, false},
		{"image/format,auto/format,jpg", imagetype.JPEG, imagetype.AVIF, true},
		{"image/format,png/format,gif", imagetype.JPEG, imagetype.Unknown, true},
		{"image/format,gif/format,png", imagetype.GIF, imagetype.Unknown, false},
		{"image/resize,w_9", imagetype.JPEG, imagetype.Unknown, true},
	} {
		c, err := Parse(tc.chain)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.PreservesOriginalFormat(tc.source, tc.auto); got != tc.want {
			t.Errorf("%s of a %s, auto %s: %v, want %v", tc.chain, tc.source, tc.auto, got, tc.want)
		}
	}
}
