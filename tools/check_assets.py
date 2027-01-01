"""Check local Zalo PC assets, fonts, SVGs/PNGs, style_gen.go, and packed emoji table without running JS."""
from pathlib import Path
import gzip
import hashlib
import json
import re
import struct
import sys

from PIL import Image

root = Path(__file__).resolve().parents[1]
pc = Path(sys.argv[1]).resolve(strict=True) if len(sys.argv) > 1 else root.parent / "app/resources/upstream-ui/pc-dist"
assets = root / "internal/resources/assets"

EXPECTED_FONTS = {
    "zalo-font.ttf",
    "Zalo-Segoe-UI.ttf",
    "Zalo-Segoe-UI-Semibold.ttf",
    "Zalo-Segoe-UI-Text.ttf",
    "Zalo-Segoe-UI-Text-Semibold.ttf",
    "Zalo-Segoe-UI-Bold.ttf",
    "Zalo-Segoe-UI-Light.ttf",
    "Zalo-Segoe-UI-Semilight.ttf",
    "zalo-pc-screencap.ttf",
}

EXPECTED_NOTI_MP3 = (
    20094,
    "70c2d7f28dacfb07ef2e9ed95bd4efd0aabc3b66e305749cebd758fcfa4ba0cc",
)

# Active call MP3 payloads in upstream-ui/plugins/capture/ZaloCall.exe Qt QRC:
# filename -> (qrc_offset, byte_length, sha256)
EXPECTED_CALL_MP3S = {
    "zalo_ringtone.mp3": (0xF28AD8, 46437, "e558dc216016a8d38e7391b80e9d71a4d56dd4ed1e8c4e20618721df7705cd1b"),
    "zalo_ringback.mp3": (0xF34041, 15669, "3525e4596104aabd78b63336591c7f3dd08c34167b8c11acff161bf1aafece46"),
    "connecting.mp3": (0xF46C0D, 111874, "365191245c2f3bf2b559b0efb2bfe5fab3f874c4f3867abdaf937d8b7196bbc7"),
    "busy.mp3": (0xF0BD11, 111900, "db4c15fc94c06d782fe31c8f260cb8dd3c80b4a2811f408599b444416d954919"),
    "disconnect.mp3": (0xF37D7A, 50384, "71adbd70b4e6ad2c98710711b91ba28a04ed4768c36d078e0eef6a38a2d4001a"),
    "endcall.mp3": (0xF27231, 6307, "8fdc9afdc5063f1c0002433aa65b6a82deaa0708252141de4012fb0385c5beaf"),
}


def check_sounds():
    if (assets / "noti.wav").exists():
        raise ValueError("Synthetic assets/noti.wav must not exist; use real assets/sounds/noti.mp3")
    sounds_dir = assets / "sounds"
    if not sounds_dir.is_dir():
        raise ValueError("Missing assets/sounds/ directory")
    found = {p.name for p in sounds_dir.iterdir() if p.is_file()}
    expected = {"noti.mp3", *EXPECTED_CALL_MP3S.keys()}
    if found != expected:
        raise ValueError(f"Bundled sounds mismatch: expected {sorted(expected)}, got {sorted(found)}")

    noti_path = sounds_dir / "noti.mp3"
    noti_bytes = noti_path.read_bytes()
    noti_sha = hashlib.sha256(noti_bytes).hexdigest()
    exp_len, exp_sha = EXPECTED_NOTI_MP3
    if len(noti_bytes) != exp_len or noti_sha != exp_sha:
        raise ValueError(
            f"assets/sounds/noti.mp3 mismatch: got {len(noti_bytes)} B {noti_sha}, "
            f"expected {exp_len} B {exp_sha}"
        )
    print(f"assets/sounds/noti.mp3  {noti_sha}  stc-chat.zdn.vn/sound/noti.mp3 ({len(noti_bytes)} B)")

    zalo_call_exe = pc.parent / "plugins/capture/ZaloCall.exe"
    call_bin = zalo_call_exe.read_bytes() if zalo_call_exe.is_file() else None
    for name, (offset, length, want_sha) in sorted(EXPECTED_CALL_MP3S.items()):
        p = sounds_dir / name
        data = p.read_bytes()
        got_sha = hashlib.sha256(data).hexdigest()
        if len(data) != length or got_sha != want_sha:
            raise ValueError(
                f"assets/sounds/{name} mismatch: got {len(data)} B {got_sha}, "
                f"expected {length} B {want_sha}"
            )
        if call_bin is not None:
            qrc_len = struct.unpack_from(">I", call_bin, offset - 4)[0]
            qrc_slice = call_bin[offset:offset + length]
            if qrc_len != length or qrc_slice != data:
                raise ValueError(f"assets/sounds/{name} differs from ZaloCall.exe QRC at 0x{offset:x}")
        src_note = f"ZaloCall.exe QRC @0x{offset:x}" if call_bin is not None else "sha256 verified"
        print(f"assets/sounds/{name}  {got_sha}  {src_note} ({len(data)} B)")
    print(f"assets/sounds/  all {len(expected)} real Zalo PC MP3 assets verified")


def exact(target, originals):
    content = target.read_bytes()
    match = next((src for src in originals if src.read_bytes() == content), None)
    if match is None:
        raise ValueError(f"No identical original for {target.relative_to(root)}")
    print(f"{target.relative_to(root)}  {hashlib.sha256(content).hexdigest()}  {match.relative_to(pc)}")


def check_style_gen():
    sg = (root / "internal/desktop/style_gen.go").read_text(encoding="utf-8")
    header = sg.splitlines()[0]
    refs = re.findall(r"(?:compact-app-pc|login-startup)\.[0-9a-f]+\.(?:css|js)", header)
    if len(refs) < 3:
        raise ValueError(f"style_gen.go missing bundle header references: {header}")
    for ref in refs:
        if not (pc / ref).is_file():
            raise ValueError(f"style_gen.go references missing pc-dist file: {ref}")
    icon_count = len(re.findall(r'^\t"[^"]+":\s+0x[0-9a-f]+,$', sg, re.MULTILINE))
    if icon_count < 1049:
        raise ValueError(f"style_gen.go icon count unexpectedly low: {icon_count}")
    asset_entries = re.findall(r'^\t"([^"]+)":\s+"(assets/[^"]+)",$', sg, re.MULTILINE)
    if not asset_entries:
        raise ValueError("style_gen.go missing pcAssets manifest")
    for name, rel in asset_entries:
        p = assets.parent / rel
        if not p.is_file():
            raise ValueError(f"pcAssets[{name!r}] points to missing file {rel}")
    print(f"style_gen.go  header verified ({len(refs)} bundles), {icon_count} icons, {len(asset_entries)} asset manifest entries")


def check():
    exact(assets / "logo-new.svg", (pc / "assets").glob("logo-new.*.svg"))
    exact(root / "tools/app.ico", [pc / "favicon.ico"])
    with Image.open(pc / "favicon.ico") as ico, Image.open(assets / "app.png") as app:
        rgba = ico.ico.getimage(app.size).convert("RGBA")
        if app.size != (256, 256) or app.convert("RGBA").tobytes() != rgba.tobytes():
            raise ValueError("Window icon differs from favicon")
        print("app.png  256x256 pixels RGBA identical to favicon.ico")

    fonts = sorted(assets.glob("*.ttf"))
    found_fonts = {f.name for f in fonts}
    if found_fonts != EXPECTED_FONTS:
        raise ValueError(f"Bundled fonts mismatch: expected {sorted(EXPECTED_FONTS)}, got {sorted(found_fonts)}")
    for font in fonts:
        exact(font, (pc / "fonts").glob(font.stem + ".*.ttf"))

    pc_dir = assets / "pc"
    pc_assets = sorted(p for p in pc_dir.iterdir() if p.is_file()) if pc_dir.is_dir() else []
    if len(pc_assets) < 50:
        raise ValueError(f"Expected >=50 official pc-dist assets in assets/pc/, found {len(pc_assets)}")
    for asset in pc_assets:
        exact(asset, (pc / "assets").glob(asset.stem + ".*" + asset.suffix))
    print(f"assets/pc/  {len(pc_assets)} official SVGs/PNGs verified byte-identical")

    packed = (assets / "emoji.pack").read_bytes()
    size = struct.unpack_from("<I", packed)[0]
    index = json.loads(packed[4:4 + size])
    payload_end = len(packed)
    meta = None
    if len(packed) >= 4 + size + 8 and packed[-4:] == b"ZEM1":
        meta_len = struct.unpack_from("<I", packed, len(packed) - 8)[0]
        meta_start = len(packed) - 8 - meta_len
        if meta_start < 4 + size:
            raise ValueError("Invalid ZEM1 trailer offset in emoji.pack")
        meta = json.loads(gzip.decompress(packed[meta_start:len(packed) - 8]).decode("utf-8"))
        payload_end = meta_start
    payload = memoryview(packed)[4 + size:payload_end]
    source = pc / "emoji"
    codes = json.loads((source / "emoji-rc.json").read_text(encoding="utf-8"))
    expected = {
        k for k in codes
        if not (len(k) > 2 and k.startswith(":") and k.endswith(":") and k.isascii())
    }
    if set(index) != expected:
        raise ValueError("Emoji code list differs")
    seen = set()
    for name in sorted(index):
        col, row = map(int, codes[name].split())
        begin, length = index[name]
        entry = (col, row, begin, length)
        if entry in seen:
            continue
        seen.add(entry)
        original = source / f"emoji-32/row-{row}-column-{col}.png"
        if begin < 0 or length <= 0 or begin + length > len(payload) or payload[begin:begin + length] != original.read_bytes():
            raise ValueError(f"Emoji mismatch at {col}, {row}")
    if meta is None:
        raise ValueError("Missing ZEM1 metadata trailer in emoji.pack")
    order = meta.get("order") or []
    sections = meta.get("sections") or []
    if len(order) < 1300 or len(sections) != 9 or sections[1] != 86:
        raise ValueError(f"Invalid ZEM1 metadata: order={len(order)} sections={sections}")
    print(f"emoji.pack  {len(index)} codes, {len(seen)} original 32x32 PNGs, {len(order)} curated ({sections[1]} Zalo) verified")

    check_sounds()
    check_style_gen()


if __name__ == "__main__":
    check()
