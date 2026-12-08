#include "watch.h"

// Go holds the calling goroutine on this OS thread for the life of a watch.
static _Thread_local uintptr_t current_watch;

extern int ixossWatchCanceled(uintptr_t id);

uintptr_t
ixoss_watch_swap(uintptr_t id)
{
  uintptr_t previous = current_watch;
  current_watch = id;
  return previous;
}

// libvips emits progress on the image passed to vips_image_set_progress()
// for every image derived from it, and vips_image_iskilled() checks that
// image's kill flag, so one flag stops decode, transforms and encode alike.
static void
watch_eval(VipsImage *image, VipsProgress *progress, void *data)
{
  if (ixossWatchCanceled((uintptr_t) data))
    vips_image_set_kill(image, TRUE);
}

void
ixoss_watch_image(VipsImage *image)
{
  uintptr_t id = current_watch;

  if (!id || !image || image->progress_signal)
    return;

  vips_image_set_progress(image, TRUE);
  // The id stays valid after the watch ends: lookups of a retired id report
  // not canceled, so images outliving the request evaluate normally.
  g_signal_connect(image, "preeval", G_CALLBACK(watch_eval), (gpointer) id);
  g_signal_connect(image, "eval", G_CALLBACK(watch_eval), (gpointer) id);
}
