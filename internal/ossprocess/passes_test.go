package ossprocess

import (
	"slices"
	"strings"
	"testing"
)

func TestPasses(t *testing.T) {
	const logo, mark = "watermark,image_bG9nby5wbmc", "watermark,text_SGk"
	for _, tc := range []struct {
		chain     string
		want      []string // the names of each pass's actions
		reordered bool
	}{
		// The pipeline's own order takes one run, whatever is left out of it.
		{"", []string{""}, false},
		{"format,png", []string{""}, false},
		{"resize,w_9", []string{"resize"}, false},
		{"trim/rotate,90/crop,w_9/resize,w_9/rotate,45/blur,r_3,s_2/sharpen,99/pixelate,9/contrast,9/bright,9/circle,r_9/" + mark,
			[]string{"trim rotate crop resize rotate blur sharpen pixelate contrast bright circle watermark"}, false},

		// What concerns the whole request counts wherever it stands.
		{"format,png/crop,w_9/quality,q_9/resize,w_9/interlace,1/auto-orient,0/blur,r_3,s_2",
			[]string{"crop resize blur"}, false},

		{"resize,w_9/crop,w_9", []string{"resize", "crop"}, true},
		{"resize,w_9/indexcrop,x_9,i_0", []string{"resize", "indexcrop"}, true},
		{"resize,w_9/rotate,90", []string{"resize", "rotate"}, true},
		{"resize,w_9/rotate,45", []string{"resize rotate"}, false},
		{"rotate,45/resize,w_9", []string{"rotate", "resize"}, true},
		{"rotate,90/resize,w_9", []string{"rotate resize"}, false},
		{"crop,w_9/rotate,90/resize,w_9", []string{"crop", "rotate resize"}, true},
		{mark + "/resize,w_9/format,png", []string{"watermark", "resize"}, true},
		{"crop,w_9/resize,w_9/crop,w_5/resize,w_5", []string{"crop resize", "crop resize"}, true},

		// Two of a kind are done one after the other.
		{"resize,w_9/resize,w_5", []string{"resize", "resize"}, true},
		{logo + "/" + mark, []string{"watermark", "watermark"}, true},
		{"crop,w_9/indexcrop,x_9,i_0", []string{"crop", "indexcrop"}, true},
		{"rotate,90/rotate,0", []string{"rotate", "rotate"}, true},

		// The margin of a pad is filled at the end of the run.
		{"resize,m_pad,w_9,h_9/" + mark, []string{"resize watermark"}, false},
		{"resize,m_pad,w_9,h_9/rotate,45", []string{"resize", "rotate"}, true},
		{"resize,m_pad,w_9,h_9/blur,r_3,s_2", []string{"resize", "blur"}, true},
		{"resize,w_9,h_9,m_PAD/circle,r_9", []string{"resize", "circle"}, true},

		// contrast and bright are one step, which can do them in either order.
		{"bright,9/contrast,9", []string{"bright contrast"}, true},
		{"bright,9/bright,9", []string{"bright bright"}, true},
		{"contrast,9/contrast,9", []string{"contrast contrast"}, true},
	} {
		c, err := Parse("image/" + tc.chain)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", tc.chain, err)
		}
		var got []string
		for _, pass := range c.passes() {
			var names []string
			for _, a := range pass.Actions {
				names = append(names, a.Name)
			}
			got = append(got, strings.Join(names, " "))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: passes %q, want %q", tc.chain, got, tc.want)
		}
		if c.Reordered() != tc.reordered {
			t.Errorf("%s: Reordered = %v", tc.chain, c.Reordered())
		}
	}
}

func TestChangesScaledSize(t *testing.T) {
	for chain, want := range map[string]bool{
		"crop,w_9/resize,w_9/rotate,90/format,png": false,
		"rounded-corners,r_9/blur,r_3,s_2":         false,
		"resize,w_9/rotate,45":                     true,
		"rotate,45/resize,w_9":                     true,
		"circle,r_9":                               true,
	} {
		c, err := Parse("image/" + chain)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.ChangesScaledSize(); got != want {
			t.Errorf("%s: %v, want %v", chain, got, want)
		}
	}
}

func TestWatermarkPaths(t *testing.T) {
	c, err := Parse("image/watermark,image_YS5wbmc/watermark,text_SGk/resize,w_9/watermark,image_Yi5wbmc/watermark,image_YS5wbmc")
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.WatermarkPaths()
	if err != nil || !slices.Equal(got, []string{"a.png", "b.png"}) {
		t.Errorf("paths %q, %v", got, err)
	}
}

func TestFillsUnderAPixel(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"image/resize,m_fill,w_3000,h_1", true},
		{"image/resize,m_fill,w_1,h_3000", true},
		{"image/crop,w_9/resize,m_fill,w_3000,h_29/format,png", true},
		{"image/resize,m_fill,w_3000,h_30", false},
		{"image/resize,m_fill,w_100,h_1", false},
		{"image/resize,m_fill,w_3000", false},
		{"image/resize,m_pad,w_3000,h_1", false},
		{"image/resize,w_3000,h_1", false},
		{"image/format,png", false},
	} {
		c, err := Parse(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.FillsUnderAPixel(100); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.raw, got, tc.want)
		}
	}
}
