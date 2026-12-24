## Highlights

## Breaking changes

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

- `rotate` by an angle that is not a multiple of 90 works on greyscale
  images, which it answered with `500`.
- Health probes against a libvips that does not return no longer start
  one more call into libvips each. Every probe used to leave a thread
  behind, until the process ran out of them.

## Upgrade notes

- Requests that resize to more than 16,384 pixels a side or 16,777,216 in
  all need a smaller size; no setting raises the bounds. Where
  `IXOSS_MAX_RESULT_DIMENSION` is set, results are still scaled down to it
  first. Larger results cached by an earlier version are served until they
  expire or are purged.
- Converting a source without resizing it is bounded only by
  `IXOSS_MAX_SRC_RESOLUTION`, and AVIF takes about 21 MiB per megapixel.
  Lower it where strangers can add files to `IXOSS_ROOT`.
- Run iXoSS under a restart policy, such as `restart: unless-stopped` in
  Compose, as the example does, or `Restart=on-failure` in systemd, so
  that a process the watchdog stops is replaced. Docker does not restart
  a container for failing its health check.
