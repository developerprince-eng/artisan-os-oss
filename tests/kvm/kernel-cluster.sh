#!/usr/bin/env bash
# Experimental K6 three-node Hive lifecycle and failure test for the upstream
# kernel flavor (ADR 0008). Runs the existing cluster growth test
# tests/kvm/cluster/grow.sh (ADR 0004 sections 6 and 7: one control-plane node
# and a worker, growth to three control-plane nodes, a refused token, a power
# cut while joining, loss of node 1 with quorum kept, node 1 coming back)
# against a digest-pinned upstream image, then boots node 1 again from its disk
# as a snapshot and records the running kernel, SELinux and the booted digest.
# Lab evidence only: it never signs, publishes or promotes, and refuses the
# Rocky flavor, unpinned images and images not labeled upstream.
#
#   KERNEL_FLAVOR=upstream IMAGE=localhost/artisan/os-upstream@sha256:<digest> \
#     bash tests/kvm/kernel-cluster.sh
#
# Optional: LAB (default /var/tmp/artisan-kernel-cluster; Linux filesystem),
# KEEP_DISKS=1 (keep disk images; by default they are deleted at the end and
# logs, results and hashes stay), MIN_FREE_GB (default 30).
set -uo pipefail
# shellcheck source=../../scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../../scripts/lib.sh"
set +e

[[ "$KERNEL_FLAVOR" == upstream ]] || die "kernel-cluster.sh is for KERNEL_FLAVOR=upstream only (got $KERNEL_FLAVOR)"
IMAGE="${IMAGE:-}"
[[ "$IMAGE" =~ ^[a-z0-9./_-]+@sha256:[0-9a-f]{64}$ ]] || die "IMAGE must be a digest-pinned reference (name@sha256:<64 hex>)"
expected_digest="sha256:${IMAGE##*@sha256:}"
LAB="${LAB:-/var/tmp/artisan-kernel-cluster}"
KEEP_DISKS="${KEEP_DISKS:-0}"
MIN_FREE_GB="${MIN_FREE_GB:-30}"
[[ "$KEEP_DISKS" == 0 || "$KEEP_DISKS" == 1 ]] || die "KEEP_DISKS must be 0 or 1 (got $KEEP_DISKS)"
[[ "$MIN_FREE_GB" =~ ^[0-9]+$ ]] || die "MIN_FREE_GB must be a whole number of GiB (got $MIN_FREE_GB)"
for t in podman qemu-system-x86_64 qemu-img ssh sha256sum jq; do require_tool "$t"; done
[[ "$LAB" != /mnt/* ]] || die "LAB must be on a Linux filesystem, not $LAB"
actual="$(podman image inspect --format '{{.Digest}}' "$IMAGE" 2>/dev/null)"
[[ "$actual" == "$expected_digest" ]] || die "$IMAGE is not in local storage with that digest (found: ${actual:-none})"
flavor_label="$(podman image inspect --format '{{index .Labels "io.artisan.os.kernel-flavor"}}' "$IMAGE" 2>/dev/null)"
[[ "$flavor_label" == upstream ]] || die "$IMAGE is not labeled io.artisan.os.kernel-flavor=upstream (found: ${flavor_label:-none})"

dir="$LAB"
while [[ ! -d "$dir" ]]; do dir="$(dirname "$dir")"; done
avail_kb="$(df -Pk "$dir" | awk 'NR == 2 {print $4}')"
if [[ "$avail_kb" =~ ^[0-9]+$ ]] && (( avail_kb < MIN_FREE_GB * 1024 * 1024 )); then
  die "only $((avail_kb / 1024 / 1024)) GiB free on the filesystem of $dir; need at least $MIN_FREE_GB GiB (MIN_FREE_GB)"
fi

if [[ -e "$LAB" ]]; then
  [[ -e "$LAB/.artisan-kernel-cluster" ]] || die "$LAB exists and is not a kernel cluster test directory"
  rm -rf "$LAB"
fi
install -d -m 0700 "$LAB" && touch "$LAB/.artisan-kernel-cluster"
GROW="$LAB/grow"
RESULTS="$LAB/results.txt"
fails=0
note() { echo "$(date +%T) $*" | tee -a "$RESULTS"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then note "PASS $1"; else note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-400)"; fails=$((fails + 1)); fi
}

cleanup() {
  if [[ -f "$LAB/check.pid" ]]; then kill "$(cat "$LAB/check.pid")" 2>/dev/null; fi
  [[ "$KEEP_DISKS" == 1 ]] && return 0
  rm -f -- "$GROW"/base.raw "$GROW"/*.qcow2 "$GROW"/*.vars
  echo "$(date +%T) Removed disk images from $GROW (KEEP_DISKS=1 keeps them)" | tee -a "$RESULTS"
}
trap cleanup EXIT

note "Running tests/kvm/cluster/grow.sh with $IMAGE"
IMAGE="$IMAGE" LAB="$GROW" bash "$ROOT/tests/kvm/cluster/grow.sh" >"$LAB/grow.log" 2>&1
grow_rc=$?
grow_pass="$(grep -c ' PASS ' "$GROW/results.txt" 2>/dev/null)"
grow_fail="$(grep -c ' FAIL ' "$GROW/results.txt" 2>/dev/null)"
note "INFO grow.sh exit $grow_rc; PASS lines ${grow_pass:-0}; FAIL lines ${grow_fail:-0}"
check "grow.sh three-node lifecycle and failure checks" "$grow_rc ${grow_fail:-missing} $(tail -n 1 "$GROW/results.txt" 2>/dev/null)" '^0 0 .*DONE failures=0$'

# Node 1 again, as a snapshot so its disk is not changed.
OVMF="${OVMF:-/usr/share/edk2/ovmf}"
if [[ -f "$GROW/1.qcow2" ]]; then
  qemu-system-x86_64 -name artisan-kernel-cluster-check -enable-kvm -machine q35 -cpu host -m 4096 -smp 2 -snapshot \
    -drive "if=pflash,format=raw,readonly=on,file=$OVMF/OVMF_CODE.fd" -drive "if=pflash,format=raw,file=$GROW/1.vars" \
    -drive "file=$GROW/1.qcow2,if=virtio,format=qcow2" \
    -netdev "user,id=user,hostfwd=tcp:127.0.0.1:2399-:22" -device virtio-net-pci,netdev=user \
    -display none -vga none -serial "file:$LAB/check.console" -daemonize -pidfile "$LAB/check.pid"
  g() { timeout 30 ssh -q -i "$GROW/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 -p 2399 tester@127.0.0.1 "$@" </dev/null 2>/dev/null; }
  end=$((SECONDS + 300))
  until [[ "$(g 'id -un')" == tester ]]; do
    (( SECONDS < end )) || break
    sleep 5
  done
  check "node 1 reachable over SSH for the kernel check" "$(g 'id -un')" '^tester$'
  check "node 1 runs the upstream kernel" "$(g 'uname -r')" "^$EXPECTED_KERNEL_RELEASE$"
  check "node 1 SELinux enforcing" "$(g 'getenforce')" '^Enforcing$'
  check "node 1 no AVC denials" "$(g 'sudo ausearch -m avc -ts boot 2>/dev/null | grep -c "avc: *denied"')" '^0$'
  check "node 1 booted the upstream image" "$(g 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" "^$expected_digest$"
  note "INFO node 1 system state at check: $(g 'systemctl is-system-running') (nodes 2-4 are off, so the cluster has no quorum)"
  kill "$(cat "$LAB/check.pid")" 2>/dev/null
  rm -f "$LAB/check.pid"
else
  note "FAIL node 1 disk missing; kernel check not run"
  fails=$((fails + 1))
fi
(cd "$GROW" 2>/dev/null && sha256sum base.raw >"$LAB/base.sha256" 2>/dev/null)

note "DONE failures=$fails"
(( fails == 0 ))
