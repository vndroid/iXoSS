## Highlights

Operating the service: every request is logged, Prometheus metrics are available on their own port, and a readiness probe reports whether traffic should be sent.

## Breaking changes

- `GET /readyz` is now the readiness probe, so an object named `readyz` at the top of `IXOSS_ROOT` can no longer be served. Rename such an object.

## Added

- Access logs include the `x-oss-process` query value and omit all other query parameters, including `x-ixoss-signature`. `IXOSS_ACCESS_LOG=false` turns access logs off.
- `GET /readyz` answers `503` when libvips, `IXOSS_ROOT` or `IXOSS_CACHE_DIR` is unusable. It needs no signature.
- `IXOSS_METRICS_BIND` serves Prometheus metrics at `/metrics` on a separate listener. It is off by default and has no authentication.
- Run `docker run --rm -it IMAGE sh` to open a debug shell. The image still starts `ixoss` by default and accepts `--version` directly.
- Import `grafana/ixoss-overview.json` to monitor iXoSS traffic, latency, cache activity, processing saturation and libvips memory in Grafana.
- Original images and unchanged shortcuts support byte-range GETs and `Last-Modified` revalidation. Generated images retain content-based ETags.
- Set `IXOSS_CORS_ORIGINS` to explicit origins or `*` to enable cross-origin image reads, including preflights for range and conditional requests.
- Set one of `IXOSS_WATERMARK_DATA`, `IXOSS_WATERMARK_PATH`, or `IXOSS_WATERMARK_URL` to add a default fixed watermark to transformed images.
- Enable `POST /admin/v1/cache/purge` on a separate admin listener to reset the processed disk cache with a SHA-256-verified bearer token.

## Changed

- The published container and its native packages are built on Alpine 3.24.
- Startup warns when `IXOSS_CACHE_DIR` is set without `IXOSS_CACHE_MAX_BYTES` or `IXOSS_CACHE_MAX_AGE_HOURS`, since nothing is then evicted.

## Upgrade notes

- Log volume grows with traffic now that access logging is on by default.
- Point readiness checks at `/readyz`; keep liveness checks on `/healthz`.
- Replace `IXOSS_MAX_SRC_FILE_SIZE` with `IXOSS_MAX_SOURCE_BYTES`. The old setting is ignored and logs a warning when set.
