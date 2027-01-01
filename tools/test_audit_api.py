"""Local controls use invented endpoints and no upstream assets."""
import csv
import tempfile
import unittest
from pathlib import Path

import audit_api as audit


class AuditTests(unittest.TestCase):
    def test_znoise_separates_the_two_pc_callers(self):
        with tempfile.TemporaryDirectory() as tmp:
            js, startup = Path(tmp) / "desktop.js", Path(tmp) / "startup.js"
            startup.write_text("a.getnuid(users,groups)", encoding="utf-8")
            content = ('static getNoisedUids(){\nlet a="/api/znoise?";\nreturn this._get(a,null,12390);\n}\n'
                       'static getnuid(){\nlet x="https://zwid.api.zalo.me/api/znoise?"+this._getCommonParams();\n'
                       'return this._post(x,"params="+r,null,12390);\n}\nstatic other(){}')
            for s, expected in [(content, {"POST"}), (content.replace("_post(x,", "_post(y,"), set()),
                                (content.replace("getnuid()", "other()"), set()),
                                (content.replace("zwid.api.zalo.me", "other.invalid"), set())]:
                js.write_text(s, encoding="utf-8")
                _, verbs, ev, linked, _ = audit.desktop_calls(js, startup)
                self.assertEqual(ev["/api/znoise"], {2, 6})
                self.assertEqual(verbs["/api/znoise"], {"GET", "POST"})
                self.assertEqual(linked["/api/znoise", "12390"], expected)
            startup.write_text("a.getNoisedUids(users,groups)", encoding="utf-8")
            js.write_text(content, encoding="utf-8")
            self.assertFalse(audit.desktop_calls(js, startup)[3]["/api/znoise", "12390"])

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

    def test_subtab_method_binds_its_own_url(self):
        with tempfile.TemporaryDirectory() as temp:
            renderer, startup = Path(temp) / "a.js", Path(temp) / "b.js"
            renderer.write_text('p="/api/subtab/seen";', encoding="utf-8")
            for url_name, extra, match in [("addr", "", True), ("other", "", False),
                                            ("addr", ";}catch(x){", False),
                                            ("addr", ',p="/api/demo"', False)]:
                startup.write_text('async sendConversationBoxSeen(x){try{const addr=`${host}${"/api/subtab/seen"}`'
                                   + extra + ',r=await fake._post(' + url_name + ',body,{retry:0},12345,0);}',
                                   encoding="utf-8")
                _, _, _, linked, _ = audit.desktop_calls(renderer, startup)
                self.assertEqual(linked["/api/subtab/seen", "12345"], {"POST"} if match else set())

    def test_bundle_counts_distinct_files_not_substrings(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "lazy").mkdir()
            (root / "main.js").write_text('"/api/demo";"/api/demo?x"', encoding="utf-8")
            (root / "lazy" / "worker.js").write_text('"/api/demo2";"/api/demo/sub";', encoding="utf-8")
            out = root / "routes.tsv"
            self.assertEqual(audit.write_bundle_routes(out, root, {"/api/demo", "/api/other"}), (2, 1))
            self.assertEqual(out.read_text(encoding="utf-8").splitlines()[1:],
                             ["PRESENT\t/api/demo\t1", "MISSING\t/api/other\t0"])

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


    def test_client_implementation_uses_module_relative_paths(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "client").mkdir()
            (root / "client/client.go").touch()
            (root / "client/service_file.go").write_text(
                'func (s *FileService) Share() {\npath := "/api/demo/share"\n}\n', encoding="utf-8")
            (root / "facade.go").write_text('var dummy = "/api/demo/alias"', encoding="utf-8")
            self.assertEqual(list(audit.go_calls(root)),
                             [("/api/demo/share", "POST", "", "client/service_file.go", 2, "File.Share")])


if __name__ == "__main__":
    unittest.main()
