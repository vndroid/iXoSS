package processing

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"sync/atomic"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/options/keys"
	"github.com/vndroid/iXoSS/internal/timeout"
)

// cancelOnFirstCheck cancels when Err is first called. The pipeline's own
// checks read Done and call Err only once it is closed, so the first call
// comes from the libvips watch, during an evaluation.
type cancelOnFirstCheck struct {
	context.Context
	cancel context.CancelFunc
	checks atomic.Int32
}

func (c *cancelOnFirstCheck) Err() error {
	if c.checks.Add(1) == 1 {
		c.cancel()
	}
	return c.Context.Err()
}

func pngSource(t *testing.T, w, h int) imagedata.ImageData {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8(x ^ y), A: 0xFF})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	d, err := imagedata.NewFromBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestProcessImageStopsLibvipsWorkWhenCanceled(t *testing.T) {
	proc := newProcessor(t, 1)
	src := pngSource(t, 1024, 1024)

	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &cancelOnFirstCheck{Context: base, cancel: cancel}

	o := options.New()
	o.Set(keys.Format, imagetype.JPEG)
	res, err := proc.ProcessImage(ctx, src, o)
	if err == nil {
		res.OutData.Close()
		t.Fatal("processing finished after cancellation during evaluation")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want the context error instead of the libvips one", err)
	}
	if ctx.checks.Load() == 0 {
		t.Fatal("libvips never consulted the context")
	}
}

func TestProcessImageReportsDeadlineAsTimeout(t *testing.T) {
	proc := newProcessor(t, 1)
	src := pngSource(t, 64, 64)

	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	o := options.New()
	o.Set(keys.Format, imagetype.JPEG)
	if _, err := proc.ProcessImage(ctx, src, o); !errors.Is(err, timeout.ErrTimeout) ||
		!errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want the processing timeout", err)
	}
}

func TestProcessImageWithoutCancellationStillWorks(t *testing.T) {
	proc := newProcessor(t, 1)
	src := pngSource(t, 64, 64)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := options.New()
	o.Set(keys.Format, imagetype.JPEG)
	res, err := proc.ProcessImage(ctx, src, o)
	if err != nil {
		t.Fatal(err)
	}
	res.OutData.Close()
}
