"""Use tiny fixtures only. No extracted desktop files are needed to run these tests."""
import csv
import hashlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path

import js_map as m


class JSMapTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.app = self.root / "app"
        self.core = self.root / "core"
        for folder in [self.app / "tools/js_evidence", self.app / "docs", self.core]:
            folder.mkdir(parents=True)
        self.file("app/go.go", "package foo\nfunc Run() {}\n")
        self.file("core/service.go", "package service\n")
        self.file("app/demo_test.go", "package foo\n")
        self.file("app/docs/API-CONTRACTS.tsv",
                  "route\tcore\tdirect_app_references\n/api/example\tservice.go:1\tgo.go:2\n")
        self.file("app/tools/js_evidence/x.tsv", "\t".join(m.FIELDS) + "\n"
                  + "study/main/main/a/.js\t@0\tOpen\tgo.go:2\tservice.go:1\tdemo_test.go\tTest\n")
        for js, raw in m.PRETTY.items():
            self.file(js, "pretty")
            self.file(raw.replace("*", "abc"), "raw")
        for bundle in ["main", "compact-app", "migration"]:
            path = "study/main/" + bundle
            self.file(path + "/bundle.json", json.dumps(
                {"entryId": "a/", "modules": [{"id": "a/", "path": "./a/.js"}]}))
            self.file(path + "/a/.js", "payload" if bundle != "migration" else "")
            self.file("upstream/main-dist/" + bundle + ".js", "webpack")
        self.file(m.PC + "/pc-dist/x.js", "'/api/example' + '/api/example?x=1'")
        self.file(m.PC + "/pc-dist/y.js", "'/api/example/x' + '/api/example-not'")

    def file(self, name, content):
        target = self.root / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content, encoding="utf-8")

    def build(self):
        return m.build(self.root, self.app, self.core)

    def test_one_row_per_physical_file_and_case_sensitive_module(self):
        recs, evidence = self.build()
        rows = list(csv.DictReader(io.StringIO(m.inventory(recs)), delimiter="\t"))
        expected = {p.relative_to(self.root).as_posix() for p in self.root.rglob("*")
                    if p.is_file() and p.name.endswith(".js")}
        self.assertEqual(len(rows), len(expected))
        self.assertEqual({r["source"] for r in rows}, expected)
        self.assertEqual(recs["study/main/main/a/.js"].webpack_id, "a/")
        self.assertEqual(recs["study/main/main/a/.js"].original, "upstream/main-dist/main.js")
        self.assertIn("docs/JS-EVIDENCE.md#x-2", m.overview(self.app, recs, evidence))
        self.assertIn('id="x-2"', m.evidence_md(self.app, evidence))
        self.assertEqual(m.inventory(recs), m.inventory(self.build()[0]))

    def test_same_bytes_do_not_count_as_second_review(self):
        recs, _ = self.build()
        orig, copy = recs["study/main/main/a/.js"], recs["study/main/compact-app/a/.js"]
        self.assertEqual(orig.status, "Đã đọc đoạn")
        self.assertEqual(orig.sha256, hashlib.sha256(b"payload").hexdigest())
        self.assertEqual(copy.status, "Trùng đoạn")
        self.assertEqual(copy.same_as, orig.source)
        self.assertEqual(copy.go, ["go.go:2"])
        self.assertEqual(recs["study/main/migration/a/.js"].status, "Rỗng")
        self.assertEqual(recs[orig.original].status, "Chưa rà")

    def signoff(self, source="study/main/main/a/.js", duplicate=False):
        line = source + "\t" + hashlib.sha256(b"payload").hexdigest() + "\tWhole JS file\n"
        self.file("app/tools/js_complete.tsv", "source\tsha256\tnote\n" + line * (2 if duplicate else 1))

    def test_full_review_locked_to_one_path_and_hash(self):
        self.signoff()
        recs, evidence = self.build()
        self.assertEqual(recs["study/main/main/a/.js"].status, "Đã đọc hết JS")
        self.assertEqual(recs["study/main/compact-app/a/.js"].status, "Trùng đoạn")
        self.assertIn("Whole JS file", m.evidence_md(self.app, evidence, recs))
        self.assertIn("Whole JS file", m.inventory(recs))
        self.file("study/main/main/a/.js", "changed")
        with self.assertRaisesRegex(ValueError, "hash"):
            self.build()

    def test_no_signoff_on_inferred_duplicate_or_unreviewed_files(self):
        for path in ["study/main/compact-app/a/.js", "upstream/main-dist/main.js", "unknown.js"]:
            self.signoff(path)
            with self.assertRaisesRegex(ValueError, "direct evidence"):
                self.build()
        self.signoff(duplicate=True)
        with self.assertRaisesRegex(ValueError, "unique review"):
            self.build()

    def test_match_requires_whole_route_and_does_not_mark_reviewed(self):
        recs, _ = self.build()
        rec = recs[m.PC + "/pc-dist/x.js"]
        self.assertEqual(rec.status, "Khớp API")
        self.assertEqual(rec.routes, ["/api/example"])
        self.assertEqual(rec.core, ["service.go:1"])
        self.assertEqual(rec.go, ["go.go:2"])
        self.assertFalse(rec.manual_go)
        self.assertFalse(rec.evidence)
        self.assertEqual(recs[m.PC + "/pc-dist/y.js"].status, "Chưa rà")

    def test_source_pairs_and_inferred_routes_do_not_upgrade_an_original(self):
        records, evidence = self.build()
        raw = "upstream/main-dist/main.js"
        source = "study/main/main/a/.js"
        rec = records[raw]
        self.assertEqual(rec.status, "Chưa rà")
        self.assertEqual(rec.derived_sources, [source])
        self.assertEqual(rec.derived_go, ["go.go:2"])
        self.assertFalse(rec.manual_go)
        self.assertIn("Bản tách ", m.mapped_refs(rec, "go"))
        self.assertIn("Gốc " + m.code(raw), m.go_index_md(self.app, evidence, records))
        self.assertIn("File gốc " + m.code(raw), m.evidence_md(self.app, evidence, records))
        rows = {r["source"]: r for r in csv.DictReader(io.StringIO(m.inventory(records)), delimiter="\t")}
        self.assertEqual(rows[raw]["derived_go"], "go.go:2")
        self.assertEqual(rows[raw]["direct_go"], "")
        self.assertEqual(rows[source]["direct_go"], "go.go:2")
        self.assertEqual(rows[source]["direct_anchor_count"], "1")
        self.assertEqual(rows[raw]["direct_anchor_count"], "0")
        self.assertEqual(rows["study/main/compact-app/a/.js"]["direct_anchor_count"], "0")
        for text in (m.inventory(records), m.dependencies(records)):
            self.assertTrue(all(not line.endswith("\t") for line in text.splitlines()))
        candidate = rows[m.PC + "/pc-dist/x.js"]
        self.assertEqual(candidate["route_go"], "go.go:2")
        self.assertEqual(candidate["direct_go"], "")
        self.assertIn("API ", m.mapped_refs(records[candidate["source"]], "go"))
        for r in rows.values():
            self.assertNotIn(None, r)
            self.assertNotIn(None, r.values())

    def test_identical_peers_collect_every_direct_anchor_without_owning_them(self):
        self.file("study/main/migration/a/.js", "payload")
        with (self.app / "tools/js_evidence/x.tsv").open("a", encoding="utf-8") as f:
            f.write("study/main/migration/a/.js\t@1\tCommit\tgo.go:1\t\t\tMigration\n")
        records, evidence = self.build()
        copy = records["study/main/compact-app/a/.js"]
        self.assertEqual(copy.status, "Trùng đoạn")
        self.assertEqual(set(copy.evidence), {"x.tsv:2", "x.tsv:3"})
        self.assertEqual(set(copy.identical_go), {"go.go:1", "go.go:2"})
        self.assertEqual(copy.manual_go, [])
        self.assertIn("Trùng ", m.mapped_refs(copy, "go"))
        self.assertEqual(len(evidence), 2)
        self.assertEqual(records["study/main/main/a/.js"].manual_go, ["go.go:2"])

    def test_symbols_are_physical_and_separate_the_repositories(self):
        self.file("app/go.go", "package foo\nfunc (s *State) Run() {}\n")
        self.file("core/service.go", "package service\nfunc Save() {}\n")
        self.file("app/demo_test.go", "package foo\nfunc TestRun() {}\n")
        self.file("app/tools/js_evidence/x.tsv", "\t".join(m.FIELDS) + "\n"
                  + "study/main/main/a/.js\t@0\tOpen\tgo.go:1,go.go:2\tservice.go:2\tdemo_test.go:2\tTest\n")
        records, evidence = self.build()
        names = m.go_symbols(self.app, self.core, evidence)
        self.assertEqual(names, {("go", "go.go:2"): "State.Run", ("core", "service.go:2"): "Save",
                                 ("test", "demo_test.go:2"): "TestRun"})
        for text in [m.evidence_md(self.app, evidence, records, names),
                     m.go_index_md(self.app, evidence, records, names)]:
            self.assertIn(m.code("State.Run"), text)
            self.assertIn(m.code("Save"), text)
            self.assertIn(m.code("TestRun"), text)

    def test_rejects_shifted_anchor_even_with_valid_line_number(self):
        row = dict(anchor="ui.tsv:2", go="file.go:6", core="", test="reader_test.go:15")
        evidence = {"view.js": [row]}
        names = {("go", "file.go:6"): "Panel.Open"}
        with self.assertRaisesRegex(ValueError, "ui.tsv:2 -> test reader_test.go:15"):
            m.require_declared_refs(evidence, names)
        names["test", "reader_test.go:15"] = "TestPanel"
        m.require_declared_refs(evidence, names)

    def test_rejects_missing_module_and_manifest_escape(self):
        for path in ["../compact-app/a/.js", "./absent.js"]:
            self.file("study/main/main/bundle.json", json.dumps(
                {"entryId": 1, "modules": [{"id": 1, "path": path}]}))
            with self.assertRaisesRegex(ValueError, "out-of-tree"):
                self.build()

    def test_reverse_mapping_is_many_to_many_and_excludes_inferences(self):
        with (self.app / "tools/js_evidence/x.tsv").open("a", encoding="utf-8") as stream:
            stream.write("study/main/main/a/.js\t@1\tSave\tgo.go:1,go.go:2\t\tdemo_test.go\tOther\n")
        recs, evidence = self.build()
        idx = m.by_go(evidence)
        self.assertEqual(len(idx[("go", "go.go")]), 2)
        self.assertEqual(len(idx[("core", "service.go")]), 1)
        self.assertEqual(idx[("go", "go.go")][1][1], ["go.go:1", "go.go:2"])
        reverse = m.go_index_md(self.app, evidence)
        self.assertIn("JS-EVIDENCE.md#x-3", reverse)
        self.assertIn("../go.go#L2", reverse)
        self.assertIn(m.CORE_URL + "service.go#L1", reverse)
        self.assertIn("../demo_test.go", reverse)
        self.assertIn("docs/JS-GO.md", m.overview(self.app, recs, evidence))
        self.assertNotIn("study/main/compact-app/a/.js", reverse)
        self.assertNotIn("pc-dist/x.js", reverse)

    def test_rejects_module_id_collision(self):
        self.file("study/main/main/c.js", "x")
        self.file("study/main/main/bundle.json", json.dumps(
            {"entryId": 1, "modules": [{"id": 1, "path": "./a/.js"},
                                       {"id": "1", "path": "./c.js"}]}))
        with self.assertRaisesRegex(ValueError, "Duplicate"):
            self.build()

    def test_local_imports_preserve_module_ownership_and_review_boundary(self):
        package = self.root / "study/main/main"
        manifest = json.loads((package / "bundle.json").read_text())
        manifest["modules"].append({"id": "leaf", "path": "./leaf.js"})
        self.file("study/main/main/bundle.json", json.dumps(manifest))
        self.file("study/main/main/a/.js", 'require("../leaf.js");require("../leaf.js")')
        self.file("study/main/main/leaf.js", "leaf")
        recs, _ = self.build()
        dep_rows = list(csv.DictReader(io.StringIO(m.dependencies(recs)), delimiter="\t"))
        parent = next(r for r in dep_rows if r["source"] == "study/main/main/a/.js")
        child = next(r for r in dep_rows if r["source"] == "study/main/main/leaf.js")
        self.assertEqual(parent["requires_ids"], "leaf")
        self.assertEqual(child["required_by_ids"], "a/")
        self.assertEqual(child["reviewed_neighbors"], parent["source"])
        self.assertEqual(child["status"], "Chưa rà")
        self.file("study/main/main/leaf.js", 'require("../migration/a/.js")')
        with self.assertRaisesRegex(ValueError, "Unresolved local import"):
            self.build()

    def test_invalid_js_offsets_and_go_source_lines_fail(self):
        p = self.app / "tools/js_evidence/x.tsv"
        old = p.read_text(encoding="utf-8")
        for value in [old.replace("@0", "@7"), old.replace("@0", "2"),
                      old.replace("go.go:2", "go.go:3"), old.replace("service.go:1", "../app/go.go:1")]:
            p.write_text(value, encoding="utf-8")
            with self.assertRaises(ValueError):
                self.build()

    def test_hash_normalization_never_carries_review_between_versions(self):
        a = m.PC + "/pc-dist/widget.abcdef01234567890123.js"
        b = "upstream/pc-dist/widget.11111111111111111111.js"
        self.file(a, "alpha")
        self.file(b, "beta")
        recs, _ = self.build()
        self.assertEqual(recs[a].other_version, b)
        self.assertEqual(recs[b].other_version, a)
        self.assertFalse(recs[a].same_as)
        self.assertFalse(recs[b].evidence)

    @unittest.skipUnless(os.name == "nt", "Windows case-preserving directories")
    def test_different_case_in_shared_directory_keeps_original_id(self):
        package = self.root / "study/main/main"
        manifest = json.loads((package / "bundle.json").read_text())
        manifest["modules"].append({"id": "a/B", "path": "./a/B.js"})
        self.file("study/main/main/bundle.json", json.dumps(manifest))
        self.file("study/main/main/a/B.js", "sample")
        self.file("study/main/main/a/.js", 'require("../A/B.js")')
        recs, _ = self.build()
        deps = recs["study/main/main/a/.js"].imports
        self.assertEqual(len(deps), 1)
        self.assertEqual(recs[deps[0]].webpack_id, "a/B")


if __name__ == "__main__":
    unittest.main()
