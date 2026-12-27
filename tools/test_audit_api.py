"""Local controls use invented endpoints and no upstream assets."""
import csv
import tempfile
import unittest
from pathlib import Path

import audit_api as audit


class AuditTests(unittest.TestCase):
    def test_wrong_method_or_command_is_not_a_match(self):
        self.assertEqual(audit.compare("GET", "13579", {"POST"}, {"13578"}, {1}),
                         "different_verb,different_cmd")
        self.assertEqual(audit.compare("GET", "13579", set(), {"13579"}, {1}), "unknown_verb")
        self.assertEqual(audit.compare("GET", "13579", {"GET"}, {"13579"}, set()), "no_literal")
        self.assertEqual(audit.compare("GET", "13579", {"GET", "POST"}, {"13579"}, {1}),
                         "multiple_verb")

    def test_renderer_stops_at_method_boundary_and_lists_unused_paths(self):
        with tempfile.TemporaryDirectory() as temp:
            renderer = Path(temp) / "renderer.js"
            renderer.write_text(
                'const a = {commandId: 13579, path: "/api/demo/only-table"};\n'
                'static check() {\nlet p = "/api/demo/get?";\nreturn this._get(p, null, 13580);\n}\n'
                'static spare() {\nlet p = "/api/demo/unused?";\n}\n'
                'static another() {\nreturn this._post(x, y, null, 13581);\n}\n', encoding="utf-8")
            ids, verbs, evidence, linked, _ = audit.desktop_calls(renderer)
            self.assertEqual(ids["/api/demo/get"], {"13580"})
            self.assertEqual(verbs["/api/demo/get"], {"GET"})
            self.assertEqual(verbs["/api/demo/only-table"], set())
            self.assertEqual(verbs["/api/demo/unused"], set())
            other = Path(temp) / "other.tsv"
            audit.write_other_routes(other, {"/api/demo/get"}, ids, verbs, evidence, linked)
            with other.open(encoding="utf-8") as src:
                self.assertEqual([r["route"] for r in csv.DictReader(src, delimiter="\t")],
                                 ["/api/demo/only-table", "/api/demo/unused"])

    def test_go_call_ignores_tests_and_comments(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp) / "service.go"
            source.write_text(
                'func (s *DemoService) Get() {\n// "/api/demo/wrong"\n'
                's.client.http.SessionGetCommand(ctx, domain, "/api/demo/get", 13580, nil, nil)\n}\n',
                encoding="utf-8")
            (Path(temp) / "fake_test.go").write_bytes(source.read_bytes())
            self.assertEqual(list(audit.go_calls(Path(temp))),
                             [("/api/demo/get", "GET", "13580", "service.go", 3, "Demo.Get")])


if __name__ == "__main__":
    unittest.main()
