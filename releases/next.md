## Highlights

## Breaking changes

## Fixed

- A cached `m_fill` result that 0.8.0 or earlier did not crop, because
  `IXOSS_MAX_RESULT_DIMENSION` left less than half a pixel of a side, is no
  longer served. 0.8.1 fixed the size but kept using such cached results.

## Upgrade notes
