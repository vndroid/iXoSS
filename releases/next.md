## Highlights

## Breaking changes

## Fixed

- Transforming a PNG that ends after its header, or whose pixel data
  libpng cannot read, returns HTTP 422 instead of 500.
- Changes to `IXOSS_MAX_SRC_RESOLUTION`, `IXOSS_MAX_RESULT_DIMENSION`,
  `IXOSS_MAX_ANIMATION_FRAMES` and `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION`
  now apply to results already in `IXOSS_CACHE_DIR`. Cached results over
  the limits, including those kept from before 0.5.0, were still served.
- Changes to `IXOSS_MAX_WATERMARK_RESOLUTION`, `IXOSS_MAX_WATERMARK_BYTES`
  and an `IXOSS_WATERMARK_CACHE_BYTES` that lowers the latter likewise
  apply to cached results with a `watermark` action.

## Upgrade notes

- Processed images cached by earlier versions are not reused. Expect more
  encoding until the cache refills. Sweeps remove the old files when the
  cache reaches its size limit; purge the cache to free the space at once.
