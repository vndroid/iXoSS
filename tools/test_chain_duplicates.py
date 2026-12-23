"""The canonical-chain estimate, against hand-written log lines."""
import io
import unittest

import chain_duplicates as cd


def line(path, process=None):
    s = f"time=2026-12-23T10:00:00Z level=INFO msg=request method=GET path={path} status=200"
    return s + (f" process={process}" if process is not None else "") + " cache=MISS\n"


class Canonical(unittest.TestCase):
    def test_sorts_keyed_parameters_and_drops_empty_segments(self):
        self.assertEqual(cd.canonical("image/resize,w_100,h_50/"), "image/resize,h_50,w_100")
        self.assertEqual(cd.canonical("image//resize,h_50,,w_100"), "image/resize,h_50,w_100")

    def test_keeps_action_order_values_and_bare_parameters(self):
        self.assertEqual(cd.canonical("image/format,webp/resize,w_10"), "image/format,webp/resize,w_10")
        self.assertEqual(cd.canonical("image/resize,m_LFIT,w_1"), "image/resize,m_LFIT,w_1")
        self.assertEqual(cd.canonical("image/rotate,90"), "image/rotate,90")

    def test_leaves_other_services_alone(self):
        self.assertEqual(cd.canonical("style/thumb"), "style/thumb")


class Summary(unittest.TestCase):
    def test_counts_entries_per_object(self):
        s = cd.summarize([
            line("/a.jpg", "image/resize,w_100,h_50"),
            line("/a.jpg", "image/resize,h_50,w_100"),
            line("/b.jpg", "image/resize,w_100,h_50"),  # another object: its own entry
            line("/a.jpg", '"image/watermark,text_5rWL6K+V="'),
            line("/c.jpg"),  # no process: not counted
            "level=INFO msg=listening addr=:8080\n",
        ])
        self.assertEqual((s["requests"], s["written"], s["canonical"]), (4, 4, 3))
        self.assertEqual(list(s["examples"]), [("/a.jpg", "image/resize,h_50,w_100")])

    def test_reports_nothing_to_measure(self):
        out = io.StringIO()
        code = cd.main(["/dev/null"], out=out)
        self.assertEqual(code, 1)
        self.assertIn("no request lines", out.getvalue())


if __name__ == "__main__":
    unittest.main()
