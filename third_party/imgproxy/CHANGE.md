# imgproxy port changes

Record each upstream release in this file, newest first. Include applicable
patches, intentional exclusions, OSS compatibility, validation and rollback.
Keep commit-level decisions in REVIEWS.json and the source lock in UPSTREAM.json.
Do not create separate version-number Markdown files.

## v4.0.28 applicability and validation

Upstream target: 6413d16fc1dacf9c9cc0ed2d768a202912f40a89. Type: two security
fixes plus dependency and base image updates. All three commits are in
REVIEWS.json; the interval is complete.

### Source band limit (ported in 693dde2)

`a44923bb` refuses sources with more than five bands (CMYK plus alpha). The
pixel budget counts pixels, not bytes, and a TIFF can declare thousands of extra
samples, so a source inside `IXOSS_MAX_SRC_RESOLUTION` could still exhaust
memory once decoded. TIFF is a supported source here, so the fix applies.

- Upstream adds a `bands` argument to `CheckDimensions`. iXoSS adds
  `security.CheckBands` instead, because the header-only callers of
  `CheckDimensions` (passthrough and the average-hue pre-check) have no band
  count. It runs after the libvips header load, before pixels are decoded.
- Callers: the processor's `checkImageSize` (main image, skipped processing and
  image watermarks), `average-hue`, the fixed watermark at startup and the
  object-key watermark joined to text, which are decoded outside the processor.
- Refusals are `ImageResolutionError`, HTTP 422 with "Invalid source image".
  An identity request still serves the original bytes, since nothing is decoded.
- `MaxSrcBands` joins the cache identity, so results made for such sources
  before the limit are not served from an existing `IXOSS_CACHE_DIR`. Every
  existing entry misses once after the upgrade.
- Tests rebuild upstream's 5- and 6-band CMYK TIFFs in code and fail rather than
  skip without TIFF support. 6 bands: 422 for format, resize, average-hue and as
  an image watermark, on GET and HEAD, and for fixed and mixed watermarks.
  5 bands: 200.

### Not applicable: SVG sanitizer bypass

`11f5ec13` decodes character references in SMIL `attributeName` and blocks
`on*` targets, closing script injection through sanitized SVG. iXoSS has no SVG
sanitizer and refuses SVG instead of serving or rasterizing it, so there is no
sanitized output to bypass.

### Release commit and native libraries (assessed)

`6413d16f` updates Go modules for code iXoSS removed; the iXoSS module graph is
only go-xmp v1.0.0, unchanged. imgproxy-base v4.0.19 updates four libraries:

| Library | Alpine 3.24 / base v4.0.19 | Assessment | Decision |
| --- | --- | --- | --- |
| PCRE2 | 10.49 / 10.50 | Twelve advisories. PCRE2 is linked only through GLib's GRegex; nothing in iXoSS calls it, and no library on the request path compiles or matches a regex on request data | Not built; revisit if Alpine publishes 10.50 |
| libjpeg-turbo | 3.1.3 / 3.2.2 | Fixes are in TJBench, the TurboJPEG API and Java wrapper, the in-tree zlib, and a merged-upsampler read at scaling factors above 1. libvips uses the classic libjpeg API and only shrinks | Not applicable |
| librsvg | 2.62.3 / 2.63.5 | Needs SVG input, which is refused | Not applicable |
| GLib | 2.88.4 / 2.91.1 | Development release; the base changelog says 2.91.2 but `versions.sh` pins 2.91.1 | Nothing to do |

This follows release notes, not an exploit for each fix. OSS contract: sources
with more than five bands now return 422. Rollback: revert 693dde2 and
regenerate the source lock; the cache identity change would then repeat.

## v4.0.27 applicability and validation

Upstream target: fc3fec6b3f854bf892cdc85f33fa6abf606074f2. Type: security fixes for remote and cloud
sources plus dependency updates. All four commits are in REVIEWS.json; the
interval is complete.

### Not applicable: the two source fixes

- `aaa35c37` makes the private address guard recognise IPv4 addresses embedded
  in the NAT64 local-use prefix `64:ff9b:1::/48`. It protects source URLs that a
  request supplies. iXoSS reads only `IXOSS_ROOT`, so there is no such URL and no
  guard. Its one outbound request is `IXOSS_WATERMARK_URL`, chosen by the
  operator, fetched once at startup and not redirected; a private address there
  is a legitimate setup, so a guard would break it.
- `d4e6c728` and `96ca0ed4` concern Azure Blob container names and the bucket
  allow and deny lists of the storage backends, all removed with upstream mode.

### Go 1.27.5 (applied through the release workflow)

imgproxy-base v4.0.18 moves to Go 1.27.5 (2026-12-08), which fixes security
issues in `net/http`, `encoding/json`, `encoding/json/v2`, `mime` and
`mime/multipart`: quadratic HTTP/2 server CPU with many trailers, HTTP/2
connection pooling under an HTTPS proxy, and Punycode length checks. iXoSS serves
plain HTTP/1.1 and its client use is the single watermark fetch, so exposure is
small.

This replaces the `go.mod` floor of v4.0.24. `go.mod` now says `go 1.27.0`, so
any Go 1.27 builds the module, and the newest patch comes from the floating
`golang:1.27-alpine3.24` images, pulled fresh by CI (`docker build --pull`,
`setup-go` with `check-latest`) and by the server regression.
`tools/check_go_version.py` compares the toolchain with the newest 1.27 release
on go.dev: CI only warns, and the release workflow refuses to publish an image
whose `ixoss --version` reports an older runtime. A build from source with an
older 1.27.x is no longer refused; the README tells builders to use the newest
patch. Published images now get Go 1.27.5.

### Native libraries (assessed)

| Library | Alpine 3.24 / base v4.0.18 | Assessment | Decision |
| --- | --- | --- | --- |
| libffi | 3.8.3 / 3.8.3 | Alpine is current; the release fixes closure allocation and struct layout issues | Nothing to do |
| Pango | 1.57.1 / 1.59.0 | Out-of-bounds writes from unvalidated attribute ranges and a letter-spacing overflow in shaping both need Pango attributes; watermark text is escaped, so a request cannot supply markup. `pango_parse_stretch()` reads an uninitialised width when parsing fails; the `type_` font name goes through Pango's font description parser, so a request can reach it. It is bounded to 256 bytes and no worse than a wrong stretch value is known, which has not been verified | Not built; revisit if Alpine publishes 1.59 or text watermarks misbehave on odd font names |

This follows release notes, not an exploit for each fix. Go module updates are
outside the iXoSS module graph; go-xmp is unchanged. OSS contract: no change.
Rollback: restoring a `go.mod` floor brings back the refusal for every build;
dropping the release check would let a lagging image be published.

## v4.0.26 applicability and validation

Upstream target: 71a252d9459f0f645484b470174356c91d2cf67c. Type: security hardening plus bug fixes and
dependency updates. All seven commits are in REVIEWS.json; the interval is
complete.

### Dot-only path segments (ported in 7b01e9e)

`47634b8f` forbids source URLs with segments such as `/../`. The upstream check
is for remote sources, which iXoSS does not have, but the same issue existed in
the local resolver: it collapsed `..` underneath `IXOSS_ROOT`. Nothing could
leave the root, yet a request naming one directory could read another.

Measured before the fix, with `public/` and `private/` under one root, each of
these returned the private object: `/public/../private/x`, `%2e%2e`, doubly
encoded `%252e%252e` (the resolver unescapes a second time), `%252F..%252F`, and
a watermark `image_` key containing `..`. A reverse proxy or CDN that allows only
`/public/` could therefore be bypassed. Request signing already covers the exact
path, so signed deployments were exposed only to URLs the key holder signed.

Any segment of two or more dots and nothing else is now refused, checked after
the last unescape. Paths get the usual `404 NoSuchKey`; a watermark key gets the
same `400` as a missing watermark. A single `.` segment and names containing
dots, such as `..photo.jpg`, still work.

**Compatibility:** URLs that relied on `..` being collapsed now fail. Browsers
and most HTTP clients resolve `..` before sending, so they are normally
unaffected. Objects stored under a directory literally named `...` are no longer
reachable. Cached results are keyed by resolved file and are only looked up after
this check, so no cache clearing is needed. Revert 7b01e9e to restore the old
behavior.

### libexpat 2.11.0 (applied in 47658f4)

The runtime floor moves from 2.10.0 to `libexpat>=2.11.0-r0`, which Alpine 3.23
ships. 2.11.0 fixes an overread in the unknown-encoding decoder, a symlink attack
in the `xmlwf` tool, and isolated UTF-16 surrogates reaching handlers, and
restores `-fno-strict-aliasing`. As before, no request reaches expat here.

### libvips and GLib (assessed, not built)

| Library | Alpine 3.23 / upstream | Assessment |
| --- | --- | --- |
| libvips | 8.17.3-r1 / 8.18.8 | The base image's `versions.sh` moves 8.18.7 to 8.18.8; its changelog says 8.19.0. 8.18.8 includes height and bounds checks reachable through TIFF, HEIF, WebP, GIF and JXL sources, an ICC blob copy fix, and a fontconfig initialization race in `vips_text`, which concurrent text watermarks could hit |
| GLib | 2.86.5 / 2.91.0 | A development series; its security fixes are not itemized |

libffi 3.8.2 is already Alpine's version. Decision on 2026-12-01: libvips and GLib
are not built; the risk is accepted while source images are maintained by the
operator. libvips is the core of this service and replacing it needs its own
validation. Only the 8.18.8 and 2.91.0 notes were read: fixes between Alpine's
versions and those releases were not reviewed, nor was whether Alpine's `-r1`
backports any. Revisit when sources can come from untrusted parties, when Alpine
publishes newer packages, or if text watermarks crash under concurrency.

### Not applicable

SVG sanitizer (`44789bd5`) and asyncbuffer (`26d5a114`): both components are
absent. File leaks (`29ad9d72`): the replaced local reader already closes files
on every early return, as do the cache and all callers. Go module updates are
outside the iXoSS module graph; go-xmp is unchanged and `go.mod` already
requires Go 1.27.4.

## v4.0.25 applicability and validation

Upstream target: f62ffd293514606b9c91e551823f79cb27c98b17. Type: fix release plus dependency updates.
Upstream lists the IPTC change under "Fixed" rather than naming it a
vulnerability; because a crafted image can make a request panic, it is treated
here as a denial-of-service fix. All three commits are in REVIEWS.json; the
interval is complete.

### IPTC dataset lengths (ported in 5e2b4c3)

`f62ffd29`: a dataset's declared length was converted to `int` and passed to
`bytes.Buffer.Next` without checking it against the remaining data.

- An 8-byte length with the high bit set became negative and **panicked**.
- An oversized short or 4-byte length silently truncated the value to whatever
  data was left.

**Reachable by default.** Processing parses IPTC when `IXOSS_STRIP_METADATA` and
`IXOSS_KEEP_COPYRIGHT` are both true, which is the default. The input is the
source image, not the request URL.

**Impact here, measured before the fix:** resizing a crafted JPEG returned 500
with `slice bounds out of range`. singleflight recovered the panic, so the
process stayed up and, with `IXOSS_CONCURRENCY=1`, later requests still
succeeded. The effect was limited to requests for that image.

Now such IPTC is an error: processing succeeds and, as upstream does, drops the
whole IPTC block instead of keeping a partial one. XMP and EXIF copyright are
handled separately. Valid IPTC is unchanged. Failed requests were never cached,
but results already cached from a *truncated* dataset keep the old metadata until
evicted. Tests port the upstream parser cases and the `stripPS3` case.

### imgproxy-base v4.0.16 dependency review

| Library | Alpine 3.23 / upstream | Assessment | Decision |
| --- | --- | --- | --- |
| libffi | 3.8.2 / 3.8.1 | Alpine is already newer | Nothing to do |
| dav1d | 1.5.2 / 1.5.5 | Decodes every AVIF source. 1.5.5 fixes an out-of-bounds read in high bit depth AVX-512 code, plus allocation-failure paths | Risk accepted: source images are maintained by the operator |
| fontconfig | 2.17.1 / 2.18.4 | An out-of-bounds access in `FcCharSetMerge` and an arbitrary free in cache validation; fonts and caches come from the image. Requests supply only a font family string and watermark text. Only the 2.18.4 notes were reviewed, not 2.17.1 to 2.18.3 | Not built |
| HarfBuzz | 15.1.0 at review / 15.2.0 | Shaping and font handling fixes, including FreeType and Cairo regressions | 15.2.0 now built as a signed APK |

lychee is not part of this image. This follows release notes, not an exploit for
each fix. Revisit dav1d if source images can come from untrusted parties, and all
four when Alpine publishes newer packages. Go module updates, including
golang.org/x/net, are outside the iXoSS module graph; go-xmp is unchanged.

### OSS contract and rollback

No change to URL syntax or HTTP behavior for valid images. A source with a bad
IPTC length now processes successfully instead of returning 500. Revert 5e2b4c3 to
roll back; that restores the panic.

## v4.0.24 applicability and validation

Upstream target: 4735a54944a53a3d572c166b38649c841862520c. Type: security fix
("Fixes potential security bypasses") plus dependency updates. All five commits
are in REVIEWS.json; the interval is complete.

### URL pattern wildcard (ported in f7bd129, not reachable here)

`1d8e164`: a `*` in a URL pattern also matched `?` and `#`, so a pattern such as
`http://*.mycdn.dev/` accepted `http://evil.dev?.mycdn.dev/`. Upstream uses this
for `IMGPROXY_ALLOWED_SOURCES`. iXoSS has no source allowlist: it was removed with
upstream mode, and `RegexpFromPattern` is called only by the unused
`URLReplacements` descriptor. The one-line change is ported anyway so the shared
function stays correct if it is reused, with a regression test that fails on the
old pattern. There is no behavior change for a running iXoSS.

### Go 1.27.4 (applied, f7bd129)

imgproxy-base v4.0.15 moves to Go 1.27.4 (2026-11-10), which fixes security
issues in cgo, the go command, the compiler, the linker and net/http. iXoSS
serves HTTP with net/http, so `go.mod` now requires `go 1.27.4`. The golang
images pin `GOTOOLCHAIN=local`, so an older toolchain fails with
`go.mod requires go >= 1.27.4 (running go 1.27.3; GOTOOLCHAIN=local)` instead of
quietly building with the old standard library from a cached image layer. Builds
that use the floating `golang:1.27-alpine3.23` tag need no change. The individual
Go CVEs are not described publicly in detail yet; this follows the release notes.

### libjxl 0.13.0 (assessed, not built)

imgproxy-base v4.0.15 also updates libjxl to 0.13.0, a security release: a brotli
CVE, hardening of the decoder (output buffer, patch rectangles, overflows), JPEG
reconstruction, splines and chunked frame adapters. Alpine 3.23 ships 0.11.2.

| Part | Reachable here | Note |
| --- | --- | --- |
| brotli CVE-2026-111497 | covered | libjxl links the system brotli, and the runtime stage already requires brotli>=1.2.1 |
| decoder fixes | yes | vips-jxl calls `JxlDecoderSetImageOutBuffer` when decoding a JXL source image |
| chunked frame adapters | yes | vips-jxl encodes with `JxlEncoderAddChunkedFrame` for `format,jxl` |
| JPEG reconstruction, splines, EXR/APNG/PGX/PNM plugins | no | not used by libvips' JXL loader and saver, or tool-only |

Decision on 2026-11-20: not built; risk accepted because source images are
maintained by the operator and encoder inputs are the operator's own pixels. This
is the same basis as lcms2 and aom in v4.0.21. Revisit when any of these changes:

- source images can be supplied by users or other untrusted parties;
- Alpine publishes libjxl 0.13 or later (re-check at each Alpine package update);
- the JXL decode or `format,jxl` path is exposed to untrusted input.

`IXOSS_PREFERRED_FORMATS` and `format,auto` only choose JXL when the client
asks for it, and request signing limits which URLs can trigger an encode.

### Not applicable

Go module updates and klauspost/compress are outside the iXoSS module graph;
go-xmp is unchanged. The upstream changelog and version commits do not apply.
OSS contract: no change. Rollback: revert f7bd129; the Go floor is safe to lower only
if the toolchain in use still contains the 1.27.4 security fixes.

## v4.0.23 applicability and validation

Upstream target: 0f78670a74c7900066fb755ce25f648d4499ea34. Type: compatibility
fix plus dependency updates; no vulnerability fix. All five commits are in
REVIEWS.json as not applicable, and the interval is complete.

- `0e74ef1` gives `video/` and `audio/` responses a media-specific
  Content-Security-Policy so browsers can play them. It relaxes upstream's
  default policy. The upstream response writer is not part of this port, iXoSS
  sets no CSP, and it serves neither media type.
- Go module updates, including klauspost/compress 1.20.3, are outside the iXoSS
  module graph; go-xmp is unchanged. The upstream base image stays at v4.0.14.

OSS contract: no change. Validation: source lock and maintenance-tool tests,
upstream history audit and server regression. Rollback: revert this record only.

## v4.0.22 applicability and validation

Upstream target: a08006d11003eef87218a7407b1f21a40f6da615. Type: bug-fix release
("Minor bugs in bmp image loader") plus dependency updates. No source change is
a vulnerability fix; the one security item is libexpat in the base image. All
five commits are in REVIEWS.json; the interval is complete.

### libexpat floor (applied)

imgproxy-base v4.0.14 moves to libexpat 2.10.0, which fixes CVE-2026-113351,
CVE-2026-115506, CVE-2026-117610 and CVE-2026-118370. Alpine 3.23 already ships
2.10.0-r0; the runtime stage now requires it, as it does Brotli and the CA
bundle, so a cached layer cannot keep an older package. No request reaches
expat here: libvips uses it only for its `.v` format, which iXoSS never loads,
and fontconfig only for local configuration files.

### BMP correctness fixes (ported in 069d45a)

`823aa6b` is not a security fix, and was ported to correct the output:

| Input | Before | After |
| --- | --- | --- |
| 16-bit BI_RGB (RGB555), white | black | near-white |
| 16-bit BITFIELDS 5-5-5, white | `787cf8` | near-white |
| RLE8 MOVE_TO with dy > 0 | rows one too far down | correct rows |

ASAN reported nothing on the old decoder. Its NULL checks in bmpload.c and
bmpsave.c are ported to stay close to upstream but cannot trigger: `VIPS_MALLOC`
is `g_malloc0`, which aborts rather than returns NULL. It also zeroes the buffer,
so indices past a truncated palette read zeros, not heap data; a test pins this.
Upstream's samples are rebuilt byte for byte in the tests.

**Upgrade note:** the processed-cache key does not cover decoder changes. Resized
or converted results of affected BMPs keep their old pixels until those entries
are evicted or the cache is cleared. Deployments that serve such BMPs should stop
all instances sharing the cache directory and clear it. Other images are unaffected.

### HarfBuzz 15.1.0 (applied)

The signed HarfBuzz APK now uses the checksum-pinned official 15.1.0 archive.
This release includes text shaping, FreeType integration, and malformed-font
fixes. Fonts are supplied by the image. The Alpine subpackage layout and the
disabled raster, vector, and GPU components remain as before.

HarfBuzz version changes can affect rendered text. To regenerate existing
cached text watermarks, stop instances sharing the cache and clear their
dedicated processed-image cache.

### Not applicable

- go-jose and the other Go updates belong to removed cloud code; go-xmp is
  unchanged. Upstream workflow changes do not apply.

### OSS contract and rollback

No change to URL syntax or HTTP behavior; only the pixels of the affected BMPs
change. Revert 069d45a independently to restore the old decoding, then clear the
cache in the same way. Reverting the floor is safe only while the Alpine
repository still resolves libexpat to 2.10.0 or later.

## v4.0.21 applicability and validation

Upstream target: 302105ccd183d0038ef71aa11ab4ff3de5f0c989. Type: security
release ("Fixed several vulnerabilities in BMP and ICO loaders") plus
dependency updates. Both commits are recorded in REVIEWS.json; the interval
is complete.

### BMP/ICO loader fixes (ported in 4f13fb5)

`a0bbb32` (GHSA-c4f2-mxv4-6fp5) is ported to internal/vips:

- bmpload.c: width and height are capped at 1,000,000 and the pixel area at
  INT_MAX/4 before any row-size arithmetic; an INT32_MIN height is rejected
  before negation; row sizes use size_t; strip-geometry `g_assert`s become
  errors, so a malformed BMP fails one request instead of aborting the process.
- icoload.c: the embedded BMP must have a 40-byte BITMAPINFOHEADER, its palette
  must fit the entry, and the synthesized header is written with memcpy.
- bmpsave.c checks the palette write; source.go keeps bytes returned together
  with io.EOF; vips.go rejects blobs over 2 GiB and ignores empty blob writes.

The port already parenthesized `MAX_ICO_ENTRY_DATA_SIZE` and keeps its g_free
cleanup. Upstream's binary fixtures are rebuilt in code from their headers.
The deleted bpp=40 integration test corresponds to 60d367c, already present;
a unit regression now pins it.

Evidence against the unpatched code: 10 of 11 new cases failed. Overflowing
widths and an INT32_MIN height were accepted; a 100000x100000 header made
ASAN abort on a 28 GiB allocation; a 1000001-row bottom-up BMP aborted the
whole process on an assertion. With the fix all cases pass, including under
Clang ASAN, together with the full server regression.

### Native library updates (assessed, not built)

imgproxy-base v4.0.13 updates four libraries that Alpine 3.23 ships older.
Each was checked against the functions this image actually calls (library
linkage and imported symbols in Alpine 3.23 vips, libheif plugin priorities).
Decision on 2026-11-03: none is built for now.

| Library | Alpine / upstream | Reached through | Fixes on that path | Decision |
| --- | --- | --- | --- | --- |
| libjpeg-turbo | 3.1.2 / 3.2.1 | libvips, every JPEG | None. libvips uses only the classic libjpeg API (`jpeg_read_scanlines` etc.); the fixes, including CVE-2026-75466, are in TurboJPEG `tj3*`, the Java wrapper, jpegtran, `jpeg_crop_scanline`/`jpeg_skip_scanlines` or API misuse | Not applicable |
| fribidi | 1.0.16 / 1.0.18 | Pango, text watermarks | Pango calls only `fribidi_get_par_embedding_levels_ex`, `fribidi_get_bidi_type` and `fribidi_get_bracket`. The out-of-bounds write (`fribidi_remove_bidi_marks`) and unchecked allocations (`reorder_line`, `log2vis`) are not called. The quadratic time on many isolates is reachable from `text_` | Mitigated by the 14-column text cap (899d7e6) |
| lcms2 | 2.19 / 2.20 | libvips, embedded ICC profiles of source images | Profile I/O double-free guards (`153fd047`) and float CLUT interpolation bounds (`8db7d032`); libvips opens embedded profiles and builds float transforms | Risk accepted: source images are maintained by the operator |
| aom | 3.14.1 / 3.15.3 | libheif, AVIF encoding only (dav1d, priority 150, decodes AVIF ahead of aom's 100) | 3.15.0 fixed a multithreaded-encoding double free; libheif encodes with one thread per CPU. The 3.15.3 overflow is in realtime partitioning, not libheif's default good-quality mode | Risk accepted: encoded pixels come from operator-maintained images |

Revisit lcms2 and aom when any of these changes:

- source images can be supplied by users or other untrusted parties;
- Alpine publishes these versions (re-check at each Alpine package update);
- a fix is published with a known exploit for a path listed above.

Enabling request signing (`IXOSS_KEY`/`IXOSS_SALT`) further limits aom exposure:
unsigned requests can force AVIF encoding of any source at chosen dimensions.
The assessment follows call paths and release notes; no exploit was built for
each fix, and aom 3.15.0's security fixes are only partly described upstream.
This is not a comprehensive native vulnerability audit.
The Go module updates affect removed cloud/telemetry code; go-xmp is unchanged.

### OSS contract

No change to URL syntax, status codes or response bodies for valid images.
Malformed BMP and ICO inputs that were previously accepted, or crashed the
process, now fail with the normal processing error. Separately, 899d7e6 caps
`watermark,text_` at 7 CJK or 14 other characters (400 above that); OSS
documents no such limit, see DIFF.md.

### Rollback

Revert 4f13fb5 together with this record. Do not roll back the loader fixes
without restricting BMP and ICO input, because the assertion failure is a
process-level denial of service.

## v4.0.20 applicability and validation

Upstream target: 40db5f87cd15d64b5bfd35ac645185f075fa31b5.
All four commits are recorded in REVIEWS.json. An `adapted` decision identifies
an independent local implementation in the same release commit; unlike a
historical `ported` decision, it does not require a self-referential commit hash.

### Runtime security updates

imgproxy-base v4.0.12 updates Brotli, libheif, HarfBuzz and librsvg.
Alpine 3.23 supplies Brotli 1.2.1 but older libheif and HarfBuzz packages.
The Dockerfile builds checksum-pinned libheif 1.23.7 from its official source
archive, retaining the shared-library ABI used by libvips. HarfBuzz uses the
signed abuild package (15.0.0-r0). libheif includes libde265/x265 and
AOM/dav1d codecs.
Brotli 1.2.1 is required explicitly. Preserve the existing CA distrust floor.

References:
- https://github.com/google/brotli/releases/tag/v1.2.1
- https://github.com/strukturag/libheif/releases/tag/v1.23.7
- https://github.com/harfbuzz/harfbuzz/releases/tag/15.0.0

The libheif source archive is included in the source-export artifact and
licenses/version information in the runtime image. libheif is installed as
a genuine locally built APK. HarfBuzz now uses its own standard abuild stage
as recorded below.
The package database, ownership and exported inventory record installed versions.
The unused libheif plugin directory is removed. native-versions.txt
also records the source-built libheif version; harfbuzz-version.txt and alpine-packages.txt
record HarfBuzz.
This is not a comprehensive native package vulnerability audit.
librsvg remains Alpine-managed: SVG input processing is deliberately absent.
Pebble is absent. The only direct Go dependency, go-xmp, is unchanged by this release.

### 2026-11-02: build signed native APKs with abuild

Build libheif 1.23.7 and HarfBuzz 15.0.0 from official checksum-pinned release
sources using packaging/libheif/APKBUILD and packaging/harfbuzz/APKBUILD,
based on Alpine 3.23 recipes. Each library has a separate non-root Alpine SDK
stage. abuild applies distribution compiler settings, runs upstream tests,
generates dependency metadata and standard subpackages, and signs the APKs.

The Go stage installs matching libheif runtime/dev packages and HarfBuzz
core/dev/Cairo/GObject/ICU/subset/static/utility/document packages. The final
image installs only the required runtime packages. HarfBuzz's unused new
raster/vector/GPU backends are disabled. APK installation verifies signatures;
extra signing-key trust is removed afterward, without --allow-untrusted.
The native-export target exposes APKs and public keys. Source export includes
both recipes and matching native sources, with original licenses and no private
keys. This improves provenance and dependency resolution; it does not guarantee
a vulnerability scan with no findings.

Validation: libheif CTest had 39 passed and 12 conditionally skipped entries,
with no failures; all 241 HarfBuzz Meson tests passed. Exported APK signatures,
C header/link probes, header/runtime versions, automatic shared-library
dependencies and matching source/license checks passed. The final runtime has
no development packages or temporary signing keys. Full application regression
and ordinary/Race tests in the native SDK passed. Latin, Chinese, mixed and
missing-font fallback watermark samples matched the preceding image pixel for
pixel; these samples do not guarantee unchanged output for every font. Retain
the preceding image, configuration and matching source for rollback.

### OSS contract

Keep P_ in 1..100 and reject P_0/negative values. Omitting P_ keeps the watermark
at its native size. Do not import imgproxy's URL parser or expose its scale
argument. No change to application version, URL syntax or HTTP semantics.

### Validation and rollback

Run the project full regression, including ordinary/race tests, native ICO/BMP
ASAN checks and govulncheck. On the actual image verify loaded library versions,
HEIC/AVIF and other formats, Chinese/mixed watermarks, BYPASS, cache, signing,
ETag, SVG rejection, CA subjects and source-download integrity.

Retain the previous image digest, compose configuration and matching source.
On regression restore that image/configuration without deleting image data or
cache volumes; isolate processed caches across versions when output differs.
Revert this version commit independently. Rolling back native security fixes
requires restricting affected input formats until a fixed image is available.

## v4.0.19 applicability

All six upstream commits are recorded separately in REVIEWS.json.

The applicable trust-store change is already implemented in ca1ac3d:
both Docker stages require ca-certificates-bundle >= 20261020-r0.
Image regression checks the actual trusted subjects and rejects the three
removed emSign roots. Retain that behavior and the existing Alpine runtime.

Ubuntu migration, AWS Lambda adapter, allocator entrypoint, cloud SDKs and
upstream release version do not map to local runtime components.
The local go-xmp dependency is unchanged upstream. No OSS behavior changes.

Verification: full server regression passed, including native bounds tests.
Rollback: reverting this record must not remove the existing CA package floor.

## v4.0.18 applicability

Baseline: v4.0.17. All 12 upstream commits are recorded in REVIEWS.json.

- BMP RLE8 row-buffer padding fix is already in ca1ac3d, including pixel and
  truncation regressions. Keep the 256-byte minimum and local cleanup.
- ASAN coverage is already in CI. The upstream DCT test helper is absent.
- SVG/XML sanitization and remote Content-Disposition code are absent.
  Preserve SVG rejection and local fixed source-download filename.
- Cloud SDK updates, upstream test harness and Ubuntu base are not imported.
- OSS URL syntax, status codes and watermark semantics stay unchanged.

Verification: source lock, maintenance-tool tests and server regression.
Rollback: revert this record only; do not undo existing BMP security fixes.
