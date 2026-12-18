#!/usr/bin/env bash
# Boots the published disk images in disposable QEMU guests:
#   qcow2  starts with cloud-init user data, as on a hypervisor
#   iso    booted and left alone, it waits for an answer and leaves the disk as
#          it was; then it installs with a kickstart that gives the answers, and
#          the installed machine starts
#
# Needs KVM, qemu-system-x86_64, OVMF, genisoimage, jq, ssh. Run as root after
# make qcow2 installer:
#   bash tests/kvm/disk-images.sh
set -uo pipefail
# shellcheck source=../../scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../../scripts/lib.sh"
set +e
LAB="${LAB:-/var/tmp/artisan-disk-test}"
OVMF="${OVMF:-/usr/share/edk2/ovmf}"
PORT="${PORT:-2330}"
WAIT="${WAIT:-3600}"         # for a boot or an installation
IDLE="${IDLE:-300}"          # how long the ISO is left alone
name="artisan-os-$OS_VERSION-$ARCH"
QCOW2="${QCOW2:-$OUT/qcow2/$name.qcow2}" ISO="${ISO:-$OUT/iso/$name.iso}"
target="${UPDATE_REF:-$RELEASE_REPOSITORY:$OS_VERSION}"
for t in qemu-system-x86_64 qemu-img genisoimage jq ssh-keygen; do require_tool "$t"; done
[[ -s "$QCOW2" && -s "$ISO" ]] || die "build the images first (make qcow2 installer)"

guest_pid() {
  local pid; pid="$(cat "$LAB/pid" 2>/dev/null)" || return 1
  [[ -r "/proc/$pid/cmdline" ]] && grep -qxF "$LAB/pid" < <(tr '\0' '\n' <"/proc/$pid/cmdline") && echo "$pid"
}
stop_guest() { local pid; pid="$(guest_pid)" || return 0; kill "$pid"; while kill -0 "$pid" 2>/dev/null; do sleep 1; done; }
stop_guest
if [[ -e "$LAB" ]]; then
  [[ -e "$LAB/.artisan-disk-test" ]] || die "$LAB exists and is not a test directory"
  rm -rf "$LAB"
fi
install -d -m 0700 "$LAB" && touch "$LAB/.artisan-disk-test"
trap stop_guest EXIT
ssh-keygen -q -t ed25519 -N '' -f "$LAB/key"

fails=0
note() { echo "$(date +%T) $*" | tee -a "$LAB/results.txt"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then note "PASS $1"; else note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-600)"; fails=$((fails+1)); fi
}
until_ok() { local end=$((SECONDS + $1)); shift; until "$@"; do (( SECONDS < end )) || return 1; sleep 5; done; }
q() {
  timeout 300 ssh -q -i "$LAB/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o ConnectTimeout=30 -p "$PORT" tester@127.0.0.1 "$@" </dev/null 2>&1
}
up() { [[ "$(q id -un)" == tester ]]; }
gone() { ! guest_pid >/dev/null; }
start() { # start NAME DISK [QEMU-ARGS...]
  local n="$1" disk="$2"; shift 2
  cp "$OVMF/OVMF_VARS.fd" "$LAB/$n.vars"
  qemu-system-x86_64 -name "$n" -enable-kvm -machine q35 -cpu host -m 4096 -smp 4 \
    -drive "if=pflash,format=raw,readonly=on,file=$OVMF/OVMF_CODE.fd" -drive "if=pflash,format=raw,file=$LAB/$n.vars" \
    -drive "file=$disk,if=virtio,format=qcow2,cache=unsafe" \
    -netdev "user,id=user,hostfwd=tcp:127.0.0.1:$PORT-:22" -device virtio-net-pci,netdev=user \
    -display none -vga std -serial "file:$LAB/$n.console" -monitor "unix:$LAB/monitor,server,nowait" \
    -daemonize -pidfile "$LAB/pid" "$@"
}
check_system() { # check_system NAME: what must hold on any installed machine
  until_ok "$WAIT" up || { note "FAIL $1 starts (console: $LAB)"; fails=$((fails+1)); return; }
  note "PASS $1 starts"
  q 'sudo systemctl is-system-running --wait' >/dev/null
  check "$1 runs Artisan OS" "$(q '. /usr/lib/os-release; echo "$ID $VERSION_ID"; rpm -q artisan-os artisan-hive artisan-etcd | xargs')" 'artisan-os-[0-9.]+-.* artisan-hive-.* artisan-etcd-'
  check "$1 follows $target" "$(q 'sudo bootc status --json | jq -r .status.booted.image.image.image')" "^$target\$"
  check "$1 waits for an operator" "$(q 'sudo journalctl -b -u artisan-bootstrap --no-pager')" 'artisan-bootstrap create-cluster'
  check "$1 has an ext4 root" "$(q 'findmnt -no FSTYPE /sysroot')" '^ext4$'
  check "$1 enforces SELinux" "$(q getenforce)" '^Enforcing$'
  check "$1 has the Artisan boot menu" "$(q '. /usr/lib/os-release; echo "$LOGO" $(sudo grep -c "BEGIN 05_artisan-theme.cfg" /boot/grub2/grub.cfg) $(sudo ls /boot/grub2/themes/artisan/theme.txt)')" '^artisan-os 1 /boot/grub2/themes/artisan/theme.txt$'
  check "$1 has no failed units" "$(q 'systemctl --failed --no-legend --plain | wc -l; systemctl --failed --no-legend --plain')" '^0$'
}

# ── QCOW2 ────────────────────────────────────────────────────────────────────
mkdir "$LAB/seed"
printf 'instance-id: disk-1\nlocal-hostname: disk-1\n' >"$LAB/seed/meta-data"
cat >"$LAB/seed/user-data" <<UD
#cloud-config
users:
  - name: tester
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    ssh_authorized_keys: ["$(cat "$LAB/key.pub")"]
UD
genisoimage -quiet -output "$LAB/seed.iso" -volid cidata -joliet -rock "$LAB/seed"
qemu-img create -q -f qcow2 -F qcow2 -b "$(realpath "$QCOW2")" "$LAB/qcow2.qcow2" 40G
start qcow2 "$LAB/qcow2.qcow2" -drive "file=$LAB/seed.iso,if=virtio,format=raw,readonly=on"
check_system "the qcow2"
check "its root grows with the disk" "$(q "df -BG --output=size /sysroot | tail -n 1")" '^ *3[0-9]G$'
stop_guest

# ── ISO, left alone ──────────────────────────────────────────────────────────
cdrom=(-drive "file=$ISO,media=cdrom,format=raw,readonly=on")
qemu-img create -q -f qcow2 "$LAB/idle.qcow2" 40G
start idle "$LAB/idle.qcow2" "${cdrom[@]}" -boot d
sleep "$IDLE"
echo "screendump $LAB/idle.ppm" | timeout 5 nc -U "$LAB/monitor" >/dev/null 2>&1
check "the ISO waits for answers" "$(gone && echo ended || echo waiting)" '^waiting$'
stop_guest
# An untouched disk has no data clusters at all.
check "and leaves the disk alone" "$(qemu-img map --output=json "$LAB/idle.qcow2" | jq '[.[] | select(.data)] | length')" '^0$'

# ── ISO, with answers ────────────────────────────────────────────────────────
mkdir "$LAB/ks"
# Read, not mounted: a container may not see a loop device made after it started.
iso_file() { isoinfo -R -i "$ISO" -x "$1"; }
for f in vmlinuz initrd.img; do iso_file "/images/pxeboot/$f" >"$LAB/$f"; done
label="$(grep -om1 'inst.stage2=[^ ]*' < <(iso_file /EFI/BOOT/grub.cfg))"
[[ -s "$LAB/vmlinuz" && -s "$LAB/initrd.img" && -n "$label" ]] || { echo "cannot read the installer's kernel from $ISO" >&2; exit 1; }
check "the ISO's boot menu is Artisan's" "$({ for c in /boot/grub2/grub.cfg /EFI/BOOT/grub.cfg; do iso_file "$c" | grep -c -e '^menuentry .Install Artisan OS' -e '^ *set theme=/boot/grub2/themes/artisan/theme.txt'; done
  iso_file /boot/grub2/themes/artisan/theme.txt | grep -c desktop-color; } | xargs)" '^2 2 1$'
cat >"$LAB/ks/ks.cfg" <<KS
%include /run/install/repo/osbuild-base.ks
text
lang en_US.UTF-8
keyboard us
timezone UTC --utc
network --device=link --bootproto=dhcp --onboot=on --activate --hostname=disk-2
ignoredisk --only-use=vda
zerombr
clearpart --all --initlabel
autopart --nohome --type=plain
rootpw --lock
user --name=tester --groups=wheel
sshkey --username=tester "$(cat "$LAB/key.pub")"
poweroff
%post
echo 'tester ALL=(ALL) NOPASSWD:ALL' >/etc/sudoers.d/tester
%end
KS
genisoimage -quiet -output "$LAB/ks.iso" -volid ANSWERS -joliet -rock "$LAB/ks"
qemu-img create -q -f qcow2 "$LAB/iso.qcow2" 40G
start install "$LAB/iso.qcow2" "${cdrom[@]}" -drive "file=$LAB/ks.iso,media=cdrom,format=raw,readonly=on" \
  -kernel "$LAB/vmlinuz" -initrd "$LAB/initrd.img" -append "$label inst.ks=hd:LABEL=ANSWERS:/ks.cfg inst.text console=ttyS0"
until_ok "$WAIT" gone
check "the ISO installs" "$(tail -c 200000 "$LAB/install.console" | tr -d '\r')" 'Install finished'
stop_guest
start installed "$LAB/iso.qcow2"
check_system "the installed machine"
stop_guest

note "DONE failures=$fails"
(( fails == 0 ))
