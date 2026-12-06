FROM alpine:3.24 AS native
RUN apk add --no-cache alpine-sdk doas 'ca-certificates-bundle>=20261020-r0' \
    && adduser -D builder \
    && addgroup builder abuild \
    && mkdir -p /etc/doas.d /home/builder/aports/main/libheif \
        /native-apks /native-keys /native-src /native-licenses \
    && echo 'permit nopass :abuild' > /etc/doas.d/abuild.conf \
    && chown -R builder:builder /home/builder /native-apks /native-keys /native-src /native-licenses
COPY --chown=builder:builder packaging/libheif/APKBUILD /home/builder/aports/main/libheif/APKBUILD
COPY tools/build_native.sh /build_native.sh
USER builder
ENV PACKAGER="iXoSS build <build@ixoss.invalid>" JOBS=2
RUN sh /build_native.sh

# A separate SDK stage keeps HarfBuzz changes from rebuilding libheif.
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
COPY --from=native /native-apks/ /tmp/libheif-apks/
COPY --from=native /native-keys/ /tmp/libheif-keys/
USER builder
ENV PACKAGER="iXoSS libvips build <vips-build@ixoss.invalid>" JOBS=2
RUN sh /build_vips.sh

# Export the signed APKs and public verification key independently of the app.
FROM scratch AS native-export
COPY --from=native /native-apks/ /apks/
COPY --from=native /native-keys/ /keys/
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
        /tmp/native-apks/libheif-[0-9]*.apk /tmp/native-apks/libheif-dev-*.apk \
        /tmp/native-apks/harfbuzz-[0-9]*.apk /tmp/native-apks/harfbuzz-dev-*.apk \
        /tmp/native-apks/harfbuzz-cairo-*.apk /tmp/native-apks/harfbuzz-gobject-*.apk \
        /tmp/native-apks/harfbuzz-icu-*.apk /tmp/native-apks/harfbuzz-subset-*.apk \
        /tmp/native-apks/vips-[0-9]*.apk /tmp/native-apks/vips-dev-*.apk \
        /tmp/native-apks/vips-cpp-*.apk /tmp/native-apks/vips-heif-*.apk /tmp/native-apks/vips-jxl-*.apk \
    && for key in /tmp/native-keys/*.pub; do rm "/etc/apk/keys/$(basename "$key")"; done
COPY --from=native /native-src/libheif.tar.gz /out/native-source/libheif.tar.gz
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

FROM alpine:3.24 AS runtime
ARG IXOSS_SOURCE_URL=""

# Trust this build's key only for installation; retain the normal Alpine keys.
RUN --mount=type=bind,from=native-export,source=/apks,target=/tmp/native-apks \
    --mount=type=bind,from=native-export,source=/keys,target=/tmp/native-keys \
    cp /tmp/native-keys/*.pub /etc/apk/keys/ \
    && apk add --no-cache 'ca-certificates-bundle>=20261020-r0' \
        'brotli>=1.2.1-r0' 'libexpat>=2.11.0-r0' font-wqy-zenhei \
        /tmp/native-apks/libheif-[0-9]*.apk /tmp/native-apks/harfbuzz-[0-9]*.apk \
        /tmp/native-apks/vips-[0-9]*.apk /tmp/native-apks/vips-heif-*.apk /tmp/native-apks/vips-jxl-*.apk \
    && for key in /tmp/native-keys/*.pub; do rm "/etc/apk/keys/$(basename "$key")"; done \
    && addgroup -S -g 10001 ixoss \
    && adduser -S -D -H -u 10001 -G ixoss ixoss \
    && mkdir -p /srv/images /var/cache/ixoss \
    && chown ixoss:ixoss /srv/images /var/cache/ixoss

COPY --from=native /native-licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=harfbuzz-native /harfbuzz-licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=vips-native /vips-licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=build /out/ixoss /usr/local/bin/ixoss
COPY --chmod=755 docker-entrypoint.sh /docker-entrypoint.sh
COPY LICENSE LICENSE-imgproxy NOTICE /usr/share/doc/ixoss/
COPY third_party/imgproxy/ /usr/share/doc/ixoss/imgproxy/
COPY third_party/licenses/ /usr/share/doc/ixoss/licenses/
COPY --from=build /out/licenses/ /usr/share/doc/ixoss/licenses/
RUN apk --no-cache info -vv > /usr/share/doc/ixoss/alpine-packages.txt \
    && cp /lib/apk/db/installed /usr/share/doc/ixoss/alpine-package-metadata.txt

ENV IXOSS_ROOT=/srv/images \
    IXOSS_CACHE_DIR=/var/cache/ixoss \
    IXOSS_BIND=0.0.0.0:8080 \
    IXOSS_SOURCE_URL=${IXOSS_SOURCE_URL}

USER ixoss:ixoss
EXPOSE 8080
ENTRYPOINT ["/docker-entrypoint.sh"]
CMD ["ixoss"]
