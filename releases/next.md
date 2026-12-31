## Highlights

## Breaking changes

## Fixed

- A cached `m_fill` result that 0.8.0 or earlier did not crop, because
  `IXOSS_MAX_RESULT_DIMENSION` left less than half a pixel of a side, is no
  longer served. 0.8.1 fixed the size but kept using such cached results.
- `info` answers `503` with `Retry-After` when the file is rewritten in place
  while it is read, as other actions do. It could answer `200` with the size
  of the old file and the dimensions of the new one.

## Upgrade notes
