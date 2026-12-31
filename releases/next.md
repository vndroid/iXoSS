## Highlights

## Breaking changes

## Fixed

- A cached `m_fill` result that 0.8.0 or earlier did not crop, because
  `IXOSS_MAX_RESULT_DIMENSION` left less than half a pixel of a side, is no
  longer served. 0.8.1 fixed the size but kept using such cached results.
- `info` answers `503` with `Retry-After` when the file is rewritten in place
  while it is read, as other actions do. It could answer `200` with the size
  of the old file and the dimensions of the new one.
- `info` answers `413` and not `422` when `IXOSS_MAX_SOURCE_BYTES` is too low
  to read even the start of a file whose format takes a libvips load.
- `format,auto` reads an `Accept` header sent as several lines as one list. It
  read the first line only.

## Security

- At `IXOSS_LOG_LEVEL=debug` the access log keeps only the scheme, host and
  path of the `Referer` header. Its query, fragment and user information,
  which may hold tokens, were logged as received. The default level, `info`,
  never logged the header.

## Upgrade notes

- If you ran with `IXOSS_LOG_LEVEL=debug`, earlier logs may hold tokens from
  the `Referer` header. Delete those logs or restrict access to them.
