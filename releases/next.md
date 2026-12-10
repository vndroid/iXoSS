## Highlights

## Breaking changes

- When `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION` is set, animations must
  also fit `IXOSS_MAX_SRC_RESOLUTION` across all frames.

## Security

- Truncated Photoshop resource names in source metadata no longer
  crash the transform with HTTP 500.
- `IXOSS_MAX_ANIMATION_FRAME_RESOLUTION` no longer replaces the total
  pixel budget for animations.

## Upgrade notes
