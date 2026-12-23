## Highlights

## Breaking changes

- A value that does not parse in `IXOSS_CONCURRENCY`, `IXOSS_MAX_QUEUE`,
  `IXOSS_MAX_SOURCE_BYTES`, `IXOSS_PROCESS_TIMEOUT_MS`,
  `IXOSS_CACHE_MAX_BYTES`, `IXOSS_CACHE_MAX_AGE_HOURS`,
  `IXOSS_CACHE_EVICT_INTERVAL_MIN`, `IXOSS_MAX_CONNECTIONS`,
  `IXOSS_MAX_WATERMARK_BYTES`, `IXOSS_WATERMARK_CACHE_BYTES`,
  `IXOSS_MAX_WATERMARK_RESOLUTION`, `IXOSS_ACCESS_LOG`,
  `IXOSS_PASSTHROUGH_NON_IMAGES` or `IXOSS_LOG_LEVEL` now stops the
  start with an error naming the variable. It used to log a warning and
  run with the default, so `IXOSS_CACHE_MAX_BYTES=10G` ran with 1 GiB.

## Changed

- Transforms read a source into one buffer of its size instead of one
  that grows as it reads, which lowers peak memory for large sources.
- `x-oss-process=image/info` on AVIF, HEIC, JXL, TIFF and BMP sources,
  and requests that may be answered with the original file unchanged,
  now read the image header in place instead of reading the whole
  source into memory first.
- When the disk cache is full and refuses a result, eviction now runs
  soon after, at most every 30 seconds, instead of waiting for the
  next `IXOSS_CACHE_EVICT_INTERVAL_MIN` sweep.
- `IXOSS_LOG_LEVEL` accepts any case, so `DEBUG` now means debug
  rather than info.
- `x-oss-process=image/average-hue` answers are cached and concurrent
  requests for the same image share one decode; the response now
  carries `X-IXoSS-Cache`.
- On `SIGTERM` requests in flight get `IXOSS_PROCESS_TIMEOUT_MS` plus
  five seconds, at least 15 seconds, instead of a fixed 15 seconds, and
  running out of that time is a warning with exit status 0 instead of a
  fatal error.
- libvips in the container image is built without FITS, OpenEXR,
  JPEG 2000, SVG, PDF and ImageMagick loading, dzsave archives and
  FFTW, none of which iXoSS uses. The libraries they pulled in were
  about 30 MB of the unpacked image.

## Fixed

- Cache eviction counts a hit as use, to within an hour, whatever the
  cache volume's mount options. On a `noatime` mount, entries in
  constant use expired under `IXOSS_CACHE_MAX_AGE_HOURS` as if never
  read, and the size bound removed them in the order they were
  written.
- A watermark object or text that several requests need at once no
  longer fails all of them when the request that started building it
  is cancelled or runs out of time.

## Upgrade notes

- A deployment that started with an `ignoring unparseable value`
  warning now fails to start until that variable is fixed or removed.
- Give the container at least 30 seconds to stop, for example
  `stop_grace_period: 30s` in Compose or `docker run --stop-timeout 30`.
