"""Package only the named release files, verify integrity, launchers, build.json,
and guarantee zero private data, DBs, keys, or cookies leak into release artifacts."""
from pathlib import Path
import argparse
import fnmatch
import hashlib
import json
import struct
import tarfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
SHARED = ["README.md", "FEATURES.md", "README-SDL.txt", "LICENSE", "OFL-BeVietnamPro.txt", "Apache-MaterialIcons.txt", "FONT-NOTICES.md"]
WIN_FILES = ["ZaloGo.exe", "ZaloGo.cmd", "SDL2.dll", "Du-lieu-mau.cmd", *SHARED]
LINUX_FILES = ["zalo-go", *SHARED]
SDL2_DLL_SHA256 = "b37740a72a7a9706216df9f0134894bb7a850b356fd149398c67d874cbcfacb4"

PRIVATE_PATTERNS = (
    "*.db",
    "*.db-wal",
    "*.db-shm",
    "*.sqlite",
    "*.sqlite3",
    "*.key",
    "*cookie*",
    "*session*",
    "history-*",
    ".env*",
    "*.jsonl",
    "*.log",
    "*.pprof",
    "*.pem",
    "*.pfx",
)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    return sha256_bytes(path.read_bytes())


def is_forbidden_name(name: str) -> bool:
    lower = name.lower()
    if lower == "build.json":
        return True
    return any(fnmatch.fnmatch(lower, pat) for pat in PRIVATE_PATTERNS)


def verify_pe64_amd64(data: bytes, label: str) -> None:
    if len(data) < 0x40 or not data.startswith(b"MZ"):
        raise AssertionError(f"{label} is not a valid PE binary (missing MZ header)")
    pe_off = struct.unpack_from("<I", data, 0x3C)[0]
    if pe_off + 6 > len(data) or data[pe_off:pe_off + 4] != b"PE\x00\x00":
        raise AssertionError(f"{label} has invalid PE signature")
    machine = struct.unpack_from("<H", data, pe_off + 4)[0]
    if machine != 0x8664:
        raise AssertionError(f"{label} is not AMD64 PE (machine=0x{machine:04x})")


def verify_elf64_amd64(data: bytes, label: str) -> None:
    if len(data) < 20 or not data.startswith(b"\x7fELF"):
        raise AssertionError(f"{label} is not a valid ELF binary")
    if data[4] != 2 or data[5] != 1:
        raise AssertionError(f"{label} is not ELF64 little-endian")
    machine = struct.unpack_from("<H", data, 18)[0]
    if machine != 0x3E:
        raise AssertionError(f"{label} is not x86-64 ELF (machine=0x{machine:04x})")


def verify_staging_dir(folder: Path, allowlist: list[str], label: str) -> None:
    if not folder.is_dir():
        raise AssertionError(f"Missing {label} staging directory: {folder}")
    allowed = set(allowlist)
    seen = set()
    for item in folder.rglob("*"):
        rel = item.relative_to(folder).as_posix()
        if item.is_symlink():
            raise AssertionError(f"Forbidden symlink in {label}: {rel}")
        if is_forbidden_name(item.name):
            raise AssertionError(f"Forbidden private/metadata file in {label}: {rel}")
        if item.is_dir():
            raise AssertionError(f"Unexpected directory in {label}: {rel}")
        if rel not in allowed:
            raise AssertionError(f"Unexpected stray file in {label}: {rel}")
        if item.stat().st_size == 0:
            raise AssertionError(f"Empty release file in {label}: {rel}")
        seen.add(rel)
    missing = [name for name in allowlist if name not in seen]
    if missing:
        raise AssertionError(f"Missing files in {label}: {missing}")


def verify_launchers(dist: Path, tools_dir: Path) -> None:
    for name, expected_tokens in (
        ("ZaloGo.cmd", ("windows\\ZaloGo.exe", "SDL2.dll", "build.json")),
        ("Du-lieu-mau.cmd", ("windows\\ZaloGo.exe", "SDL2.dll", "sample")),
    ):
        src = tools_dir / name
        staged = dist / "windows" / name
        if not src.is_file():
            raise AssertionError(f"Missing canonical launcher template: {src}")
        src_bytes = src.read_bytes()
        if staged.read_bytes() != src_bytes:
            raise AssertionError(f"Launcher mismatch between {src} and {staged}")
        text = src_bytes.decode("utf-8")
        for token in expected_tokens:
            if token not in text:
                raise AssertionError(f"Launcher {name} missing required guard/token: {token}")
        top_launcher = dist / name
        if top_launcher.exists() and top_launcher.read_bytes() != src_bytes:
            raise AssertionError(f"Top-level launcher mismatch: {top_launcher} != {src}")
    if (dist / "windows" / "build.json").exists():
        raise AssertionError("build.json must live in dist/, never inside dist/windows/")


def verify_build_json(dist: Path) -> dict:
    meta_path = dist / "build.json"
    if not meta_path.is_file():
        raise AssertionError(f"Missing {meta_path}")
    meta = json.loads(meta_path.read_text(encoding="utf-8-sig"))
    if not isinstance(meta, dict):
        raise AssertionError("dist/build.json must be a JSON object")
    if not meta.get("build") or not isinstance(meta["build"], str):
        raise AssertionError("dist/build.json missing non-empty build ID")
    if meta.get("windows") != "windows/ZaloGo.exe":
        raise AssertionError(f"Unexpected windows path in build.json: {meta.get('windows')!r}")
    if meta.get("linux") != "linux/zalo-go":
        raise AssertionError(f"Unexpected linux path in build.json: {meta.get('linux')!r}")

    hash_checks = (
        ("windows_sha256", dist / "windows" / "ZaloGo.exe"),
        ("linux_sha256", dist / "linux" / "zalo-go"),
        ("sdl2_dll_sha256", dist / "windows" / "SDL2.dll"),
    )
    for key, target in hash_checks:
        if key in meta:
            actual = sha256_file(target)
            if meta[key].lower() != actual:
                raise AssertionError(f"build.json {key} mismatch: {meta[key]} != {actual}")
    if "measure_sha256" in meta and (dist / "measure.exe").is_file():
        actual = sha256_file(dist / "measure.exe")
        if meta["measure_sha256"].lower() != actual:
            raise AssertionError(f"build.json measure_sha256 mismatch: {meta['measure_sha256']} != {actual}")
    return meta


def verify_windows_zip(windows_zip: Path, win_dir: Path) -> None:
    with zipfile.ZipFile(windows_zip) as z:
        names = z.namelist()
        if names != WIN_FILES:
            raise AssertionError(f"Unexpected windows zip entries: {names}")
        if z.testzip() is not None:
            raise AssertionError("Corrupt CRC in windows zip")
        for name in WIN_FILES:
            if "/" in name or "\\" in name or ".." in name or is_forbidden_name(name):
                raise AssertionError(f"Forbidden archive entry in windows zip: {name}")
            payload = z.read(name)
            if payload != (win_dir / name).read_bytes():
                raise AssertionError(f"Byte mismatch in windows zip for {name}")
        verify_pe64_amd64(z.read("ZaloGo.exe"), "zalo-go-windows-amd64.zip:ZaloGo.exe")
        dll_hash = sha256_bytes(z.read("SDL2.dll"))
        if dll_hash != SDL2_DLL_SHA256:
            raise AssertionError(f"Unexpected SDL2.dll SHA-256 in zip: {dll_hash}")


def verify_linux_tar(linux_tar: Path, linux_dir: Path) -> None:
    with tarfile.open(linux_tar, "r:gz") as t:
        members = t.getmembers()
        names = [m.name for m in members]
        if names != LINUX_FILES:
            raise AssertionError(f"Unexpected linux tar entries: {names}")
        for m in members:
            if "/" in m.name or ".." in m.name or not m.isfile() or is_forbidden_name(m.name):
                raise AssertionError(f"Forbidden archive entry in linux tar: {m.name}")
            expected_mode = 0o755 if m.name == "zalo-go" else 0o644
            if m.mode != expected_mode:
                raise AssertionError(f"Unexpected mode for {m.name}: {oct(m.mode)} != {oct(expected_mode)}")
            extracted = t.extractfile(m)
            assert extracted is not None
            payload = extracted.read()
            if payload != (linux_dir / m.name).read_bytes():
                raise AssertionError(f"Byte mismatch in linux tar for {m.name}")
            if m.name == "zalo-go":
                verify_elf64_amd64(payload, "zalo-go-linux-amd64.tar.gz:zalo-go")


def verify_checksums(dist: Path, archives: tuple[Path, Path]) -> None:
    sums_path = dist / "SHA256SUMS.txt"
    if not sums_path.is_file():
        raise AssertionError(f"Missing {sums_path}")
    lines = [line for line in sums_path.read_text(encoding="ascii").splitlines() if line.strip()]
    expected = {}
    for archive in archives:
        expected[archive.name] = sha256_file(archive)
    if len(lines) != len(expected):
        raise AssertionError(f"Unexpected SHA256SUMS.txt entry count: {len(lines)}")
    parsed = {}
    for line in lines:
        parts = line.split("  ")
        if len(parts) != 2:
            raise AssertionError(f"Malformed SHA256SUMS.txt line: {line!r}")
        digest, name = parts
        parsed[name] = digest.lower()
    if parsed != expected:
        raise AssertionError(f"SHA256SUMS.txt mismatch: {parsed} != {expected}")


def package_and_verify(dist: Path, tools_dir: Path, verify_only: bool) -> None:
    win_dir = dist / "windows"
    linux_dir = dist / "linux"
    verify_staging_dir(win_dir, WIN_FILES, "dist/windows")
    verify_staging_dir(linux_dir, LINUX_FILES, "dist/linux")
    verify_pe64_amd64((win_dir / "ZaloGo.exe").read_bytes(), str(win_dir / "ZaloGo.exe"))
    verify_elf64_amd64((linux_dir / "zalo-go").read_bytes(), str(linux_dir / "zalo-go"))
    if sha256_file(win_dir / "SDL2.dll") != SDL2_DLL_SHA256:
        raise AssertionError("Staged dist/windows/SDL2.dll SHA-256 mismatch")
    verify_launchers(dist, tools_dir)
    verify_build_json(dist)

    windows_zip = dist / "zalo-go-windows-amd64.zip"
    linux_tar = dist / "zalo-go-linux-amd64.tar.gz"
    if not verify_only:
        with zipfile.ZipFile(windows_zip, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as z:
            for name in WIN_FILES:
                z.write(win_dir / name, name)
        with tarfile.open(linux_tar, "w:gz", compresslevel=6) as t:
            for name in LINUX_FILES:
                f = linux_dir / name
                info = tarfile.TarInfo(name)
                info.mode = 0o755 if name == "zalo-go" else 0o644
                info.size = f.stat().st_size
                with f.open("rb") as stream:
                    t.addfile(info, stream)

    verify_windows_zip(windows_zip, win_dir)
    verify_linux_tar(linux_tar, linux_dir)

    if not verify_only:
        with (dist / "SHA256SUMS.txt").open("w", encoding="ascii", newline="\n") as fp:
            for f in (windows_zip, linux_tar):
                digest = sha256_file(f)
                fp.write(f"{digest}  {f.name}\n")
                print(f.name, f.stat().st_size, digest)
    verify_checksums(dist, (windows_zip, linux_tar))


def main() -> None:
    parser = argparse.ArgumentParser(description="Package and verify Zalo Go release archives.")
    parser.add_argument("--dist", type=Path, default=ROOT / "dist", help="dist directory path")
    parser.add_argument("--tools", type=Path, default=ROOT / "tools", help="tools directory path")
    parser.add_argument("--verify-only", action="store_true", help="verify existing archives and metadata without writing")
    args = parser.parse_args()
    package_and_verify(args.dist.resolve(), args.tools.resolve(), args.verify_only)


if __name__ == "__main__":
    main()
