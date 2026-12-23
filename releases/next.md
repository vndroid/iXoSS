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
- The container image no longer contains `apk`. An image built `FROM`
  it that runs `apk add` has to copy those packages from an Alpine
  stage of its own instead.
- `IXOSS_SVG_UNLIMITED` and `IXOSS_ALWAYS_RASTERIZE_SVG` are no longer
  read. Neither had any effect: SVG sources are refused, and libvips is
  now built without SVG support. A value that does not parse no longer
  stops the start either.

## Changed

- Transforms read a source into one buffer of its size instead of one
  that grows as it reads, which lowers peak memory for large sources.
- `x-oss-process=image/info` on AVIF, HEIC, JXL, TIFF and BMP sources,
  and requests that may be answered with the original file unchanged,
  now read the file in place, only as much of it as libvips needs,
  instead of reading the whole source into memory first.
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
- The container image ships its filesystem as one layer, followed by
  the binary and the notices, and is about 28% smaller than 0.6.0's:
  37 MB instead of 51.5 MB to pull, 97 MB instead of 135 MB unpacked.
- The entrypoint is `docker-entrypoint.sh` in `/usr/local/bin`, on
  `PATH`, so `docker ps` lists it the way it lists official images.
  `/docker-entrypoint.sh` remains as a link to it.
- An empty value for a libvips setting such as `IXOSS_AVIF_SPEED`,
  `IXOSS_PNG_QUANTIZE` or `IXOSS_WEBP_PRESET` now leaves it at its
  default, as an empty value already did for every other number or
  switch, instead of stopping the start.
- `IXOSS_MAX_SRC_FILE_SIZE`, ignored since 0.3.0 in favour of
  `IXOSS_MAX_SOURCE_BYTES`, no longer logs a warning at startup.
- `x-oss-process=image/info` on a source over `IXOSS_MAX_SOURCE_BYTES`
  whose header libvips reads on its own, such as a TIFF, HEIC, AVIF or
  BMP, is answered from that header instead of refused with 413. The
  limit now bounds what the fallback reads: a load that reads past it
  still gets 413, and WebP, GIF and JPEG XL, whose frames libvips
  counts by reading the whole file, are still judged by size.
- Transforms and `image/average-hue` read the source in place instead
  of loading it into memory first. On six concurrent thumbnails of
  9 MB JPEGs, peak memory fell from 136 MiB to 55 MiB, and on three
  concurrent resizes of a 13 MB animated GIF from 183 MiB to 111 MiB,
  with throughput unchanged.
- A cache sweep keeps less about each file while it runs: one over
  150,000 entries grew the process by 38 MiB instead of 81 MiB, in the
  same time.
- An empty `IXOSS_CACHE_CONTROL` sends no `Cache-Control` header on
  successful responses, instead of an empty one, so the CDN or proxy in
  front applies its own policy. Errors keep `no-store`.

## Fixed

- Cache eviction counts a hit as use, to within an hour, whatever the
  cache volume's mount options. On a `noatime` mount, entries in
  constant use expired under `IXOSS_CACHE_MAX_AGE_HOURS` as if never
  read, and the size bound removed them in the order they were
  written.
- A watermark object or text that several requests need at once no
  longer fails all of them when the request that started building it
  is cancelled or runs out of time.
- A configuration error links iXoSS's configuration table instead of an
  imgproxy documentation page that has no entry for the variable.
- A stop that runs out of grace with requests still running no longer
  shuts libvips down underneath them, which could crash the process as
  it exited.
- An empty `IXOSS_BIND` listens on the default `:8080`. It used to
  listen on whatever port the system picked, which the startup log did
  not show.

## Security

- The image installs Alpine 3.24's current package updates when it is
  built, instead of keeping the versions in the `alpine:3.24` base
  image. That brings zlib 1.4-r0 (CVE-2026-4738) and BusyBox
  1.37.0-r35 (CVE-2025-60876, CVE-2026-38753, CVE-2026-38754,
  CVE-2026-38755, CVE-2026-124747, CVE-2026-140044). OpenSSL is no
  longer in the image at all.

## Upgrade notes

- A deployment that started with an `ignoring unparseable value`
  warning now fails to start until that variable is fixed or removed.
- Give the container at least 30 seconds to stop, for example
  `stop_grace_period: 30s` in Compose or `docker run --stop-timeout 30`.
- Images built `FROM ghcr.io/vndroid/ixoss` that run `apk add` need
  to copy their packages from an Alpine stage instead.
- A source rewritten in place while a request reads it, for example by
  `cp` over an existing file, now answers that request 503 with
  `Retry-After` instead of a result that may mix both versions. Update
  sources by writing a new file and renaming it over the old one.
