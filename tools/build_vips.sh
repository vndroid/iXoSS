#!/bin/sh
set -eu
cd /home/builder/aports/community/vips
abuild-keygen -a -i -n -b 4096
doas apk update
# The recipe resolves libheif-dev from Alpine. Enable the runtime codecs
# while running the upstream tests as well.
doas apk add libheif-aom libheif-x265 libheif-jpeg
abuild -r -K -P /home/builder/packages -s /home/builder/distfiles
CARCH=$(abuild -A)
. ./APKBUILD
cp /home/builder/packages/community/"$CARCH"/vips-*.apk /vips-apks/
cp /home/builder/.abuild/*.rsa.pub /vips-keys/
cp "/home/builder/distfiles/$pkgname-$pkgver.tar.xz" /vips-src/vips.tar.xz
cp "src/$pkgname-$pkgver/LICENSE" /vips-licenses/LICENSE-libvips
printf 'vips %s (abuild)\n' "$pkgver" > /vips-licenses/vips-version.txt
