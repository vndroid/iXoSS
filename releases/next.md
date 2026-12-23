## Highlights

## Breaking changes

## Changed

- Transforms read a source into one buffer of its size instead of one
  that grows as it reads, which lowers peak memory for large sources.
- `x-oss-process=image/info` on AVIF, HEIC, JXL, TIFF and BMP sources,
  and requests that may be answered with the original file unchanged,
  now read the image header in place instead of reading the whole
  source into memory first.

## Upgrade notes
