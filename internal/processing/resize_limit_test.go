package processing

import (
	"errors"
	"strings"
	"testing"
)

func TestResizeLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    resizeResult
		want string // part of the refusal; empty: allowed
	}{
		{"exactly the area", resizeResult{srcW: 40, srcH: 40, w: 4096, h: 4096}, ""},
		{"one column over", resizeResult{srcW: 40, srcH: 40, w: 4097, h: 4096}, "4097x4096"},
		{"exactly a side", resizeResult{srcW: 40, srcH: 40, w: 16384, h: 1024}, ""},
		{"a side over", resizeResult{srcW: 40, srcH: 40, w: 1, h: 16385}, "1x16385"},
		{"shrinking to too much", resizeResult{srcW: 10000, srcH: 7500, w: 8000, h: 6000}, "8000x6000"},

		// limit_1, or a target equal to the source, resizes nothing.
		{"unchanged large source", resizeResult{srcW: 10000, srcH: 7500, w: 10000, h: 7500}, ""},
		{"unchanged long source", resizeResult{srcW: 1000, srcH: 60000, w: 1000, h: 60000}, ""},

		{"padded within", resizeResult{srcW: 10, srcH: 4096, w: 10, h: 4096, padW: 4096, padH: 4096}, ""},
		// The image keeps its size; the canvas is what grows.
		{"padded over", resizeResult{srcW: 1, srcH: 15000, w: 1, h: 15000, padW: 16384, padH: 15000}, "16384x15000"},

		// The most OSS itself can rotate, exactly on the bound.
		{"square rotated", resizeResult{srcW: 40, srcH: 40, w: 4096, h: 4096, angle: 45}, ""},
		{"square rotated the other way", resizeResult{srcW: 40, srcH: 40, w: 4096, h: 4096, angle: 315}, ""},
		{"strip rotated a little", resizeResult{srcW: 40, srcH: 40, w: 16384, h: 1024, angle: 1}, ""},
		{"strip rotated", resizeResult{srcW: 40, srcH: 40, w: 16384, h: 1024, angle: 45}, "12309x12309"},
		{"thin strip rotated", resizeResult{srcW: 40, srcH: 40, w: 1, h: 16384, angle: 135}, "\"rotate\""},
		{"padded after rotating", resizeResult{srcW: 40, srcH: 4, w: 100, h: 10, padW: 4096, padH: 4096, angle: 45}, ""},
		// A rotation alone is bounded by the pixel budget, not by this, unless
		// the request made what it rotates.
		{"unchanged source rotated", resizeResult{srcW: 16384, srcH: 1024, w: 16384, h: 1024, angle: 45}, ""},
		{"result of an earlier pass rotated", resizeResult{srcW: 16384, srcH: 1024, w: 16384, h: 1024, angle: 45, made: true}, "\"rotate\""},
		{"result of an earlier pass left alone", resizeResult{srcW: 9000, srcH: 9000, w: 9000, h: 9000, made: true}, ""},
	} {
		err := tc.r.check()
		var limit ResizeLimitError
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.want != "" && !errors.As(err, &limit):
			t.Errorf("%s: allowed (%v)", tc.name, err)
		case tc.want != "" && !strings.Contains(err.Error(), tc.want):
			t.Errorf("%s: %q does not mention %s", tc.name, err, tc.want)
		}
	}
}
