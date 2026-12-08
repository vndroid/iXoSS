package vips

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/vndroid/iXoSS/internal/imagetype"
)

// countingContext cancels itself on the nth Err call, which only the watch
// makes, so cancellation lands inside a libvips evaluation.
type countingContext struct {
	context.Context
	cancel context.CancelFunc
	at     int32
	checks atomic.Int32
}

func newCountingContext(t *testing.T, at int32) *countingContext {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &countingContext{Context: ctx, cancel: cancel, at: at}
}

func (c *countingContext) Err() error {
	if c.checks.Add(1) == c.at {
		c.cancel()
	}
	return c.Context.Err()
}

// watchedImage makes a memory root inside the current watch, then derives a
// large lazy image from it so saving takes many evaluation ticks.
func watchedImage(t *testing.T, size int) *Image {
	t.Helper()
	img, err := newProbeImage()
	if err != nil {
		t.Fatal(err)
	}
	if err := img.CopyMemory(); err != nil {
		img.Clear()
		t.Fatal(err)
	}
	if err := img.Embed(size, size, 0, 0); err != nil {
		img.Clear()
		t.Fatal(err)
	}
	return img
}

func save(img *Image) error {
	d, err := img.Save(imagetype.JPEG, 80, SaveOverrides{})
	if err == nil {
		d.Close()
	}
	return err
}

func TestWatchContextKillsEvaluationInProgress(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer Cleanup()

	ctx := newCountingContext(t, 2) // preeval passes, first eval cancels
	stop := WatchContext(ctx)
	defer stop()
	img := watchedImage(t, 2048)
	defer img.Clear()

	if err := save(img); err == nil {
		t.Fatal("save completed after its context was canceled")
	}
	if ctx.checks.Load() < 2 {
		t.Fatalf("watch checked the context %d times, want a check during evaluation", ctx.checks.Load())
	}
}

func TestWatchContextFollowsMemoryCopies(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer Cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := WatchContext(ctx)
	defer stop()
	img := watchedImage(t, 256)
	defer img.Clear()

	// copy_memory breaks every upstream link, dropping inherited progress.
	if err := img.CopyMemory(); err != nil {
		t.Fatal(err)
	}
	if err := img.Embed(1024, 1024, 0, 0); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := save(img); err == nil {
		t.Fatal("an image derived from a memory copy ignored cancellation")
	}
}

func TestWatchContextEndsWithStop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer Cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	stop := WatchContext(ctx)
	inside := watchedImage(t, 256)
	defer inside.Clear()
	stop()
	cancel()

	// An image made during the watch outlives it without being killed.
	if err := save(inside); err != nil {
		t.Fatalf("image from an ended watch: %v", err)
	}
	// The thread no longer watches new images.
	outside := watchedImage(t, 256)
	defer outside.Clear()
	if err := save(outside); err != nil {
		t.Fatalf("image after the watch: %v", err)
	}
}

func TestWatchContextWithoutDeadlineIsInert(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer Cleanup()

	stop := WatchContext(context.Background())
	defer stop()
	img := watchedImage(t, 256)
	defer img.Clear()
	if err := save(img); err != nil {
		t.Fatal(err)
	}
}
