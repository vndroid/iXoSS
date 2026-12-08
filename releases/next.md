## Highlights

Limit disk use during traffic spikes while continuing to serve images
that do not fit in the cache.

## Breaking changes

- `IXOSS_CACHE_MAX_BYTES` now defaults to 1 GiB. Set it to `0` for
  unlimited writes. The limit also applies when sweeps are disabled.
- Absolute symlinks under `IXOSS_ROOT` are rejected. Replace them with
  relative links that stay inside the root.

## Changed

- The Docker image uses Alpine's libheif packages with AVIF and HEIC encoders.
  The installed APK metadata identifies the matching Alpine source recipe.

## Security

- Image and watermark reads stay inside the directory opened at startup
  even when a link under `IXOSS_ROOT` changes during lookup.

## Upgrade notes

- Review `IXOSS_CACHE_MAX_BYTES` before upgrading. Allow room for temporary
  files and entries awaiting cleanup after a purge.
