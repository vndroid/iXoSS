## Highlights

## Breaking changes

- Actions run in the order they are written, as in OSS. They used to run in
  one fixed order whatever the request said, so
  `resize,w_200/crop,w_100,h_100` cropped the full-size image, and
  `resize,w_100/rotate,90` made a 400x300 image 100x75 instead of 75x100.
  Two actions of a kind are now both done; the later one used to replace
  the earlier. `format`, `quality`, `interlace` and `auto-orient` still
  count wherever they stand. Chains written in the old fixed order come out
  as before: `trim`, `rotate` by a multiple of 90, `crop`, `resize`, any
  other `rotate`, `blur`, `sharpen`, `pixelate`, `contrast`, `bright`,
  `circle` or `rounded-corners`, `watermark`.
- A resize may produce at most 16,384 pixels a side and 16,777,216 in all,
  and `w_`, `h_`, `l_` and `s_` stop at 16384, as OSS documents. Anything
  larger is a `400 InvalidArgument`. The bounds were 65,536 a side and 250
  megapixels, so with `limit_0` any small image could be turned into a
  100-megapixel AVIF, which took 2 GiB of memory for one request; the
  largest a resize can ask for now takes about 360 MiB. Shrinking to more
  than the bounds is refused too: `resize,w_750` on a 1080x30000
  screenshot would be 20,833 pixels tall. A free `rotate` after the resize
  may grow the canvas to 33,554,432 pixels, the most OSS's own limits
  allow, and takes up to 1.1 GiB.

## Added

- A watchdog notices work that libvips does not give back.
  `IXOSS_PROCESS_TIMEOUT_MS` stops libvips only between the pieces of an
  image it computes, so a call into a codec that never returned kept its
  processing slot until the process was restarted, while `/healthz` went
  on answering `200`. A slot held five minutes past the timeout is now
  logged with the request holding it and counted in the new
  `ixoss_processing_slots_stuck` gauge. Once every slot is stuck, or a
  health probe has been inside libvips that long, `/healthz` and `/readyz`
  answer `503` and the process exits with status 1 five seconds later.

## Changed

- The Compose example limits the container to 2 GiB of memory, so that
  running out stops this container and not another one on the host.

## Fixed

- A resize keeps the proportions of an image that is not shown the way its
  file stores it. The side a request leaves out, `p_`, `s_`, `m_mfit` and
  `limit_1` went by the size in the source header, so portrait photos that
  a phone stores on their side with an EXIF orientation tag came out
  squashed: `resize,w_150` on one shown at 300x400 gave 150x112, not
  150x200. So did an image trimmed, cropped or turned by 90 degrees to other
  proportions first, as in `crop,w_100,h_100/resize,w_50`. `indexcrop` cut
  such photos in the wrong places.
- `rotate` by an angle that is not a multiple of 90 works on greyscale
  images, which it answered with `500`.
- Health probes against a libvips that does not return no longer start
  one more call into libvips each. Every probe used to leave a thread
  behind, until the process ran out of them.

## Upgrade notes

- Requests that resize to more than 16,384 pixels a side or 16,777,216 in
  all need a smaller size; no setting raises the bounds. Where
  `IXOSS_MAX_RESULT_DIMENSION` is set, a `resize` that ends the chain is
  still scaled down to it first.
- An action written before a `resize` now works on the full-size image and
  takes longer: `bright,10/resize,w_400` went from 0.07 to 0.33 seconds on
  a 24 megapixel photo. Put the `resize` first where the result allows it.
- Cached results of chains with `resize` or `indexcrop`, or with actions out
  of the old fixed order, are not used after the upgrade, since they may be
  out of proportion or in the wrong order. Each is made again when it is
  next asked for, so expect more processing for a while. Other cached
  results stay valid. The old files count towards `IXOSS_CACHE_MAX_BYTES`
  until a sweep removes them. A CDN in front may hold wrong results of its
  own: purge it.
- Converting a source without resizing it is bounded only by
  `IXOSS_MAX_SRC_RESOLUTION`, and AVIF takes about 21 MiB per megapixel.
  Lower it where strangers can add files to `IXOSS_ROOT`.
- Run iXoSS under a restart policy, such as `restart: unless-stopped` in
  Compose, as the example does, or `Restart=on-failure` in systemd, so
  that a process the watchdog stops is replaced. Docker does not restart
  a container for failing its health check.
