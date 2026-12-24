## Highlights

## Breaking changes

## Fixed

- Health probes against a libvips that does not return no longer start
  one more call into libvips each. Every probe used to leave a thread
  behind, until the process ran out of them.

## Upgrade notes
