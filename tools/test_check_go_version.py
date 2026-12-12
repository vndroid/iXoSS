"""The Go patch check, against a fixed release list."""
import contextlib
import io
import unittest

import check_go_version as check

RELEASES = [
    {"version": "go1.28rc1", "stable": False},
    {"version": "go1.27.5", "stable": True},
    {"version": "go1.27.4", "stable": True},
    {"version": "go1.27.0", "stable": True},
    {"version": "go1.26.9", "stable": True},
]


def run(*argv, releases=RELEASES):
    out, err = io.StringIO(), io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
        code = check.main(list(argv), releases=releases)
    return code, out.getvalue() + err.getvalue()


class GoVersion(unittest.TestCase):
    def test_parses_every_spelling(self):
        for text in ("go1.27.5", "go version go1.27.5 linux/amd64", "  Runtime: go1.27.5"):
            self.assertEqual(check.parse(text), (1, 27, 5))
        self.assertEqual(check.parse("go1.27"), (1, 27, 0))

    def test_newest_patch_passes(self):
        self.assertEqual(run("go version go1.27.5 linux/amd64", "--strict")[0], 0)
        self.assertEqual(run("go1.26.9", "--strict")[0], 0)

    def test_stale_patch_warns_in_ci_and_fails_a_release(self):
        code, out = run("go1.27.4")
        self.assertEqual(code, 0)
        self.assertIn("::warning", out)
        self.assertIn("go1.27.5 is released", out)
        code, out = run("go1.27.4", "--strict")
        self.assertEqual(code, 1)
        self.assertIn("error:", out)

    def test_patch_above_the_list_is_not_the_newest(self):
        code, out = run("go1.27.6", "--strict")
        self.assertEqual(code, 1)
        self.assertIn("go.dev does not list", out)
        code, out = run("go1.27.6")
        self.assertEqual(code, 0)
        self.assertIn("::warning", out)
        self.assertNotIn("is the newest 1.27 release", out)

    def test_only_the_exact_release_name_passes(self):
        for text in ("go1.27.5-custom", "go1.27.5.1", "go1.27.5+auto", "go1.27.05",
                     "go1.27.5rc1", "go version go1.27.5.1 linux/amd64",
                     "  Runtime: go1.27.5-custom", "devel go1.27-abc"):
            code, out = run(text, "--strict")
            self.assertEqual(code, 1, text)
            self.assertIn("error:", out, text)
            self.assertNotIn("is the newest", out, text)
            code, out = run(text)
            self.assertEqual(code, 0, text)
            self.assertIn("::warning", out, text)
            self.assertNotIn("is the newest", out, text)
        with self.assertRaises(ValueError):
            check.parse("go1.27.5-custom")

    def test_unknown_release_list_is_not_a_pass(self):
        self.assertEqual(run("go1.27.5", "--strict", releases=[])[0], 1)
        self.assertEqual(run("nonsense", "--strict")[0], 1)
        self.assertEqual(run("go1.27.5", releases=[])[0], 0)


if __name__ == "__main__":
    unittest.main()
