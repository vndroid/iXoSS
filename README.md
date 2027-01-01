# iXoSS

An image service that speaks the Alibaba Cloud OSS `x-oss-process` URL grammar,
built on libvips. The image engine is ported from
[imgproxy](https://github.com/imgproxy/imgproxy) (Apache-2.0); see `NOTICE`.
iXoSS itself is AGPL-3.0 — see `LICENSE`, and the License section at the end
for why those two go together.

iXoSS is an independent project and is not affiliated with Alibaba Cloud. "OSS"
refers only to the `x-oss-process` URL grammar it implements.

Version: **0.8.2**. The project is in initial development;
interfaces may change before 1.0.0. Releases published by GitHub Actions report
the `RELEASE` channel and ship as
`ghcr.io/vndroid/ixoss:<app-version>-alpine<alpine-version>`; builds you
make yourself default to `DEVELOPMENT`. See [Releases](https://github.com/vndroid/iXoSS/releases).

Status: **working.** `resize`, `crop`, `indexcrop`, `trim`, `rotate`,
`auto-orient`, `blur`, `sharpen`, `pixelate`, `bright`, `contrast`, `circle`,
`rounded-corners`, `watermark`, `quality`, `format`, `interlace`, `info` and
`average-hue` are served over HTTP from a local directory,
with a bounded disk cache, request coalescing,
a concurrency limit, `Accept`-based format negotiation and optional HMAC request
signing.

**Migrating from OSS?** `DIFF.md` is the checklist of everywhere the two differ:
what is missing, what is added, which numbers are approximations rather than
matches, and where the limits sit.

## Usage

Run `ixoss --version` or `ixoss -v` to print the version, build channel, UTC
build time, Git revision, platform and Go runtime, then exit without requiring
`IXOSS_ROOT` or starting the image engine. Terminal output highlights labels
in cyan (`#22d3ee`); redirected output, `NO_COLOR=1` and `TERM=dumb` use plain text.
Build metadata defaults to DEVELOPMENT/unknown for direct Go builds. Docker
records the UTC build time and accepts `CHANNEL`, `BUILD_DATE` and `REVISION`
build arguments; pass `--build-arg REVISION="$(git rev-parse HEAD)"` when building
from a clean checkout. Direct Go builds also use embedded VCS metadata when
available. The project version is maintained in `cmd/ixoss/version.go`.

```sh
IXOSS_ROOT=/srv/images \
IXOSS_CACHE_DIR=/var/cache/ixoss \
IXOSS_BIND=127.0.0.1:8080 \
  ixoss
```

```
GET /photo.jpg                                    the source, untouched
GET /photo.jpg?x-oss-process=image/format,avif
GET /photo.jpg?x-oss-process=image/resize,w_800
GET /photo.jpg?x-oss-process=image/resize,m_fill,w_200,h_200/quality,q_80/format,avif
GET /photo.jpg?x-oss-process=image/info           JSON metadata
GET /healthz                                      liveness
GET /readyz                                       readiness
```

Requests with repeated path slashes receive a `308` redirect to a canonical
URL: `//` becomes `/`, and `//sub//photo.jpg` becomes `/sub/photo.jpg`. Only
`x-oss-process` and `x-ixoss-signature` affect processing and authentication, and
each may appear at most once or the request receives `400`. Other
parameters are ignored without a redirect. Invalid processing options receive
`400` before any path redirect. Query pairs keep their original order and URL
encoding, including readable `/` and commas. Required escapes such as `%26`,
`%23` and `%2B` remain intact. Malformed query encoding, unescaped semicolons or
characters invalid in a URI query receive `400`. Signatures cover the path with
repeated slashes collapsed, so they remain valid after the redirect. Re-sign
older URLs whose signatures were generated from paths containing repeated
slashes.

The request path is percent-decoded exactly once: `a%2520b.jpg` names the file
`a%20b.jpg`. Watermark object keys are not percent-decoded at all.

A decoded path segment made only of two or more dots, such as `..`, `%2e%2e` or
`...`, is refused with `404 NoSuchKey`; watermark object keys follow the same
rule. It is not collapsed, so a proxy that only allows `/public/` cannot
be bypassed with `/public/../private/`. A single `.` and names that merely
contain dots, such as `..photo.jpg`, are served normally.

### Response headers and conditional requests

All responses include `X-Content-Type-Options: nosniff`. Errors, health checks,
and canonical redirects use `Cache-Control: no-store`. Successful image,
metadata and average-hue responses default to `public, max-age=300` (five
minutes), configurable through `IXOSS_CACHE_CONTROL`. For content-hashed or
versioned URLs, `public, max-age=31536000, immutable` can be configured explicitly.
An empty `IXOSS_CACHE_CONTROL` sends no `Cache-Control` on them at all, which
leaves the policy to the CDN or proxy in front.
Previously cached responses keep their old lifetime until they expire or are
purged; changing the server policy does not evict browser or CDN caches.

Original files and explicitly enabled original-byte shortcuts use weak ETags based on
file identity, size and nanosecond mtime;
replacing a file must update its mtime. Processed images, info JSON and
average-hue results use strong SHA-256 ETags of the actual response bytes.
GET and HEAD accept `If-None-Match` (including weak tags, lists and `*`) and
return a bodyless `304` when the selected representation matches. Authorization,
parameter validation and resource checks happen before conditional responses.
`304` retains the ETag, cache policy and, for `format,auto`, `Vary: Accept`.

Original files and original-byte shortcuts include `Last-Modified` from the
source file and honor `If-Modified-Since` when `If-None-Match` is absent.
They advertise `Accept-Ranges: bytes`. A satisfiable byte range on GET
returns `206 Partial Content`. A range outside the file returns `416` with
`Content-Range: bytes */<size>`. HEAD ignores the Range header, and a weak
ETag in `If-Range` falls back to the full response. Generated representations
continue to use their content ETags and return full bodies for GET requests.

A HEAD request that requires processing does the same work as GET and
returns the same status and headers, including the content ETag and output
length, without the body. On a cache miss it encodes the image and stores the
result, so the GET that follows is a cache hit. Conditional requests save
response bandwidth; an uncached processed request still needs to produce the
output to calculate its content ETag.

### Unchanged image requests

A chain containing only `resize` and/or `format` returns the original bytes when
all requested actions preserve the source dimensions and format. The check runs
only after a disk cache miss, and only when both
`IXOSS_STRIP_METADATA=false` and `IXOSS_STRIP_COLOR_PROFILE=false`. It does not
encode or write a new entry, and reports `X-IXoSS-Cache: BYPASS`. Original
requests without processing parameters report the same marker, including GET,
HEAD and conditional `304` responses.

For a 700x500 JPEG, `image/resize,w_700`, `image/resize,w_700,h_500`,
`image/format,jpg` and `image/resize,w_700/format,jpg` all qualify when both
stripping settings are disabled. With the default
stripping settings, they use normal processing and remove metadata even when
the requested dimensions match.
A resize blocked by the default `limit_1` rule also qualifies. An image larger
than `IXOSS_MAX_RESULT_DIMENSION` does not, since it is scaled down. `format,auto`
qualifies only when its negotiated format (or source fallback) is unchanged;
it still sends `Vary: Accept`. Of several `format` actions only the last one is
looked at. The `format,gif` compatibility rule continues to
preserve non-GIF source formats.

Quality, crop, rotation, watermark and all other actions keep the normal
processing path, even if the output dimensions match. When explicitly enabled, passthrough retains the
original metadata, color profile, orientation and animation bytes instead of
applying the processor's default cleanup, quality or preferred-format settings.
GET and HEAD share the original file's weak ETag and length, including `304`
conditional responses. Parameter/signature validation, source byte limits and
known source pixel limits still apply.

Dimensions normally come from the header. Containers without a supported header
parser may require reading the source and loading metadata to confirm the size;
this does not transcode the image. If an unchanged result cannot be confirmed,
the request continues through the regular processing path.

### Supported actions

Actions are carried out in the order they are written, as in OSS:
`resize,w_200/crop,w_100,h_100` crops the resized image,
`crop,w_100,h_100/resize,w_200` resizes the crop, and two of a kind are both
done. `format`, `quality`, `interlace` and `auto-orient` concern the request as
a whole and count wherever they stand.

The order also decides the cost. A `resize` at the front lets the file be
decoded at a smaller scale and leaves the rest less to do; what stands before it
is done at full size. On a 24 MP photo `resize,w_400/watermark,…` took 75 ms and
`watermark,…/resize,w_400` 177 ms.

**`resize`** — `m_` mode, `w_`/`h_` box, `l_` longest side, `s_` shortest side,
`p_` percent, `limit_0|1`, `color_RRGGBB`.

| mode | meaning |
|---|---|
| `lfit` *(default)* | fit inside w×h, keep aspect |
| `mfit` | cover w×h without cropping, so one side overflows |
| `fill` | cover w×h then centre-crop to exactly w×h |
| `pad` | fit inside w×h then pad to exactly w×h with `color_` (default white) |
| `fixed` | force exactly w×h, ignoring aspect |

`limit_1` is the default and matches OSS: if honouring the request would enlarge
the source, the source is returned unchanged. `limit_0` allows upscaling.

The side a request leaves out, a percentage, and whether a resize enlarges are
worked out from the image as it is by then: upright by its EXIF orientation, and
as the actions before the resize left it.

A resize produces at most 16,384 pixels a side and 16,777,216 (4096×4096) in
all, and `w_`, `h_`, `l_` and `s_` stop at 16384, as in OSS; past that the
answer is `400 InvalidArgument`. It counts for shrinking too, but not for a
resize that changes nothing, such as one `limit_1` leaves alone. A free `rotate`
after the resize may grow the canvas to twice that area.
`IXOSS_MAX_RESULT_DIMENSION`, when set, scales the final result down first; a
resize with a `crop`, a `circle` or a `rotate` by a multiple of 90 after it is
not final.

**`crop`** — `w_`/`h_` size, `x_`/`y_` offset, `g_` anchor
(`nw` *(default)* `north` `ne` `west` `center` `east` `sw` `south` `se`).
A crop larger than the image is clamped to the image, as in OSS. One that reaches
past an edge is moved back inside, where OSS cuts it short or answers `400`: see
[DIFF.md](DIFF.md#crop).

**`rotate`** — `0..360`, clockwise, as in OSS.

A multiple of 90 is a lossless transpose and keeps the frame. Any other angle is
a resample: the canvas grows to the bounding box of the rotated rectangle, and
the corners it exposes are transparent — or the background colour when the
output format has no alpha, which is what OSS does. A 300×200 source at 45°
comes out 354×354, and `rotate,45/format,jpg` has white corners.

A free rotation after a resize keeps all of the resized image:
`resize,m_fill,w_100,h_100/rotate,45` gives a 141×141 result, not a 100×100 one
with its corners sheared off. `rotate,45/resize,m_fill,w_100,h_100` does give
100×100.

**`auto-orient`** — `0` or `1`: whether to apply the EXIF orientation tag.
Default 1, same as OSS.

**`blur`** — `r_1..50`, `s_1..50`. Both are required, as in OSS, but only `s_`
(the standard deviation) reaches the pipeline: libvips' gaussian blur takes a
sigma and derives its own kernel radius, so `r_` is accepted for URL
compatibility and does not change the output.

**`indexcrop`** — `x_<size>,i_<index>` or `y_<size>,i_<index>`. Cuts the image
into slices of `size` pixels along one axis and keeps the `index`-th, 0-based.
Despite the name, `x_`/`y_` are the slice width/height, not a count. A final
short slice is kept rather than discarded, as in OSS.

**`sharpen`** — `50..399`. OSS does not say what the number means; the pipeline
takes a gaussian sigma, so this maps `v/100`, putting OSS's recommended 100 at
sigma 1. A calibration, not a specification — output will not be bit-identical
to OSS.

**`pixelate`** — `1..1000`, the block edge in source pixels: `pixelate,8`
averages every 8×8 block. `1` is a no-op rather than an error, so a caller
computing the block size from a zoom level need not special-case the smallest.

> `pixelate` is an **iXoSS addition**, not an OSS action — OSS's effect list has
> blur, sharpen, bright and contrast but no pixelate. It is here because it is
> the one effect that reliably makes a face or a plate unreadable without
> leaving a recoverable original; a blur strong enough to do that usually ruins
> the rest of the frame.

**`trim`** — `t_0..254` threshold (default 10), `c_RRGGBB` border colour,
`eh_0|1` / `ev_0|1` equal-sides. Removes a uniform border.

Omitting `c_` detects the colour from the image's own border, which is what you
want almost always; giving it trims that colour specifically and leaves anything
else alone. `eh_1`/`ev_1` remove the *same* amount from opposite sides, keeping
the subject centred rather than flush. An image less than 3 pixels wide or high
is left as it is.

> `trim` is an **iXoSS addition**, not an OSS action. It earns its place because
> it fixes a class of source file rather than restyling it: screenshots and
> exported logos routinely carry a band of background that no amount of resizing
> removes, and trimming at serve time avoids re-cutting the originals.

**`bright`** — `-100..100`, `0` unchanged. The value becomes an offset on the
0..255 scale (`v * 2.55`), so `bright,100` is white and `bright,-100` is black.

**`contrast`** — `-100..100`, `0` unchanged. Mapped through the standard contrast
curve `259*(c+255) / (255*(259-c))` with `c = v * 2.55`: `-100` collapses to a
flat mid-grey, `100` reaches ~129x and acts as a threshold. A plain linear
multiplier would waste the positive half — doubling contrast is barely visible,
and the interesting values all sit above 4x.

> Both are calibrations, not specifications: OSS states the ranges but not the
> units, so output will not be bit-identical to OSS. Alpha is left alone, so
> brightening a transparent PNG does not make it opaque. When both are given they
> are folded into **one** linear pass, which matters: applied separately, a
> `contrast,-100/bright,50` chain would clip twice.

**`circle`** — `r_1..4096`. Returns a `(2r+1)`-square containing the inscribed
circle. A radius past what the image can hold is clamped to the largest
inscribed circle, as in OSS — a 300×200 source with `circle,r_4096` gives
199×199, i.e. `r = (min edge - 1) / 2`.

**`rounded-corners`** — `r_1..4096`. Keeps the frame and rounds the corners; the
radius is clamped to half the shorter side, at which point the shape is a
stadium.

> Both cut transparent pixels out of the result, so the output format matters:
> PNG and WebP keep the transparency, JPEG gets the background colour (white by
> default) — OSS behaves the same way. `circle/format,auto` therefore negotiates
> to an alpha-capable format rather than JPEG. An image that was *already* partly
> transparent stays that way: the mask multiplies into the existing alpha instead
> of replacing it.
>
> The mask is arithmetic — a signed-distance field evaluated with libvips
> operations — rather than a rasterised shape, so it needs nothing from librsvg
> and gets a one-pixel antialiased arc for free.

**`watermark`** — an image, a line of text, or both side by side. Every
parameter OSS documents is accepted.

| | |
|---|---|
| `image_` | base64url of an object key |
| `text_` | base64url of UTF-8 text, at most 7 CJK or 14 other characters |
| `t_0..100` | opacity, default 100 |
| `g_` | anchor, default `se` |
| `x_`/`y_0..4096` | offset from the anchored edges, default 10; from the centre line where the anchor is centred, default 0 |
| `voffset_-1000..1000` | offset from the centre line, for the middle row of anchors, default 0 |
| `P_1..100` | scale an image watermark to a percentage of the base image |
| `fill_0|1` | tile the watermark across the whole image |
| `padx_`/`pady_0..4096` | gaps between tiles |
| `type_` | base64url of a font name, default `wqy-zenhei` |
| `color_RRGGBB` | text colour, default black |
| `size_1..1000` | text size in pixels, default 40 |
| `shadow_0..100` | drop-shadow opacity, default 0 |
| `rotate_0..360` | rotate the text |
| `order_0|1` | which of image and text comes first, default image |
| `align_0|1|2` | top / middle / bottom, default bottom |
| `interval_0..1000` | gap between image and text |

The object key is read from the same root as the image, through the same
resolver, so traversal and symlink escapes are refused there too. All four
base64 spellings (raw/padded × url/standard alphabet) are accepted.

Image, text and combined watermarks share a bounded in-memory LRU (64 entries,
64 MiB by default). A text watermark's key covers all rendering parameters;
repeated identical requests reuse it, while arbitrary new strings can only
evict older entries. Text is escaped before Pango rendering, so markup in a
request cannot override the checked font size.

Watermark text is limited to 14 display columns: an East Asian wide or
fullwidth character (CJK, kana, Hangul, fullwidth forms, emoji) counts as two,
any other character as one. That allows 7 Chinese characters, 14 Latin ones,
or a mix such as `版权 iXoSS 012`. Longer or non-UTF-8 text is a `400
InvalidArgument`. Pango and its bidi pass (fribidi) run in cgo where
`IXOSS_PROCESS_TIMEOUT_MS` cannot interrupt them, so the cap keeps their work
fixed rather than proportional to the request.

Combinations that cannot all be honoured are refused rather than half-applied:
`y_` with `voffset_` (both are the vertical offset), `g_`/`x_`/`y_` with
`fill_1` (which has no anchor), `padx_`/`pady_` without it, `P_` without an
image, the text parameters without text, and `order_`/`align_`/`interval_`
without both.

> Two things about text cannot match OSS byte for byte. **Which font a name
> resolves to** is the host's fontconfig, not ours: OSS's identifiers are mapped
> onto family lists with a generic fallback, and an unlisted name is passed
> through so a deployment can ask for a font it has actually installed. And the
> **drop shadow's geometry** is a calibration — OSS's `shadow_` gives only its
> transparency, so the offset and blur are scaled from the font size here.

**`format`** — `jpg` `jpeg` `png` `webp` `gif` `avif` `heic` `jxl` `tiff` `bmp`,
plus **`auto`**.

`format,gif` follows OSS's unusual compatibility rule: a GIF source remains
GIF, while any other source keeps its own format. It does not quantize a JPEG,
PNG or WebP into GIF.

`format,auto` is an iXoSS addition, not an OSS action. It picks the acceptable,
available format with the client's highest `q` value — AVIF wins ties over WebP
— then falls back to the source's own format, or to PNG where a `circle`,
`rounded-corners` or free `rotate` leaves transparent corners that format cannot
hold, and sets `Vary: Accept`. It exists
because the alternative is a `<picture>` element with an AVIF `<source>` and a
fallback, hand-written at every call site and stale the moment browser support
moves. Of several `format` actions in a chain the last one counts, `auto`
included.

Wildcards are ignored on purpose: every browser sends `*/*`, and treating that
as "AVIF is fine" would send AVIF to clients that cannot read it. JPEG XL is not
a candidate — at ~15% support it would mean encoding a format almost nobody can
read, and it is the slowest of the three to produce. Ask for it explicitly.

**`quality`** — `Q_1..100` (absolute) or `q_1..100`.

> **`q_` is an approximation.** In OSS, `q_n` is *relative*: for JPEG it means n
> percent of the source's own quality, while `Q_n` is absolute. Recovering a
> source's quality means reading back its quantisation tables, which libvips does
> not expose, and rejecting `q_` would break the spelling most OSS URLs use. So
> iXoSS treats both as absolute. For a source saved near iXoSS's default
> quality the two agree closely; for a heavily-compressed source, `q_n` here
> produces a larger file than OSS would.

**`interlace`** — `0` or `1`. `1` encodes the result so a browser can paint it
progressively as it downloads.

OSS documents this for JPEG only, where it means a progressive scan order.
iXoSS applies it to PNG as well, where the equivalent is Adam7 interlacing:
the caller is asking for the same behaviour and the encoder has it. On any other
output format it does nothing. Absent, the process-wide
`IXOSS_JPEG_PROGRESSIVE` / `IXOSS_PNG_INTERLACED` settings apply — the action
overrides them per request rather than replacing them.

**`info`** — terminal, cannot be chained with transforms (same rule as OSS).

`image/info` returns the OSS shape, every value a string:

```json
{
  "FileSize": {"value": "17947"},
  "Format": {"value": "jpg"},
  "FrameCount": {"value": "1"},
  "ImageHeight": {"value": "267"},
  "ImageWidth": {"value": "400"}
}
```

When the source carries EXIF, its tags are merged into the same object, as OSS
does — `Make`, `Model`, `DateTime`, `Orientation`, `LensModel`, the GPS block and
so on. Tags come from JPEG's `APP1`, PNG's `eXIf` chunk and WebP's `EXIF` chunk
directly; for AVIF, HEIC, JXL and TIFF they come from libvips, which hands back
the same bare TIFF block whatever the container wrapped it in. The five fields
above are unconditional. `ResolutionUnit`, `XResolution` and `YResolution` are
added only when the source actually carries JFIF, EXIF or PNG `pHYs` resolution
metadata. Parsing PNG EXIF is an iXoSS extension; OSS currently documents PNG
as a supported info container but does not expose its EXIF tags.

> Two deliberate differences, both about *formatting* rather than which tags
> appear. Values are rendered from the raw EXIF types — `GPSLatitude` is
> `"39/1 54/1 2668/100"`, where OSS runs the same tags through exiv2's
> pretty-printer and says `"39deg 54' 26.68\""`. And tags with no standard name,
> along with `UNDEFINED`-typed ones such as `MakerNote`, are skipped rather than
> emitted as hex blobs.

`info` describes the *source object*, so `FrameCount` is the file's own frame
count even where the pipeline could not produce that many — see the APNG note
below, where a transform that would have had to flatten is refused instead.

`info` answers from the first 64 KiB of the file wherever it can — that is the
point of the endpoint, and it is what makes it far cheaper than fetching the
image. Three cases cannot be answered that way and fall back to a libvips
header load, which reads the file in place, only as much of it as the format's
loader needs:

- a container with no header walk here: AVIF, HEIC, JXL, TIFF, BMP;
- a JPEG whose `SOF` marker sits past 64 KiB — a large EXIF thumbnail plus a
  segmented ICC profile is enough, and no camera has to do anything unusual to
  produce one;
- an animated WebP, or a GIF whose blocks outrun the window, where the geometry
  is known but the frame count is not. WebP has no frame-count field at all: the
  frames are `ANMF` chunks, so counting them means walking the file.

How much that load reads depends on the format. libvips reads all of a WebP,
a GIF or a JPEG XL file to count its frames, so for them
`IXOSS_MAX_SOURCE_BYTES` decides by size, before anything is read: over it, a
WebP or GIF skips the refinement and is served the frame count the header walk
found as a floor, and a JPEG XL, which has no header walk to fall back on, gets
`413`. The other loaders read their headers — a few kilobytes, even of a
multi-gigabyte TIFF — so a source over the limit is answered all the same. Whatever the format, a fallback that
reads more than `IXOSS_MAX_SOURCE_BYTES` stops there with `413`, the same
answer a transform of the source gets. A large JPEG the header walk can answer
never reaches the fallback at all.

The fallback takes a processing slot. A request that cannot have one gets `503`
with `Retry-After`, like a transform, and not the floor.

### Animation

An animated source keeps its animation through `resize`, `crop`, `watermark`
and the rest, as it does on OSS, as long as the output format can hold one.
Two can: WebP and GIF. Everything else is a still, so `format,jpg` and
`format,avif` flatten to the first frame — AVIF included, because libvips
writes single-image HEIF only. `format,auto` passes over AVIF for an animated
source, and picks WebP where the client accepts it.

`IXOSS_MAX_ANIMATION_FRAMES` caps the length at 300 frames, and a source with
more is **refused** with `422`, naming both numbers:

```
{"Code":"InvalidImage","Message":"Source animation has 400 frames, limit is 300"}
```

Refusing rather than trimming is the point. Trimming is what this used to do —
load the first N frames and carry on — and it produced a well-formed animation
of the wrong length with nothing to say so, which is the one outcome a caller
cannot detect. `image/info` reports the source's real frame count, so trimming
also left the two endpoints contradicting each other. Only animated *output*
is affected: the same over-long GIF asked for as JPEG or AVIF is a still and is
served normally.

> The default departs from imgproxy's, which is `1` — "never animate". That is
> a reasonable default for a proxy pointed at the open internet and the wrong
> one here. Raising it does not loosen anything: the real budget is
> `width x height x frames` against `IXOSS_MAX_SRC_RESOLUTION`, the same
> product OSS bounds and now the same 250 MP. At 300 frames that refuses
> anything past roughly 912x912 per frame, whatever the frame cap says. What
> the cap governs is the per-frame overhead a pixel count cannot see — a
> small, endless animation. `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION` can add a
> per-frame limit on top; unlike imgproxy, it never replaces the total budget.
> Results are held to the same budget, so rotating a source or enlarging every
> frame of an animation cannot ask for more pixels than a source may have; such
> requests get `422`. A single resized image has a tighter bound, given under
> [`resize`](#supported-actions).

One surprise worth knowing about: the output can have **fewer** frames than the
source, without anything having been dropped. libwebp merges a frame identical
to its predecessor into it and extends that frame's duration. A 300-frame GIF
whose palette quantisation made some neighbours identical came out as a
294-frame WebP here — both 12,000 ms long, and visually the same animation.

#### APNG

The header parser reads the APNG frame count from the `acTL` chunk for
`image/info`. The Docker build uses libvips 8.19.0 with an APNG-capable libpng,
so conversion to an animated format such as WebP can preserve the frames.
The same animation limits apply as for GIF and WebP input.

On builds that can only load the default PNG image, an explicit request for an
animated format returns 422 when the container reports additional frames.
Still output and automatic format selection remain available.

**`average-hue`** — terminal, like `info`, and the response is **plain text**,
not JSON, because that is what OSS returns:

```
0x285ac8
```

Unlike `info` this needs the pixels, so it decodes the image — one decode, no
resize and no encode, for an eight-byte body. Only the first frame of an
animation is read. The answer is stored in the disk cache like a transformed
image, and concurrent requests for it share one decode; `X-IXoSS-Cache` reports
`MISS`, `HIT` or `COALESCED`.

> **Transparency is weighted, not ignored.** A logo on a transparent field is
> stored as mostly transparent *black*, and a flat mean of those pixels answers
> "black" for an image a person would call green. iXoSS premultiplies and
> divides by the summed alpha, so a green mark on transparency reports green. For
> a fully opaque image the two are identical, so this only changes the answer
> where the flat mean was wrong.

Errors use the OSS envelope, so a client written against OSS parses them
unchanged:

```json
{"Code": "InvalidArgument", "Message": "unsupported format \"tga\""}
```

### Configuration

An empty value leaves a number or a switch at its default, so
`IXOSS_AVIF_SPEED=` in a Compose file is the same as leaving it out. A value
that does not parse, such as `10G` for a byte count, stops the start with an
error naming the variable; it never runs with the default instead.

| variable | default | meaning |
|---|---|---|
| `IXOSS_ROOT` | *(required)* | directory images are served from |
| `IXOSS_CACHE_DIR` | *(unset — no cache)* | where transcoded results are stored; changing an output or pixel limit setting starts new entries |
| `IXOSS_STYLES` | *(unset)* | JSON file mapping style names to `image/...` chains; loaded and validated at startup |
| `IXOSS_PASSTHROUGH_NON_IMAGES` | `false` | allow the original-object endpoint to serve bytes that are not a registered image type; otherwise return `415` |
| `IXOSS_BIND` | `:8080` | listen address; an empty value means the default |
| `IXOSS_MAX_CONNECTIONS` | `1024` | open client connections on the image listener; further clients wait; `0` removes the bound |
| `IXOSS_CONCURRENCY` | `GOMAXPROCS` | simultaneous image decodes and encodes |
| `IXOSS_MAX_QUEUE` | `256` | requests waiting for one of those slots; `0` removes the bound |
| `IXOSS_MAX_SOURCE_BYTES` | `104857600` | reject larger sources |
| `IXOSS_WATERMARK_DATA` | *(unset)* | base64-encoded fixed watermark image |
| `IXOSS_WATERMARK_PATH` | *(unset)* | local fixed watermark file at startup |
| `IXOSS_WATERMARK_URL` | *(unset)* | HTTP(S) URL fetched once at startup |
| `IXOSS_PROCESS_TIMEOUT_MS` | `20000` | per-request deadline, covering the wait for a slot and the processing |
| `IXOSS_CACHE_CONTROL` | `public, max-age=300` | successful response cache policy; empty sends none |
| `IXOSS_CORS_ORIGINS` | *(unset — CORS off)* | comma-separated HTTP(S) origins, or `*` for public reads |
| `IXOSS_CACHE_MAX_BYTES` | `1073741824` (1 GiB) | maximum cached file bytes, zero disables the size bound |
| `IXOSS_CACHE_MAX_AGE_HOURS` | `0` *(no age bound)* | evict entries untouched for longer |
| `IXOSS_CACHE_EVICT_INTERVAL_MIN` | `10` | how often to sweep; a write refused because the cache is full starts a sweep sooner, at most every 30 seconds |
| `IXOSS_AVIF_SPEED` | `8` | 0 slowest/smallest .. 9 fastest/largest |
| `IXOSS_MAX_ANIMATION_FRAMES` | `300` | refuse animations longer than this |
| `IXOSS_MAX_SRC_RESOLUTION` | `250` *(megapixels)* | refuse sources and results of more pixels than this, counting every frame |
| `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION` | `0` *(off)* | also refuse animations with any frame of more megapixels than this |
| `IXOSS_MAX_RESULT_DIMENSION` | `0` *(off)* | scale results down so neither side exceeds this many pixels; `circle`, `rounded-corners`, `blur` and `pixelate` shrink with them |
| `IXOSS_MAX_WATERMARK_RESOLUTION` | `8` *(megapixels)* | refuse a watermark of more pixels than this — see [Watermark limits](#watermark-limits) |
| `IXOSS_MAX_WATERMARK_BYTES` | `16777216` | refuse a watermark larger than this on the wire |
| `IXOSS_WATERMARK_CACHE_BYTES` | `67108864` | total memory the watermark cache may hold |
| `IXOSS_KEY` | *(unset — no signing)* | hex HMAC key, comma-separated for rotation |
| `IXOSS_SALT` | *(unset — no signing)* | hex HMAC salt, one per key |
| `IXOSS_SIGNATURE_SIZE` | `32` | bytes of the HMAC kept, 16..32 |
| `IXOSS_TRUSTED_SIGNATURES` | *(unset)* | signature strings accepted verbatim for **any** path and chain — see [Trusted signatures](#trusted-signatures) |
| `IXOSS_LOG_LEVEL` | `info` | debug / info / warn / error, in any case |
| `IXOSS_ACCESS_LOG` | `true` | one log line per request |
| `IXOSS_METRICS_BIND` | *(unset)* | separate listen address for `/metrics`; unset serves no metrics |
| `IXOSS_ADMIN_BIND` | *(unset)* | separate management address, for example `127.0.0.1:9091` |
| `IXOSS_ADMIN_TOKEN_SHA256` | *(unset)* | 64-character hexadecimal SHA-256 digest of the admin token |
| `IXOSS_ADMIN_TOKEN_SHA256_FILE` | *(unset)* | file containing that digest, as an alternative to the environment value |

A source is read only after a slot is held, and then in place, as much of it as
libvips needs, so waiting requests cost little. A request is answered `503
ServiceUnavailable` with `Retry-After` when the queue is full, when no slot frees
up before the deadline, or when its source is rewritten in place while it is
read, since the result could hold parts of both versions; writing a new file and
renaming it over the old one avoids that. It gets `504 RequestTimeout` when
processing itself runs past the deadline. Identical requests share one
piece of work, which is abandoned only when every client waiting for it has gone.
Cache hits, original files and header-only `info` need no slot.

`IXOSS_ROOT` is required and must name an existing directory.
If the configured root symlink changes targets, readiness fails until restart.
Decoded processing chains (including style definitions) allow up to 64 KiB,
64 actions and 64 parameters per action. Longer chains return HTTP 400.
Each response write of up to 64 KiB has a 30-second deadline. Active downloads
can continue past 30 seconds. The processing deadline also applies when
`image/info` needs libvips. Explicit image watermark cache keys track the
file identity, size and modification time. Use atomic replacement when changing
a watermark while preserving its size and timestamp.

Saved styles use `?x-oss-process=style/thumb` (not combined with other actions).
For example, set `IXOSS_STYLES=/etc/ixoss/styles.json` and put this in the file:

```json
{"thumb":"image/resize,w_200/quality,q_80","hero":"image/resize,w_1600/format,auto"}
```

Names contain 1–63 ASCII letters, digits, `_`, `-` or `.`. Definitions cannot reference
another style. Invalid definitions prevent startup; edits take effect after a
restart. Cache entries are keyed by the expanded chain, so changing a style
does not reuse its previous output. Signed URLs still sign the public alias
(`style/thumb`): changing a definition also changes what an existing signed
URL requests.
An external CDN or browser can still hold the old response under the same URL,
until its cache lifetime expires. Use versioned style names
(for example `thumb-v2`) or purge external caches when changing a definition.

### Operating

**Access log.** Each request writes one `msg=request` line with the method,
path, status, body bytes, duration, peer address, the `x-oss-process` value and
the cache status. `forwarded_for` repeats the `X-Forwarded-For` header as
received, and `client_gone` marks a client that hung up. No other query
parameter is logged, including `x-ixoss-signature`. Probe requests are logged
only at `debug`. At `IXOSS_LOG_LEVEL=debug` the line also carries `host`,
`proto`, the `local` address, `query_keys` (the other query parameter names,
without values), a fixed set of request headers under lower-case names
(`user-agent`, `referer`, `accept`, `accept-encoding`, `origin`, `range`,
`if-none-match`, `if-modified-since`, `forwarded`, `x-forwarded-host`,
`x-forwarded-proto`, `x-forwarded-port`, `x-real-ip`, `via`) and the response's
`resp_content-type` and `resp_etag`. `referer` is logged without its query,
fragment and user information. `Authorization`, `Cookie` and other headers
are never logged.

**Probes.** `GET /healthz` is liveness: libvips answers. `GET /readyz` is
readiness: libvips answers, `IXOSS_ROOT` can be listed and, when caching, a file
can be written to `IXOSS_CACHE_DIR`. A failure is `503` with `not ready:` and
one of `libvips`, `source` or `cache`; the cause is logged. Both are exempt from
signing, so an object named `healthz` or `readyz` at the root cannot be served.
The probe checks directory access. It cannot verify that the intended filesystem is mounted.

**Stuck libvips.** `IXOSS_PROCESS_TIMEOUT_MS` stops libvips between the pieces
of an image it computes, but a single call into a codec runs to its end: a
100 MP HEIC result runs on past any deadline, and a call that never returns,
such as a decoder caught in a loop by a malformed file, keeps its processing
slot for good. A watchdog counts a slot held five minutes past
`IXOSS_PROCESS_TIMEOUT_MS` as stuck and logs the request holding it. The server
keeps serving with the slots left, and `ixoss_processing_slots_stuck` says how
many are gone. Once every slot is stuck, or a probe has been inside libvips
that long, nothing that needs libvips can run: `/healthz` and `/readyz` answer
`503`, and five seconds later the process exits with status 1, so that a
restart policy brings up a new one, such as the Compose example's
`restart: unless-stopped`, systemd's `Restart=on-failure` or an orchestrator.
Docker does not restart a container for failing its health check. Probes that
arrive while one is still inside libvips wait for it instead of starting
another. With `IXOSS_PROCESS_TIMEOUT_MS=0` the watchdog is off.

**Metrics.** Set `IXOSS_METRICS_BIND`, for example `127.0.0.1:9090`, to serve
Prometheus text format at `/metrics` on that address only. It has no
authentication; do not publish it. Series include
`ixoss_http_requests_total{method,code}`,
`ixoss_cache_responses_total{status}`, request and processing duration
histograms, `ixoss_processing_slots`, `ixoss_processing_slots_in_use`,
`ixoss_processing_slots_stuck`, `ixoss_processing_queue_length`,
`ixoss_processing_rejections_total{reason}`,
`ixoss_cache_write_errors_total`, libvips memory gauges and `ixoss_build_info`.
Probe requests are not counted.

**Cache size.** With a disk cache configured, the default is 1 GiB. Writes
that exceed the limit are skipped and the image is still returned. The next
sweep frees space by removing least-recently-used entries. Retired cache files
count until reclaimed. The byte limit is enforced even with sweeps disabled.

### Purging the processed image cache

Set `IXOSS_ADMIN_BIND` and exactly one digest source to enable the management
listener. It requires `IXOSS_CACHE_DIR`. Generate a random 32-byte token,
encode it as hex, and hash the exact encoded string sent by clients. Store the
digest in the environment or in a file readable by the container user. The
client keeps the original token. Restart iXoSS after rotating the digest.

Send an empty `POST /admin/v1/cache/purge` to the management listener with
`Authorization: Bearer <original-token>`. Keep the listener off public
networks and use HTTPS for calls across hosts. The image and metrics listeners
have no purge endpoint.

A successful request returns `200` and
`{"status":"purged","scope":"processed_disk_cache","cleanup":"scheduled"}`.
New requests use an empty cache immediately. Older transfers can finish, and
old entries are removed in the background. The active generation survives
restart. Each iXoSS instance must have its own cache directory. Purge covers
only the processed disk cache. Cached images at the CDN or in browsers require
their own invalidation.

An invalid token returns `401`. Requests with a body or query return `400`,
other methods return `405`, concurrent switches return `409`, and a failed
generation switch returns `500` while the active cache remains in use.

### Watermark limits

Set one of `IXOSS_WATERMARK_DATA`, `IXOSS_WATERMARK_PATH` or
`IXOSS_WATERMARK_URL` to apply a fixed image watermark to transformed output.
The default watermark fits within 25% of the output width and height and sits
in the bottom-right corner. A request's explicit watermark takes precedence.
Original downloads and metadata requests are unaffected.

The fixed watermark is loaded at startup under the same size, pixel and
memory limits as request watermarks. The URL has a 10-second timeout and does
not follow redirects. Restart to reload it. A new watermark changes the server
cache key for affected transforms. Invalidate existing CDN copies separately
if the change needs to appear before their cache lifetime ends.

A watermark is a decoration composited onto an image, and it gets its own
budgets rather than the source image's. Three of them, because they stop three
different things:

| variable | bounds | why it is not the others |
|---|---|---|
| `IXOSS_MAX_WATERMARK_RESOLUTION` | one watermark, in pixels | **The one that protects the process.** Bytes and pixels are barely related: a 440 KB PNG of a flat colour decodes to 144 megapixels and cost a measured 444 MB of RSS for one request. No byte limit low enough to be useful catches it, and the source image's own 250 MP budget — right for a photograph, absurd for a logo — let it through. |
| `IXOSS_MAX_WATERMARK_BYTES` | one watermark, on the wire | The cheap check; it needs no decode. |
| `IXOSS_WATERMARK_CACHE_BYTES` | every retained watermark together | A per-item limit bounds one entry and the entry cap bounds how many. Their product is what is actually resident, and 64 entries at the source's 100 MiB limit came to 6.25 GiB. |

Defaults are 8 MP, 16 MiB and 64 MiB, plus a fixed cap of 64 retained
watermarks. 8 MP is a 2828×2828 square or a 4000×2000 banner. Cost scales at
roughly 3 MB of RSS per megapixel, so the default is about 25 MB per concurrent
use — multiply by `IXOSS_CONCURRENCY` before raising it. A watermark past any
of these gets `413 SourceTooLarge`, decided from the header, before anything is
decoded.

The pixel budget covers `text_` too, and has to: `text_`, `size_` and `rotate_`
are free request parameters, so the canvas a text watermark produces is bounded
by no file at all. Before the text cap, `text_<30 chars>,size_1000` was
served at 350 MB of RSS, and `text_<20 chars>,size_1000,rotate_45` was refused by the pipeline only
*after* spending 598 MB — a refusal that costs more than the work it refuses is
not a limit. The budget is now applied before the render (from a deliberate
under-estimate of the canvas, so it never refuses text that would have fitted),
after it, and again after any rotation, since rotating 45° grows the bounding
box by up to half again. Text that clears the estimate but not the real budget
is still rendered before being refused; that residual is bounded by Pango's own
surface limit of roughly 32767 px.

If `IXOSS_WATERMARK_CACHE_BYTES` is set below `IXOSS_MAX_WATERMARK_BYTES`, the
per-item limit comes down to meet it and the server says so at startup: the
total is the memory bound, and a memory bound someone set deliberately should
not be quietly raised by a per-item default.

Concurrent first-time requests for the same watermark are collapsed into one
fetch, so a cold cache and a burst of traffic cost one download rather than one
per request.

Use `IXOSS_MAX_SOURCE_BYTES` to limit source bytes used for processing.
iXoSS returns the original error when a source is unavailable. Use your client
or CDN to serve a placeholder when needed.

### Request signing

Off by default. Set **both** `IXOSS_KEY` and `IXOSS_SALT` (hex-encoded) to require
a valid `x-ixoss-signature` on image requests. Rejected signatures receive
`403` with `{"Code":"AccessDenied","Message":"Forbidden"}`. The health and
readiness probes and the configured corresponding-source download are exempt.
When both variables are unset, signing is disabled. Configure a nonempty salt for every key.

An unsigned instance lets anyone who can reach the port transform any object
under `IXOSS_ROOT`. Configure signing when access needs to be restricted.

```sh
IXOSS_KEY=$(openssl rand -hex 32) IXOSS_SALT=$(openssl rand -hex 32) ixoss
```

The v2 HMAC message starts with `/ixoss-signature-v2` and one NUL byte.
Append the decoded object path after collapsing repeated slashes, then the
unchanged decoded process value. Prefix each field with its decimal byte
length and a colon. The fields for an original image are `10:/photo.jpg0:`.
Other query parameters are ignored and retained on path redirects.

Upgrade signers and servers together and regenerate existing signed URLs.
Use only nonempty entries in key, salt and trusted-signature lists.

`cmd/sign` computes it, reading the same two variables:

```sh
go build -o sign ./cmd/sign
SIG=$(IXOSS_KEY=$KEY IXOSS_SALT=$SALT ./sign '/photo.jpg?x-oss-process=image/resize,w_800')
curl "http://localhost:8080/photo.jpg?x-oss-process=image/resize,w_800&x-ixoss-signature=$SIG"
```

The chain has to match byte for byte, including the order of its own
parameters, because that string is what was signed.

Signatures have no built-in expiry. A CDN or gateway can apply a hotlink policy
or per-client rate limits. iXoSS caps concurrent processing and its waiting queue.

Two details worth knowing. `IXOSS_KEY` and `IXOSS_SALT` are comma-separated
lists, and **any** configured pair validates, so a new key can be rolled out
before the old one is retired. And the rejection body is deliberately the same
for a missing signature, a wrong key and a signature issued for another path —
the real reason goes to the log at debug level, not to the client.

imgproxy signs in the URL path, because its path *is* the request. iXoSS's path
is the object key and nothing else, so the signature is a query parameter rather
than a segment spliced in front of a real filename.

#### Trusted signatures

`IXOSS_TRUSTED_SIGNATURES` is a bypass, not a kind of signature. It is a
comma-separated list, and each entry is compared literally with the decoded
`x-ixoss-signature`; a match serves the request without checking the HMAC. Know these consequences before using it:

- **It covers everything.** An entry is not bound to a path or a processing
  chain. Anyone who learns one can fetch any object under `IXOSS_ROOT` with any
  `x-oss-process` chain, exactly as if signing were off.
- **It never expires.** It stays valid until it is removed from the variable
  and the service restarts; there is no per-entry revocation at runtime.
- **The comparison is not constant-time.** Response timing may reveal how much
  of a guessed value matches an entry. Long random values make that useless.
- **It only matters with signing on.** Without `IXOSS_KEY` and `IXOSS_SALT`
  every request is served anyway, and the list is not consulted.

Treat each entry as a shared secret with full read access. Generate it with
`openssl rand -hex 32`, never a short or memorable word; base64 output can
contain `+`, which a query string decodes as a space. Keep it
in server-side callers only, not in pages or apps, and remember that CDNs,
proxies and browsers can log full URLs even though iXoSS does not log the
parameter. Prefer per-URL HMAC signatures wherever the caller can compute one.

### Cross-origin image requests

Set `IXOSS_CORS_ORIGINS='*'` for a public service, or list specific origins
such as `https://www.example.com,https://app.example.com:8443`. Use scheme,
host and any non-default port. Requests from listed origins vary on `Origin`
for shared caches. A wildcard sends a static header to keep cache sharing.

Browsers can read image and metadata responses through GET or HEAD and can
preflight range and conditional headers with OPTIONS. JavaScript can read
`Accept-Ranges`, `Content-Range`, `ETag` and `X-IXoSS-Cache`. This is for
requests without browser credentials. Image URLs still need valid signatures
when signing is enabled. Probes, the corresponding-source download and the
separate metrics listener keep their existing behavior.

## Why not just run imgproxy

imgproxy already does the transcoding well, but two things don't fit:

- its URL grammar is its own, not `x-oss-process`
- its `/info` endpoint is a **Pro (paid)** feature

So iXoSS keeps imgproxy's libvips layer, which is the part that took years to
get right, and replaces the URL front-end and the info endpoint.

## What was ported, and what was left behind

The whole imgproxy `processing` package is here — resize, crop, gravity, trim,
padding, extend, watermark, filters, colour management, metadata stripping.
What did *not* come with it is the dependency tree.

| | internal packages | Go lines | third-party modules |
|---|---:|---:|---:|
| imgproxy's `processing` closure | 56 | 25,271 | 25 |
| **iXoSS** | **19** | **8,208** | **1** |

The 25 modules include the AWS SDK, Azure SDK, Google Cloud Storage, OpenStack
Swift, OpenTelemetry, Datadog, New Relic, Sentry, Airbrake, Bugsnag, Prometheus
and gopsutil. None of them are needed to process an image. They arrive
transitively along exactly two edges:

    processing -> server    -> monitoring -> every observability backend
    processing -> imagedata -> fetcher    -> storage -> every cloud backend

Cut those two edges and the whole thing collapses. `processing` touches `server`
at three call sites, all of them `server.CheckTimeout(ctx)`; that is now
`internal/timeout`. `imagedata` was rewritten small. The one direct dependency left is
`github.com/trimmer-io/go-xmp`, which `processing` genuinely uses to preserve
XMP metadata.

### Ported from imgproxy

The maintained port is pinned to the **v4.0.17 audit/security baseline**
(`2c89e4ebff3384caf6752db2ec861b4ef5fe675c`), with iXoSS modifications and
selected master changes. The original import did not record its exact revision.
Security review now covers all commits through **v4.0.28**. Backported fixes
include the v4.0.18 BMP RLE8 padding bound, the v4.0.21 BMP/ICO loader
hardening, the v4.0.25 IPTC length check, the v4.0.26 rejection of `..` path
segments and the v4.0.28 five-band source limit; the v4.0.22 BMP decoding fixes are ported too. Docker requires
Alpine's fixed CA bundle and libexpat, uses Alpine's libheif, and builds HarfBuzz.
Other native updates from the upstream base image (through v4.0.17, including
libvips, libjxl and dav1d) were assessed and are not built while source images
are operator-maintained. The original baseline remains unchanged; see
[CHANGE.md](third_party/imgproxy/CHANGE.md) for each release's adopted changes
and fixes that do not apply to this port.
See [the upstream audit](third_party/imgproxy/README.md) and
[version lock](third_party/imgproxy/UPSTREAM.json) for provenance, file hashes
and backported security fixes. This marker is separate from iXoSS's version.

```
internal/processing/     the pipeline, in full
internal/options/        typed option bag used as the pipeline's IR
internal/security/       source-image limits (max resolution, max frames, ...)
internal/vips/           libvips cgo bindings and C helpers, including BMP and ICO codecs
internal/imagetype/      format registry and magic-byte detection
internal/imagemeta/      IPTC and Photoshop metadata blocks
internal/auximageprovider/  watermark source
internal/env/            typed env-var descriptors
internal/bufreader/  internal/errctx/  internal/ioutil/  internal/imath/  internal/ensure/
```

### Written for iXoSS

```
internal/imagedata/      refcounted bytes+format holder
internal/timeout/        the one function iXoSS needed from imgproxy's server package
```

### What was changed relative to imgproxy

1. **`imagedata` rewritten small.** Kept: reference counting and the cancel
   hook — not optional, since `vips.Image.Save()` returns a buffer owned by a
   `VipsTarget` and the attached cancel function is the only thing that frees
   it. Dropped: HTTP download, response limits, streaming providers, and the
   cloud-storage transports behind them.

2. **`vips` no longer imports `imagedata` and `options`.** Coupling was 8 call
   sites. `vips.Image.Save()` lost its `*options.Options` parameter, which
   imgproxy declared but never read (`newSaveOptions(_ *options.Options)`).

3. **`env` lost `aws.go`, `gcp.go`, `load.go`.** Those resolve config values
   from AWS Secrets Manager, AWS SSM and GCP Secret Manager, and are the sole
   reason three cloud SDKs appear in the graph. The typed-descriptor core is
   unchanged.

4. **`server.CheckTimeout` → `internal/timeout.Check`.** Three call sites.

5. **`options/parser` removed.** That is imgproxy's own URL grammar; iXoSS
   parses `x-oss-process` instead. This also drops `clientfeatures`.

6. **SVG removed** — both `imagetype/svg.go` (detection) and `processing/svg`
   (sanitizing). Both need imgproxy's `xmlparser`, which needs
   `golang.org/x/net/html/charset`. iXoSS does not rasterize or serve vectors,
   and passing SVG through *unsanitized* would be worse than refusing it, so
   `skipStandardProcessing` returns an explicit error for SVG input.

7. **Watermarks load from disk only.** imgproxy's `NewStaticProvider` also
   accepts a URL and downloads it, which is what pulls in `imagedata.Factory`
   and the fetcher/storage tree.

8. **Env prefix `IMGPROXY_*` → `IXOSS_*`.** The unused source-URL allowlist
   and its `IXOSS_ALLOWED_SOURCES` configuration were removed; source objects
   are resolved only under `IXOSS_ROOT`.

9. **Tests not carried over.** They depend on `testify` and a large `testdata`
   tree.

10. **Six operations added to the cgo layer**, in `internal/vips/vips.c` with
    their bindings in `vips.go`. imgproxy has none of them.

    | | |
    |---|---|
    | `vips_linear_go` | linear transform of the colour bands, alpha untouched — `bright`, `contrast` |
    | `vips_round_corners_go` | rounded-rectangle alpha mask — `circle`, `rounded-corners` |
    | `vips_rotate_go` | arbitrary-angle rotation with a transparent background — `rotate` |
    | `vips_text_go` | Pango text as a coloured RGBA image, with an optional drop shadow — `watermark,text_` |
    | `vips_ensure_alpha_go` | add an opaque alpha band, so embedding leaves a transparent margin |
    | `vips_average_hue_go` | per-band mean in one pass, alpha-weighted — `average-hue` |

    Three matching pipeline steps — `processing.adjust`, `processing.rotateFree`
    and `processing.roundCorners` — sit between `cropToResult` and `fixSize`.
    The last two change the size of the image, which `limitScale` allows for.

11. **EXIF reading added to `internal/imageinfo`.** imgproxy has no info
    endpoint; the TIFF/IFD walk that answers `image/info` is iXoSS's.

12. **`vips.Image.Save` gained a `SaveOverrides` parameter.** imgproxy's save
    options are all process-wide; OSS's `interlace` is per URL. The override
    struct carries just that one field, so `internal/vips` still does not import
    the options bag it was decoupled from in (2).

13. **The main pipeline may run more than once per request.** imgproxy has one
    order of steps, OSS the order of the request. `ossprocess` divides a chain
    into passes where it departs from the pipeline's order, and
    `processing.runPasses` runs the pipeline for each; a chain in the pipeline's
    order still takes a single run. Three more steps serve this:
    `applyGeometry` works out a resize or an indexed crop from the image each
    pass is given, `checkResizeLimit` holds the result to OSS's bounds, and
    `settleRotated` copies a rotated image to memory before it is scaled.

## Build requirements

**Linux only.** That is the whole of the support claim: Linux is what CI
builds and tests, what the Dockerfile below produces, and the only platform
any of this has been measured on. Nothing here is deliberately hostile to
another Unix — the code is ordinary cgo and the build tags are honest about
which platform they cover — but if it does not build or does not behave on
macOS or a BSD, that is not a bug against iXoSS. The macOS notes further
down are for working on the code, not for running it.

- Go 1.27 (`go.mod` says `go 1.27.0`); use the newest 1.27 patch release, which
  carries the standard library security fixes. Published images always do.
- libvips 8.13+ with, at minimum: libjpeg, libpng, libwebp (8.16+ only if you
  need to *read* animated JPEG XL — see "Not built yet")
- TIFF loads on any of those. On libvips 8.17 built against libtiff 4.7+ the
  loader's `unlimited` flag is passed through as configured; on anything older
  the flag does not exist and libvips keeps its own decode limits, which is the
  safe direction. Which one you have is logged by `go test ./internal/vips`
- for `watermark,text_`: libvips built with Pango, plus fonts installed on the
  host — including a CJK face if the text will be Chinese, or Pango renders
  boxes
- for AVIF output: libheif built with an AV1 **encoder** (aom, SVT-AV1 or rav1e)
- for JPEG XL output: libjxl

Alpine 3.24 (using the distribution packages):

```sh
apk add --no-cache \
  build-base pkgconf \
  vips-dev vips-heif vips-jxl libheif-aom libheif-x265 libheif-jpeg \
  font-wqy-zenhei font-noto-cjk
```

Alpine's packaged Go can lag behind the newest Go 1.27 patch release and its
standard-library security fixes. CI and the image below build with the official
`golang:1.27-alpine3.24` image instead,
whose tag floats to the newest 1.27.x; outside Docker, install Go from go.dev
rather than from apk. `tools/check_go_version.py` compares a toolchain with the
newest release of its series on go.dev: CI warns when the two differ, and the
release workflow refuses to publish.

Runtime only, without the toolchain:

```sh
apk add --no-cache vips vips-heif vips-jxl libheif-aom libheif-x265 libheif-jpeg font-wqy-zenhei
```

**`vips-heif` and `vips-jxl` are not optional extras.** Alpine builds libvips
with those two codecs as *dynamic modules* in their own packages, so
`vips-dev` alone gives a libvips that passes startup and then fails the first
`format,avif` request with "cannot be produced by this build of libvips".

Which formats a build can really encode is settled at startup by encoding a
32x32 image in each, and logged:

```
level=INFO msg="encodable formats" formats="[jpg png webp gif avif jxl tiff bmp ico]"
```

Checking the operation table instead is not good enough, and AVIF is exactly
where it fails. libvips has one `heifsave`; it hands the pixels to libheif,
which dispatches to a codec plugin chosen by `compression`. A build with libheif
and no AV1 encoder — Debian and Ubuntu's default — *has* `heifsave_target`, so
the table says yes, the request passes validation, and the encode fails deep in
the pipeline as a `500` with no usable message. The probe costs about 25 ms of
startup for all ten formats and turns that into a `400` naming the format.

On Alpine 3.24, `libheif-aom` adds the AVIF encoder and `libheif-x265` adds
the HEIC encoder. The base `libheif` package pulls in the default AVIF and
HEIC decoders. `libheif-jpeg` handles JPEG-compressed content in HEIF.

The fonts matter only for `watermark,text_`. `font-wqy-zenhei` is worth
preferring because it is the face OSS names by default, so `type_` resolves to
the same font iXoSS's mapping expects; `font-noto-cjk` is a large package and
can be dropped if the text will never be Chinese.

Build the repository's [Dockerfile](Dockerfile), which uses Go 1.27 on Alpine
3.24 for compilation and Alpine 3.24 for the runtime:

Separate Alpine SDK stages build signed libvips 8.19.0 and HarfBuzz 15.2.0
APKs with abuild and run their upstream tests. The HEIF module uses Alpine's
`libheif-dev`, and the Go and runtime images install Alpine's libheif and codec
plugins. The Go stage installs the matching libvips and HarfBuzz development
packages. Build verification keys are removed after installation.
The [libvips recipe](packaging/vips/README.md) and
[HarfBuzz recipe](packaging/harfbuzz/README.md) describe the custom APKs and
public-key export.

```sh
docker build -t ixoss:alpine3.24 .
mkdir -p images
docker run --rm -p 8080:8080 \
  --cap-add=SYS_NICE \
  -v "$PWD/images:/srv/images:ro" \
  --mount type=volume,source=ixoss-cache,target=/var/cache/ixoss \
  ixoss:alpine3.24
```

The image includes AVIF and JPEG XL modules, Chinese watermark fonts and the
license notices. It runs as UID/GID 10001; source files must be readable by that
user. The default disk cache lives at `/var/cache/ixoss`; if you bind-mount a
cache directory instead of using the named volume above, make it writable by
UID 10001. Override configuration with Docker's `-e IXOSS_...` options.
The build context includes source, package recipes, module files and license notices;
private configuration and build artifacts are excluded.

Start a temporary shell in the image with `docker run --rm -it ixoss:alpine3.24 sh`,
or run `docker exec -it <container> sh` to inspect a running instance. The image
has BusyBox but no package manager: `apk` is removed once its packages are
installed, so an image built `FROM` it that needs more packages has to copy them
from an Alpine stage of its own. The image
starts `ixoss` by default, forwards flag-only invocations such as `--version`
to `ixoss`, and runs commands such as `sh` with their arguments as supplied.
The shell uses the same UID/GID 10001 by default.

Or use the [Compose example](compose.example.yaml), which includes a persistent
cache volume, a health check and automatic restart. It checks the cache every
10 minutes, enforcing a 1 GiB size limit and removing entries not accessed for
7 days. Adjust the `IXOSS_CACHE_*` environment variables in the example to
change these limits:

```sh
mkdir -p images
docker compose -f compose.example.yaml up -d --build
```

Both examples add `SYS_NICE` to allow the HEIC encoder's NUMA memory policy
calls and avoid `set_mempolicy: Operation not permitted` messages at startup.

On `SIGTERM` the server stops accepting requests and gives those in flight
`IXOSS_PROCESS_TIMEOUT_MS` plus five seconds, at least 15 seconds, to finish.
Docker kills a container 10 seconds after asking it to stop unless told
otherwise, so the Compose example sets `stop_grace_period: 30s`; with
`docker run`, pass `--stop-timeout 30`.

Ubuntu 24.04:

```sh
apt-get install -y libvips-dev libheif-plugin-aomenc libheif-plugin-dav1d
```

The stock `libvips-dev` on Ubuntu has HEIF *decode* only; without
`libheif-plugin-aomenc` an AVIF save fails with `heifsave: Unsupported compression`.

macOS — for local development only, untested and unsupported as a target:

```sh
brew install vips        # includes libheif with aom, and libjxl
```

Verify the encoders are actually present before trusting a build:

```sh
vips copy input.png /tmp/probe.avif && echo AVIF ok
vips copy input.png /tmp/probe.jxl  && echo JXL ok
```

## Measured

`cmd/smoke` runs one image through the full pipeline. On 2 vCPU, a 2400×1350
photo (source JPEG q85, 130,340 bytes):

```
选项                     输出尺寸        字节      耗时
format,avif            2400x1350     31,697    149 ms
format,jxl             2400x1350     63,198    546 ms
format,webp            2400x1350     45,402    221 ms
format,jpg             2400x1350    102,136     18 ms
resize w=800 + avif    800x450       11,637     58 ms
```

The last row is not on the roadmap below — resize came along with the port and
already works. Only the URL grammar for it is missing.

AVIF speed is controlled by `IXOSS_AVIF_SPEED` (0 slowest/smallest ..
9 fastest/largest, default 8). Measured with `avifenc` on the same machine and
image, for calibration:

```
-s 0   7.56 s   22 KB
-s 4   2.08 s   24 KB
-s 6   0.38 s   25 KB     <- size/time knee
-s 8   0.19 s   41 KB
-s 10  0.14 s   63 KB
```

Every conversion result must be cached; at 149 ms a page of thumbnails would
otherwise saturate a small box.

## Verified end to end

Against a running server, source `t.jpg` 2400×1350:

```
info (jpg/png/gif/webp)     dimensions match Pillow exactly; GIF frame count too
info (avif)                 2400x1350 via the libvips fallback
format,avif|jxl|webp|png|jpg  200, correct Content-Type, decodes to 2400x1350
cache                       MISS 223ms -> HIT 1.4ms
singleflight                12 concurrent identical requests -> 1 MISS + 11 COALESCED,
                            1 cache entry (not 12 encodes)
HEAD                        200, no body;  POST -> 405
```

Resize, against a 400×300 source, checking the decoded output not just the status:

```
m_lfit,w_200,h_200            -> 200x150     m_mfit,w_200,h_200   -> 267x200
m_fill,w_200,h_200            -> 200x200     m_pad,w_200,h_200    -> 200x200
m_fixed,w_200,h_200           -> 200x200     w_200                -> 200x150
h_150                         -> 200x150     l_200                -> 200x150
s_150                         -> 200x150     p_50                 -> 200x150
p_200                         -> 400x300     p_200,limit_0        -> 800x600
m_lfit,w_800,h_600            -> 400x300     ...,limit_0          -> 800x600
w_200/format,avif             -> 200x150 image/avif
```

The two `limit` rows are the OSS default in action: asking for something bigger
than the source returns the source untouched.

Pad fills with the requested colour (`color_FF8000` gives a `(255,127,0)`
border), and quality is monotonic: `Q_30` 7,423 B, `Q_60` 11,016 B,
`Q_90` 30,425 B.

Crop and rotate are checked by pixel, not by status code, against a 400×300
image painted in four quadrants — red top-left, green top-right, blue
bottom-left, yellow bottom-right:

```
crop,w_200,h_150             -> all red      (nw is the default anchor)
crop,w_200,h_150,g_ne        -> all green
crop,w_200,h_150,g_sw        -> all blue
crop,w_200,h_150,g_se        -> all yellow
crop,w_200,h_150,x_200       -> all green    (x_/y_ are absolute pixels)
crop,w_200,h_150,y_150       -> all blue
crop,w_200,h_150,x_200,y_150 -> all yellow
crop,w_200,h_150,g_center    -> all four quadrants, as the centre box straddles them

rotate,90   300x400, red moves top-left -> top-right   (clockwise, like OSS)
rotate,180  400x300, red moves top-left -> bottom-right
rotate,270  300x400, red moves top-left -> bottom-left
```

Blur is monotonic, measured as the colour difference across the hard quadrant
boundary: unblurred 510, `s_8` 160, `s_25` 52.

A full chain — `crop,w_200,h_150,g_se/resize,w_100/format,avif` — returns a
100×75 AVIF of 581 bytes whose centre pixel is `(255,255,2)`, i.e. the yellow
quadrant, scaled and re-encoded.

`indexcrop` on the same 400×300 quadrant image:

```
indexcrop,x_200,i_0  -> 200x300, left half   (red over blue)
indexcrop,x_200,i_1  -> 200x300, right half  (green over yellow)
indexcrop,y_150,i_1  -> 400x150, bottom half (blue and yellow)
indexcrop,x_150,i_2  -> 100x300               (the short final slice, kept)
indexcrop,x_200,i_5  -> 400 "i is 5 but the image only has 2 slice(s) of 200 px"
```

`watermark` with an 80×40 magenta logo lands in the anchored corner
(`g_se`/`g_nw`/`g_center` all verified by scanning for magenta in that region),
and opacity blends: over the yellow quadrant, `t_20` gives `(255,215,40)` and
`t_100` gives `(255,54,200)`. A watermark key of `../../etc/passwd`, a symlink
out of the root, and a missing file all return the same 400 —
`watermark image not found` — so the endpoint cannot be used to probe the
filesystem.

`format,auto`:

```
Accept: image/avif,image/webp,*/*   -> image/avif   Vary: Accept
Accept: image/webp,*/*              -> image/webp   Vary: Accept
Accept: */*                         -> image/png    (the source format)
Accept: (absent)                    -> image/png
```

Three distinct capabilities produced three cache entries; the last two share one.

`pixelate` on a 160×160 image of per-pixel random noise, counting distinct
colours in the output — the block count should be exactly (160/n)²:

```
n        distinct colours   expected   distinct in a 16x16 corner
(none)             25,584     25,600                          256
2                   6,397      6,400                           64
4                   1,595      1,600                           16
8                     399        400                            4
16                     98        100                            1
40                     16         16                            1
```

`trim` on a 300×200 image with a 120×80 red block at (40,30) — margins of
40 left, 140 right, 30 top, 90 bottom:

```
(none)                  300x200
trim                    120x80    border detected and removed entirely
trim,t_0                120x80    a flat border needs no tolerance
trim,c_FFFFFF           120x80    the same border, named explicitly
trim,eh_1               220x80    40 off each side, the smaller margin
trim,ev_1               120x140   30 off top and bottom
trim,eh_1,ev_1          220x140
```

On a *black*-bordered copy of the same image, `trim` still gives 120×80 while
`trim,c_FFFFFF` correctly does nothing (300×200) — the explicit-colour path
really uses the colour it was given. On a copy whose border carries ±6 noise,
`trim,t_0` cannot cut (300×200) and `trim,t_20` can (120×80).

Chained: `trim/resize,w_60/format,avif` gives a 60×40 AVIF.

`interlace` read back from the encoded bytes — the JPEG `SOF` marker and the
PNG `IHDR` interlace byte:

```
format,jpg                    baseline (SOF0)      830 B
interlace,0/format,jpg        baseline (SOF0)      830 B
interlace,1/format,jpg        PROGRESSIVE (SOF2)  1068 B
format,png                    none                 851 B
interlace,1/format,png        ADAM7               1100 B
interlace,1/format,webp       encodes fine, no such thing in the format
```

`average-hue` against images whose mean is known by construction:

```
solid (120,60,180)                 0x783cb4   exact
half red | half blue               0x800080   (127.5, 0, 127.5) rounded
greyscale L=200                    0xc8c8c8
half transparent | half green      0x00ff00   the transparent half does not vote
a red square over 25% of a clear canvas   0xff0000
uniform blue at alpha 128          0x0000ff
fully transparent                  0x000000
```

Both queries are terminal: `info/format,png`, `resize,w_10/average-hue`,
`average-hue,r_1` and `info/average-hue` all return 400.

`rotate` on a 300×200 source. Every angle lands on the bounding box the
trigonometry predicts, and only the multiples of 90 keep the frame:

```
rotate,0    300x200 RGB     rotate,90   200x300 RGB
rotate,30   360x323 RGBA    rotate,45   354x354 RGBA
rotate,70   291x350 RGBA    rotate,359  303x205 RGBA
```

Corners come out `a=0` on PNG and white on JPEG, `rotate,45/format,auto` with an
AVIF `Accept` returns AVIF **RGBA** where the same request without the rotation
returns RGB, and `resize,m_fill,w_100,h_100/rotate,45` gives 141×141 — the crop
happens first, so the rotation is not sheared off.

`watermark`, measured on a 600×400 canvas by which quadrant the ink lands in and
by the centroid of each layer:

```
default (se, 10px)      ink only in SE       g_nw               ink only in NW
g_center,voffset_-150   ink moves to the top row
P_50                    1172 -> 30297 ink px  (the logo scaled to half the base)
fill_1                  29300 px in each of the four quadrants — even tiling
fill_1,padx_100,pady_100 2724 px per quadrant — the gaps take effect
t_20                    same coverage, visibly faint
```

Text: `text_` renders through Pango — Latin and CJK both — and `size_`,
`color_`, `shadow_` and `rotate_` each change the pixels as asked. Image + text:
`order_0` puts the logo at x≈40 and the text at x≈147; `order_1` swaps them to
x≈182 and x≈67. With a 12px text beside a 40px logo, `align_0/1/2` place the text
at rows 10–22, 23–35 and 37–49 against the logo's 15–44 — top, middle, bottom.

Twelve malformed watermark URLs return 400 with the real reason, including a
base64 object key of `../../etc/passwd`, which is refused as "watermark image not
found" rather than confirming what does exist.

`info` on a JPEG carrying a full EXIF block and resolution metadata returns 34
fields — the 5 basic ones, 3 resolution fields, plus `Make`, `Model`, `Software`,
`DateTime`, `Orientation`, `ExposureTime`,
`FNumber`, `ISOSpeedRatings`, `LensModel`, the GPS block and the rest. The same
EXIF written into a PNG (`eXIf`) and a WebP (`EXIF` chunk) returns the same 34
fields, so all three container paths agree. `UserComment`, an `UNDEFINED` tag, is
skipped. An image with neither EXIF nor resolution metadata returns exactly 5
fields.

`circle` and `rounded-corners` on a 300×200 solid blue source, reading the alpha
channel of the PNG result:

```
circle,r_50           101x101   centre a=255, corner a=0, edge pixel a=127
circle,r_4096         199x199   clamped to (min edge - 1) / 2 = 99, as OSS does
rounded-corners,r_30  300x200   corner a=0, mid-edge a=127, centre a=255
rounded-corners,r_4096 300x200  clamped to half the shorter side: a stadium,
                                so the top edge midpoint stays a=255
```

The `a=127` readings are the antialiased arc: exactly one pixel wide, at the
radius, in both shapes. On a source that is already 50% transparent, `circle`
leaves the inside at `a=128` rather than pushing it to 255 — the mask multiplies.
Output format follows: `circle,r_40/format,auto` with `Accept: image/avif,...`
returns AVIF RGBA; the same request without `circle` returns AVIF RGB. With
`format,jpg` the outside is white. On a 3-frame animated GIF,
`circle,r_20/format,webp` gives a 3-frame 41×41 WebP with every frame masked —
that one needed `IXOSS_MAX_ANIMATION_FRAMES=20` when it was measured, and
needs nothing now that the default keeps animation.

`bright` and `contrast` on a 256×64 image holding a full 0..255 grey ramp,
sampling x = 0, 64, 128, 192, 255:

```
(none)              [  0,  64, 128, 192, 255]
bright,20           [ 51, 115, 179, 243, 255]   +51 = 20 * 2.55
bright,100          [255, 255, 255, 255, 255]
bright,-100         [  0,   0,   0,   0,   0]
contrast,0          [  0,  64, 128, 192, 255]   byte-identical to no action
contrast,-100       [127, 127, 127, 127, 127]
contrast,50         [  0,   0, 128, 255, 255]
bright,20/contrast,20 [ 0,  83, 179, 255, 255]
```

A 16-bit grey source gives the same numbers, because the step converts to 8-bit
sRGB before applying the pivot. On an RGBA source, `bright,50` and `contrast,50`
both leave alpha at 128.

`pixelate,1` returns bytes identical to no pixelate at all (same SHA-256 of the
decoded pixels). Chained: `crop,w_120,h_80,g_nw/pixelate,20` gives 120×80 with
exactly 24 colours, i.e. 6×4 blocks.

Cache eviction, ten entries totalling 438,603 bytes with the largest at 88,298:
a 200,000-byte bound left two entries and 164,834 bytes. A 60,000-byte bound
emptied the cache, which is correct — the largest single entry exceeds that
budget on its own.

Path safety, all returning 404 with no content leaked:

```
/../etc/passwd            /..%2f..%2fetc%2fpasswd    /sub/../../etc/passwd
/etc/passwd               /  (directory)
/escape.jpg               (a symlink inside the root pointing at /etc/passwd)
```

Argument errors, all 400 with an OSS envelope: `image/info,x_1`,
`image/format`, `image/format,tga`, `image/info/format,avif`,
`image/resize,w_100`, `video/info`.

`go test ./...` covers the grammar, the path resolver, the header
parsers, the cache evictor, the watermark provider's caching rule, the signature
and the info fallbacks. Most of those packages are pure logic and need no
libvips, which is deliberate — see the note on `Validate` vs `CheckEncoders`
below.

`internal/vips`, `internal/processing`, `internal/decode`, `internal/watermark`
and `internal/httpserver` are the exceptions, and have to be: their tests initialize the real libvips and fail
the test process when it is unavailable rather than silently skipping broad
coverage. CI must install the libvips development package and `pkg-config`.
They check that a TIFF loads, that the argument lookup the TIFF guard
rests on answers correctly, and that the encoder probe agrees with a real encode
at a size no encoder treats specially. The pixel-level checks above are still not
in there: they need real images, and they were run by hand.

CI (`.github/workflows/ci.yml`) builds and runs those tests on Alpine 3.24
(`golang:1.27-alpine3.24`) with `vips-heif` and `vips-jxl` installed, runs
`staticcheck` against the same libvips headers, and adds a `gofmt` and
`go mod tidy` check.
`.github/workflows/govulncheck.yml` checks for reachable known vulnerabilities
weekly and on every release, since a new advisory arrives without a push. A
cgo project needs the build itself to be the test — "it compiles here" is a
claim about one libvips, not about Go.

CI runs on pushes to `main`, on pull requests from forks and on releases;
pull requests from branches of this repository skip it. Run the same checks
plus `govulncheck` on any machine with Docker before you push, as described in
[deploy/regression](deploy/regression/README.md):

    deploy/regression/run.sh <host>

## Not built yet

Every action in OSS's own list is implemented. What is left is not an action.

**Not an action**

- `padding`, `extend` and focus-point gravity are imgproxy features with no OSS
  spelling. `extend` is already reachable through `resize,m_pad`; the other two
  would need an iXoSS-invented action name.

**Version-dependent**

- **Animated JPEG XL needs libvips 8.16.** `jxlload` gained animation — and with
  it the `page`/`n` load options — in 8.16. `vips_jxlload_source_go` passes them
  only when built against 8.16 or newer; on older libvips it loads a JXL as a
  single frame, which is self-consistent because that loader also sets no page
  metadata, so `IsAnimated()` stays false and the animated path is never taken.
  Still images and JXL output are unaffected either way.
- **Animated PNG requires an APNG-capable libvips build.** libvips 8.19.0
  supports APNG with an APNG-capable libpng. iXoSS checks whether the PNG
  loader accepts frame options before passing them. PNG output remains still.
- **TIFF's `unlimited` load flag needs libvips 8.17 built against libtiff
  4.7+.** iXoSS asks the loader whether it has the property rather than
  reading the version, because 8.17 on an older libtiff does not register it.
  Where it is absent, libvips keeps its own decode limits and TIFFs load
  normally.

## Two design notes worth keeping

`ossprocess.Validate()` checks grammar only. Whether libvips can actually
*encode* a format is `CheckEncoders()`, called separately after `vips.Init()`.

They are split because `vips.SupportsSave()` calls into the C library, and
libvips aborts the process with `SIGABRT` if `vips_init` has not run — not an
error return, a crash. A syntax check that touched it could not be unit-tested,
and any code path reaching it before startup would take the process down. The
test suite found this the first time it ran.

**`resize` resolves against the source, not in the parser.** Three of OSS's
parameters cannot become a scale factor without knowing the source size: `m_mfit`
and `s_` constrain the *smaller* output side, which depends on the aspect ratio,
and `limit_1` is a comparison against the source. So `ossprocess.Resize` is a
description, and `Resolve(srcW, srcH)` produces the concrete target.
`Chain.NeedsSourceSize()` lets the server skip the header read for chains that
do not need it — `format,avif` alone, the common case, still costs nothing.

That also explains `m_mfit` mapping to `ResizeForce` rather than `ResizeFill`:
imgproxy's Fill scales to cover *and then crops*, which is `m_fill`. For `m_mfit`
the covering size is computed here and forced, so nothing is cropped.

## A note on JPEG XL

`jxlsave` works and is wired up, but browser support is 14.63% globally
(caniuse): Chrome 145–155 has it behind a flag, **Edge does not support it**,
Firefox does not, Safari 17+ is partial. Serve it only via `Accept` negotiation,
and expect near-zero traffic.

## License

iXoSS is licensed under the **GNU Affero General Public License, version 3**
(`LICENSE`). It is a network service, so section 13 is the clause that matters:
modify it and let other people use it over a network, and you owe them the
modified source.

The image engine is imgproxy's, under Apache-2.0 (`LICENSE-imgproxy`).
Apache-2.0 is one-way compatible with the GPL family at version 3, so a work
built from it may be distributed under AGPL-3.0 — the compatibility does not
run the other way, and nothing here relicenses imgproxy itself. libvips is
LGPL-2.1 *or later*, and it is that "or later" which makes the link lawful: it
allows LGPL-3.0, which is compatible with AGPL-3.0. `NOTICE` has the full
attribution, the file-by-file provenance and the third-party list.

Modified imgproxy files carry individual modification notices. The original
upstream NOTICE and additional Go/module/font license files are retained under
`third_party/` and included in Docker images.

Pushing a `vX.Y.Z` tag that matches `cmd/ixoss/version.go` runs the
[release workflow](.github/workflows/release.yml): after the CI and govulncheck
jobs pass, native runners build the `RELEASE` image for `linux/amd64` and
`linux/arm64`. Each runner pushes and checks its image by digest; the check
fails when the image was built with an older Go 1.27 patch than go.dev lists. The workflow
checks that both builds produced the same source archive, byte for byte (the
Dockerfile builds it reproducibly), then publishes that one
`ixoss-source.tar.gz` and its checksum on the GitHub release. Both
images use the same `IXOSS_SOURCE_URL`. The workflow then publishes one image
index for both platforms under
`ghcr.io/vndroid/ixoss:<app-version>-alpine<alpine-version>` (for example,
`ghcr.io/vndroid/ixoss:0.8.2-alpine3.24`) and `:latest`, and removes untagged
GHCR versions older than a day that no tagged image references, such as the
digests of a failed run. The rest of this section
is for images you build and distribute yourself.

The runtime Docker image does not include a source archive. Export the actual
build source, build instructions and vendored Go dependency for each release:

```sh
docker buildx build --target source-export \
  --output type=local,dest=./dist .
```

Upload `dist/ixoss-source.tar.gz` as an asset of the matching tag's release,
with clear download instructions for image recipients. Build the runtime
image from the same unchanged source tree and builder image, using
`--build-arg IXOSS_SOURCE_URL=https://github.com/vndroid/iXoSS/releases/download/<tag>/ixoss-source.tar.gz`,
or set `IXOSS_SOURCE_URL` at deployment. The URL must offer the exact build's
complete corresponding source free of charge and remain available as required
by the license. A moving branch link or GitHub's automatic tag archive alone
does not replace this build-input archive, which also contains vendored code.
Publish the source before distributing the image or relying on the link for
a required network source offer. Without a configured archive or URL, the
program does not advertise a source offer.

Alternatively, mount a matching source archive and configure
`IXOSS_SOURCE_ARCHIVE` to its readable path. HTTP responses then advertise
GET `/_ixoss/source.tar.gz` (HEAD and ranges also work without image signing).
This path is reserved when `IXOSS_SOURCE_ARCHIVE` is configured. It reads only
the configured trusted archive, never the image directory or private workspace.

Standalone deployments can set `IXOSS_SOURCE_ARCHIVE` to a readable source
archive or `IXOSS_SOURCE_URL` to an absolute HTTP(S) source download URL for
that exact build. An archive takes precedence; both default to unset unless
a URL was provided at image build time. Keep the source offer accessible through
proxies and update it when changing the running code.
See [distribution notices](third_party/licenses/README.md)
for package inventories, original notices and native-library source obligations.

### Metadata and processed-cache policy

`IXOSS_STRIP_METADATA` and `IXOSS_STRIP_COLOR_PROFILE` default to `true`.
They apply to every processed request, including equal-size resize and same-format
requests. Original requests without processing options always return original
bytes; they can contain EXIF/GPS. Disabling both stripping settings permits the
identity shortcut on cache misses and retains all original metadata.

Processed cache files atomically store the image's length and SHA-256 digest
followed by its bytes. Cache hits read the saved digest for strong ETags; they do
not rehash the image. A file whose size does not match the length, as a power
loss can leave behind, is a miss and is made again.
The format, processing settings and libvips encoder settings are part of cache
identity. Settings that cannot change a successful result are not:
`IXOSS_VIPS_LEAK_CHECK`, `IXOSS_VIPS_CACHE_TRACE` and `IXOSS_TIFF_UNLIMITED`,
so toggling them keeps existing entries.
`IXOSS_PNG_UNLIMITED` is excluded only while metadata is stripped: with
`IXOSS_STRIP_METADATA=false` it decides whether more than 20 PNG text chunks
reach the output. Upgrades or configuration changes can leave unused entries.
The byte limit counts this header as well as the image. Use a filesystem
quota to bound filesystem overhead and the footprint of open, deleted files.
