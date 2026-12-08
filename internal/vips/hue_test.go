package vips

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
)

type hueTestContext struct {
	context.Context
	cancel context.CancelFunc
	checks atomic.Int32
}

func (c *hueTestContext) Err() error {
	if c.checks.Add(1) == 2 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestAverageHueObservesCancellationDuringEvaluation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer Cleanup()
	img, err := testImage(512, 512)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Clear()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progress := &hueTestContext{Context: ctx, cancel: cancel}
	if _, err := img.AverageHue(progress); !errors.Is(err, context.Canceled) {
		t.Fatalf("AverageHue: got %v, want canceled", err)
	}
	// Without a callback the Go wrapper only checks once before and once
	// after the native call.
	if progress.checks.Load() < 3 {
		t.Fatal("no context check during native evaluation")
	}
}
