FROM alpine:3.24 AS harfbuzz-native
RUN apk add --no-cache alpine-sdk doas 'ca-certificates-bundle>=20261020-r0' \
    && adduser -D builder \
    && addgroup builder abuild \
    && mkdir -p /etc/doas.d /home/builder/aports/main/harfbuzz \
        /harfbuzz-apks /harfbuzz-keys /harfbuzz-src /harfbuzz-licenses \
    && echo 'permit nopass :abuild' > /etc/doas.d/abuild.conf \
    && chown -R builder:builder /home/builder /harfbuzz-apks /harfbuzz-keys /harfbuzz-src /harfbuzz-licenses
COPY --chown=builder:builder packaging/harfbuzz/APKBUILD /home/builder/aports/main/harfbuzz/APKBUILD
COPY tools/build_harfbuzz.sh /build_harfbuzz.sh
USER builder
ENV PACKAGER="iXoSS HarfBuzz build <harfbuzz-build@ixoss.invalid>" JOBS=2
RUN sh /build_harfbuzz.sh

FROM alpine:3.24 AS vips-native
RUN apk add --no-cache alpine-sdk doas 'ca-certificates-bundle>=20261020-r0' \
    && adduser -D builder \
    && addgroup builder abuild \
    && mkdir -p /etc/doas.d /home/builder/aports/community/vips \
        /vips-apks /vips-keys /vips-src /vips-licenses \
    && echo 'permit nopass :abuild' > /etc/doas.d/abuild.conf \
    && chown -R builder:builder /home/builder /vips-apks /vips-keys /vips-src /vips-licenses
COPY --chown=builder:builder packaging/vips/APKBUILD /home/builder/aports/community/vips/APKBUILD
COPY tools/build_vips.sh /build_vips.sh
USER builder
ENV PACKAGER="iXoSS libvips build <vips-build@ixoss.invalid>" JOBS=2
RUN sh /build_vips.sh

# Export the signed APKs and public verification key independently of the app.
FROM scratch AS native-export
COPY --from=harfbuzz-native /harfbuzz-apks/ /apks/
COPY --from=harfbuzz-native /harfbuzz-keys/ /keys/

COPY --from=vips-native /vips-apks/ /apks/
COPY --from=vips-native /vips-keys/ /keys/

FROM golang:1.27-alpine3.24 AS build
# Use the signed packages directly from the export stage during installation.
RUN --mount=type=bind,from=native-export,source=/apks,target=/tmp/native-apks \
    --mount=type=bind,from=native-export,source=/keys,target=/tmp/native-keys \
    cp /tmp/native-keys/*.pub /etc/apk/keys/ \
    && apk add --no-cache 'ca-certificates-bundle>=20261020-r0' \
        build-base pkgconf tar gzip \
        libheif libheif-aom libheif-x265 libheif-jpeg \
        /tmp/native-apks/harfbuzz-[0-9]*.apk /tmp/native-apks/harfbuzz-dev-*.apk \
        /tmp/native-apks/harfbuzz-cairo-*.apk /tmp/native-apks/harfbuzz-gobject-*.apk \
        /tmp/native-apks/harfbuzz-icu-*.apk /tmp/native-apks/harfbuzz-subset-*.apk \
        /tmp/native-apks/vips-[0-9]*.apk /tmp/native-apks/vips-dev-*.apk \
        /tmp/native-apks/vips-cpp-*.apk /tmp/native-apks/vips-heif-*.apk /tmp/native-apks/vips-jxl-*.apk \
    && for key in /tmp/native-keys/*.pub; do rm "/etc/apk/keys/$(basename "$key")"; done
COPY --from=harfbuzz-native /harfbuzz-src/harfbuzz.tar.xz /out/native-source/harfbuzz.tar.xz
COPY --from=vips-native /vips-src/vips.tar.xz /out/native-source/vips.tar.xz
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY tools/ ./tools/
COPY releases/ ./releases/
COPY packaging/ ./packaging/
COPY third_party/ ./third_party/
COPY LICENSE LICENSE-imgproxy NOTICE README.md DIFF.md Dockerfile docker-entrypoint.sh compose.example.yaml ./
# The source archive is byte-for-byte reproducible: GNU tar with sorted
# entries, fixed times, owners and modes, and gzip without a name or timestamp,
# so every build of the same tree, on any architecture or runner, gives the
# same archive. The release workflow relies on that.
RUN set -o pipefail \
    && go mod vendor \
    && mkdir -p /out/licenses \
    && cp /usr/local/go/LICENSE /out/licenses/LICENSE-Go \
    && cp /usr/local/go/PATENTS /out/licenses/PATENTS-Go \
    && cp -r /out/native-source ./native-source \
    && tar --format=gnu --sort=name --mtime=@0 \
        --owner=0 --group=0 --numeric-owner --mode=u+rwX,go=rX \
        -cf - native-source cmd internal vendor tools releases packaging third_party \
        go.mod go.sum LICENSE LICENSE-imgproxy NOTICE README.md DIFF.md Dockerfile docker-entrypoint.sh compose.example.yaml \
        | gzip -n > /out/source.tar.gz
ARG CHANNEL=DEVELOPMENT
ARG BUILD_DATE=""
ARG REVISION=unknown
RUN build_date="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}" \
    && CGO_ENABLED=1 go build -trimpath \
        -ldflags="-s -w -X main.Channel=${CHANNEL} -X main.BuildDate=${build_date} -X main.Revision=${REVISION}" \
        -o /out/ixoss ./cmd/ixoss

# Export matching source as a release asset, separate from the runtime image.
FROM scratch AS source-export
COPY --from=build /out/source.tar.gz /ixoss-source.tar.gz

# The runtime filesystem is assembled here and copied into an empty image as a
# single layer. apk upgrade replaces files alpine:3.24 already ships, and in a
# layer above the base image those replaced files would stay in the base layer
# and ship twice. apk itself is removed once the packages are in: the image
# never installs anything at run time, and without apk and busybox's TLS
# helper nothing needs OpenSSL.
# release.yml reads the image tag's Alpine version from this line.
FROM alpine:3.24 AS rootfs
# Trust this build's key only for installation; retain the normal Alpine keys.
RUN --mount=type=bind,from=native-export,source=/apks,target=/tmp/native-apks \
    --mount=type=bind,from=native-export,source=/keys,target=/tmp/native-keys \
    cp /tmp/native-keys/*.pub /etc/apk/keys/ \
    && apk upgrade --no-cache \
    && apk add --no-cache 'ca-certificates-bundle>=20261020-r0' \
        'brotli>=1.2.1-r0' 'libexpat>=2.11.0-r0' font-wqy-zenhei \
        libheif libheif-aom libheif-x265 libheif-jpeg libheif-openjpeg \
        /tmp/native-apks/harfbuzz-[0-9]*.apk \
        /tmp/native-apks/vips-[0-9]*.apk /tmp/native-apks/vips-heif-*.apk /tmp/native-apks/vips-jxl-*.apk \
    && for key in /tmp/native-keys/*.pub; do rm "/etc/apk/keys/$(basename "$key")"; done \
    && apk del --no-cache apk-tools ssl_client \
    && addgroup -S -g 10001 ixoss \
    && adduser -S -D -H -u 10001 -G ixoss ixoss \
    && mkdir -p /srv/images /var/cache/ixoss /usr/share/doc/ixoss \
    && chown ixoss:ixoss /srv/images /var/cache/ixoss \
    && ln -s usr/local/bin/docker-entrypoint.sh /docker-entrypoint.sh \
    && awk -F: '$1 == "P" { p = substr($0, 3) } $1 == "V" { v = substr($0, 3) } \
        $1 == "T" { t = substr($0, 3) } $0 == "" && p != "" { print p "-" v " - " t; p = "" } \
        END { if (p != "") print p "-" v " - " t }' /lib/apk/db/installed \
        | sort > /usr/share/doc/ixoss/alpine-packages.txt \
    && cp /lib/apk/db/installed /usr/share/doc/ixoss/alpine-package-metadata.txt

FROM scratch AS runtime
ARG IXOSS_SOURCE_URL=""

COPY --from=rootfs / /
COPY --from=harfbuzz-native /harfbuzz-licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=vips-native /vips-licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=build /out/ixoss /usr/local/bin/ixoss
# On PATH and named without a directory, as official images do, so `docker ps`
# shows it the same way. /docker-entrypoint.sh stays as a link for anyone who
# names it in --entrypoint.
COPY --chmod=755 docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
COPY LICENSE LICENSE-imgproxy NOTICE /usr/share/doc/ixoss/
COPY third_party/imgproxy/ /usr/share/doc/ixoss/imgproxy/
COPY third_party/licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=build /out/licenses/ /usr/share/doc/ixoss/licenses/

# An empty image inherits no environment, so PATH is alpine:3.24's, restated.
ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    IXOSS_ROOT=/srv/images \
    IXOSS_CACHE_DIR=/var/cache/ixoss \
    IXOSS_BIND=0.0.0.0:8080 \
    IXOSS_SOURCE_URL=${IXOSS_SOURCE_URL}

USER ixoss:ixoss
EXPOSE 8080
ENTRYPOINT ["docker-entrypoint.sh"]
CMD ["ixoss"]
