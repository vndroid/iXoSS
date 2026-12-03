#!/bin/sh
set -eu
cd /home/builder/aports/community/vips
abuild-keygen -a -i -n -b 4096
doas apk update
# Build the HEIF module against the same libheif used in the final image.
doas cp /tmp/libheif-keys/*.pub /etc/apk/keys/
doas apk add /tmp/libheif-apks/libheif-*.apk
abuild -r -K -P /home/builder/packages -s /home/builder/distfiles
CARCH=$(abuild -A)
. ./APKBUILD
cp /home/builder/packages/community/"$CARCH"/vips-*.apk /vips-apks/
cp /home/builder/.abuild/*.rsa.pub /vips-keys/
cp "/home/builder/distfiles/$pkgname-$pkgver.tar.xz" /vips-src/vips.tar.xz
cp "src/$pkgname-$pkgver/LICENSE" /vips-licenses/LICENSE-libvips
printf 'vips %s (abuild)\n' "$pkgver" > /vips-licenses/vips-version.txt
