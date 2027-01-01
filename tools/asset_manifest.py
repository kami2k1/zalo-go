"""Regenerate the desktop asset manifest from the files used by the build."""
from pathlib import Path
from hashlib import sha256

root = Path(__file__).resolve().parents[1]
paths = sorted((p for p in (root / "internal/resources/assets").rglob("*") if p.is_file()), key=lambda p: p.as_posix())
paths.append(root / "tools/app.ico")
lines = []
for path in paths:
    if path.is_symlink() or path.suffix not in {".jpg", ".png", ".svg", ".ttf", ".pack", ".rgba", ".mp3", ".wasm", ".ico"}:
        raise SystemExit(f"Review unexpected asset {path.name}")
    base = root if path == root / "tools/app.ico" else root / "internal/resources"
    lines.append(f"{sha256(path.read_bytes()).hexdigest()}  {path.relative_to(base).as_posix()}")
(root / "docs/assets.sha256").write_bytes(("\n".join(lines) + "\n").encode("utf-8"))
