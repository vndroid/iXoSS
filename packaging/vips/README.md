# Alpine libvips APKs

The recipe follows Alpine's community/vips APKBUILD for 8.19.0-r0 and
builds the checksum-pinned official libvips release on Alpine 3.24, as
8.19.0-r1 with the features iXoSS never calls disabled: FITS, OpenEXR,
JPEG 2000, SVG, PDF and ImageMagick loading, dzsave archives and FFTW.
Each of them linked its own libraries, which the runtime image then had
to carry: SVG alone brought librsvg, glycin, gdk-pixbuf and the MIME
database, and FITS brought libcurl. Together they were about 30 MB of the
unpacked image.
abuild runs the Meson test suite, generates shared-library dependency
metadata, and signs the packages. The codec modules require the matching
core package. The HEIF module builds against Alpine's `libheif-dev`. The build tests and
runtime image install Alpine's AOM, x265 and JPEG plugins.

The Go build uses the matching development package. The final image
installs the core, HEIF, and JPEG XL packages. Export the signed packages
and public keys with:

```sh
docker buildx build --target native-export --output type=local,dest=./dist/native .
```

The matching source export includes the libvips archive, recipe and build
script. The runtime image includes the upstream license and installed APK
metadata. Build signing keys are temporary and private keys stay in the
SDK stages.

Processed results encoded with a previous libvips version can remain in the
cache. Clear the dedicated cache with all sharing instances stopped if
existing results need to be regenerated.
