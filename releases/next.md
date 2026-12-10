## Highlights

## Breaking changes

- When `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION` is set, animations must
  also fit `IXOSS_MAX_SRC_RESOLUTION` across all frames.
- Results larger than `IXOSS_MAX_SRC_RESOLUTION` (250 MP by default,
  counting every frame) return HTTP 422. This includes padding and
  rotation that enlarge the canvas.

## Security

- Truncated Photoshop resource names in source metadata no longer
  crash the transform with HTTP 500.
- `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION` no longer replaces the total
  pixel budget for animations.
- Resizing, padding and rotation can no longer ask libvips for more
  pixels than a source may have. A 1-pixel-wide strip padded to a square
  previously requested four billion pixels.

## Upgrade notes

- Raise `IXOSS_MAX_SRC_RESOLUTION` if legitimate results exceed 250 MP.
