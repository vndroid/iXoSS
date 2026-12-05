#!/usr/bin/env python3
"""Check release notes against the format in releases/README.md."""
import argparse
from pathlib import Path
import re
import sys

SECTIONS = ("Highlights", "Breaking changes", "Added", "Changed", "Fixed",
            "Security", "Upgrade notes")
REQUIRED = ("Highlights", "Breaking changes", "Upgrade notes")
PRIVATE = re.compile(r"\b(?:10|192\.168|172\.(?:1[6-9]|2\d|3[01]))(?:\.\d{1,3}){2,3}\b"
                     r"|/Users/|/home/\w")
PLACEHOLDER = re.compile(r"\b(?:TODO|TBD|FIXME)\b")


def problems(text, draft=False):
    """Return what is wrong with the notes; a draft may still be incomplete."""
    found = []
    text = re.sub(r"<!--.*?-->", "", text, flags=re.S)
    sections, current = [], None
    for number, line in enumerate(text.splitlines(), 1):
        if line.startswith("## "):
            current = (line[3:].strip(), [])
            sections.append(current)
        elif line.startswith("# "):
            found.append(f"line {number}: no title, the release has one")
        elif current is None:
            if line.strip():
                found.append(f"line {number}: text before the first section")
        else:
            current[1].append(line)
        if PRIVATE.search(line):
            found.append(f"line {number}: private address or local path")
        if PLACEHOLDER.search(line) and not draft:
            found.append(f"line {number}: unfinished placeholder")

    names = [name for name, _ in sections]
    for name in names:
        if name not in SECTIONS:
            found.append(f"unknown section: {name}")
    known = [SECTIONS.index(n) for n in names if n in SECTIONS]
    if known != sorted(set(known)):
        found.append("sections are repeated or out of order: " + ", ".join(SECTIONS))
    if not draft:
        found += [f"missing section: {n}" for n in REQUIRED if n not in names]

    for name, lines in sections:
        body = [line for line in lines if line.strip()]
        if not body:
            if not draft:
                found.append(f"empty section: {name}")
            continue
        if name == "Highlights":
            continue
        if body == ["None."]:
            if name not in REQUIRED:
                found.append(f"{name}: omit the section instead of writing None.")
            continue
        # A bullet, or the indented continuation of one.
        if not body[0].startswith("- ") or any(
                not (line.startswith("- ") or line.startswith("  ")) for line in body):
            found.append(f"{name}: write bullets")
    return found


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file", type=Path)
    parser.add_argument("--draft", action="store_true",
                        help="allow missing and empty sections")
    args = parser.parse_args()
    found = problems(args.file.read_text(encoding="utf-8"), args.draft)
    for problem in found:
        print(f"{args.file}: {problem}", file=sys.stderr)
    sys.exit(1 if found else 0)


if __name__ == "__main__":
    try:
        main()
    except OSError as error:
        print(f"release notes: {error}", file=sys.stderr)
        sys.exit(1)
