#!/usr/bin/env python3
"""Estimate what a canonical cache key would save, from iXoSS access logs.

The processed cache is keyed by the x-oss-process value as written, so
`resize,w_100,h_50` and `resize,h_50,w_100` on the same object are two
entries and two encodes. This reads access log lines (the `path=` and
`process=` fields of each `msg=request` line), rewrites every chain the way a
canonical key would - empty segments dropped, keyed parameters stably sorted
within each action, values and action order untouched - and reports how many
(path, chain) entries that would merge. A share near zero means a canonical
key is not worth having.

    python3 tools/chain_duplicates.py ACCESS_LOG [...]
    docker compose logs --no-log-prefix ixoss | python3 tools/chain_duplicates.py
    docker logs CONTAINER 2>&1 | python3 tools/chain_duplicates.py

Under Compose the container is named after the project, such as
ixoss-ixoss-1, not after the service; `docker ps` lists the names.
"""

import collections
import json
import re
import sys

FIELD = r'(?:^|\s){}=("(?:[^"\\]|\\.)*"|\S*)'
PATH = re.compile(FIELD.format("path"))
PROCESS = re.compile(FIELD.format("process"))


def value(match):
    """A field's value, unquoted the way slog's text handler quotes it."""
    v = match.group(1)
    if v.startswith('"'):
        try:
            return json.loads(v)
        except ValueError:
            return v[1:-1]
    return v


def canonical(chain):
    """The chain with empty segments dropped and each action's keyed
    parameters stably sorted. Anything but an image chain is left as is."""
    service, _, rest = chain.partition("/")
    if service != "image":
        return chain
    actions = []
    for segment in rest.split("/"):
        if not segment:
            continue
        name, _, params = segment.partition(",")
        kept = [p for p in params.split(",") if p]
        kept.sort(key=lambda p: p.split("_", 1)[0] if "_" in p else "")
        actions.append(",".join([name] + kept))
    return "image/" + "/".join(actions)


def summarize(lines):
    """Count requests and the entries they map to, as written and canonical."""
    read, logged, requests = 0, 0, 0
    first = []
    written = set()
    groups = collections.defaultdict(set)
    for line in lines:
        read += 1
        if len(first) < 3 and line.strip():
            first.append(line.rstrip("\n")[:200])
        if "msg=request" not in line:
            continue
        logged += 1
        p, c = PATH.search(line), PROCESS.search(line)
        if not p or not c:
            continue
        path, chain = value(p), value(c)
        if not chain:
            continue
        requests += 1
        written.add((path, chain))
        groups[(path, canonical(chain))].add(chain)
    merged = {k: v for k, v in groups.items() if len(v) > 1}
    return {"read": read, "logged": logged, "requests": requests, "first": first,
            "written": len(written), "canonical": len(groups), "examples": merged}


def main(argv=None, out=sys.stdout):
    paths = (sys.argv[1:] if argv is None else argv) or ["-"]
    lines = []
    for path in paths:
        if path == "-":
            lines.extend(sys.stdin)
            continue
        with open(path, encoding="utf-8", errors="replace") as f:
            lines.extend(f)
    s = summarize(lines)
    if not s["requests"]:
        print(f"no request lines with x-oss-process found: read {s['read']} lines, "
              f"{s['logged']} of them access log lines", file=out)
        if not s["logged"]:
            for line in s["first"]:
                print(f"  {line}", file=out)
            print("access log lines need IXOSS_ACCESS_LOG=true, the default, and "
                  "IXOSS_LOG_LEVEL at info or debug; a docker error above means the "
                  "container name is wrong, see `docker ps`", file=out)
        return 1
    saved = s["written"] - s["canonical"]
    print(f"requests with x-oss-process:        {s['requests']}", file=out)
    print(f"(path, chain) entries as written:   {s['written']}", file=out)
    print(f"(path, chain) entries if canonical: {s['canonical']}", file=out)
    print(f"entries a canonical key would save: {saved} ({100 * saved / s['written']:.2f}%)", file=out)
    for (path, _), spellings in list(s["examples"].items())[:10]:
        print(f"  {path}: " + " | ".join(sorted(spellings)), file=out)
    return 0


if __name__ == "__main__":
    sys.exit(main())
