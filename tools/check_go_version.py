#!/usr/bin/env python3
"""Check that a Go toolchain is the newest patch release of its series.

go.mod names only the series (go 1.27.0), so any 1.27.x builds the module.
Builds pick up the newest patch through the floating golang:1.27 images; this
check notices when one did not. With --strict any version other than the newest
listed one is an error, for releases; otherwise it is a GitHub Actions warning,
for CI. A version above the list is refused too: go.dev publishes the list with
each release, so either the list is out of date or the toolchain is not one.

The version is given as "go1.27.5", as `go version` prints it, or as the
"Runtime:" line of `ixoss --version`.
"""
import argparse
import json
import re
import sys
import urllib.request

RELEASES = "https://go.dev/dl/?mode=json&include=all"
VERSION = re.compile(r"\bgo(\d+)\.(\d+)(?:\.(\d+))?\b")


def parse(text):
    """Return (major, minor, patch) from text naming a released Go version."""
    match = VERSION.search(text)
    if not match:
        raise ValueError(f"no Go version in {text!r}")
    return tuple(int(part or 0) for part in match.groups())


def latest_patch(releases, series):
    """The newest stable release in series, a (major, minor) pair."""
    found = [parse(r["version"]) for r in releases
             if r.get("stable") and VERSION.fullmatch(r["version"])
             and parse(r["version"])[:2] == series]
    if not found:
        raise ValueError("go.dev lists no stable go%d.%d release" % series)
    return max(found)


def fetch():
    request = urllib.request.Request(RELEASES, headers={"User-Agent": "ixoss-ci"})
    with urllib.request.urlopen(request, timeout=30) as response:
        return json.load(response)


def show(version):
    return "go%d.%d.%d" % version


def main(argv=None, releases=None):
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("version", help='e.g. "go version go1.27.5 linux/amd64"')
    parser.add_argument("--strict", action="store_true",
                        help="fail instead of warning unless the version is the newest listed")
    args = parser.parse_args(argv)

    def report(message):
        if args.strict:
            print("error: " + message, file=sys.stderr)
            return 1
        print("::warning title=Go toolchain::" + message)
        return 0

    try:
        used = parse(args.version)
        newest = latest_patch(releases if releases is not None else fetch(), used[:2])
    except (OSError, ValueError, KeyError, TypeError) as error:
        return report(f"cannot confirm the Go patch release: {error}")
    if used < newest:
        return report(f"built with {show(used)}, but {show(newest)} is released; "
                      "the golang image has not caught up yet, or a cached one was used")
    if used > newest:
        return report(f"built with {show(used)}, which go.dev does not list; "
                      f"its newest is {show(newest)}, retry if the list is out of date")
    print(f"Go toolchain {show(used)} is the newest {used[0]}.{used[1]} release")
    return 0


if __name__ == "__main__":
    sys.exit(main())
