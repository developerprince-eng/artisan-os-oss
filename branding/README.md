# Branding

The Artisan logo kit's vector masters are in [`logo/`](logo/), with the kit's
own notes in [`logo/KIT-README.md`](logo/KIT-README.md): navy `#203072`, teal
`#69CCCC`. Everything the OS installs is rendered from them by
[`render.sh`](render.sh) into `rootfs/` and committed, so builds need no
graphics tools. Run it again after the logo changes; it says how.

What the image gets (all from the `artisan-os` RPM, except os-release):

| What | Where |
| --- | --- |
| Logo masters (SVG) | `/usr/share/artisan/logo/` |
| Icon `artisan-os` (the mark), 64 to 512 px and SVG | `/usr/share/icons/hicolor/*/apps/`, `/usr/share/pixmaps/artisan-os.png` |
| os-release | `PRETTY_NAME="Artisan OS <version> (Rocky Linux <version>)"`, `LOGO="artisan-os"`, `ANSI_COLOR="0;36"`; `ID` and `VERSION_ID` stay Rocky's. Set in the `Containerfile`. |
| Boot menu theme | `/usr/share/artisan/grub-theme/`: the logo on navy, the selected entry in teal, DejaVu fonts |

## Boot menu

![The boot menu of an installed machine, in a VM at 800x600](boot-menu.png)

GRUB cannot read the image's `/usr`, so the theme reaches the boot partition in
two pieces:

* `05_artisan-theme.cfg` is a bootupd drop-in
  (`/usr/lib/bootupd/grub2-static/configs.d/`). bootupd writes it into
  `/boot/grub2/grub.cfg` when the machine is installed, from the QCOW2 or the
  ISO alike. It turns the theme on when the theme is on `/boot`.
* `artisan-boot-theme.service` copies the theme to `/boot/grub2/themes/artisan`
  on every boot where the image's copy differs, so a release that changes the
  theme takes effect from the boot after it is activated.

So the first boot of a new machine shows the plain text menu; every later boot
shows the theme. The menu stays text when there is no display (GRUB then logs
"no suitable video mode found" once on the serial console) and when a platform
`console.cfg` chooses the terminals, as serial-console setups do.

Machines installed before this change keep their `grub.cfg`: bootupd does not
rewrite it on updates. They get the theme on `/boot` but do not use it until
reinstalled.

## Installer ISO

image-builder writes the ISO's boot menus and has no option to theme or name
them, so `make installer` edits the finished ISO with
[`scripts/theme-iso.sh`](../scripts/theme-iso.sh), run in the installer
environment image (xorriso, isomd5sum, mtools). It puts the same theme on the
ISO at `/boot/grub2/themes/artisan`, turns it on in all three menus (BIOS
`/boot/grub2/grub.cfg`, UEFI `/EFI/BOOT/grub.cfg`, and the copy inside the EFI
boot image, which is also the ISO's EFI partition), renames the entries
"Install Artisan OS <version>", replays the original boot records and implants
the media check sum again, so "Test this media" still passes. It stops the
build if image-builder's menu no longer looks as expected.

![The installer ISO's boot menu](installer-menu.png)
