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
- `format,auto` turns an animation into WebP for a client that accepts both
  AVIF and WebP, as it does for one that accepts WebP alone. It kept the
  source format, usually GIF, because AVIF cannot hold an animation.
- Of several `format` actions the last one counts, `format,auto` included.
  With `format,auto` and a fixed format in one chain, in either order, a
  client that accepts AVIF or WebP got the fixed format and any other client
  the source's. The shortcut that sends an unchanged original, and the `400`
  for a format this build cannot write, go by the last one too.
- `format,auto` after `circle`, `rounded-corners` or a `rotate` by an angle
  that is not a multiple of 90 gives a client that accepts neither AVIF nor
  WebP a PNG where the source format, such as JPEG, cannot hold the
  transparent corners. It gave a JPEG with white ones, against what the
  README says. A `resize,m_pad` after the action counts as filling them only
  where it does add a margin, which depends on the size the image has by then.
- The same holds without a `format`, where the source format is not among
  `IXOSS_PREFERRED_FORMATS`, such as WebP by default: a `circle` followed by a
  `resize,m_pad` that adds no margin gives a PNG and not a JPEG.
- Where such a `resize,m_pad` does add a margin and the result is a JPEG, the
  corners take the colour of the margin, as in the AVIF or WebP that other
  clients get. They were white whatever the `color_`.
- A cached result cut short by a power loss or a crash of the host is made
  again. It was served as a complete `200` with the ETag of the whole image.
- `info` answers `503` with `Retry-After` when counting the frames of an
  animated WebP or a long GIF finds no free processing slot. It answered `200`
  with the frames seen in the first 64 KiB, which caches could then keep.
- `trim` with `eh_1` or `ev_1` keeps the sides equal that the caller sees. On
  an image its EXIF orientation turns by 90 degrees, such as a photo taken
  upright, `eh_1` acted on the top and bottom and `ev_1` on the left and right.
- A watermark anchored at `g_center`, `g_north`, `g_south`, `g_west` or
  `g_east` without an offset sits on the centre line, as on OSS. The default
  offset of 10 px, meant for edges, moved it 10 px right or down, or both.
  Offsets given in the request work as before.
- `rounded-corners`, `blur` and `pixelate` shrink with a result that
  `IXOSS_MAX_RESULT_DIMENSION` scales down, as `circle` does. Their pixel sizes
  were kept, so the smaller the bound, the stronger the effect.
- A file rewritten in place while it is read gives `503` with `Retry-After`
  also where what was read cannot be decoded or breaks a limit. `info`,
  `average-hue` and transforms answered `422`, as for a damaged image.

## Security

- At `IXOSS_LOG_LEVEL=debug` the access log keeps only the scheme, host and
  path of the `Referer` header. Its query, fragment and user information,
  which may hold tokens, were logged as received. The default level, `info`,
  never logged the header.
- `watermark,type_` refuses control characters and invalid UTF-8 with a `400`.
  A NUL character after a number in the font name made that number the font
  size, past the limit on `size_` and the check made before rendering. One
  request could take several hundred MB, enough to have the process killed in
  a container with little memory. It needed an installed font and, where
  requests are signed, a valid signature.

## Upgrade notes

- If you ran with `IXOSS_LOG_LEVEL=debug`, earlier logs may hold tokens from
  the `Referer` header. Delete those logs or restrict access to them.
- The disk cache starts empty, because its files have a new format: each result
  is made again when it is first asked for, so expect more CPU use at first.
  The old files are no longer read. They count towards
  `IXOSS_CACHE_MAX_BYTES` until they are evicted or the cache is purged.
