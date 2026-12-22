"""Import optional resources from a permitted local pc-dist. Never run upstream JS."""
from pathlib import Path
import hashlib
import shutil
import re
import subprocess
import sys

root = Path(__file__).resolve().parents[1]
pc = Path(sys.argv[1]).resolve(strict=True)
if not (pc / 'fonts').is_dir() or not (pc / 'assets').is_dir():
    raise SystemExit('Expected the extracted pc-dist directory')
assets = root / 'assets'
def copy_one(folder, name, dest):
    matches = list((pc / folder).glob(name.stem + '.*' + name.suffix))
    if len(matches) != 1:
        print('Skip missing or ambiguous resource:', name)
        return
    src = matches[0].resolve(strict=True)
    if not src.is_relative_to(pc) or not src.is_file():
        raise SystemExit('Unexpected input path')
    if name.suffix == '.wasm':
        digest = hashlib.sha256(src.read_bytes()).hexdigest()
        if digest not in {
            '3a868037a32739a4fcb3c22425150745613006f9dbc561f30fd705effaed55fa',  # 26.10.20
            '398a2016ede72d1e604a6ac13bc7c62f2c44a43f0c1d7b996e968427380fc739',  # 26.12.10
        }:
            raise SystemExit('Unknown WASM version, refusing to embed it')
    if dest.is_symlink() or not dest.resolve().is_relative_to(assets.resolve()):
        raise SystemExit('Unexpected destination')
    dest.parent.mkdir(parents=True,exist_ok=True)
    shutil.copyfile(src,dest)

names = re.findall(r'"(assets/(?:pc/)?[\w.-]+\.(?:png|svg))"',(root/'style_gen.go').read_text('utf8'))
for rel in sorted(set(names)):
    copy_one('assets',Path(rel),root/rel)
for name in ('zalo-font','zalo-pc-screencap','Zalo-Segoe-UI','Zalo-Segoe-UI-Semibold','Zalo-Segoe-UI-Text','Zalo-Segoe-UI-Text-Semibold','Zalo-Segoe-UI-Bold','Zalo-Segoe-UI-Light','Zalo-Segoe-UI-Semilight'):
    target = assets / (name+'.ttf')
    copy_one('fonts',target,target)
if (pc/'emoji/emoji-rc.json').exists():
    subprocess.run([sys.executable,str(root/'tools/emoji.py'),str(pc)],check=True)
copy_one('libs',Path('libzproto_wasm_bg.wasm'),assets/'wasm/libzproto_wasm_bg.wasm')
print('Local import finished. Rebuild for personal testing. Do not distribute the embedded resources.')
