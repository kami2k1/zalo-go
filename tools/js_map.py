"""Build the file-by-file Zalo Desktop to Go review index from local snapshots."""
import argparse
import csv
import hashlib
import io
import json
import posixpath
import re
import subprocess
from collections import Counter, defaultdict
from dataclasses import dataclass, field
from pathlib import Path

APP = Path(__file__).resolve().parents[1]
PC = "study/pc-26.12.20"
ORIG = "upstream"
MAIN = "study/main"
CORE_URL = "https://github.com/kami2k1/zalo-api/blob/main/"
ROUTE = re.compile(rb"/api/[\w./-]+")
IMPORT = re.compile(rb"""\brequire\(\s*["'](\.{1,2}/[-a-zA-Z0-9.+_/]+\.js)["']\s*\)""")
FIELDS = "source line feature go core test note".split()
COLUMNS = ("source version kind bytes sha256 webpack_id original other_version "
           "status same_as go core test routes evidence complete_note "
           "direct_go direct_core route_go route_core identical_sources "
           "derived_sources derived_go derived_core identical_go identical_core direct_anchor_count").split()
TICK = chr(96)
STAT = ("Đã đọc đoạn", "Trùng đoạn", "Khớp API", "Chưa rà", "Rỗng", "Đã đọc hết JS")
REVIEWED = {STAT[0], STAT[5]}
# These are source relationships, not assertions of semantic parity.
PRETTY = {
    PC + "/compact-app-pc.pretty.js": PC + "/pc-dist/compact-app-pc.*.js",
    "study/renderer/compact-app-pc.pretty.js": ORIG + "/pc-dist/compact-app-pc.*.js",
    "study/analysis/main-worker-pretty.js": ORIG + "/main-dist/mainless-worker.js",
    "study/analysis/worker-pretty.js": ORIG + "/pc-dist/mainless-worker.*.js",
}


def unique(seq):
    return list(dict.fromkeys(seq))


def parts(s):
    return [x.strip() for x in s.split(",") if x.strip()]


def checked_path(parent, rel):
    p = (parent / rel).resolve()
    if Path(rel).is_absolute() or not p.is_relative_to(parent.resolve()) or not p.is_file():
        raise ValueError(f"Missing or out-of-tree path {rel}")
    return p


def modules(root):
    entries = {}
    for package in ("main", "compact-app", "migration"):
        folder = root / MAIN / package
        manifest = json.loads((folder / "bundle.json").read_text(encoding="utf-8-sig"))
        ids = set()
        for item in manifest["modules"]:
            path = checked_path(folder, item["path"]).relative_to(root).as_posix()
            module_id = str(item["id"])
            if not path.lower().endswith(".js") or path in entries or module_id in ids:
                raise ValueError(f"Duplicate or invalid module {path} / {module_id}")
            entries[path] = module_id
            ids.add(module_id)
        if str(manifest["entryId"]) not in ids:
            raise ValueError(f"Missing entry point of {package}")
    return entries


def sources(root):
    # Some Webpack IDs end with '/'. Their basename is exactly '.js'.
    for tree in ("study", ORIG):
        for p in (root / tree).rglob("*"):
            if p.name.lower().endswith(".js") and p.is_file():
                rel = p.relative_to(root).as_posix()
                if not p.resolve().is_relative_to((root / tree).resolve()):
                    raise ValueError(f"Source outside snapshot {rel}")
                yield rel


def origin(root, source):
    if source in PRETTY:
        files = list(root.glob(PRETTY[source]))
        if len(files) != 1:
            raise ValueError(f"Expected one raw source for {source}")
        return files[0].relative_to(root).as_posix()
    if source.startswith(MAIN + "/"):
        return ORIG + "/main-dist/" + source.split("/")[2] + ".js"
    return ""


def other_key(source):
    for prefix in (PC, ORIG):
        if source.startswith(prefix + "/") and source not in PRETTY:
            return re.sub(r"\.[a-f0-9]{20}(?=\.js$)", "", source[len(prefix)+1:])
    return ""


def tsv_rows(p):
    with p.open(encoding="utf-8-sig", newline="") as stream:
        yield from csv.DictReader(stream, delimiter="\t")


def api_index(app, core):
    routes = defaultdict(list)
    checked = set()
    for row in tsv_rows(app / "docs/API-CONTRACTS.tsv"):
        if not row["route"].startswith("/api/"):
            raise ValueError("Unexpected route in API-CONTRACTS.tsv")
        for folder, key in [(app, "direct_app_references"), (core, "core")]:
            for ref in parts(row[key]):
                path = ref.partition(":")[0]
                if (folder, path) not in checked:
                    checked_path(folder, path)
                    checked.add((folder, path))
        routes[row["route"]].append(row)
    return routes


def read_refs(app, core, folder):
    evidence = defaultdict(list)
    lengths = {}
    refs = set()
    for file in sorted(folder.glob("*.tsv")):
        for n, row in enumerate(tsv_rows(file), 2):
            label = f"{file.name}:{n}"
            if list(row) != FIELDS or None in row.values() or not all(row[k].strip()
                    for k in ("source", "line", "feature", "note")):
                raise ValueError(f"{label} incomplete evidence")
            if not re.fullmatch(r"(?:@[0-9]+|[1-9][0-9]*)", row["line"]):
                raise ValueError(f"{label} invalid JS line or offset")
            key = (row["source"], row["line"], row["feature"])
            if key in refs:
                raise ValueError(f"{label} duplicate anchor {key}")
            refs.add(key)
            for col in ("go", "core", "test"):
                for ref in parts(row[col]):
                    name, _, line = ref.partition(":")
                    if not re.fullmatch(r"[\w./-]+\.(?:go|js)", name):
                        raise ValueError(f"{label} unexpected reference {ref}")
                    directory = core if col == "core" else app
                    if col == "test" and not (app / name).is_file():
                        directory = core
                    target = checked_path(directory, name)
                    if line:
                        if target not in lengths:
                            lengths[target] = len(target.read_bytes().splitlines())
                        if not 0 < int(line) <= lengths[target]:
                            raise ValueError(f"{label} bad line {ref}")
            evidence[row["source"]].append(dict(row, anchor=label))
    return evidence


@dataclass
class Record:
    source: str
    version: str
    kind: str
    size: int
    sha256: str
    webpack_id: str = ""
    original: str = ""
    other_version: str = ""
    status: str = ""
    same_as: str = ""
    go: list = field(default_factory=list)
    core: list = field(default_factory=list)
    manual_go: list = field(default_factory=list)
    manual_core: list = field(default_factory=list)
    route_go: list = field(default_factory=list)
    route_core: list = field(default_factory=list)
    identical_sources: list = field(default_factory=list)
    identical_go: list = field(default_factory=list)
    identical_core: list = field(default_factory=list)
    derived_sources: list = field(default_factory=list)
    derived_go: list = field(default_factory=list)
    derived_core: list = field(default_factory=list)
    test: list = field(default_factory=list)
    routes: list = field(default_factory=list)
    evidence: list = field(default_factory=list)
    imports: list = field(default_factory=list)
    imported_by: list = field(default_factory=list)
    complete_note: str = ""


def classify(rec, direct, identical):
    if not rec.size:
        return STAT[4]
    if direct:
        return STAT[0]
    if identical:
        return STAT[1]
    if rec.routes:
        return STAT[2]
    return STAT[3]


def group(source):
    if source in PRETTY:
        return "Bản định dạng lại"
    if source.startswith(PC + "/"):
        return "Zalo PC 26.12.20"
    if source.startswith(ORIG + "/"):
        return "Zalo PC 26.10.20"
    if source.startswith(MAIN + "/"):
        return "Webpack " + source.split("/")[2]
    return "Nguồn khác"


def inspect_source(root, source, ids, routes, evidence):
    data = (root / source).read_bytes()
    orig = origin(root, source)
    kind = ("pretty" if source in PRETTY else "module" if source in ids
            else "bundle" if orig else "original")
    version = "26.12.20" if source.startswith(PC + "/") else "26.10.20"
    rec = Record(source, version, kind, len(data), hashlib.sha256(data).hexdigest(),
                 ids.get(source, ""), orig)
    rec.routes = sorted({x.decode("ascii") for x in ROUTE.findall(data)} & routes.keys())
    if rec.webpack_id:
        # Resolve against the containing module, including paths such as ab/.js.
        # Never guess dependencies between versions or execute a bundle.
        base = posixpath.dirname(source)
        parent = "/".join(source.split("/")[:3]) + "/"
        for raw in sorted(set(IMPORT.findall(data))):
            dep = posixpath.normpath(posixpath.join(base, raw.decode("ascii")))
            if dep.startswith(parent) and dep not in ids and (root / dep).is_file():
                # On Windows, two distinct IDs may share a directory whose
                # spelling differs only by case. Use the physical path while
                # preserving the exact, case-sensitive ID from the manifest.
                dep = checked_path(root, dep).relative_to(root).as_posix()
            if not dep.startswith(parent) or dep not in ids:
                raise ValueError(f"Unresolved local import {source} -> {dep}")
            rec.imports.append(dep)
        rec.imports = sorted(set(rec.imports))
    if source in evidence:
        s = data.decode("utf-8-sig")
        lines = s.count("\n") + int(not s.endswith("\n"))
        for row in evidence[source]:
            pos = row["line"]
            ok = (int(pos[1:]) < len(s)) if pos.startswith("@") else int(pos) <= lines
            if not ok or not rec.size:
                raise ValueError(f"{row['anchor']} invalid JS position {source} {pos}")
    return rec


def attach_refs(records, evidence, routes):
    by_sha = defaultdict(list)
    by_name = defaultdict(list)
    for rec in records.values():
        by_sha[rec.sha256].append(rec.source)
        key = other_key(rec.source)
        if key:
            by_name[key].append(rec.source)
    for rec in records.values():
        matches = by_sha[rec.sha256]
        direct = evidence.get(rec.source, [])
        rec.identical_sources = [p for p in matches if p != rec.source and p in evidence]
        peer = next(iter(rec.identical_sources), "")
        rec.same_as = peer or next((p for p in matches if p != rec.source), "")
        rec.status = classify(rec, direct, peer)
        rec.other_version = ",".join(p for p in by_name[other_key(rec.source)]
                                     if records[p].version != rec.version)
        # A byte-identical copy may occur in several module contexts.
        # Keep their anchors on the copy, never count them as direct reads.
        doc = direct or [r for p in rec.identical_sources for r in evidence[p]]
        rec.evidence = [r["anchor"] for r in doc]
        for col in ("go", "core", "test"):
            refs = [x for r in doc for x in parts(r[col])]
            if col != "test":
                setattr(rec, "manual_" + col, unique(refs) if direct else [])
                setattr(rec, "identical_" + col, unique(refs) if not direct else [])
                key = "direct_app_references" if col == "go" else "core"
                inferred = unique(x for url in rec.routes for r in routes[url] for x in parts(r[key]))
                setattr(rec, "route_" + col, inferred)
                refs += inferred
            setattr(rec, col, unique(refs))
    for rec in records.values():
        if rec.original and rec.source in evidence:
            parent = records[rec.original]
            parent.derived_sources.append(rec.source)
            parent.derived_go.extend(rec.manual_go)
            parent.derived_core.extend(rec.manual_core)
    for rec in records.values():
        rec.derived_go = unique(rec.derived_go)
        rec.derived_core = unique(rec.derived_core)


def apply_completion(records, file):
    """Accept only explicit full-file reviews of these exact bytes and path."""
    if not file.is_file():
        return
    for n, row in enumerate(tsv_rows(file), 2):
        label = f"{file.name}:{n}"
        if list(row) != ["source", "sha256", "note"] or not all(
                v and v.strip() for v in row.values()):
            raise ValueError(f"{label} incomplete review")
        rec = records.get(row["source"])
        if not rec or rec.status != STAT[0]:
            raise ValueError(f"{label} expected direct evidence and unique review for {row['source']}")
        if rec.sha256 != row["sha256"]:
            raise ValueError(f"{label} review hash no longer matches {rec.source}")
        rec.complete_note = row["note"]
        rec.status = STAT[5]


def build(root, app, core):
    ids = modules(root)
    routes = api_index(app, core)
    evidence = read_refs(app, core, app / "tools/js_evidence")
    names = sorted(sources(root))
    missing = (set(ids) | set(evidence) | set(PRETTY)) - set(names)
    if missing:
        raise ValueError(f"Missing JS references {sorted(missing)[:4]}")
    records = {p: inspect_source(root, p, ids, routes, evidence) for p in names}
    for rec in records.values():
        if rec.original and rec.original not in records:
            raise ValueError(f"Missing original for {rec.source}")
        for dep in rec.imports:
            records[dep].imported_by.append(rec.source)
    attach_refs(records, evidence, routes)
    apply_completion(records, app / "tools/js_complete.tsv")
    return records, evidence


def inventory(records):
    buf = io.StringIO()
    writer = csv.writer(buf, delimiter="\t", lineterminator="\n")
    writer.writerow(COLUMNS)
    for r in records.values():
        writer.writerow([r.source, r.version, r.kind, r.size, r.sha256, r.webpack_id,
                         r.original, r.other_version, r.status, r.same_as,
                         *[",".join(x) for x in (r.go, r.core, r.test, r.routes, r.evidence)],
                         r.complete_note, *[",".join(x) for x in (
                             r.manual_go, r.manual_core, r.route_go, r.route_core,
                             r.identical_sources, r.derived_sources, r.derived_go, r.derived_core,
                             r.identical_go, r.identical_core)],
                         len(r.evidence) if r.status in REVIEWED else 0])
    return buf.getvalue()


def dependencies(records):
    buf = io.StringIO()
    writer = csv.writer(buf, delimiter="\t", lineterminator="\n")
    writer.writerow(["source", "webpack_id", "status", "requires_ids", "required_by_ids",
                     "reviewed_neighbors", "requires_count", "required_by_count"])
    for r in records.values():
        if not r.webpack_id:
            continue
        deps = ",".join(records[p].webpack_id for p in r.imports)
        callers = ",".join(records[p].webpack_id for p in r.imported_by)
        adjacent = [p for p in sorted(set(r.imports + r.imported_by))
                    if records[p].status in REVIEWED]
        writer.writerow([r.source, r.webpack_id, r.status, deps, callers, ",".join(adjacent),
                         len(r.imports), len(r.imported_by)])
    return buf.getvalue()


def cell(s):
    return s.replace("|", "&#124;").replace("\n", " ")


def code(s):
    return TICK + cell(s) + TICK


def target(ref, is_core=False, prefix=""):
    name, _, line = ref.partition(":")
    link = (CORE_URL if is_core else prefix) + name
    if line:
        link += "#L" + line
    return f"[{cell(ref)}]({link})"


def go_symbols(app, core, evidence):
    """Resolve declared functions and types only at the supplied physical lines."""
    paths = defaultdict(set)
    for rows in evidence.values():
        for row in rows:
            for col in ("go", "core", "test"):
                for ref in parts(row[col]):
                    name, _, line = ref.partition(":")
                    if not name.endswith(".go") or not line:
                        continue
                    root = core if col == "core" or (col == "test" and not (app / name).is_file()) else app
                    path = checked_path(root, name)
                    paths[str(path)].add((col, ref, int(line)))
    if not paths:
        return {}
    # Run only this repo's parser. Never import or execute the inspected code.
    proc = subprocess.run(["go", "run", "./tools/jssymbols"], cwd=APP, check=True,
                          input=json.dumps(sorted(paths)), encoding="utf-8", stdout=subprocess.PIPE)
    index = json.loads(proc.stdout)
    result = {}
    for path, refs in paths.items():
        for col, ref, line in refs:
            found = [s["name"] for s in index[path] if s["start"] <= line <= s["end"]]
            if len(found) == 1:
                result[(col, ref)] = found[0]
    return result


def require_declared_refs(evidence, symbols):
    """Do not publish a line link that drifted into whitespace or a package header."""
    missing = []
    for rows in evidence.values():
        for row in rows:
            for col in ("go", "core", "test"):
                for ref in parts(row[col]):
                    if ".go:" in ref and (col, ref) not in symbols:
                        missing.append(f"{row['anchor']} -> {col} {ref}")
    if missing:
        raise ValueError("Go references outside a declaration: " + ", ".join(missing))


def refs_text(raw, col, app, prefix="", limit=None, symbols=None):
    refs = parts(raw)
    out = []
    for x in refs[:limit]:
        core = col == "core" or (col == "test" and not (app / x.split(":")[0]).is_file())
        name = (symbols or {}).get((col, x))
        out.append(target(x, core, prefix) + (" " + code(name) if name else ""))
    return ", ".join(out) or "—"


def short_refs(refs, is_core=False, limit=3):
    names = unique(r.partition(":")[0] for r in refs)
    rest = len(names) - limit
    return (", ".join(target(name, is_core) for name in names[:limit])
            + (f" +{rest}" if rest > 0 else "")) if names else "—"


def mapped_refs(rec, col):
    core = col == "core"
    direct = getattr(rec, "manual_" + col)
    derived = getattr(rec, "derived_" + col)
    inferred = getattr(rec, "route_" + col)
    seen = set()
    blocks = []
    for prefix, refs in (("", direct), ("Bản tách ", derived)):
        fresh = [r for r in refs if r.partition(":")[0] not in seen]
        if fresh:
            blocks.append(prefix + short_refs(fresh, core))
            seen.update(r.partition(":")[0] for r in fresh)
    if rec.status == STAT[1]:
        same = getattr(rec, "identical_" + col)
        if same:
            blocks.append("Trùng " + short_refs(same, core))
    if inferred and not blocks:
        blocks.append("API " + short_refs(inferred, core))
    return "<br>".join(blocks) or "—"


def evidence_md(app, evidence, records=None, symbols=None):
    lines = ["# Đối chiếu từng đoạn JS với Go", "",
             "Tra theo [file JS](../map.md) hoặc [hợp đồng API](API-CONTRACTS.tsv). "
             "Đường dẫn JS tính từ thư mục chứa hai thư mục study và upstream. "
             "Số dòng bắt đầu từ 1. Dấu @ chỉ vị trí ký tự tính từ 0 trong file nén đã đọc theo UTF-8.", "",
             "Mỗi dòng ghi một hành vi đã kiểm tra trong mã nguồn. Cột test chỉ tới mã kiểm thử liên quan. "
             "Cần xem nhật ký chạy riêng để biết kết quả. Dấu — nghĩa là chưa có đối chiếu ở cột đó.", ""]
    for source, rows in sorted(evidence.items()):
        lines += ["## " + code(source), ""]
        if records and records[source].original:
            lines += ["File gốc " + code(records[source].original) + ".", ""]
        if records and records[source].complete_note:
            lines += ["**Đã đọc hết JS** · " + cell(records[source].complete_note), ""]
        lines += ["| Mốc | Hành vi | zalo-go | zalo-api | Test | Nhận xét |",
                  "|---|---|---|---|---|---|"]
        for r in sorted(rows, key=lambda r: int(r["line"].lstrip("@"))):
            anchor = r["anchor"].replace(".tsv:", "-")
            link = f'<a id="{anchor}"></a>' + code(r["line"])
            fields = [link, cell(r["feature"])]
            fields.extend(refs_text(r[x], x, app, "../", symbols=symbols) for x in ("go", "core", "test"))
            lines.append("| " + " | ".join(fields + [cell(r["note"])]) + " |")
        lines.append("")
    return "\n".join(lines)


def detail(anchor, title):
    return f"[{title}](docs/JS-EVIDENCE.md#{anchor.replace('.tsv:', '-')})"


def by_go(evidence):
    """Reverse only explicit links. A shared API string does not identify a UI."""
    index = defaultdict(list)
    for rows in evidence.values():
        for row in rows:
            for col in ("go", "core"):
                names = defaultdict(list)
                for ref in parts(row[col]):
                    names[ref.partition(":")[0]].append(ref)
                for filename, refs in names.items():
                    index[(col, filename)].append((row, unique(refs)))
    return index


def go_anchor(col, filename):
    return col + "-" + re.sub(r"[^a-zA-Z0-9_-]", "-", filename)


def go_index_md(app, evidence, records=None, symbols=None):
    index = by_go(evidence)
    counts = Counter(col for col, name in index)
    lines = ["# Từ file Go về JS gốc và bản đã tách", "",
             f"Có {counts['go']} file trong zalo-go và {counts['core']} file trong zalo-api được nối trực tiếp "
             "với một hoặc nhiều đoạn JS đã đọc. Chọn file bên dưới hoặc dùng Ctrl+F. "
             "Mỗi dòng dẫn tới nhận xét đối chiếu, vị trí mã nguồn và test nếu có.", "",
             "Bảng này chỉ dùng các mốc đã ghi nhận. Những vị trí suy từ tên API nằm trong "
             "[bảng API](API-CONTRACTS.tsv). Xem [toàn bộ file JS](../map.md) để tìm các phần chưa đối chiếu.", ""]
    for col, repo in (("go", "zalo-go"), ("core", "zalo-api")):
        names = sorted(name for key, name in index if key == col)
        lines += ["## " + repo, ""]
        for i in range(0, len(names), 6):
            lines.append("- " + " · ".join(f"[{cell(x)}](#{go_anchor(col, x)})" for x in names[i:i + 6]))
        lines.append("")
        for name in names:
            lines += [f'<a id="{go_anchor(col, name)}"></a>', "",
                      "### " + target(name, col == "core", "../"), "",
                      "| Vị trí Go | File JS | Mốc | Chức năng và nhận xét | Test |",
                      "|---|---|---|---|---|"]
            def order(pair):
                r, refs = pair
                return (int(refs[0].partition(":")[2] or 0), r["source"], int(r["line"].lstrip("@")))
            for row, refs in sorted(index[(col, name)], key=order):
                link = "JS-EVIDENCE.md#" + row["anchor"].replace(".tsv:", "-")
                title = "[" + cell(row["feature"]) + "](" + link + ")"
                locations = refs_text(",".join(refs), col, app, "../", symbols=symbols)
                tests = refs_text(row["test"], "test", app, "../", symbols=symbols)
                source = row["source"]
                raw = records[source].original if records else ""
                shown = code(source) + ("<br>Gốc " + code(raw) if raw else "")
                cells = [locations, shown, code(row["line"]), title, tests]
                lines.append("| " + " | ".join(cells) + " |")
            lines.append("")
    return "\n".join(lines)


PICKS = (
    "V1 · yêu cầu điện thoại", "V1 · đổi mã hội thoại di động", "V1 · chọn bộ đọc",
    "V2 · phân loại sự kiện", "V2 · chờ sau xác nhận", "V2 · ghép mã nhóm",
    "V2 · nhận diện đúng hội thoại", "Lấy tin cuối theo hội thoại",
    "Đối soát mốc đọc từ máy chủ", "Đã xem · nhóm", "My Documents", "Ghim hội thoại",
    "Rời nhóm · hợp đồng 26.12.20", "Xóa hội thoại nhóm", "Tìm sticker theo từ khóa đang soạn",
    "Ghim hội thoại · áp dụng", "Hiện dải khi chỉ có GIF", "Gửi GIF từ dải gợi ý",
    "Thứ tự thử các mức ảnh", "Vừa khung khi mở", "Bấm biểu tượng lỗi", "Phím tắt chụp màn hình",
    "Trình ảnh · duyệt hai phía", "Nhận dạng chữ · giao diện gọi OCR", "Thẻ Zinstant V1 · dữ liệu",
    "Đồng bộ V1 · tách trích dẫn", "Đồng bộ V2 · thời hạn riêng", "Chụp màn hình · phím toàn hệ thống",
    "Thu nhỏ đúng cửa sổ", "Menu khay hệ thống", "Chia sẻ màn hình", "Báo trạng thái camera",
    "Ghim tin · định vị bằng mã máy gửi", "Ghim tin · khi thiếu bản gốc",
    "Đồng bộ · nối trang sau khi nhập", "Tìm trong chat · khớp cụm từ và tiền tố",
    "Rời nhóm · kiểm tra phản hồi trước thao tác tiếp theo", "Dải ảnh · giữ vị trí khi thêm trang cũ",
)


def source_pairs(records):
    children = defaultdict(list)
    for rec in records.values():
        if rec.original:
            children[rec.original].append(rec)
    lines = ["## Từ file gốc sang bản dễ đọc", "",
             "Bảng này nối các file cùng nguồn, kể cả khi chỉ mới đọc một số module đã tách. "
             "Cột Go lấy theo những đoạn có ghi chú, không tự chuyển trạng thái cho cả gói.", "",
             "| File gốc | Bản dễ đọc | Đoạn đã đọc | zalo-go | zalo-api |",
             "|---|---|---:|---|---|"]
    for raw, entries in sorted(children.items()):
        pretty = (entries[0].source if len(entries) == 1
                  else "/".join(entries[0].source.split("/")[:3]) + "/")
        direct = [r for r in entries if r.status in REVIEWED]
        n = sum(len(r.evidence) for r in direct)
        count = detail(direct[0].evidence[0], str(n)) if n and len(direct) == 1 else str(n)
        cells = [code(raw), code(pretty), count]
        for name in ("go", "core"):
            refs = [x for r in direct for x in getattr(r, "manual_" + name)]
            cells.append(short_refs(refs, name == "core"))
        lines.append("| " + " | ".join(cells) + " |")
    return lines + [""]


def unreviewed_current(records):
    """Name gaps in the current distribution without conflating old modules."""
    missing = [r for r in records.values() if r.version == "26.12.20"
               and r.kind == "original" and r.status not in REVIEWED]
    if not missing:
        return []
    return ["## File gốc 26.12.20 chưa đọc trực tiếp", ""] + [
        "- " + code(r.source) + " · " + r.status for r in missing] + [""]


def overview(app, records, evidence, symbols=None):
    records_list = list(records.values())
    n = len(records)
    checks = sum(map(len, evidence.values()))
    unique_hashes = len({r.sha256 for r in records_list})
    stats = Counter(r.status for r in records_list)
    pc = Counter(r.status for r in records_list if r.version == "26.12.20" and r.kind == "original")
    reviewed = [r for r in records_list if r.status in REVIEWED]
    with_go = sum(bool(r.manual_go or r.manual_core) for r in reviewed)
    with_tests = sum(bool(r.test) for r in reviewed)
    lines = [
        "# Bản đồ JS của Zalo PC và mã Go tương ứng", "",
        f"**{n:,} file JS** trong hai thư mục upstream và study, gồm **{unique_hashes:,} nội dung khác nhau** theo SHA-256. "
        f"Có **{checks:,} mốc trong {stats[STAT[0]] + stats[STAT[5]]:,} file**. "
        f"Đã đọc hết JS của **{stats[STAT[5]]:,} file**, đọc một phần **{stats[STAT[0]]:,} file**. "
        f"**{stats[STAT[3]]:,} file chưa rà**.", "",
        f"**Riêng {sum(pc.values())} file gốc của Zalo PC 26.12.20** có {pc[STAT[5]]} file đã đọc hết JS, "
        f"{pc[STAT[0]]} file đã đọc một phần và {sum(pc.values()) - pc[STAT[0]] - pc[STAT[5]]} "
        "file chưa đọc trực tiếp. Phép đếm này tách riêng bản đã định dạng lại và các module tách từ bản cũ.", "",
        f"Trong **{len(reviewed)} file đã đọc trực tiếp**, {with_go} file có mốc bên ứng dụng hoặc core, "
        f"{len(reviewed)-with_go} file chưa xác định được phần tương ứng và {with_tests} file có test liên quan. "
        "Một file JS có thể chứa nhiều chức năng. Mỗi chức năng có thể đi qua nhiều file Go.", "",
        "**[Tra từ file Go về JS](docs/JS-GO.md)** · "
        "[Tra bằng tên API](docs/API-CONTRACTS.tsv) · "
        "[Tra từ hàm core](https://github.com/kami2k1/zalo-api/blob/main/map.md)", "",
        "Tìm tên JS, ID Webpack hoặc tên file Go bằng Ctrl+F. "
        "Chọn số mốc để xem dòng JS, hàm Go, test và sai khác. "
        "Với ô có +N, mở [bảng đầy đủ](docs/JS-FILES.tsv) rồi lọc cột source, direct_go hoặc direct_core. "
        "Xem thêm [từng đoạn đã đọc](docs/JS-EVIDENCE.md).", "",
        "## Tra nhanh theo chức năng", "",
        "| Chức năng | JS và vị trí | zalo-go | zalo-api | Test liên quan |",
        "|---|---|---|---|---|",
    ]
    rows = [r for items in evidence.values() for r in items]
    for name in PICKS:
        r = next((r for r in rows if r["feature"].casefold().startswith(name.casefold()) and r["go"]), None)
        if not r:
            continue
        position = r["source"] + ("" if r["line"].startswith("@") else ":") + r["line"]
        cells = [detail(r["anchor"], cell(r["feature"])), code(position)]
        cells.extend(refs_text(r[x], x, app, limit=1, symbols=symbols) for x in ("go", "core", "test"))
        lines.append("| " + " | ".join(cells) + " |")
    lines += [""] + source_pairs(records) + unreviewed_current(records)
    n_edges = sum(len(r.imports) for r in records_list)
    n_modules = sum(bool(r.webpack_id) for r in records_list)
    lines += [
        "## Tìm đường gọi giữa các module", "",
        f"[Bảng phụ thuộc Webpack](docs/JS-IMPORTS.tsv) ghi {n_edges:,} liên kết require tĩnh "
        f"giữa {n_modules:,} module. Lọc theo source, xem requires_ids để biết module này nạp những ID nào, "
        "required_by_ids để xem module nào nạp nó, và reviewed_neighbors để tìm file bên cạnh đã đọc đoạn. "
        "Mỗi ID chỉ có nghĩa trong cùng gói main, compact-app hoặc migration. "
        "Quan hệ nạp file không đủ để xác nhận hành vi hoặc gán một file Go.", "",
        "## Mức kiểm tra", "",
        "- **Đã đọc hết JS** có ghi chú cho đúng đường dẫn và [SHA-256 của file](tools/js_complete.tsv). "
        "Mức này chỉ tính phần JS trong file, chưa bao gồm module được nạp, thư viện native hoặc việc chạy thử tính năng.",
        "- **Đã đọc đoạn** có mốc JS và nhận xét cụ thể. Một file có thể chứa nhiều chức năng chưa rà.",
        "- **Trùng đoạn** có nội dung cả file trùng SHA-256 với một file đã đọc đoạn. Cần kiểm tra đường gọi riêng.",
        "- **Khớp API** chỉ tìm thấy chuỗi đường dẫn API trùng trong mã. Chưa xác minh tham số, quyền hoặc cách giao diện gọi. "
        "Xem [bảng lời gọi](docs/API-CONTRACTS.tsv) và lọc cột classification theo `unknown_verb` để tìm phương thức HTTP còn thiếu bằng chứng.",
        "- **Chưa rà** chưa có mốc hoặc đường dẫn API đã đối chiếu. **Rỗng** có 0 byte. Dấu — là chưa xác định.",
        "",
        "Các cột Go ưu tiên mốc đọc trực tiếp. Nhãn **Bản tách** chỉ mốc ở bản dễ đọc hoặc module con. "
        "Nhãn **Trùng** chỉ mốc ở file giống từng byte. Nhãn **API** chỉ ứng viên tìm theo đường dẫn. "
        "Trong TSV, direct_go và direct_core là vị trí đọc trực tiếp, derived_go và derived_core là của bản tách, "
        "route_go và route_core là ứng viên qua đường dẫn. Cột go và core gộp các mốc trực tiếp hoặc trùng với ứng viên API. "
        "Cột gốc, bản khác phiên bản, file trùng, SHA-256, tất cả test và API nằm trong [JS-FILES.tsv](docs/JS-FILES.tsv). "
        "Tên giống nhau giữa hai phiên bản chỉ giúp tìm file để so sánh.", "",
        "## Số liệu theo nguồn", "",
        "| Nguồn | File | " + " | ".join(STAT) + " |",
        "|---|" + "---:|" * (1 + len(STAT)),
    ]
    groups = defaultdict(list)
    for rec in records_list:
        groups[group(rec.source)].append(rec)
    for title, entries in list(groups.items()) + [("Tổng", records_list)]:
        counts = Counter(r.status for r in entries)
        lines.append("| " + " | ".join([title, str(len(entries))] + [str(counts[k]) for k in STAT]) + " |")
    lines += [
        "", "## Cách duy trì", "",
        "Các bản JS được giữ trên máy phát triển. Repo chỉ lưu chỉ mục cùng nhận xét và vị trí đối chiếu. "
        "Thêm mốc vào [tools/js_evidence](tools/js_evidence) sau khi đọc cả hai phía. "
        "Khi đã đọc toàn bộ một file, ghi thêm đường dẫn, SHA-256 và phạm vi trong [js_complete.tsv](tools/js_complete.tsv). "
        "Nếu nội dung file thay đổi, phải rà lại hoặc bỏ dòng xác nhận cũ. "
        "Số dòng bắt đầu từ 1, còn @ tính từ ký tự 0. Tên hàm và khai báo Go lấy từ cú pháp tại đúng dòng đó. "
        "Chạy từ thư mục zalo-go với Python và Go khi có đủ hai bộ JS và core ở thư mục bên cạnh.", "",
        TICK * 3 + "powershell", "python tools/js_map.py --root .. --core ../zalo-api --core-map",
        "python tools/js_map.py --root .. --core ../zalo-api --core-map --check", TICK * 3, "",
        "## Từng file JS", "",
        "Mỗi hàng là một đường dẫn vật lý. Ba bảng Webpack dùng ID từ bundle.json, kể cả khi tên file là .js. "
        "Các file định dạng lại có hàng riêng. Đường dẫn tính từ thư mục cha của zalo-go.", "",
    ]
    for title, entries in groups.items():
        lines += ["### " + title, ""]
        for i, rec in enumerate(entries):
            # Small tables keep the index navigable in Markdown viewers.
            if i % 180 == 0:
                if i:
                    lines.append("")
                lines += ["| JS | ID | Mức | zalo-go | zalo-api | Mốc | API |",
                          "|---|---|---|---|---|---:|---:|"]
            anchor = detail(rec.evidence[0], str(len(rec.evidence))) if rec.evidence else "—"
            cells = [code(rec.source), code(rec.webpack_id) if rec.webpack_id else "—",
                     rec.status, mapped_refs(rec, "go"), mapped_refs(rec, "core"), anchor,
                     str(len(rec.routes)) if rec.routes else "—"]
            lines.append("|" + "|".join(cells) + "|")
        lines.append("")
    return "\n".join(lines)


def core_overview(app, records=None):
    rows = list(tsv_rows(app / "docs/API-CONTRACTS.tsv"))
    repo = "https://github.com/kami2k1/zalo-go/blob/main/"
    match = sum(row["classification"] == "match" for row in rows)
    paths = len({row["route"] for row in rows})
    data = defaultdict(list)
    for row in rows:
        data[row["core"].partition(":")[0]].append(row)
    lines = ["# Từ hàm zalo-api đến JS và giao diện Zalo Go", "",
             f"[Tra từng file JS]({repo}map.md) · [Tra từ file Go]({repo}docs/JS-GO.md) · "
             f"[Các đoạn đã đọc và test]({repo}docs/JS-EVIDENCE.md) "
             f"· [Chi tiết phương thức và lệnh]({repo}docs/API-CONTRACTS.tsv)", "",
             f"Bảng này liệt kê **{len(rows)} lời gọi** trên **{paths} đường dẫn API**. "
             f"Có {match} lời gọi khớp kiểm tra tĩnh, {len(rows)-match} lời gọi cần xác minh thêm. "
             "Mức khớp không bảo đảm tham số, phản hồi hoặc giao diện đã đúng.", "",
             "Dòng JS tính từ 1 trong study/pc-26.12.20/compact-app-pc.pretty.js. "
             "Một đường dẫn có thể xuất hiện ở nhiều lệnh hoặc bảng cấu hình. "
             "Dùng tên hàm, phương thức HTTP và mã lệnh để phân biệt các vị trí này. "
             "Cột zalo-go chỉ liệt kê nơi gọi trực tiếp, hoặc tên hàm trung gian đã xác định. "
             "Dấu — là chưa tìm thấy nơi gọi trực tiếp.", "",
             "Tạo lại từ repo zalo-go bằng " + code("python tools/js_map.py --core ../zalo-api --core-map") +
             " khi có đủ bản JS tham chiếu.", ""]
    if records:
        counts = Counter(r.status for r in records.values())
        lines[4:4] = [f"Trong {len(records):,} file JS được lập chỉ mục, {counts[STAT[5]]} file đã đọc hết, "
                      f"{counts[STAT[0]]} file đã đọc một phần và {counts[STAT[3]]:,} file chưa rà. "
                      f"Xem [bản đồ đầy đủ]({repo}map.md) để phân biệt bản gốc, bản đã định dạng và module đã tách.", ""]
    for filename, entries in sorted(data.items()):
        lines += ["## " + code(filename), "",
                  "| Hàm core | HTTP và đường dẫn | Mã lệnh | Dòng JS | zalo-go | Đối chiếu |",
                  "|---|---|---|---|---|---|"]
        for r in sorted(entries, key=lambda r: (int(r["core"].split(":")[1]), r["method"])):
            link = r["core"].replace(":", "#L")
            refs = ", ".join(target(x, prefix=repo) for x in parts(r["direct_app_references"]))
            if not refs and r["via_core"]:
                refs = "Qua " + code(r["via_core"])
            verdict = {"match": "Khớp", "unknown_verb": "Chưa rõ HTTP"}.get(
                r["classification"], "Cần rà")
            values = [f"[{cell(r['method'])}]({link})", code(r["go_http"] + " " + r["route"]),
                      r["go_cmd"] or "—", r["pc_lines"] or "—", refs or "—", verdict]
            lines.append("| " + " | ".join(values) + " |")
        lines.append("")
    return "\n".join(lines)



def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=APP.parent)
    parser.add_argument("--core", type=Path, default=APP.parent / "zalo-api")
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--core-map", action="store_true", help="Also write the reverse core index")
    args = parser.parse_args()
    data, evidence = build(args.root.resolve(), APP, args.core.resolve())
    symbols = go_symbols(APP, args.core.resolve(), evidence)
    require_declared_refs(evidence, symbols)
    outputs = {APP / "map.md": overview(APP, data, evidence, symbols),
               APP / "docs/JS-EVIDENCE.md": evidence_md(APP, evidence, data, symbols),
               APP / "docs/JS-GO.md": go_index_md(APP, evidence, data, symbols),
               APP / "docs/JS-FILES.tsv": inventory(data),
               APP / "docs/JS-IMPORTS.tsv": dependencies(data)}
    if args.core_map:
        outputs[args.core.resolve() / "map.md"] = core_overview(APP, data)
    stale = []
    for p, s in outputs.items():
        if args.check:
            if not p.is_file() or p.read_text(encoding="utf-8") != s:
                stale.append(p.name)
        else:
            p.write_bytes(s.encode("utf-8"))
    print(f"{len(data)} JS, {sum(map(len, evidence.values()))} anchors", dict(Counter(r.status for r in data.values())))
    if stale:
        raise SystemExit("Stale JS index: " + ", ".join(stale))


if __name__ == "__main__":
    main()
