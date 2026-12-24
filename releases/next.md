## Highlights

## Breaking changes

## Fixed

- `rotate` by an angle that is not a multiple of 90 keeps to
  `IXOSS_MAX_RESULT_DIMENSION`. It grew the image after that had been scaled
  down, so with the setting at 4096 a 6000x4000 image turned by 45 degrees
  came out at 4827x4827.
- An image larger than `IXOSS_MAX_RESULT_DIMENSION` is also scaled down when
  a request changes nothing else about it, such as `format,jpg` on a JPEG.
  Where `IXOSS_STRIP_METADATA` and `IXOSS_STRIP_COLOR_PROFILE` are both off,
  the original file was sent.
- `circle` cuts out what it is asked to where `IXOSS_MAX_RESULT_DIMENSION`
  is set. The whole image was scaled down first, though the circle may fit
  as it is: with the setting at 1000, `circle,r_200` on a 2400x1600 image
  took in 962 pixels across instead of 401, and `circle,r_4096` came out at
  667x667 instead of 999x999.
- `m_fill` still crops when `IXOSS_MAX_RESULT_DIMENSION` leaves less than
  half a pixel of a side. With the setting at 1000,
  `resize,m_fill,w_3000,h_1,limit_0` on a 500x1000 image came out at
  1000x2000 instead of 1000x1.
- `trim` leaves an image less than 3 pixels wide or high as it is. It
  answered with `500`.

## Upgrade notes

- Where `IXOSS_MAX_RESULT_DIMENSION` is set, cached results with a `circle`
  or a `rotate` by an angle that is not a multiple of 90 are not used after
  the upgrade, and each is made again when it is next asked for. Other
  cached results stay valid. A CDN in front may hold wrong results of its
  own: purge it.
- With that setting, a `resize` over 16,384 pixels a side or 16,777,216 in
  all that a `circle` follows gets the `400` it gets without it, as one that
  a `crop` follows already did. Resize to less, or leave the `resize` out.
- Plan more memory for images with an alpha channel, which many PNG files
  have though nothing in them is transparent. Turning one into AVIF takes
  about 36 MiB per megapixel, not 21; `DIFF.md` lists the other formats.
  Setting `IXOSS_MAX_RESULT_DIMENSION` to 4096 keeps the largest results at
  about 610 MiB.
