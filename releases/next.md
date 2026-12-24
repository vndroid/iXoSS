## Highlights

## Breaking changes

## Added

- A watchdog notices work that libvips does not give back.
  `IXOSS_PROCESS_TIMEOUT_MS` stops libvips only between the pieces of an
  image it computes, so a call into a codec that never returned kept its
  processing slot until the process was restarted, while `/healthz` went
  on answering `200`. A slot held five minutes past the timeout is now
  logged with the request holding it and counted in the new
  `ixoss_processing_slots_stuck` gauge. Once every slot is stuck, or a
  health probe has been inside libvips that long, `/healthz` and `/readyz`
  answer `503` and the process exits with status 1 five seconds later.

## Changed

- The Compose example limits the container to 2 GiB of memory, so that
  running out stops this container and not another one on the host.

## Fixed

- Health probes against a libvips that does not return no longer start
  one more call into libvips each. Every probe used to leave a thread
  behind, until the process ran out of them.

## Upgrade notes

- Run iXoSS under a restart policy, such as `restart: unless-stopped` in
  Compose, as the example does, or `Restart=on-failure` in systemd, so
  that a process the watchdog stops is replaced. Docker does not restart
  a container for failing its health check.
