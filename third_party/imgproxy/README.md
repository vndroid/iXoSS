# imgproxy port baseline

The audited release baseline is **v4.0.17**, commit
`2c89e4ebff3384caf6752db2ec861b4ef5fe675c`.
The machine-readable version marker is [UPSTREAM.json](UPSTREAM.json).
This is a maintained source port, not an imgproxy module dependency or an
unmodified copy of that release. It does not set iXoSS's release version.

## Provenance and comparison

The original import did not record a tag or commit. Its exact historical origin
cannot be recovered uniquely from the adapted files. The previous description
as approximately v4.0.14/v4.0.15 was incomplete: the port also contains master
changes absent from those releases.

The audit on 2026-10-22 compared every non-test Go/C/header file in the 13
derived directories listed in NOTICE. Only the import prefix was normalized
from `github.com/vndroid/iXoSS/internal/` to
`github.com/imgproxy/imgproxy/v4/`; comments, whitespace and code were not
normalized. Against v4.0.17, 44 files match exactly after that rewrite, 38
contain modifications, and 9 have no upstream counterpart. (The 2026-10-22
audit found 51 and 31; the v4.0.21 backport moved vips/bmpsave.c and
vips/source.go from identical to modified, the v4.0.25 backport moved
imagemeta/iptc/iptc.go, the bounded resource-name parser moved
imagemeta/photoshop/photoshop.go, running actions in the order of the
request moved processing/fix_size.go, and holding rotated images and circles to
the largest result dimension moved processing/prepare.go.) UPSTREAM.json
records the local and upstream SHA-256 values and classification for each file.
[PORT.diff](PORT.diff) contains the complete normalized source differences
(a unified diff without context lines),
including the nine local-only files. It is comparison evidence; module-path
rewriting is intentionally absent from that diff.
Tests are excluded from the source count, not from verification.

Ported files now carry a common iXoSS modification notice. Raw local hashes
include it; the comparison removes only that exact prefix before the import
rewrite. Original upstream notices and other comments are not removed.
`NOTICE.upstream` retains the original upstream NOTICE verbatim, with its hash
recorded in the lock. Its dependency list is historical, not our image inventory.

For the same audited directories, v4.0.14 and v4.0.15 have identical source.
Between v4.0.15 and v4.0.17 the only production-source changes in those
directories are the two ICO security fixes listed below. Changes to upstream
dependencies and Docker base images are not source patches to this port:
iXoSS has its own go.mod and Alpine runtime, which need separate maintenance.

An additional comparison used master commit
`afd17ddbc8d8b24cdfd276b68a1064d28aaed261`: 58 of the 82 common files matched
before this backport. Six files differing from the release instead match that
master snapshot. Examples of already present master changes are:

| Commit | Already present feature |
| --- | --- |
| `89ef08ed2728f176289aa339bb5599a9825a98bc` | LogValue methods in image/gravity/resize types |
| `faf382077474eee3c406fa85e8007d340619be12` | TIFF unlimited option; iXoSS detects availability at runtime |
| `3efedd9fb5bc18a8686fbf807826b3791fd13ed1` | Auxiliary image provider Close lifecycle |

These are comparison evidence, not proof that the complete commits were
cherry-picked or that every master change was imported.

## Intentional differences

The 38 modified files fall into these groups; the per-file list is in the lock:

| Area | Differences retained by iXoSS |
| --- | --- |
| processing (11 files), options/keys | OSS-specific operations/options, several runs of the pipeline for one request, arbitrary rotation, brightness/contrast, rounded shapes and what these do to the largest result dimension, output format/animation handling, removal of SVG processing, local timeout API and error handling, deadline cancellation of libvips work, a result pixel check after every pipeline step |
| vips (13 files) | Additional C operations, runtime encoder/load-option probes, per-request save overrides, decoupling from upstream imagedata/options, configuration/error adaptation, libvips saver compatibility, ICO buffer cleanup, deadline hooks on loads and memory copies, the RLE8 padding bound and the v4.0.21 and v4.0.22 BMP/ICO loader fixes |
| security (4 files) | IXOSS configuration and limit validation, original-header checks, signing helper and adapted errors, a result pixel budget, and a frame limit that adds to rather than replaces the total budget |
| auximageprovider (3 files) | Close interface, startup-loaded fixed watermarks with bounded HTTP(S) reads, and removal of inactive fallback configuration |
| env (3 files), imagetype/type | Removal of cloud-config support, IXOSS prefix handling, master logging/type changes and the v4.0.24 wildcard fix |
| imagemeta/iptc | The v4.0.25 dataset length check |
| imagemeta/photoshop | Resource names parsed by their length byte, so truncated metadata ends parsing instead of panicking (unfixed upstream as of v4.0.28) |

The nine local-only files are processing/adjust.go, rotate_free.go,
round_corners.go, passes.go, which runs the pipeline once for each stretch of
a request that is in its order, geometry.go, which works out size-dependent
options from the image as it is cropped and scaled, and resize_limit.go,
which holds a resize to OSS's result bounds, and vips/watch.c, watch.go and
watch.h, which let a request deadline stop libvips evaluation in progress. The
rewritten internal/imagedata and internal/timeout are outside the 13 copied
directory trees. Removed upstream packages (including
cloud storage, monitoring, URL parser and SVG processing), HTTP/OSS front-end
code and new tests are not described as identical upstream files. See the
root README's "What was changed relative to imgproxy" for the functional detail.

## Security patches included

| Upstream release / commit | Ported behavior |
| --- | --- |
| v4.0.16 / `a821b6a4cb07a1bf2bb9077431d1c1e734d79917` | Reject declared ICO entries above 10 MiB before allocating; check allocation failure; free buffers on failures |
| v4.0.17 / `39fd9e844a8a46084161502e993d5a3c16ccf28d` | Require a full 40-byte BMP payload header, excluding the synthesized 14-byte BMP file header |
| v4.0.18 / `9d8bf3e54b8665a98c5934df15e7d0a31c5934e2` | Reserve 256 bytes for the longest RLE8 absolute run: 255 pixel bytes plus one word-alignment padding byte |
| v4.0.21 / `a0bbb32a218801a454f04339caa4fc0f4bf6d790` | Bound BMP width, height and area before row-size arithmetic; reject INT32_MIN height; turn strip-geometry assertions into errors; require a 40-byte BITMAPINFOHEADER and an in-bounds palette in ICO BMP entries |
| v4.0.24 / `1d8e164d6275061dd75b5c7b31ffef58371541ec` | Keep URL pattern wildcards from matching `?` and `#` (not reachable in iXoSS) |
| v4.0.25 / `f62ffd293514606b9c91e551823f79cb27c98b17` | Reject IPTC dataset lengths beyond the remaining data |
| v4.0.26 / `47634b8fced5a86d88c72832f17200cc309026e3` | Reject dot-only path segments (implemented in the rewritten `internal/source`, outside the 13 copied trees) |

The v4.0.16 length check alone was insufficient. The port uses the corrected
v4.0.17 payload check directly and retains its existing g_free cleanup.
The size cap also prevents overflowing `data_size + BMP_FILE_HEADER_LEN`.
Regression tests exercise oversized and overflowing declarations, truncated
headers (including the 26..39-byte gap), and valid PNG/BMP ICO decoding and
pixel output. Allocation failure is guarded in C but is not fault-injected.

Earlier BMP fixes (`6f56c3a1dcc5f963ee527b8a9ebd0b2bcae6ca33` and
`60d367c8deb20aa514afeb8f7b21cef7e53085ed`) are already present:
their fixes remain present; bmpload.c now differs from the pinned release by
the additional RLE8 padding bound. New tests force lazy decoding for narrow
and full-width odd/even runs, check decoded pixels and reject truncated input.
CI runs the ICO/BMP regression cases with Clang ASAN. Leak detection is disabled
because of unrelated fontconfig reports; this is a bounds check, not a leak audit.

## Reproducing the audit

Use a clean imgproxy checkout at the exact baseline commit:

```sh
git clone https://github.com/imgproxy/imgproxy.git ../imgproxy-reference
git -C ../imgproxy-reference checkout --detach 2c89e4ebff3384caf6752db2ec861b4ef5fe675c
python3 tools/audit_imgproxy.py --upstream ../imgproxy-reference
```

Without --upstream, the command checks local file hashes against the recorded
audit; CI runs this check so changes to the port require updating its record.
With --upstream it also compares upstream hashes and classifications.
It also verifies release tags, the complete reviewed commit interval and its
changed-file lists against that checkout. Offline CI validates record structure,
source hashes, notice integrity, counts and pending/completed review consistency;
it cannot prove that a human applicability decision is correct.
After reviewing an intentional source change, add --write to regenerate the
file audit. A future baseline update must explicitly change the pinned version,
commit, patch history and this document; --write does not choose a new version.

## Release review records

`UPSTREAM.json` separates the fixed source baseline from review progress and
maps copied files and rewritten/removed components to their local counterparts.
`REVIEWS.json` records every commit in v4.0.15..v4.0.17, including dependencies,
applicability reasons and validation evidence for the two adopted ICO patches.
Earlier BMP fixes are recorded as prior evidence, not a completed older review
interval. This is not a comprehensive audit of older history or native packages.

### 2026-10-22: reviewed through v4.0.19

The additional interval in `REVIEWS.json` covers all 18 commits in
v4.0.17..v4.0.19, ending at `19b29fe921c5e02c26ae30536711e477d53d5c6d`.
The source baseline remains v4.0.17; the review cursor is not a claim that this
port has become an unmodified v4.0.19 release.

- Backported `9d8bf3e`'s one-byte BMP RLE8 overflow fix. The new test reproduced
  a 256-byte write beyond a 255-byte heap allocation with the old decoder.
  ASAN reported `unknown-crash` on this toolchain, with the explicit write size
  and allocation boundary. The patched ordinary/race/ASAN cases pass.
- Adapted `29bd1cd`'s ASAN CI testing to local ICO/BMP regressions. Its DCT
  helper fix has no source target: upstream testutil/dct2.c was never imported.
- SVG sanitizer/XML fixes (`d5661b1`, `731497e`, `f729ff9`) have no local target.
  SVG is rejected by the default original endpoint (415) and processing (422).
  Explicit non-image passthrough uses application/octet-stream with nosniff;
  it deliberately does not implement or promise SVG sanitization.
- URL-query leakage into Content-Disposition (`05b1cbc`) has no local target.
  The remote fetcher and upstream response handlers are absent. Local image
  responses do not derive attachment filenames from URLs; the source archive
  download uses a fixed filename.
- Adapted v4.0.19's CA distrust outcome to Alpine: both Docker stages require
  `ca-certificates-bundle>=20261020-r0`, upgrading even a cached older base.
  Runtime bundle verification excludes emSign ECC Root CA - C3, emSign ECC
  Root CA - G3 and emSign Root CA - C1 while retaining a populated trust store.
  This is an Alpine package update, not a port of Ubuntu or the Lambda adapter.
- The upstream Go module updates affect removed cloud/telemetry/tooling code;
  go-xmp v1.0.0 is unchanged and this project already builds with Go 1.27.3.

The supplemental master check covers `afd17ddbc8d8b24cdfd276b68a1064d28aaed261`
through `5d0dd567a134d85341f9d3256b487bfd503a9f79`. Beyond the reviewed release
changes and merges, it contains a base-image version bump, not an additional
runtime source fix to port. The upstream base v4.0.9..v4.0.11 diff contains
dependency version updates rather than additional native source patches.
Native versions remain Alpine-managed; this review does not certify all
native dependencies as free of vulnerabilities.

To prepare a later release review using a temporary upstream checkout:

```sh
python3 tools/review_imgproxy.py --upstream ../imgproxy-reference \
  --from-ref v4.0.17 --to-ref NEW_RELEASE > review-candidates.json
python3 -m unittest discover -s tools -p 'test_*.py'
```

Replace NEW_RELEASE with the selected tag. The report resolves full SHAs and
includes every commit, even unmapped files, without applying patches or deciding
applicability. Review release notes, complete diffs, callers and dependencies.
Use `adapted` for an independent implementation in the same release commit,
or `ported`, `already_present`, `not_applicable`, `pending_analysis`,
`pending_port` or `pending_validation`, recording reasons and regression evidence.
Keep an interval incomplete while any decision is pending. Updating the review
cursor does not change the source baseline or make a partial port a pure release.

### 2026-10-30: per-release review through v4.0.20

The v4.0.17 source baseline is unchanged. Release-specific applicability:
[CHANGE.md](CHANGE.md), which is updated for every upstream release.
The existing BMP and CA fixes are retained. The new native security builds
adapt libheif 1.23.7 to Alpine; Brotli 1.2.1 is required. Following the
2026-11-02 packaging review, HarfBuzz 15.0.0 also uses an isolated standard
abuild stage with signed APKs.
The OSS watermark contract is unchanged. See CHANGE.md’s v4.0.20 entry for image
inventory limitations, source archives, verification and rollback.

### 2026-11-03: per-release review through v4.0.21

v4.0.21 is a security release. The BMP/ICO loader fixes from `a0bbb32` are
ported (4f13fb5); before the fix, one crafted BMP could abort the whole
process on an assertion. The v4.0.17 source baseline is unchanged.

imgproxy-base v4.0.13 updates fribidi, lcms2, aom and libjpeg-turbo, which
Alpine 3.23 ships older. Each was assessed against this image's call paths and
none is built for now: libjpeg-turbo's fixes are unreachable, fribidi's
reachable case is bounded by the watermark text cap, and the lcms2/aom risk is
accepted while source images are operator-maintained. The interval is complete;
CHANGE.md's v4.0.21 entry lists the reasons and when to revisit them.

The same review corrected a v4.0.20 record: `CHANGELOG.md` belongs to
`f9b2a42`, not to the release commit. Only `--upstream` audits can detect
such path errors; run one against a reference checkout for every new interval.

### 2026-11-06: per-release review through v4.0.22

v4.0.22 is a bug-fix release, not a vulnerability release. The image now requires
libexpat 2.10.0 from Alpine, and the BMP correctness fixes from `823aa6b` are
ported (069d45a). The interval is complete; CHANGE.md's v4.0.22 entry has the cache
upgrade note for affected BMPs. The v4.0.17 source baseline and port counts are
unchanged.

### 2026-11-09: per-release review through v4.0.23

v4.0.23 has no vulnerability fix and nothing applicable to this port: its media
CSP belongs to the removed response writer, and its Go updates to removed code.
The v4.0.17 source baseline and port counts are unchanged. See CHANGE.md.

### 2026-11-20: per-release review through v4.0.24

v4.0.24 is a security release. Its URL-pattern wildcard fix is ported (f7bd129) but is
not reachable here, since iXoSS has no source allowlist. The Go 1.27.4 update in
the base image is applied as a `go.mod` floor, because it fixes net/http issues.
libjxl 0.13.0 is assessed and not built while source images are
operator-maintained. The v4.0.17 source baseline and port counts are unchanged.
See CHANGE.md's v4.0.24 entry.

### 2026-11-27: per-release review through v4.0.25

v4.0.25 fixes IPTC dataset lengths that exceed the data. It is reachable here
with the default metadata settings and is ported (5e2b4c3). The imgproxy-base v4.0.16
library updates are assessed and not built; see CHANGE.md. The v4.0.17 source
baseline remained unchanged at that review.

### 2026-12-01: per-release review through v4.0.26

v4.0.26 forbids dot-only path segments. The local resolver had the matching
issue, so the rule is ported (7b01e9e); the libexpat floor is raised to 2.11.0
(47658f4). libvips and GLib updates are assessed and not built. The v4.0.17 source
baseline and port counts are unchanged. See CHANGE.md.


### 2026-12-09: per-release review through v4.0.27

v4.0.27 fixes a private address guard bypass and Azure container name checks for
remote and cloud sources, which iXoSS does not have. The Go 1.27.5 update in the
base image is applied by the release workflow, which refuses to publish with an
older Go 1.27 patch; `go.mod` names only `go 1.27.0`. Pango 1.59.0 is assessed and not
built. The v4.0.17 source baseline and port counts are unchanged. See CHANGE.md.

### 2026-12-22: per-release review through v4.0.28

v4.0.28 limits sources to five bands, which is reachable through TIFF and is
ported (693dde2), and fixes SVG sanitizer bypasses, which do not apply because
SVG is refused. The imgproxy-base v4.0.19 updates (PCRE2, libjpeg-turbo, librsvg,
GLib) are assessed and not built. The v4.0.17 source baseline and port counts are
unchanged. See CHANGE.md.
