#!/usr/bin/env python3
"""Rebuilds assets/fonts: JetBrains Mono Nerd Font cut down to its text and
the icons icons.go uses.

The Nerd Font patch adds about 10,000 icons to every weight (2.5 MB each);
the app uses a dozen. This keeps every character JetBrains Mono itself has
(Latin, Greek, Cyrillic, symbols, box drawing, its ligatures and features)
and only those icons. Scripts the font never had (CJK, Arabic, emoji…) are
drawn by the system's fonts as before.

Needs fontTools (pip install fonttools). Run from the repository root after
adding an icon to icons.go:

    python3 scripts/subset-fonts.py
"""

import hashlib
import io
import re
import sys
import tarfile
import urllib.request
from pathlib import Path

from fontTools import subset
from fontTools.ttLib import TTFont

VERSION = "v3.5.1"
URL = f"https://github.com/ryanoasis/nerd-fonts/releases/download/{VERSION}/JetBrainsMono.tar.xz"
SHA256 = "04d5e8f903693f9dd13e16f867e994834e681eb3c72c0d337a770dcda09010cf"
WEIGHTS = ["Regular", "Medium", "Bold"]

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "assets" / "fonts"


def icon_codepoints():
    src = (ROOT / "icons.go").read_text()
    cps = {int(h, 16) for h in re.findall(r"\\U([0-9A-Fa-f]{8})", src)}
    cps |= {int(h, 16) for h in re.findall(r"\\u([0-9A-Fa-f]{4})", src)}
    if not cps:
        sys.exit("no icons found in icons.go")
    return cps


def is_nerd_icon(cp):
    # Nerd Fonts put their icons in the Private Use Areas.
    return 0xE000 <= cp <= 0xF8FF or cp >= 0xF0000


def main():
    print(f"downloading {URL}")
    data = urllib.request.urlopen(URL).read()
    got = hashlib.sha256(data).hexdigest()
    if got != SHA256:
        sys.exit(f"checksum mismatch: {got}")
    icons = icon_codepoints()
    OUT.mkdir(parents=True, exist_ok=True)
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:xz") as tar:
        for w in WEIGHTS:
            name = f"JetBrainsMonoNerdFont-{w}.ttf"
            font = TTFont(io.BytesIO(tar.extractfile(name).read()))
            cmap = font.getBestCmap()
            keep = {cp for cp in cmap if not is_nerd_icon(cp)} | icons
            missing = icons - set(cmap)
            if missing:
                sys.exit(f"{name} lacks icons: {sorted(hex(c) for c in missing)}")
            opts = subset.Options()
            opts.layout_features = ["*"]  # ligatures, alternates, tabular digits
            opts.name_IDs = ["*"]
            opts.name_languages = ["*"]
            opts.notdef_outline = True
            opts.glyph_names = False
            s = subset.Subsetter(opts)
            s.populate(unicodes=keep)
            s.subset(font)
            path = OUT / name
            font.save(path)
            print(f"{path.relative_to(ROOT)}: {path.stat().st_size // 1024} KB, {len(keep)} characters")
        lic = tar.extractfile("OFL.txt")
        if lic:
            (OUT / "OFL.txt").write_bytes(lic.read())


if __name__ == "__main__":
    main()
