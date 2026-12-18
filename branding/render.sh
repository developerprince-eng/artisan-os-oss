#!/usr/bin/env bash
# Render the installed branding files from the vector masters in branding/logo.
# The output is committed, so builds need none of these tools. Run it again
# after the logo changes, in a throwaway Fedora container:
#
#   podman run --rm -v "$PWD:/src:z" -w /src registry.fedoraproject.org/fedora:43 \
#     bash -c 'dnf -yq install librsvg2-tools grub2-tools-extra dejavu-sans-fonts dejavu-sans-mono-fonts python3-pillow && bash branding/render.sh'
set -euo pipefail
cd "$(dirname "$0")/.."
logo=branding/logo
icons=rootfs/usr/share/icons/hicolor
theme=rootfs/usr/share/artisan/grub-theme

# Icons. os-release names "artisan-os" as the LOGO, an icon theme name.
for s in 64 128 256 512; do
  mkdir -p "$icons/${s}x$s/apps"
  rsvg-convert -w "$s" -h "$s" -o "$icons/${s}x$s/apps/artisan-os.png" "$logo/artisan-mark.svg"
done
install -Dm0644 "$logo/artisan-mark.svg" "$icons/scalable/apps/artisan-os.svg"
install -Dm0644 "$icons/256x256/apps/artisan-os.png" rootfs/usr/share/pixmaps/artisan-os.png
mkdir -p rootfs/usr/share/artisan/logo
cp "$logo"/artisan-*.svg rootfs/usr/share/artisan/logo/

# Boot menu theme. The logo's grid square is 36 units in the horizontal SVG:
# draw it at 20 px so every square lands on whole pixels.
mkdir -p "$theme"
rsvg-convert -z "$(python3 -c 'print(20/36)')" -o "$theme/logo.png" "$logo/artisan-logo-horizontal-on-dark.svg"

# Highlight of the selected entry: a teal box, as nine pieces GRUB stretches.
python3 - "$theme" <<'PY'
import sys
from PIL import Image
out, teal = sys.argv[1], (0x69, 0xCC, 0xCC, 255)
sizes = {"c": (8, 8), "n": (8, 4), "s": (8, 4), "e": (4, 8), "w": (4, 8),
         "ne": (4, 4), "nw": (4, 4), "se": (4, 4), "sw": (4, 4)}
for part, size in sizes.items():
    Image.new("RGBA", size, teal).save(f"{out}/select_{part}.png", optimize=True)
PY

# Fonts: ASCII, Latin-1, arrows and box drawing (the entry editor's frame).
ranges=0x20-0x7E,0xA0-0xFF,0x2190-0x21FF,0x2500-0x257F
sans=/usr/share/fonts/dejavu-sans-fonts
mono=/usr/share/fonts/dejavu-sans-mono-fonts
grub2-mkfont -r "$ranges" -s 18 -o "$theme/dejavu_sans_18.pf2" "$sans/DejaVuSans.ttf"
grub2-mkfont -r "$ranges" -s 18 -o "$theme/dejavu_sans_bold_18.pf2" "$sans/DejaVuSans-Bold.ttf"
grub2-mkfont -r "$ranges" -s 13 -o "$theme/dejavu_sans_13.pf2" "$sans/DejaVuSans.ttf"
grub2-mkfont -r "$ranges" -s 16 -o "$theme/dejavu_sans_mono_16.pf2" "$mono/DejaVuSansMono.ttf"
# theme.txt refers to the fonts by these names.
python3 - "$theme"/*.pf2 <<'PY'
import struct, sys
for path in sys.argv[1:]:
    data = open(path, "rb").read()
    i = data.index(b"NAME")
    (n,) = struct.unpack(">I", data[i + 4:i + 8])
    print(path.rsplit("/", 1)[1], "=", data[i + 8:i + 8 + n].rstrip(b"\0").decode())
PY
