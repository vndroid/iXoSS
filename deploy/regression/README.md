# Regression on your own machine

[中文](README.zh_CN.md)

iXoSS links libvips through cgo, so building and testing it needs the libvips
headers. `run.sh` copies your working tree, uncommitted changes included, to a
machine that has Docker and runs the same jobs there as GitHub CI
(`ci.yml` and `govulncheck.yml`), in the same images. Your own machine only
needs ssh and rsync.

Same-repository pull requests skip the GitHub CI jobs. Run this before you
push.

## Requirements

**Your machine** (macOS or Linux)

- `ssh` and `rsync` (macOS's own openrsync works)
- `python3`, optional: used for the imgproxy source lock check. If it is
  missing, the check is skipped with a warning and CI runs it.

**The test machine** (Linux, x86_64 or arm64)

- Docker, usable by the ssh user without `sudo` (in the `docker` group)
- `rsync`
- `python3`, optional: warns when the Go image is not the newest patch. If it
  is missing, the check is skipped with a message and CI runs it.
- key-based ssh login from your machine
- internet access: it pulls `golang:1.27-alpine3.24`, Alpine packages, Go
  modules and the Go vulnerability database
- disk: several GB. The first run builds libvips and HarfBuzz from
  `packaging/` (the Dockerfile's `build` stage) and takes a long time; Docker's
  layer cache makes later runs fast until `packaging/` changes.

The test machine can also be your own computer. Pass `localhost` if it runs
sshd, or run `remote.sh` directly, as shown under "Without ssh" below.

## Usage

```sh
deploy/regression/run.sh 192.0.2.10
deploy/regression/run.sh user@192.0.2.10
deploy/regression/run.sh -p 2222 -d work/ixoss my-ssh-alias
```

It prints `REGRESSION OK` when everything passes and exits non-zero otherwise.

| Option | Meaning |
|---|---|
| `-d DIR` | working directory on the host, relative to its home (default `ixoss-regression`) |
| `-p PORT` | ssh port |
| `--no-vuln` | skip `govulncheck` |
| `--no-local` | skip the local python3 checks |
| `--keep` | keep `DIR` and the `ixoss-ci:build` image on the host afterwards |

## What runs

On your machine: `tools/audit_imgproxy.py` and the tests under `tools/`.

On the host, each CI job in a throwaway container with the source mounted
read-only:

| CI job | Image | Checks |
|---|---|---|
| `tidy` | `golang:1.27-alpine3.24` | gofmt, `go mod tidy -diff` |
| `alpine` | the Dockerfile's `build` stage (`ixoss-ci:build`) | `go build`, `go vet`, staticcheck, `go test ./...`, AddressSanitizer pass over the native ICO/BMP decoders |
| `govulncheck` | `golang:1.27-alpine3.24` with Alpine's `vips-dev` | `govulncheck ./...` |

`remote.sh` mirrors the workflows by hand: change it whenever they change.

## Cleanup

When the run ends, pass or fail, `run.sh` removes `DIR` (the synced tree and
the Go caches) and the `ixoss-ci:build` image from the host. With `--keep` it
leaves both, so the next run reuses the Go caches.

Docker's build cache and the pulled base images (`alpine:3.24`,
`golang:1.27-alpine3.24`) stay either way: other projects may share them, and
the build cache is what spares the next run the native build. Reclaim it with
`docker builder prune` when you need the space.

## Without ssh

On a Linux machine with Docker, run the container part directly against a
checkout:

```sh
sh deploy/regression/remote.sh . ~/.cache/ixoss-regression
sh deploy/regression/remote.sh . ~/.cache/ixoss-regression novuln         # skip govulncheck
sh deploy/regression/remote.sh . ~/.cache/ixoss-regression vuln clean     # remove the image afterwards
```

## Security

The host runs whatever code you sync to it, inside Docker. Use your own
machine, and do not use it to test pull requests from people you do not
trust. Those are tested on GitHub's runners.
