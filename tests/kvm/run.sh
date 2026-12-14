#!/usr/bin/env bash
# KVM validation harness (blueprint §10). Boots disposable guests from the
# candidate QCOW2, enrolls them with a test Hive, and runs the scenarios
# selected with SCENARIOS (default: the first-milestone set).
#
# Requirements on the runner: libvirt/KVM, virt-install, qemu-img, cloud-
# localds (cloud-utils), jq, curl, and a reachable test Hive with an admin
# token (HIVE_URL, HIVE_TOKEN_FILE). Guests: 4 vCPU, 8 GiB, 60 GiB, CPU
# model host-passthrough (x86-64-v3). One physical host tests logical
# failures only, not independent failure domains.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
source "$HERE/../../scripts/lib.sh"
source "$HERE/lib-kvm.sh"

: "${HIVE_URL:?HIVE_URL is required}" "${HIVE_TOKEN_FILE:?HIVE_TOKEN_FILE is required}"
SCENARIOS="${SCENARIOS:-fresh-install unique-identity stage-activate rollback-retains-var untrusted-image}"
NODES="${NODES:-3}"
BASE_QCOW2="${BASE_QCOW2:-$OUT/qcow2/artisan-os-$OS_VERSION-$ARCH.qcow2}"
TARGET_REF="${TARGET_REF:-}"     # second, distinguishable candidate for upgrade tests
results="$OUT/kvm-results.jsonl"; : >"$results"

trap 'kvm_cleanup' EXIT
for i in $(seq 1 "$NODES"); do kvm_boot "artisan-test-$i" "$BASE_QCOW2"; done
for i in $(seq 1 "$NODES"); do kvm_wait_enrolled "artisan-test-$i"; done

for s in $SCENARIOS; do
  log "scenario: $s"
  if "scenario_${s//-/_}"; then status=pass; else status=fail; fi
  jq -nc --arg s "$s" --arg st "$status" --arg at "$(date -u +%FT%TZ)" '{scenario:$s,status:$st,at:$at}' >>"$results"
done

cat "$results"
! grep -q '"status":"fail"' "$results"
