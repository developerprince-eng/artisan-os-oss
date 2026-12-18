#!/usr/bin/env bash
# Give the installer ISO's boot menu the Artisan theme and name. image-builder
# has no option for either, so this edits the finished ISO: the theme goes to
# /boot/grub2/themes/artisan on the ISO 9660 tree, where both boot loaders read
# it, and the three menus are changed: /boot/grub2/grub.cfg (BIOS),
# /EFI/BOOT/grub.cfg and the one in the EFI boot image (/images/efiboot.img,
# also the ISO's appended EFI partition). The boot records are replayed from
# the original and the media check sum is implanted again.
# Runs in the installer environment image (xorriso, isomd5sum; mtools is added).
# Usage: theme-iso.sh ISO OS_VERSION THEME_DIR
set -euo pipefail
die() { echo "error: $*" >&2; exit 1; }
[[ $# == 3 ]] || die "usage: $0 ISO OS_VERSION THEME_DIR"
iso="$1" version="$2" theme="$3"
[[ -f "$iso" && -f "$theme/theme.txt" ]] || die "no $iso or no theme in $theme"
command -v mcopy >/dev/null || dnf -y -q --setopt=install_weak_deps=False install mtools >/dev/null
for t in xorriso mcopy mtype implantisomd5 checkisomd5; do command -v "$t" >/dev/null || die "$t is required"; done

work="$(mktemp -d "$(dirname "$iso")/.theme-iso.XXXXXX")"
trap 'rm -rf "$work"' EXIT
xorriso -osirrox on -indev "$iso" \
  -extract /boot/grub2/grub.cfg "$work/bios.cfg" \
  -extract /EFI/BOOT/grub.cfg "$work/efi.cfg" \
  -extract /images/efiboot.img "$work/efiboot.img" 2>/dev/null
chmod u+w "$work"/*
mtype -i "$work/efiboot.img" ::/EFI/BOOT/grub.cfg >"$work/efiboot.cfg"

# Turned on right after the menu finds the ISO (search --set=root), so the
# paths are on the ISO. Without a display GRUB keeps the text menu.
cat >"$work/snippet.cfg" <<'CFG'

# Artisan OS boot menu theme (scripts/theme-iso.sh).
if [ -f /boot/grub2/themes/artisan/theme.txt ]; then
  insmod all_video
  insmod gfxterm
  insmod png
  set gfxmode=auto
  loadfont /boot/grub2/themes/artisan/dejavu_sans_13.pf2
  loadfont /boot/grub2/themes/artisan/dejavu_sans_18.pf2
  loadfont /boot/grub2/themes/artisan/dejavu_sans_bold_18.pf2
  loadfont /boot/grub2/themes/artisan/dejavu_sans_mono_16.pf2
  if terminal_output gfxterm; then
    insmod gfxmenu
    set theme=/boot/grub2/themes/artisan/theme.txt
    export theme
  fi
fi
CFG

brand() { # brand CFG: theme on, entries named Artisan OS
  local cfg="$1"
  [[ "$(grep -c '^search --no-floppy --set=root -l ' "$cfg")" == 1 ]] || die "$cfg: no single 'search --set=root' line to put the theme after"
  awk -v snippet="$work/snippet.cfg" '
    { print }
    /^search --no-floppy --set=root -l / { while ((getline line < snippet) > 0) print line }
  ' "$cfg" >"$cfg.new"
  sed -E -i "/^[[:space:]]*(menuentry|submenu) /{s/a Rocky Linux system/an Artisan OS system/g; s/Rocky Linux [0-9][0-9.]*/Artisan OS $version/g}" "$cfg.new"
  grep -q "^menuentry 'Install Artisan OS $version'" "$cfg.new" || die "$cfg: no 'Install' entry to rename"
  mv "$cfg.new" "$cfg"
}
for cfg in bios efi efiboot; do brand "$work/$cfg.cfg"; done
mcopy -o -i "$work/efiboot.img" "$work/efiboot.cfg" ::/EFI/BOOT/grub.cfg

# The EFI boot image is both a file and the appended partition 2: replace both.
xorriso -report_about WARNING -indev "$iso" -outdev "$work/new.iso" -boot_image any replay \
  -append_partition 2 0xef "$work/efiboot.img" \
  -map "$theme" /boot/grub2/themes/artisan \
  -map "$work/bios.cfg" /boot/grub2/grub.cfg \
  -map "$work/efi.cfg" /EFI/BOOT/grub.cfg \
  -map "$work/efiboot.img" /images/efiboot.img
implantisomd5 --force "$work/new.iso" >/dev/null
checkisomd5 "$work/new.iso" >/dev/null || die "the themed ISO fails its media check"
mv "$work/new.iso" "$iso"
echo "themed the boot menu of $iso"
