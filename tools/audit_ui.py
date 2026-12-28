"""Compare static desktop labels with a local PC language bundle.

The Go scanner reads source syntax only. This script never executes JS.
A text match is a review aid, not proof that a feature works or belongs in
a particular context. No PC string table is exported.
"""
from __future__ import annotations

import argparse
import ast
import csv
import io
import json
import re
import subprocess
import unicodedata
from collections import Counter, defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def translations(source: str):
    # Match only the string passed into JSON.parse, never the containing JS.
    m = re.search(r"""JSON\.parse\(\s*('(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*")\s*\)""", source)
    if not m:
        raise ValueError("expected a JSON.parse string in the language bundle")
    values = json.loads(ast.literal_eval(m[1]))
    if not isinstance(values, dict):
        raise ValueError("invalid language map")
    return {k: v.strip() for k, v in values.items()
            if re.fullmatch(r"[A-Z][A-Z0-9_]+", k) and isinstance(v, str) and v.strip()}


def fold(text):
    return " ".join(re.sub(r"[^\w\s]", " ", unicodedata.normalize("NFC", text).casefold()).split())


def classify(refs, labels, used):
    exact, folded = defaultdict(list), defaultdict(list)
    for k, s in labels.items():
        exact[s].append(k)
        if fold(s):
            folded[fold(s)].append(k)
    for r in refs:
        text = r["Text"]
        keys, kind = exact.get(text), "exact"
        if not keys:
            keys, kind = folded.get(fold(text), []), "typography"
        if not keys:
            kind = "review"
        present = sorted(set(keys).intersection(used))
        yield (kind, r["File"] + ":" + str(r["Line"]), r["Function"], r["Kind"],
               text, ",".join(present), ",".join(sorted(set(keys) - set(present))))


def write_labels(out, rows):
    # A quoted empty last field keeps a complete TSV row without committing
    # trailing whitespace. The column remains empty for existing CSV readers.
    buf = io.StringIO(newline="")
    tsv = csv.writer(buf, delimiter="\t", lineterminator="\n")
    tsv.writerow(["classification", "go", "function", "role", "go_label",
                  "keys_in_renderer_or_startup", "other_locale_keys"])
    tsv.writerows(rows)
    out.write(buf.getvalue().replace("\t\n", '\t""\n'))


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--language", type=Path, required=True)
    ap.add_argument("--renderer", type=Path, required=True)
    ap.add_argument("--startup", type=Path)
    ap.add_argument("--out", type=Path, default=ROOT / "docs/UI-LABELS.tsv")
    args = ap.parse_args()
    labels = translations(args.language.read_text(encoding="utf-8"))
    used = set()
    for f in [args.renderer, args.startup]:
        if f:
            used.update(re.findall(r'\bSTR_[A-Z0-9_]+', f.read_text(encoding="utf-8")))
    refs = json.loads(subprocess.check_output(["go", "run", "./tools/uirefs"], cwd=ROOT))
    rows = list(classify(refs, labels, used))
    with args.out.open("w", newline="", encoding="utf-8") as out:
        write_labels(out, rows)
    print(f"{len(labels)} translations, {len(rows)} literal UI locations, {len(set(r[4] for r in rows))} unique labels")
    print(Counter(row[0] for row in rows))


if __name__ == "__main__":
    main()
