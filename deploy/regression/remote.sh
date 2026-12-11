#!/bin/sh
# Runs the iXoSS regression in Docker on the machine it runs on, job for job
# the same as GitHub CI:
#
#   tidy         .github/workflows/ci.yml          imgproxy source lock (run.sh
#                                                  does it locally), gofmt,
#                                                  go.mod tidiness
#   alpine       .github/workflows/ci.yml          Dockerfile build stage, then
#                                                  build, vet, staticcheck,
#                                                  test and the ASan pass in it
#   govulncheck  .github/workflows/govulncheck.yml golang:1.27-alpine3.24 with
#                                                  Alpine's vips-dev
#
# When a workflow changes, change this file with it.
#
# run.sh sends this over ssh after syncing the tree; on a Linux machine with
# Docker it can also be run directly against a checkout.
#
# Usage: remote.sh SRC_DIR CACHE_DIR [vuln|novuln] [keep|clean]
#
# clean removes the ixoss-ci:build image when it exits, pass or fail. Docker's
# build cache and the base images it pulled are left alone: other projects may
# share them, and the build cache is what keeps the next native build short.
set -eu

usage='usage: remote.sh SRC_DIR CACHE_DIR [vuln|novuln] [keep|clean]'
src=${1:?$usage}
cache=${2:?$usage}
vuln=${3:-vuln}
tidy_up=${4:-keep}

command -v docker >/dev/null || { echo "docker not found" >&2; exit 1; }
docker info >/dev/null 2>&1 || {
	echo "docker is not usable by $(id -un): start it, or add the user to the docker group" >&2
	exit 1
}

src=$(cd "$src" && pwd)
mkdir -p "$cache/go-mod" "$cache/go-build"
cache=$(cd "$cache" && pwd)
owner="$(id -u):$(id -g)"

if [ "$tidy_up" = clean ]; then
	trap 'docker image rm ixoss-ci:build >/dev/null 2>&1 || true' EXIT
fi

# Every container runs as root (apk add needs it) and hands the shared Go
# caches back to the calling user on the way out, pass or fail. The source is
# mounted read-only: nothing here may change the tree being checked.
in_container() {
	image=$1
	script=$2
	docker run --rm --cap-add=SYS_NICE \
		-v "$src:/src:ro" -w /src \
		-v "$cache/go-mod:/gomod" \
		-v "$cache/go-build:/gocache" \
		-e GOMODCACHE=/gomod -e GOCACHE=/gocache -e CGO_ENABLED=1 \
		-e OWNER="$owner" \
		"$image" sh -eu -c "trap 'chown -R \"\$OWNER\" /gomod /gocache' EXIT
$script"
}

# go.mod accepts any Go 1.27, so the images decide the patch: pull them as CI
# does instead of reusing whatever this machine cached.
docker pull -q golang:1.27-alpine3.24 >/dev/null

echo "== tidy: gofmt and go.mod"
in_container golang:1.27-alpine3.24 '
	go version
	unformatted="$(gofmt -l .)"
	if [ -n "$unformatted" ]; then
		echo "not gofmt-ed:"
		echo "$unformatted"
		exit 1
	fi
	go mod tidy -diff
'

echo "== alpine: Dockerfile build stage"
docker build --pull --target build -t ixoss-ci:build "$src"
# Warn only, as in CI. This host needs no python3, so do without it there.
if command -v python3 >/dev/null; then
	python3 "$src/tools/check_go_version.py" "$(docker run --rm ixoss-ci:build go version)"
else
	echo "python3 not found: skipping the Go patch check (CI runs it)" >&2
fi

echo "== alpine: build, vet, staticcheck and test"
in_container ixoss-ci:build '
	apk add --no-cache clang compiler-rt
	go version
	pkg-config --modversion vips
	go build ./...
	go vet ./...
	GOBIN=/tmp/bin go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
	/tmp/bin/staticcheck ./...
	go test ./...
	CC=clang ASAN_OPTIONS=detect_leaks=0 \
		go test -asan ./internal/vips -run "TestIco|TestBMP" -count=1
'

if [ "$vuln" = vuln ]; then
	echo "== govulncheck"
	in_container golang:1.27-alpine3.24 '
		apk add --no-cache build-base pkgconf vips-dev
		go version
		GOTOOLCHAIN=auto GOBIN=/tmp/bin go install golang.org/x/vuln/cmd/govulncheck@latest
		/tmp/bin/govulncheck ./...
	'
fi
