#!/bin/sh
# Syncs this working tree (uncommitted changes included) to a machine with
# Docker and runs the same jobs there as GitHub CI and govulncheck.
# See deploy/regression/README.md.
#
# Usage: deploy/regression/run.sh [options] HOST
set -eu

usage() {
	cat <<'EOF'
Usage: deploy/regression/run.sh [options] HOST

HOST is an IP address, user@address or an ssh config alias. The machine needs
Docker (usable without sudo), rsync and key-based ssh login.

Options:
  -d DIR      working directory on HOST, relative to the remote home
              (default: ixoss-regression)
  -p PORT     ssh port
  --no-vuln   skip govulncheck
  --no-local  skip the local python3 checks
  --keep      keep DIR and the ixoss-ci:build image on HOST afterwards
              (default: remove both, pass or fail)
  -h          show this help
EOF
}

dir=ixoss-regression
port=
vuln=vuln
local_checks=1
keep=0
host=

while [ $# -gt 0 ]; do
	case $1 in
	-d) dir=${2:?-d needs a value}; shift 2 ;;
	-p) port=${2:?-p needs a value}; shift 2 ;;
	--no-vuln) vuln=novuln; shift ;;
	--no-local) local_checks=0; shift ;;
	--keep) keep=1; shift ;;
	-h|--help) usage; exit 0 ;;
	-*) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
	*) [ -z "$host" ] || { echo "only one HOST" >&2; exit 2; }; host=$1; shift ;;
	esac
done
[ -n "$host" ] || { usage >&2; exit 2; }
# DIR is removed afterwards, so it must name a directory of its own below the
# remote home, never the home itself.
case $dir in
''|.|./|./*|/*|*..*|*' '*|*"'"*|*'"'*|*'$'*|*'`'*)
	echo "-d must be a plain path below the remote home" >&2; exit 2 ;;
esac

for tool in ssh rsync; do
	command -v "$tool" >/dev/null || { echo "$tool not found on this machine" >&2; exit 1; }
done

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
cd "$root"

ssh_cmd="ssh -o BatchMode=yes"
[ -z "$port" ] || ssh_cmd="$ssh_cmd -p $port"

# The imgproxy source lock and the tools' own tests need only python3, so they
# run here and fail before anything is copied.
if [ "$local_checks" = 1 ]; then
	if command -v python3 >/dev/null; then
		echo "== imgproxy source lock (local)"
		python3 tools/audit_imgproxy.py
		python3 -m unittest discover -s tools -p 'test_*.py'
	else
		echo "python3 not found: skipping the source lock check (CI runs it)" >&2
	fi
fi

echo "== checking $host"
$ssh_cmd "$host" 'command -v docker >/dev/null && command -v rsync >/dev/null' || {
	echo "$host: ssh failed, or docker or rsync is missing there" >&2
	exit 1
}
$ssh_cmd "$host" "mkdir -p '$dir/src' '$dir/cache'"

# --delete keeps the copy exact: a file deleted here must not survive there,
# or go build ./... would still compile it.
echo "== syncing to $host:$dir/src"
rsync -a --delete \
	--exclude-from=.gitignore --exclude=.git --exclude=.ci-cache \
	-e "$ssh_cmd" \
	./ "$host:$dir/src/"

if [ "$keep" = 1 ]; then tidy_up=keep; else tidy_up=clean; fi
status=0
$ssh_cmd "$host" "cd && sh -s -- '$dir/src' '$dir/cache' '$vuln' '$tidy_up'" \
	<"$here/remote.sh" || status=$?

if [ "$keep" = 0 ]; then
	echo "== removing $host:$dir and the ixoss-ci:build image"
	# The Go module cache is read-only by design; make it writable first.
	$ssh_cmd "$host" "cd && chmod -R u+w '$dir' && rm -rf '$dir'" ||
		echo "could not remove $host:$dir" >&2
fi

[ "$status" = 0 ] || { echo "REGRESSION FAILED" >&2; exit "$status"; }
echo "REGRESSION OK"
