## Highlights

Released images are built with the newest Go 1.27 patch release, currently Go 1.27.5 with its HTTP, JSON and MIME security fixes.

## Breaking changes

None.

## Security

- Build with Go 1.27.5 (released 2026-12-08), which fixes security issues in `net/http`, `encoding/json` and `mime`. The release workflow now refuses to publish an image built with an older Go 1.27 patch release.

## Upgrade notes

- `go.mod` requires only Go 1.27. When building from source, use the newest 1.27 patch release to get the standard library security fixes.
