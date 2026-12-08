package vips

/*
#include "watch.h"
*/
import "C"

import (
	"context"
	"sync"
)

// Watches are looked up by id from libvips callbacks, which may run on worker
// threads after the watch has ended; an unknown id is never canceled.
var (
	watchMu   sync.RWMutex
	watches   = make(map[uintptr]context.Context)
	watchNext uintptr
)

// WatchContext makes libvips abandon evaluation once ctx is done, for every
// image loaded or copied to memory on the calling OS thread until stop runs,
// and for every image derived from those. The caller must hold
// runtime.LockOSThread from before this call until after stop.
//
// The interrupted operation fails with a libvips "killed" error; callers check
// ctx to report the cancellation instead.
func WatchContext(ctx context.Context) (stop func()) {
	if ctx.Done() == nil {
		return func() {}
	}

	watchMu.Lock()
	watchNext++
	id := watchNext
	watches[id] = ctx
	watchMu.Unlock()

	previous := C.ixoss_watch_swap(C.uintptr_t(id))
	return func() {
		C.ixoss_watch_swap(previous)
		watchMu.Lock()
		delete(watches, id)
		watchMu.Unlock()
	}
}

//export ixossWatchCanceled
func ixossWatchCanceled(id C.uintptr_t) C.int {
	watchMu.RLock()
	ctx := watches[uintptr(id)]
	watchMu.RUnlock()
	if ctx != nil && ctx.Err() != nil {
		return 1
	}
	return 0
}

// watchRoot attaches the thread's watch to an image that has no upstream
// links: a fresh load or a memory copy.
func watchRoot(img *C.VipsImage) {
	C.ixoss_watch_image(img)
}
