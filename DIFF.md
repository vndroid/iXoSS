# Differences from Alibaba Cloud OSS

iXoSS answers the OSS `x-oss-process` grammar, but it is not OSS. This file is
the checklist of where the two part company, so a service migrating onto iXoSS
can find out here rather than in production.

Everything below was measured against a running server, not read off the source.
Where a row says "OSS", it is what the OSS documentation states — linked at the
bottom — not a live comparison against the service.

**Read this first if you are migrating:** the rows most likely to change a
response your callers already parse are [`info` resolution fields](#info) and
[BMP transparency](#format-conversion). The pixel budget matches OSS; the
[single-dimension limits](#limits-and-defaults) do not.

---

Every action in OSS's own list is implemented: `resize`, `crop`, `indexcrop`,
`trim`, `rotate`, `auto-orient`, `blur`, `sharpen`, `pixelate`, `bright`,
`contrast`, `circle`, `rounded-corners`, `watermark`, `quality`, `format`,
`interlace`, `info`, `average-hue`. Saved `style/<name>` presets are configured
through `IXOSS_STYLES` rather than the OSS console.

## Additions OSS does not have

| Feature | Notes |
|---|---|
| `format,auto` | Picks the best format the client's `Accept` header allows and this build can encode, then sends `Vary: Accept`. Highest `q` wins; `q=0` and malformed `q` are treated as "not acceptable"; `*/*` is never read as "AVIF is fine". |
| `format,jxl` | JPEG XL is not in OSS's format table. See the JPEG XL note in README. |
| `format,jpeg` | Accepted as an alias for `jpg`. OSS spells it `jpg` only. |
| `format,f_png` | The `key_value` spelling is accepted alongside OSS's bare `format,png`. |
| `x-ixoss-signature` | Optional HMAC request signing, off unless `IXOSS_KEY` and `IXOSS_SALT` are both set. See README. |
| `GET /healthz` | Liveness probe; exempt from signing. |
| `GET /readyz` | Readiness probe: libvips, source directory and cache directory; exempt from signing. |
| `IXOSS_METRICS_BIND` | Optional Prometheus metrics on a separate listener. |

## Crop

| Case | OSS | iXoSS |
|---|---|---|
| `crop` reaching past an edge of the image | Cut off at the edge, so the result is smaller than asked for | Moved back inside, so the result keeps the size asked for. On a 400 px wide image `crop,x_350,w_100,h_100` returns the columns 300 to 400, 100 px wide; OSS returns 50 px. |
| `crop` starting outside the image | `400 BadRequest`, `Advance cut's position is out of image.` | `200`, moved back inside in the same way: `x_500` on that image also returns the columns 300 to 400 |

A crop larger than the image is clamped to it on both.

## Format conversion

| Case | OSS | iXoSS |
|---|---|---|
| `format,gif` on a non-GIF source | Keeps the source format | Same — verified `jpg→jpeg`, `png→png`, `gif→gif` |
| WebP output wider or taller than 16383 px | Conversion fails | Rescales proportionally and returns `200`, with a `WARN` in the log. A 16400×8 source comes out 16383×8 — a 0.1% resample, no content cropped (verified by marking both edges). |
| Transparency → **BMP** | Fills white | Writes a 32-bit BITMAPV5 preserving alpha. Most decoders — libvips included when reading back — ignore BMP alpha and render the transparent area **black**. |
| Transparency → JPEG | Fills white | Same |
| Transparency → PNG / WebP | — | Preserved |
| HEIC with alpha → `jpg` | Refused | Flattened to white and converted |
| Action order | Sequential; the docs require `format` last when the chain also resizes | Same, except that `format`, `quality`, `interlace` and `auto-orient` count wherever they stand. `format,png/resize,w_100` and `resize,w_100/format,png` produce byte-identical output, because the output format is decided once, at save time. |
| `quality,Q_100` | Absolute quality | Supported. So is `q_` — see [Numeric approximations](#numeric-approximations). |
| `heic` / `avif` availability | Only in certain regions | Depends on the build; see [Build-dependent behaviour](#build-dependent-behaviour). |

## `info`

The eight-field shape for an image carrying resolution metadata is byte-identical
to OSS's documented example, key order included.

| Case | OSS | iXoSS |
|---|---|---|
| Source with **no** resolution metadata | The documented no-EXIF example returns all eight fields, `XResolution` `1/1`, `ResolutionUnit` `1` | Omits `ResolutionUnit`, `XResolution` and `YResolution`, returning five fields. **A JPEG is normally unaffected** — a JFIF `APP0` counts as resolution metadata, so an ordinary JPEG still returns eight. A PNG, WebP, GIF, TIFF or BMP with nothing to say returns five. |
| PNG EXIF | Documented as not parsed | Parsed from the `eXIf` chunk — a PNG with EXIF returns the same 25 fields a JPEG would |
| EXIF value formatting | exiv2's pretty-printer | Raw EXIF types: `FNumber` is `14/5` not `f/2.8`, `GPSLatitude` is `31/1 13/1 1236/25` not `31deg 13' 49.44"`, `ColorSpace` is `65535` |
| Tags with no standard name, and `UNDEFINED`-typed tags such as `MakerNote` | Emitted | Skipped rather than dumped as hex |
| EXIF `IFD1` (thumbnail) | Its tags appear in OSS's example | Walked, and `IFD0` wins any tag the two share — a camera writes 72 dpi in `IFD1` whatever the image's real resolution is |
| `FrameCount` for animated WebP, or a GIF longer than 64 KiB | Real count | Real count, obtained from libvips. Those two cases cost a full file read where the rest of `info` costs a 64 KiB header parse. |
| `FrameCount` for APNG | — | The real count from the `acTL` chunk, even though the pipeline cannot render those frames — see below |

> The resolution-field row is the one deliberate deviation here whose premise is
> **unconfirmed**. OSS's page states no rule either way, and its own no-EXIF
> example includes the three fields. The reasoning for omitting them is that the
> example image, being a JPEG, almost certainly carried a JFIF block. If a client
> of yours reads `XResolution` unconditionally, this is the row to revisit.

## Animation

| Case | OSS | iXoSS |
|---|---|---|
| Animated output formats | — | WebP and GIF only. `format,avif` flattens to the first frame, because libvips writes single-image HEIF. |
| Source longer than the frame cap | Bounded by total pixels only | `422 Source animation has N frames, limit is 300`. Refused rather than trimmed: a trimmed animation is well-formed at the wrong length and the caller cannot tell. Only animated *output* is affected — the same source asked for as JPEG is a still and is served. |
| APNG asked for as `format,webp` or `format,gif` | — | `422 This build of libvips cannot read png animation`. Any still format, a bare `resize`, and `format,auto` all flatten and are served normally. The refusal is a runtime comparison, not a version check, so it retires itself on any build that can read APNG frames. |

## Numeric approximations

None of these can be byte-identical to OSS; they are calibrated, not derived.

| Parameter | Note |
|---|---|
| `quality,q_N` | OSS's `q_` is *relative* — N percent of the source's own quality. iXoSS treats it as absolute. Near iXoSS's default the two agree closely; on a very low-quality source `q_` yields a larger file here than on OSS. `Q_` is absolute on both. |
| `sharpen`, `bright`, `contrast` | Mappings onto libvips operations, calibrated by eye against OSS output |
| `watermark` text shadow geometry | OSS specifies only the shadow's transparency; the offset and blur are scaled from the font size here |
| `watermark,type_` | Which font a name resolves to is the host's fontconfig. Install `font-wqy-zenhei` to match OSS's default face. |

## Limits and defaults

iXoSS is self-hosted, so these are configuration rather than platform policy.
The pixel budget and the bounds on a resize match OSS deliberately; the rest are
iXoSS's own.

| Limit | OSS | iXoSS default | Environment variable |
|---|---|---|---|
| Total pixels (`width × height × frames`) | 250,000,000 | 250,000,000 | `IXOSS_MAX_SRC_RESOLUTION` |
| Source single dimension | 30,000 px | unbounded; the pixel budget still applies | — |
| Resize result | 16,384 px a side and 16,777,216 px in all | Same: `400 InvalidArgument` past either | — |
| Resize result after a free `rotate` | no figure of its own | 33,554,432 px, which is what OSS's 4,096 px limit on `rotate` comes to at 45° | — |
| Output single dimension | as for a resize | unbounded otherwise; when set, results are scaled down to fit | `IXOSS_MAX_RESULT_DIMENSION` |
| Single dimension for `rotate` | 4,096 px | unbounded — a 5000 px source rotates fine | — |
| Animation frames | pixel budget only | 300 | `IXOSS_MAX_ANIMATION_FRAMES` |
| Source file size | — | 100 MiB | `IXOSS_MAX_SOURCE_BYTES` |
| Watermark pixels | not documented | 8 MP | `IXOSS_MAX_WATERMARK_RESOLUTION` |
| Watermark file size | not documented | 16 MiB | `IXOSS_MAX_WATERMARK_BYTES` |
| Per-request processing time, queueing included | — | 20 s | `IXOSS_PROCESS_TIMEOUT_MS` |
| Requests queued for a processing slot | — | 256 | `IXOSS_MAX_QUEUE` |

A watermark gets its own budgets rather than the source image's, and they are
much tighter: 8 MP against the source's 250 MP. A watermark is a decoration
composited onto an image, and the source ceiling is far too generous for one —
a 440 KB PNG that decodes to 144 MP passed it and cost 444 MB of RSS for a
single request. `watermark,image_` naming an object past either limit returns
`413 SourceTooLarge`, decided from the header before anything is decoded. Raise
the limits if a deployment genuinely composites something large.

`watermark,text_` is capped at 14 display columns: 7 CJK characters or 14
others, wide characters counting as two. OSS documents no such limit, so longer
text that OSS renders is a `400 InvalidArgument` here. The watermark pixel
budget still applies to the rendered text; 14 columns at the maximum
`size_1000` fit within the default budget. `rotate_` is checked again after
rotation, because a 45° turn grows the bounding box by up to half again.

The pixel budget is set to OSS's 250 MP rather than something smaller, so a
source OSS would accept is not refused here. What that costs depends on the
request, not on the source alone — measured on a 17000×14000 JPEG (238 MP) with
`IXOSS_CONCURRENCY=1`, peak RSS over one request:

| Request | Peak RSS |
|---|---|
| `resize,w_200` | 58 MiB — shrink-on-load, the full frame is never materialised |
| `format,jpg` | 787 MiB |
| `format,webp` | 1143 MiB |

A thumbnailing workload therefore sits near nothing, while a full-size transcode
near the ceiling costs about a gigabyte, multiplied by `IXOSS_CONCURRENCY`.
`IXOSS_MAX_SOURCE_BYTES` (100 MiB) bounds the file but not the pixel count — a
238 MP JPEG of a flat colour is under 4 MiB — so it is not a substitute for
sizing the box.

The output format matters as much as the size, and so does an alpha channel.
Peak memory of the container over one request, by the size of the result,
measured on results enlarged from a 12 MP JPEG and, with alpha, on PNG files:

| Result | 16.8 MP, the most a resize may produce | 16.8 MP with alpha | 100 MP | 100 MP with alpha |
|---|---|---|---|---|
| PNG | 52 MiB | 55 MiB | 200 MiB | 192 MiB |
| JPEG | 66 MiB | — | 312 MiB | — |
| TIFF | 102 MiB | 134 MiB | 580 MiB | 849 MiB |
| WebP | 141 MiB | 333 MiB | 649 MiB | 1902 MiB |
| JPEG XL | 249 MiB | 429 MiB | 433 MiB | 611 MiB |
| AVIF | 361 MiB | 614 MiB | 2080 MiB | 3505 MiB |
| HEIC | 365 MiB | 544 MiB | 1715 MiB | 3004 MiB |
| AVIF, with `rotate,45` after the resize | — | 1074 MiB | — | — |

The channel counts even if every pixel is opaque, as in many exported PNG files:
a 24 MP one takes 841 MiB to turn into AVIF, against 509 MiB for a JPEG of that
size. `circle`, `rounded-corners` and a free `rotate` add the channel to an image
that has none. AVIF comes to about 21 MiB per megapixel without it and 36 with it.

A resize can no longer reach the 100 MP columns, but `format,avif` on a source
that large still does, and by default only `IXOSS_MAX_SRC_RESOLUTION` stands in
its way: at the 250 MP ceiling AVIF would take about 5 GiB, or 9 GiB with alpha.
Where strangers can add files to `IXOSS_ROOT`, lower it or set
`IXOSS_MAX_RESULT_DIMENSION`: at 4096, no result is past the 16.8 MP columns. Cap
the container's memory in any case, as [compose.example.yaml](compose.example.yaml)
does, so that running out kills this container and not another one on the host.

The source comes on top of these figures where it is held in memory as a whole:
in HEIC, AVIF, WebP and JPEG XL files, and by `trim`, `blur`, `circle`,
`rounded-corners` or a free `rotate` in front of a `resize`. That is 4 bytes per
pixel with alpha, and about 7 for JPEG XL. On images of 40 MP, with
`IXOSS_MAX_RESULT_DIMENSION` at 4096, the heaviest requests we tried took 779 MiB,
or 896 MiB for a JPEG XL file, so that 1 GiB per slot was enough.

The single-dimension rows are the remaining gap: OSS refuses a source wider or
taller than 30,000 px, and 4,096 px for `rotate`; iXoSS enforces neither, so it
accepts shapes OSS would reject.

## Build-dependent behaviour

iXoSS is supported on **Linux only** — that is what CI builds and tests, and
the only platform any of this was measured on. The rows below are about the
libvips a Linux binary was linked against, not about iXoSS. The encodable set
is probed by a real encode at startup and logged:

```
level=INFO msg="encodable formats" formats="[jpg png webp gif avif jxl tiff bmp ico]"
```

| Case | Behaviour |
|---|---|
| A format this build cannot encode | `400 format "heic" cannot be produced by this build of libvips`, before any work starts |
| TIFF sources | The loader's `unlimited` flag needs libvips 8.17 built against libtiff 4.7+. Where it is absent libvips keeps its own decode limits; TIFFs still load. |
| Animated JPEG XL | Needs libvips 8.16 to read; older builds see a still |
| APNG | No released libvips reads APNG frames. It is on master under an unreleased `8.19.0` heading, in the libpng path only and behind `PNG_APNG_SUPPORTED`, so a future release is necessary but not sufficient. See Animation above. |

## Errors

The envelope matches OSS's shape — `{"Code": "...", "Message": "..."}` with the
same JSON layout — so a client written against OSS parses iXoSS's failures. The
`Code` strings themselves have **not** been cross-checked against OSS's list;
iXoSS emits `NoSuchKey`, `InvalidArgument`, `InvalidImage`, `SourceTooLarge`,
`AccessDenied`, `InvalidRange`, `PreconditionFailed`, `MethodNotAllowed`, `RequestTimeout`, `ServiceUnavailable` and
`InternalError`. `ServiceUnavailable` is a `503` with `Retry-After` when no
processing slot can be had.

A path that escapes the root, names a directory, or does not exist all return the
same `404 NoSuchKey`, deliberately: distinguishing them maps the filesystem for
whoever is probing. So does any path with a dot-only segment such as `..`, even
one that would stay under the root; a watermark key with one is a `400`. OSS
behavior for such keys has not been checked.

---

## Verified to match

Checked against the OSS documentation and found consistent, listed so a reader
knows they were looked at rather than overlooked:

- the eight `format` values `jpg` `png` `webp` `bmp` `gif` `tiff` `heic` `avif`
- `format,gif` keeping a non-GIF source in its own format
- transparency filling white on JPEG output
- `quality,Q_100`
- the `info` field shape, key order, `{"value": "..."}` wrapping, all-string
  values, and `jpg` rather than `jpeg` in `Format`
- `average-hue` returning bare `0xRRGGBB` as plain text, not JSON
- `info` and `average-hue` being terminal — neither can be chained with a
  transform

## Sources

- [对图片进行格式转换](https://help.aliyun.com/zh/oss/user-guide/convert-image-formats-2)
- [查询图片的EXIF信息](https://help.aliyun.com/zh/oss/user-guide/query-the-exif-data-of-an-image-4)
- [OSS图片处理常见问题及处理方法](https://help.aliyun.com/zh/oss/user-guide/faq-2)

## Identity requests and metadata

Equal-size resize or same-format requests still apply metadata and color-profile
stripping by default. A cache miss can return original bytes only when both
`IXOSS_STRIP_METADATA=false` and `IXOSS_STRIP_COLOR_PROFILE=false`, and all
actions preserve dimensions and format. This explicit shortcut preserves EXIF,
including GPS, orientation, color profiles and animation. Unprocessed original
requests always preserve original bytes. Cache hits precede identity probing.

Extra query parameters (cache-busters and analytics tags) are ignored, preserved
on path redirects, and excluded from signatures and processed-cache identity.
Invalid query encoding and invalid processing options still return 400.
