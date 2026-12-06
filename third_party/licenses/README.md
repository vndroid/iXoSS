# Distribution notices and corresponding source

The project license is `LICENSE` (AGPL-3.0). Imported imgproxy code retains
Apache-2.0 terms in `LICENSE-imgproxy`. The original upstream `NOTICE` is
preserved without edits in `third_party/imgproxy/NOTICE.upstream`; its inventory
describes upstream's build, including packages this port does not use.

Additional original notices are retained here:

- `LICENSE-HarfBuzz`: unchanged COPYING from the source-built HarfBuzz 15.2.0 package. Source:
  https://github.com/harfbuzz/harfbuzz/blob/15.2.0/COPYING
  SHA-256: `ba8f810f2455c2f08e2d56bb49b72f37fcf68f1f4fade38977cfd7372050ad64`.
  Recheck notices when the packaged version changes.

- `LICENSE-libheif`: upstream COPYING from libheif 1.23.7.
  https://github.com/strukturag/libheif/blob/v1.23.7/COPYING
  SHA-256: `fa81ce652315b013359d6e8e4744335f31a50c7c192907176d3632f78a3b4596`.

- `LICENSE-go-xmp`: github.com/trimmer-io/go-xmp v1.0.0, Apache-2.0.
- `LICENSE-Go` and `PATENTS-Go`: the Go toolchain's standard-library license
  and patent grant. Docker copies the actual builder's versions into the image.
- `WenQuanYi-COPYING`, `WenQuanYi-AUTHORS`, `WenQuanYi-README`: unchanged files
  from WenQuanYi Zen Hei 0.9.46. Alpine's package identifies the font license
  as GPL-2.0-only; its original README states a font-embedding exception.
  The original documents are preserved as received. The font is a
  separate runtime file, not linked into the program. Original archive:
  https://distfiles.alpinelinux.org/distfiles/v3.23/font-wqy-zenhei-0.9.46.tar.bz2
  SHA-512: `ff41473fc9bd69c04cc509d1f8915d5bcf99d175ed9dfd2f9627fd56f6a4e7720e4930d35313d1e89f090b229f2e3f461c948046257fadee192dd618471f7833`.

## Project source offer

The Docker build packages the actual build inputs, including uncommitted source
changes, licenses, build instructions and the vendored Go module, into
`/out/source.tar.gz` in the build stage. It excludes Git data, private configuration,
images, caches and build artifacts. The archive is created before compilation
from the same source tree used to build the executable.

The runtime image does not include that archive. Export it separately with
`docker buildx build --target source-export --output type=local,dest=./dist .`
and publish `dist/ixoss-source.tar.gz` as the matching tag's release asset.
Use the same unchanged build inputs and builder image for the runtime build.
Publish the source before distributing the runtime image and provide clear
source download directions next to the image. GitHub's automatic tag archive
does not include the vendored module generated during the build.

Set the build argument `IXOSS_SOURCE_URL` to that release asset's absolute
HTTP(S) URL to bake the offer into the image, or set the environment variable
when deploying. Responses advertise that URL through a `Link` header.
Keep the complete corresponding source available free of charge as required
by the license. The runtime image defaults to no source offer when no URL is
provided; publishing a tag alone does not configure the running service.

Alternatively, mount the matching archive and set `IXOSS_SOURCE_ARCHIVE` to
its readable path. GET/HEAD of `/_ixoss/source.tar.gz` then offer the archive
without an image-request signature. Do not block the offer through a proxy.

For a standalone binary, provide a trusted readable archive through
`IXOSS_SOURCE_ARCHIVE`, or an absolute HTTP(S) `IXOSS_SOURCE_URL` pointing to the
complete corresponding source for that specific build. An archive takes
precedence. Both are unset by default outside the Docker image; operators must
arrange the offer where the license requires it. A link to a moving branch is
not a substitute for source matching the deployed binary.

After extracting the Docker source archive, a compatible Go/libvips development
environment can build with `CGO_ENABLED=1 go build -mod=vendor ./cmd/ixoss`.
The Dockerfile describes the Alpine environment. Preserve the accompanying
license documents when distributing an extracted binary.

## Native runtime packages

The runtime image also includes `alpine-packages.txt` and
`alpine-package-metadata.txt` in `/usr/share/doc/ixoss/`. The latter preserves
installed APK metadata, including versions, origins, licenses and available
aports commit references. The local libvips and HarfBuzz packages use the
recipes under `packaging/`, and their source archives are included in the
source export. Official libheif and its codec plugins use the Alpine
`community/libheif` recipe at the commit recorded in the installed APK metadata.
For example, Alpine 3.24's `1.23.7-r0` uses aports commit
`1e0f09ea95199c8eee2d2965cd900c7caf0ce831` for its
[recipe, source checksums and patch](https://gitlab.alpinelinux.org/alpine/aports/-/tree/1e0f09ea95199c8eee2d2965cd900c7caf0ce831/community/libheif).

Alpine's packaging source is https://gitlab.alpinelinux.org/alpine/aports;
release-branch recipes and recorded package commits identify source archives
and checksums. Alpine source mirrors are at
https://distfiles.alpinelinux.org/distfiles/v3.24/.
Go source matching the actual builder version is available at https://go.dev/dl/.

The project source archive contains iXoSS and its vendored Go module, not every
Alpine library or the toolchain. When redistributing a runtime image, also meet
each native package's license/source obligations using the actual package
inventory and preserve additional relevant copyright notices. Dynamic linking
does not remove LGPL distribution obligations. For GPL/LGPL components outside
a system-library exception, arrange a compliant corresponding-source offering;
do not treat a general upstream homepage as a source offer or warranty that
all package obligations have been discharged.
