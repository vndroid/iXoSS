## Highlights

Limit disk use during traffic spikes while continuing to serve images
that do not fit in the cache.

## Breaking changes

- `IXOSS_CACHE_MAX_BYTES` now defaults to 1 GiB. Set it to `0` for
  unlimited writes. The limit also applies when sweeps are disabled.
- Absolute symlinks under `IXOSS_ROOT` are rejected. Replace them with
  relative links that stay inside the root.
- `x-ixoss-signature` now requires v2 HMAC. Upgrade signers together with
  the server and regenerate signed URLs to avoid HTTP 403.
- Remove empty entries from `IXOSS_KEY`, `IXOSS_SALT` and
  `IXOSS_TRUSTED_SIGNATURES` or the service will fail to start.
- Limit decoded `x-oss-process` chains and `IXOSS_STYLES` definitions to
  64 KiB, 64 actions and 64 parameters per action. Shorten longer chains
  to avoid HTTP 400 or a startup failure for invalid styles.
- The image listener accepts at most 1024 simultaneous connections by
  default. Set `IXOSS_MAX_CONNECTIONS` higher, or to `0` for no limit,
  if more clients connect directly.
- `IXOSS_SIGNATURE_SIZE` must be between 16 and 32. Raise smaller values
  and reissue signed URLs, or the service will fail to start.
- Requests that repeat `x-oss-process` or `x-ixoss-signature` return
  HTTP 400. Send each parameter at most once.

## Changed

- The Docker image uses Alpine's libheif packages with AVIF and HEIC encoders.
  The installed APK metadata identifies the matching Alpine source recipe.
- HTTP response writes time out after 30 seconds per chunk of up to
  64 KiB. Downloads can continue while the client keeps reading.

## Fixed

- Switching a relative symlink to a different file invalidates processed
  images and the original `ETag` even when size and timestamp match.
- After `POST /admin/v1/cache/purge` finishes background cleanup,
  preserved unknown files no longer block new cache writes.
- `/readyz` returns HTTP 503 if the `IXOSS_ROOT` symlink changes targets.
  Restart the service to open the new directory.
- Replacing a `watermark,image_` file invalidates the in-memory watermark
  and the processed image in the disk cache.
- `image/info` fallback reads and metadata loads now share
  `IXOSS_PROCESS_TIMEOUT_MS`. Expiry during processing returns HTTP 504.
- Concurrent writes to `IXOSS_CACHE_DIR` no longer block cache lookups
  while hashing or writing image data.
- Size and age sweeps of `IXOSS_CACHE_DIR` remove entries in batches
  and no longer block cache lookups and writes until the sweep ends.

## Security

- Image and watermark reads stay inside the directory opened at startup
  even when a link under `IXOSS_ROOT` changes during lookup.
- `image/average-hue` enforces `IXOSS_MAX_SRC_RESOLUTION` and
  `IXOSS_PROCESS_TIMEOUT_MS`. Oversized images return HTTP 422 and
  processing timeouts return HTTP 504.
- `IXOSS_MAX_CONNECTIONS` caps open client connections so slow readers
  cannot exhaust file descriptors. Further clients wait in the backlog.
- Signatures shorter than 16 bytes are refused because they can be
  guessed with online requests.
- Repeating `x-oss-process` or `x-ixoss-signature` is rejected so a
  proxy that reads the last value cannot cache an unsigned result.
- `IXOSS_PROCESS_TIMEOUT_MS` now interrupts libvips decoding, transforms
  and encoding while they run, not only between processing steps, so a
  costly chain releases its slot at the deadline with HTTP 504.

## Upgrade notes

- Review `IXOSS_CACHE_MAX_BYTES` before upgrading. Allow room for temporary
  files and entries awaiting cleanup after a purge.
- Update custom signers to encode the decoded path and `x-oss-process`
  as separate length-prefixed fields before issuing replacement URLs.
- Keep `IXOSS_MAX_CONNECTIONS` below the process file descriptor limit,
  leaving room for open source and cache files.

