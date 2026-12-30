import importlib.util
import pathlib
import unittest

spec = importlib.util.spec_from_file_location("hunt", pathlib.Path(__file__).with_name("hunt.py"))
hunt = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hunt)


class CorpusTests(unittest.TestCase):
    def test_resume_preserves_choices(self):
        rows = [
            dict(error="", new=["load/store"], Genes="01"),
            dict(error="timeout", new=["wrong"], Genes="02"),
            dict(error="", new=[], Genes="03"),
        ]
        a, b = hunt.Corpus(), hunt.Corpus()
        for row in rows:
            a.record(row)
        for row in rows:
            b.record(row)
        self.assertEqual(a.seen, {"load/store"})
        self.assertEqual(a.parents, ["01"])
        self.assertEqual(a.errors["timeout"], 1)
        for seed in range(100):
            self.assertEqual(a.parent(seed), b.parent(seed))
            if seed % 2 == 0:
                self.assertEqual(a.parent(seed), "")

    def test_signature(self):
        self.assertEqual(hunt.signature("panic: value 12"), hunt.signature("panic: value 19"))
        self.assertNotEqual(hunt.signature("timeout"), hunt.signature("panic: value 19"))


if __name__ == "__main__":
    unittest.main()
