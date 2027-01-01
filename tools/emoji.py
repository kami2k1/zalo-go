"""Pack native 32x32 Zalo PC emoji PNGs + canonical emoji-pos.json order + sg_emo.json keywords."""
from pathlib import Path
import gzip
import sys
import json
import struct

root = Path(__file__).resolve().parents[1]
source = Path(sys.argv[1]).resolve(strict=True) / "emoji" if len(sys.argv) > 1 else root.parent / "app/resources/upstream-ui/pc-dist/emoji"

rc_entries = json.loads((source / "emoji-rc.json").read_text(encoding="utf-8"))
pos_entries = json.loads((source / "emoji-pos.json").read_text(encoding="utf-8"))
data_entries = json.loads((source / "emoji-data.json").read_text(encoding="utf-8"))
sg_entries = json.loads((source / "sg_emo.json").read_text(encoding="utf-8"))

HIDDEN_KEYS = {":-|", ":+", ";8", "/-jj", "/-JJ"}

# Upstream Zalo PC canonical section start offsets in curated emoji-pos.json order
# (compact-app-pc.pretty.js:494000-494027):
#   0: Biểu cảm Zalo (86 emoticons), 86: People, 290: Nature, 437: Food,
#   504: Activity, 561: Travel, 676: Objects, 854: Symbols, 1124: Flags
SECTION_OFFSETS = [0, 86, 290, 437, 504, 561, 676, 854, 1124]


def is_colon_shortname(name: str) -> bool:
    return len(name) > 2 and name.startswith(":") and name.endswith(":") and name.isascii()


offsets = {}
keys = {}
payload = bytearray()

# Pack all non-shortname keys from emoji-rc.json:
# - All Unicode emojis (including flags, keycaps, multi-codepoint sequences)
# - All 145 Zalo native ASCII emoticons & aliases (all 86 canonical emoticons + uppercase aliases)
for name, pos in sorted(rc_entries.items()):
    if is_colon_shortname(name):
        continue
    col, row = map(int, pos.split())
    if pos not in offsets:
        png_path = source / f"emoji-32/row-{row}-column-{col}.png"
        data = png_path.read_bytes()
        offsets[pos] = [len(payload), len(data)]
        payload.extend(data)
    keys[name] = offsets[pos]

# Build canonical curated picker order (exact 1,381 items matching upstream emoji-pos.json).
curated_order = []
zalo_aliases = []
idx_counter = 0
for raw_key in pos_entries:
    idx_counter += 1
    if 87 <= idx_counter <= 145:
        if raw_key not in HIDDEN_KEYS and raw_key in keys:
            zalo_aliases.append(raw_key)
        continue
    if raw_key in HIDDEN_KEYS:
        continue
    canonical = data_entries.get(raw_key, raw_key)
    if canonical in keys:
        curated_order.append(canonical)
    if idx_counter >= 1440:
        break

# Build compact normalized search keyword map from upstream sg_emo.json (3,813 entries).
# Keep only emojis that resolve to our pack (or canonicalized via emoji-data).
sg_filtered = {}
for kw, ems in sg_entries.items():
    if not isinstance(ems, list):
        continue
    kept = []
    for em in ems:
        em = data_entries.get(em, em)
        if em in keys:
            kept.append(em)
        else:
            stripped = em.replace("\ufe0f", "")
            if stripped in keys:
                kept.append(stripped)
    if kept:
        sg_filtered[kw] = kept

meta = {
    "order": curated_order,
    "sections": SECTION_OFFSETS,
    "zaloAliases": zalo_aliases,
    "sg": sg_filtered,
}
meta_gz = gzip.compress(
    json.dumps(meta, ensure_ascii=False, separators=(",", ":")).encode("utf-8"),
    compresslevel=9,
)

index = json.dumps(keys, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
out_bytes = (
    struct.pack("<I", len(index))
    + index
    + bytes(payload)
    + meta_gz
    + struct.pack("<I4s", len(meta_gz), b"ZEM1")
)
(root / "internal/resources/assets/emoji.pack").write_bytes(out_bytes)
print(
    f"{len(keys)} codes, {len(offsets)} 32x32 PNGs, "
    f"{len(curated_order)} curated ({SECTION_OFFSETS[1]} Zalo), "
    f"{len(sg_filtered)} sg keywords, "
    f"total {len(out_bytes) / 1024:.1f} KiB (meta gz {len(meta_gz) / 1024:.1f} KiB)"
)
