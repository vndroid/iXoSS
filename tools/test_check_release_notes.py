"""The release notes in the tree, and the rules they are held to."""
from pathlib import Path
import unittest

import check_release_notes as notes

RELEASES = Path(__file__).resolve().parent.parent / "releases"
GOOD = """## Highlights

Why.

## Breaking changes

None.

## Fixed

- A symptom,
  continued.

## Upgrade notes

None.
"""


class ReleaseNotes(unittest.TestCase):
    def test_files_in_the_tree(self):
        for path in sorted(RELEASES.glob("v*.md")):
            self.assertEqual(notes.problems(path.read_text(encoding="utf-8")), [], path.name)
        draft = (RELEASES / "next.md").read_text(encoding="utf-8")
        self.assertEqual(notes.problems(draft, draft=True), [])

    def test_accepts_a_complete_file(self):
        self.assertEqual(notes.problems(GOOD), [])

    def test_rejects(self):
        for name, text in {
            "title": "# v1.0.0\n" + GOOD,
            "preamble": "hello\n" + GOOD,
            "missing section": GOOD.replace("## Upgrade notes\n\nNone.\n", ""),
            "unknown section": GOOD + "\n## Container image\n\n- x\n",
            "order": GOOD + "\n## Added\n\n- x\n",
            "empty": GOOD.replace("Why.", ""),
            "prose": GOOD.replace("- A symptom,\n  continued.", "A symptom."),
            "optional none": GOOD.replace("- A symptom,\n  continued.", "None."),
            "placeholder": GOOD.replace("Why.", "TODO"),
            "address": GOOD.replace("Why.", "See 192.168.1.10."),
            "path": GOOD.replace("Why.", "See /Users/someone/x."),
        }.items():
            with self.subTest(name):
                self.assertNotEqual(notes.problems(text), [])

    def test_draft_may_be_incomplete(self):
        self.assertEqual(notes.problems("## Highlights\n\n## Added\n", draft=True), [])
        self.assertNotEqual(notes.problems("## Nonsense\n", draft=True), [])


if __name__ == "__main__":
    unittest.main()
