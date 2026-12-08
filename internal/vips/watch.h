#ifndef IXOSS_WATCH_H
#define IXOSS_WATCH_H

#include <stdint.h>
#include <vips/vips.h>

// Install a watch id on the calling thread and return the previous one.
uintptr_t ixoss_watch_swap(uintptr_t id);

// Let the calling thread's watch stop evaluation of image and everything
// derived from it. Does nothing outside a watch or if image already reports
// progress elsewhere.
void ixoss_watch_image(VipsImage *image);

#endif // IXOSS_WATCH_H
