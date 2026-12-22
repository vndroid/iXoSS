## Highlights

Sources with more than five bands (CMYK plus alpha) are refused before
their pixels are decoded, closing a memory exhaustion path.

## Breaking changes

None.

## Security

- Refuse source images and watermark images with more than five bands
  with HTTP 422. A TIFF can declare thousands of extra samples, and the
  pixel limit alone did not bound the memory they take once decoded.

## Upgrade notes

- The disk cache identity now includes the band limit, so existing
  `IXOSS_CACHE_DIR` entries miss once after upgrading and are rebuilt.
