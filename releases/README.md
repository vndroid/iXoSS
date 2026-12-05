# Release notes

Every release has its notes in `releases/vX.Y.Z.md`. The release workflow
refuses to publish a tag without a file that passes
`tools/check_release_notes.py`, and uses it as the head of the GitHub release,
followed by the container image and corresponding source sections that it
generates itself.

[简体中文](README.zh_CN.md)

## Writing them

- A commit that changes anything users can observe adds a line to
  `releases/next.md` in the same commit. Refactoring, tests, CI and upstream
  review records that change nothing observable do not.
- At release time `next.md` is renamed to `vX.Y.Z.md`, completed, and replaced
  by an empty `next.md`, in the version bump commit.
- English, one bullet per change, written for someone running the service: say
  what they will see, and name the URL parameter, status code, header or
  `IXOSS_*` variable. Not a list of commit titles.
- Describe this release on its own terms; link nothing that may be deleted.
- No secrets, private hosts or local paths.

## Format

Level-two headings only, in this order. No title: the release already has one.

| Section | Required | Contents |
|---|---|---|
| `## Highlights` | yes | one to three sentences on why to take this release |
| `## Breaking changes` | yes | every incompatible change and what to do about it, or `None.` |
| `## Added` | if any | new behaviour, parameters, endpoints, variables |
| `## Changed` | if any | compatible changes to behaviour or defaults |
| `## Fixed` | if any | bugs, described by their symptom |
| `## Security` | if any | security fixes and updated components, with the advisory or version |
| `## Upgrade notes` | yes | steps for an existing deployment (cache, configuration, URLs), or `None.` |

Sections other than `Highlights` contain only bullets, apart from the single
word `None.`. Omit an optional section rather than leaving it empty.
"Incompatible" follows the project's versioning: the URL grammar, HTTP
responses, `IXOSS_*` variables and their defaults, and the `ixoss` command.
While the major version is 0 an incompatible change raises the minor version.

## Check

```sh
python3 tools/check_release_notes.py releases/v0.3.0.md
python3 tools/check_release_notes.py --draft releases/next.md
```
