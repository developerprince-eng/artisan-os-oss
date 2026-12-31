#!/usr/bin/env bash
# Experimental K5 boot test for the upstream kernel flavor (ADR 0008).
# Installs a digest-pinned upstream bootc image to a disposable raw disk with
# "bootc install to-disk --via-loopback", boots a copy of it in QEMU/KVM under
# UEFI (OVMF, Secure Boot off) and BIOS (SeaBIOS), and records guest checks and
# serial console logs. Lab evidence only: it never signs, publishes or promotes,
# and it refuses the Rocky flavor and the production release repository.
#
#   KERNEL_FLAVOR=upstream IMAGE=localhost/artisan/os-upstream@sha256:<digest> \
#     bash tests/kvm/kernel-boot.sh
#
# Optional: LAB (work directory, default /var/tmp/artisan-kernel-boot; must be
# on a Linux filesystem), FIRMWARE ("uefi bios", "uefi" or "bios"),
# CONTAINER_IMAGE (pulled by the guest for the Podman check, default
# docker.io/library/alpine:3.22), BOOT_WAIT (seconds, default 300),
# KERNEL_RELEASE (expected uname -r, default from manifests/kernel.env),
# KEEP_DISKS=1 (keep the disk images; by default disk.raw, disk.qcow2, the
# per-firmware overlays and the UEFI variables are deleted at the end, while
# logs, serial consoles, results and hashes stay), MIN_FREE_GB (free space
# required on the LAB filesystem before installing, default 30).
set -uo pipefail
# shellcheck source=../../scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../../scripts/lib.sh"
set +e

[[ "$KERNEL_FLAVOR" == upstream ]] || die "kernel-boot.sh is for KERNEL_FLAVOR=upstream only (got $KERNEL_FLAVOR)"
IMAGE="${IMAGE:-}"
[[ "$IMAGE" =~ ^[a-z0-9./_-]+@sha256:[0-9a-f]{64}$ ]] || die "IMAGE must be a digest-pinned reference (name@sha256:<64 hex>)"
expected_digest="sha256:${IMAGE##*@sha256:}"
LAB="${LAB:-/var/tmp/artisan-kernel-boot}"
FIRMWARE="${FIRMWARE:-uefi bios}"
CONTAINER_IMAGE="${CONTAINER_IMAGE:-docker.io/library/alpine:3.22}"
BOOT_WAIT="${BOOT_WAIT:-300}"
KERNEL_RELEASE="${KERNEL_RELEASE:-$EXPECTED_KERNEL_RELEASE}"
OVMF="${OVMF:-/usr/share/edk2/ovmf}"
DISK_SIZE="${DISK_SIZE:-20G}"
KEEP_DISKS="${KEEP_DISKS:-0}"
MIN_FREE_GB="${MIN_FREE_GB:-30}"
[[ "$KEEP_DISKS" == 0 || "$KEEP_DISKS" == 1 ]] || die "KEEP_DISKS must be 0 or 1 (got $KEEP_DISKS)"
[[ "$MIN_FREE_GB" =~ ^[0-9]+$ ]] || die "MIN_FREE_GB must be a whole number of GiB (got $MIN_FREE_GB)"
for fw in $FIRMWARE; do [[ "$fw" == uefi || "$fw" == bios ]] || die "unknown firmware: $fw"; done
# Fail early when the filesystem that will hold LAB has too little free space.
check_free_space() {
  local dir="$LAB" avail_kb
  while [[ ! -d "$dir" ]]; do dir="$(dirname "$dir")"; done
  avail_kb="$(df -Pk "$dir" | awk 'NR == 2 {print $4}')"
  [[ "$avail_kb" =~ ^[0-9]+$ ]] || die "cannot read free space for $dir"
  if (( avail_kb < MIN_FREE_GB * 1024 * 1024 )); then
    die "only $((avail_kb / 1024 / 1024)) GiB free on the filesystem of $dir; need at least $MIN_FREE_GB GiB (MIN_FREE_GB)"
  fi
}

check_free_space

for t in podman qemu-system-x86_64 qemu-img ssh ssh-keygen sha256sum jq; do require_tool "$t"; done
[[ "$(podman info --format '{{.Host.Security.Rootless}}')" == false ]] || die "disk installation needs rootful podman"
[[ -w /dev/kvm ]] || die "/dev/kvm is not writable"
[[ "$LAB" != /mnt/* ]] || die "LAB must be on a Linux filesystem, not $LAB"
actual="$(podman image inspect --format '{{.Digest}}' "$IMAGE" 2>/dev/null)"
[[ "$actual" == "$expected_digest" ]] || die "$IMAGE is not in local storage with that digest (found: ${actual:-none})"
flavor_label="$(podman image inspect --format '{{index .Labels "io.artisan.os.kernel-flavor"}}' "$IMAGE" 2>/dev/null)"
[[ "$flavor_label" == upstream ]] || die "$IMAGE is not labeled io.artisan.os.kernel-flavor=upstream (found: ${flavor_label:-none})"

guest_pid() { # guest_pid FW
  local pid; pid="$(cat "$LAB/$1.pid" 2>/dev/null)" || return 1
  [[ -r "/proc/$pid/cmdline" ]] && grep -q "artisan-kernel-boot-$1" < <(tr '\0' ' ' <"/proc/$pid/cmdline") && echo "$pid"
}
stop_guest() { # stop_guest FW
  local pid; pid="$(guest_pid "$1")" || return 0
  kill "$pid"; while kill -0 "$pid" 2>/dev/null; do sleep 1; done
}
stop_all() { local fw; for fw in uefi bios; do stop_guest "$fw"; done; }

# Disk images are large; remove them unless KEEP_DISKS=1. Only this test's own
# marked LAB directory is touched, and only its disk image files.
cleanup_disks() {
  [[ "$KEEP_DISKS" == 1 ]] && return 0
  [[ -e "$LAB/.artisan-kernel-boot" ]] || return 0
  local f
  for f in disk.raw disk.qcow2 uefi.qcow2 bios.qcow2 uefi.vars; do
    rm -f -- "$LAB/$f"
  done
  echo "$(date +%T) Removed disk images from $LAB (KEEP_DISKS=1 keeps them)" | tee -a "$LAB/results.txt"
}
finish() { stop_all; cleanup_disks; }


if [[ -e "$LAB" ]]; then
  [[ -e "$LAB/.artisan-kernel-boot" ]] || die "$LAB exists and is not a kernel boot test directory"
  stop_all
  rm -rf "$LAB"
fi
install -d -m 0700 "$LAB" && touch "$LAB/.artisan-kernel-boot"
trap finish EXIT
RESULTS="$LAB/results.txt"
fails=0
note() { echo "$(date +%T) $*" | tee -a "$RESULTS"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then note "PASS $1"; else note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-400)"; fails=$((fails + 1)); fi
}

# Throwaway lab-only key for root SSH into the disposable guest.
ssh-keygen -q -t ed25519 -N '' -C artisan-kernel-boot-throwaway -f "$LAB/key"
note "Installing $IMAGE to $LAB/disk.raw"
podman run --rm --privileged --pid=host --security-opt label=disable \
  -v "$LAB:/lab" -v /var/lib/containers:/var/lib/containers -v /dev:/dev \
  --entrypoint /bin/bash "$IMAGE" -c "truncate -s $DISK_SIZE /lab/disk.raw && exec bootc install to-disk --via-loopback --generic-image \
    --filesystem ext4 --karg console=tty0 --karg console=ttyS0,115200n8 \
    --root-ssh-authorized-keys /lab/key.pub /lab/disk.raw" >"$LAB/install.log" 2>&1
rc=$?
if (( rc != 0 )); then note "FAIL disk install (exit $rc, log $LAB/install.log)"; exit 1; fi
qemu-img convert -O qcow2 "$LAB/disk.raw" "$LAB/disk.qcow2" || die "qemu-img convert failed"
sha256sum "$LAB/disk.raw" "$LAB/disk.qcow2" >"$LAB/disk.sha256"
note "Disk installed: $(tr '\n' ' ' <"$LAB/disk.sha256")"

cat >"$LAB/guest-checks.sh" <<'GUEST'
echo "uname_r=$(uname -r)"
echo "getenforce=$(getenforce)"
echo "avc_journal=$(journalctl -b --no-pager | grep -c 'avc: *denied')"
ausearch -m avc,user_avc -ts boot >/tmp/avc.txt 2>&1; echo "avc_ausearch=$(grep -c 'avc: *denied' /tmp/avc.txt)"
echo "failed_units_begin"; systemctl --failed --no-legend --plain; echo "failed_units_end"
echo "system_state=$(systemctl is-system-running)"
echo "booted_digest=$(bootc status --json | jq -r .status.booted.image.imageDigest)"
echo "rollback_digest=$(bootc status --json | jq -r '.status.rollback.image.imageDigest // "none"')"
echo "modules_dirs=$(ls /usr/lib/modules | tr '\n' ' ')"
echo "kernel_rpms=$(rpm -qa | grep -E '^(kernel|artisan-kernel)' | sort | tr '\n' ' ')"
echo "virtio=$(lsmod | awk '$1 ~ /^virtio_(blk|net)$/ {print $1}' | sort | tr '\n' ' ')"
echo "cgroup=$(stat -fc %T /sys/fs/cgroup)"
echo "podman_cgroup=$(podman info --format '{{.Host.CgroupsVersion}}')"
echo "default_route=$(ip route show default)"
echo "cmdline=$(cat /proc/cmdline)"
echo "tainted=$(cat /proc/sys/kernel/tainted)"
echo "firmware=$([[ -d /sys/firmware/efi ]] && echo uefi || echo bios)"
echo "boot_theme_unit=$(systemctl show -p Result --value artisan-boot-theme.service)"
echo "boot_theme_active=$(systemctl show -p ActiveState --value artisan-boot-theme.service)"
echo "boot_theme_file=$([[ -f /boot/grub2/themes/artisan/theme.txt ]] && echo present || echo absent)"
echo "boot_theme_matches=$(diff -rq /usr/share/artisan/grub-theme /boot/grub2/themes/artisan >/dev/null 2>&1 && echo yes || echo no)"
echo "boot_mounts=$(findmnt -n -o FSTYPE,OPTIONS --target /boot/grub2 | tr '\n' '|')"
echo "secure_boot=$(bootctl status --no-pager 2>/dev/null | awk -F: '/Secure Boot/ {gsub(/^ +/, "", $2); print $2}')"
echo "os_release=$(. /etc/os-release; echo "$PRETTY_NAME")"
echo "dmesg_err_begin"; dmesg --level=emerg,alert,crit,err; echo "dmesg_err_end"
echo "dmesg_warn_begin"; dmesg --level=warn; echo "dmesg_warn_end"
GUEST

port_for() { [[ "$1" == uefi ]] && echo 2335 || echo 2336; }
q() { # q FW COMMAND
  timeout 180 ssh -q -i "$LAB/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o LogLevel=ERROR -o ConnectTimeout=20 -p "$(port_for "$1")" root@127.0.0.1 "$2" 2>&1
}
up() { [[ "$(q "$1" "id -un" </dev/null)" == root ]]; }
until_ok() { local end=$((SECONDS + $1)); shift; until "$@"; do (( SECONDS < end )) || return 1; sleep 5; done; }
field() { sed -n "s/^$2=//p" "$LAB/$1-checks.txt" | head -n1; }

start_guest() { # start_guest FW
  local fw="$1" fw_args=()
  qemu-img create -q -f qcow2 -F qcow2 -b "$LAB/disk.qcow2" "$LAB/$fw.qcow2"
  if [[ "$fw" == uefi ]]; then
    cp "$OVMF/OVMF_VARS.fd" "$LAB/uefi.vars"
    fw_args=(-machine q35 -drive "if=pflash,format=raw,readonly=on,file=$OVMF/OVMF_CODE.fd" -drive "if=pflash,format=raw,file=$LAB/uefi.vars")
  else
    fw_args=(-machine pc)
  fi
  # Commas below are inside quoted QEMU option values, not array separators.
  # shellcheck disable=SC2054
  local cmd=(qemu-system-x86_64 -name "artisan-kernel-boot-$fw" -enable-kvm "${fw_args[@]}" -cpu host -m 4096 -smp 4
    -drive "file=$LAB/$fw.qcow2,if=virtio,format=qcow2"
    -netdev "user,id=user,hostfwd=tcp:127.0.0.1:$(port_for "$fw")-:22" -device virtio-net-pci,netdev=user
    -display none -serial "file:$LAB/$fw.console" -monitor "unix:$LAB/$fw-monitor,server,nowait"
    -daemonize -pidfile "$LAB/$fw.pid")
  printf '%q ' "${cmd[@]}" >"$LAB/$fw-qemu.cmd"; echo >>"$LAB/$fw-qemu.cmd"
  "${cmd[@]}" >"$LAB/$fw-qemu.out" 2>&1
}

for fw in $FIRMWARE; do
  if [[ "$fw" == uefi && ! -f "$OVMF/OVMF_CODE.fd" ]]; then note "FAIL uefi: OVMF not found in $OVMF"; fails=$((fails + 1)); continue; fi
  note "Booting $fw guest"
  start_guest "$fw"
  if ! until_ok "$BOOT_WAIT" up "$fw"; then
    note "FAIL $fw guest reachable over SSH within ${BOOT_WAIT}s (serial: $LAB/$fw.console)"; fails=$((fails + 1)); stop_guest "$fw"; continue
  fi
  note "PASS $fw guest reachable over SSH (serial: $LAB/$fw.console)"
  q "$fw" 'cat > /root/guest-checks.sh' <<<"$(cat "$LAB/guest-checks.sh")"
  q "$fw" 'bash /root/guest-checks.sh' >"$LAB/$fw-checks.txt"
  check "$fw kernel release" "$(field "$fw" uname_r)" "^$KERNEL_RELEASE$"
  check "$fw firmware mode" "$(field "$fw" firmware)" "^$fw$"
  check "$fw SELinux enforcing" "$(field "$fw" getenforce)" '^Enforcing$'
  check "$fw no AVC denials (journal)" "$(field "$fw" avc_journal)" '^0$'
  check "$fw no AVC denials (ausearch)" "$(field "$fw" avc_ausearch)" '^0$'
  check "$fw bootc booted digest" "$(field "$fw" booted_digest)" "^$expected_digest$"
  check "$fw single kernel modules directory" "$(field "$fw" modules_dirs)" "^$KERNEL_RELEASE $"
  check "$fw only artisan-kernel packages" "$(field "$fw" kernel_rpms)" '^artisan-kernel-core-[^ ]+ artisan-kernel-modules-[^ ]+ $'
  check "$fw virtio modules loaded" "$(field "$fw" virtio)" '^virtio_blk virtio_net $'
  check "$fw cgroups v2" "$(field "$fw" cgroup)" '^cgroup2fs$'
  check "$fw network default route" "$(field "$fw" default_route)" '^default via '
  check "$fw kernel taint" "$(field "$fw" tainted)" '^0$'
  check "$fw artisan-boot-theme.service succeeded" "$(field "$fw" boot_theme_unit)" '^success$'
  check "$fw boot menu theme installed in /boot/grub2/themes/artisan" "$(field "$fw" boot_theme_file)" '^present$'
  check "$fw installed boot menu theme matches the image" "$(field "$fw" boot_theme_matches)" '^yes$'
  note "INFO $fw boot theme unit active state: $(field "$fw" boot_theme_active); mounts at /boot/grub2: $(field "$fw" boot_mounts)"
  failed="$(sed -n '/^failed_units_begin$/,/^failed_units_end$/p' "$LAB/$fw-checks.txt" | grep -v '^failed_units_')"
  note "INFO $fw system state: $(field "$fw" system_state); failed units: ${failed:-none}"
  note "INFO $fw rollback deployment: $(field "$fw" rollback_digest); Secure Boot: $(field "$fw" secure_boot) (not tested)"
  note "INFO $fw cmdline: $(field "$fw" cmdline)"
  podman_out="$(q "$fw" "podman run --rm $CONTAINER_IMAGE cat /proc/self/attr/current" </dev/null | tr -d '\0')"
  check "$fw podman runs a container as container_t" "$podman_out" 'container_t'
  q "$fw" "journalctl -b --no-pager" >"$LAB/$fw-journal.txt"
  q "$fw" "journalctl -b -u artisan-bootstrap --no-pager" >"$LAB/$fw-bootstrap.txt"
  stop_guest "$fw"
done

note "DONE failures=$fails"
(( fails == 0 ))
