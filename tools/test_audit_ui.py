import json
import unittest

from audit_ui import classify, translations


class TestLabels(unittest.TestCase):
    def test_language_table_and_typography(self):
        raw = json.dumps({"STR_A": "Hồ sơ", "STR_B": "Hồ sơ", "STR_C": "Tìm kiếm…"}, ensure_ascii=False)
        table = translations("function f(){return JSON.parse(" + repr(raw) + ")}")
        refs = [dict(Text=text, File="x.go", Line=7, Function="x", Kind="text")
                for text in ("Hồ sơ", "Tìm kiếm...", "Ho so", "Khác")]
        rows = list(classify(refs, table, {"STR_B"}))
        self.assertEqual([r[0] for r in rows], ["exact", "typography", "review", "review"])
        self.assertEqual(rows[0][-2:], ("STR_B", "STR_A"))

    def test_reject_javascript_expression(self):
        with self.assertRaises(ValueError):
            translations("JSON.parse(run())")


if __name__ == "__main__":
    unittest.main()
