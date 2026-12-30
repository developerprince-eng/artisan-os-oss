#!/usr/bin/env bash
# Experimental K6 three-node Hive lifecycle and failure test for the upstream
# kernel flavor (ADR 0008). Runs tests/kvm/cluster/grow.sh (criteria 1-8:
# cluster creation, worker join, growth to three control-plane nodes, refused
# token, power cut while joining, loss of node 1 with quorum kept, worker
# reboot, node 1 return), verifies the upstream kernel and SELinux (criterion
# 9), and when rollout inputs are provided runs criterion 10: Hive-driven OS
# rollouts across the three control-plane nodes using a local lab registry and
# lab-only signing key, including negative signature tests and auto-rollback.
#
# Lab evidence only: never signs, publishes or promotes to production, and
# refuses the Rocky flavor, unpinned images, Rocky release repositories, and
# images not labeled upstream.
#
#   KERNEL_FLAVOR=upstream IMAGE=host18.example.internal/artisan/os-upstream@sha256:<digest> \
#     bash tests/kvm/kernel-cluster.sh
#
# Optional rollout stage (criterion 10):
#   ROLLOUT_DIGEST=sha256:<64 hex> ROLLOUT_VERSION=0.2.1 LAB_CA_FILE=/path/to/ca.crt
#   ROLLOUT_REPO=host18.example.internal/artisan/os-upstream (must not be Rocky repo)
#   UNSIGNED_DIGEST=sha256:<64 hex> WRONGKEY_DIGEST=sha256:<64 hex>
#   BROKEN_DIGEST=sha256:<64 hex> BROKEN_VERSION=0.2.3
#
# Optional: LAB (default /var/tmp/artisan-kernel-cluster; Linux filesystem),
# KEEP_DISKS=1 (keep disk images; deleted by default), MIN_FREE_GB (default 30).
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
ROLLOUT_REPO="${ROLLOUT_REPO:-host18.example.internal/artisan/os-upstream}"
ROLLOUT_DIGEST="${ROLLOUT_DIGEST:-}"
ROLLOUT_VERSION="${ROLLOUT_VERSION:-0.2.1}"
UNSIGNED_DIGEST="${UNSIGNED_DIGEST:-}"
WRONGKEY_DIGEST="${WRONGKEY_DIGEST:-}"
BROKEN_DIGEST="${BROKEN_DIGEST:-}"
BROKEN_VERSION="${BROKEN_VERSION:-0.2.3}"
LAB_CA_FILE="${LAB_CA_FILE:-}"

[[ "$KEEP_DISKS" == 0 || "$KEEP_DISKS" == 1 ]] || die "KEEP_DISKS must be 0 or 1 (got $KEEP_DISKS)"
[[ "$MIN_FREE_GB" =~ ^[0-9]+$ ]] || die "MIN_FREE_GB must be a whole number of GiB (got $MIN_FREE_GB)"
[[ "$ROLLOUT_REPO" != "$ROCKY_RELEASE_REPOSITORY" ]] || die "ROLLOUT_REPO must not be the Rocky release repository ($ROCKY_RELEASE_REPOSITORY)"
if [[ -n "$ROLLOUT_DIGEST" ]]; then
  [[ "$ROLLOUT_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || die "ROLLOUT_DIGEST must be sha256:<64 hex>"
  [[ -s "$LAB_CA_FILE" ]] || die "LAB_CA_FILE is required and must be readable when ROLLOUT_DIGEST is set"
  for pair in "UNSIGNED_DIGEST:$UNSIGNED_DIGEST" "WRONGKEY_DIGEST:$WRONGKEY_DIGEST" "BROKEN_DIGEST:$BROKEN_DIGEST"; do
    k="${pair%%:*}"; v="${pair#*:}"
    [[ -z "$v" || "$v" =~ ^sha256:[0-9a-f]{64}$ ]] || die "$k must be sha256:<64 hex>"
  done
fi

for t in podman qemu-system-x86_64 qemu-img ssh sha256sum jq curl; do require_tool "$t"; done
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

stop_grow_guests() {
  local n pid
  for n in 1 2 3 4; do
    pid="$(cat "$GROW/$n.pid" 2>/dev/null)" || continue
    [[ -r "/proc/$pid/cmdline" ]] && grep -qxF "$GROW/$n.pid" < <(tr '\0' '\n' <"/proc/$pid/cmdline") && kill "$pid" 2>/dev/null
  done
  for n in 1 2 3 4; do
    pid="$(cat "$GROW/$n.pid" 2>/dev/null)" || continue
    while kill -0 "$pid" 2>/dev/null; do sleep 1; done
  done
}

cleanup() {
  if [[ -f "$LAB/check.pid" ]]; then kill "$(cat "$LAB/check.pid")" 2>/dev/null; fi
  stop_grow_guests
  [[ "$KEEP_DISKS" == 1 ]] && return 0
  rm -f -- "$GROW"/base.raw "$GROW"/*.qcow2 "$GROW"/*.vars
  echo "$(date +%T) Removed disk images from $GROW (KEEP_DISKS=1 keeps them)" | tee -a "$RESULTS"
}
trap cleanup EXIT

keep_for_rollout=0
[[ -n "$ROLLOUT_DIGEST" ]] && keep_for_rollout=1

note "Running tests/kvm/cluster/grow.sh with $IMAGE (KEEP_GUESTS=$keep_for_rollout)"
KEEP_GUESTS="$keep_for_rollout" IMAGE="$IMAGE" LAB="$GROW" bash "$ROOT/tests/kvm/cluster/grow.sh" >"$LAB/grow.log" 2>&1
grow_rc=$?
grow_pass="$(grep -c ' PASS ' "$GROW/results.txt" 2>/dev/null)"
grow_fail="$(grep -c ' FAIL ' "$GROW/results.txt" 2>/dev/null)"
note "INFO grow.sh exit $grow_rc; PASS lines ${grow_pass:-0}; FAIL lines ${grow_fail:-0}"
check "grow.sh three-node lifecycle and failure checks" "$grow_rc ${grow_fail:-missing} $(tail -n 1 "$GROW/results.txt" 2>/dev/null)" '^0 0 .*DONE failures=0$'

if [[ "$keep_for_rollout" == 0 ]]; then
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
  exit $?
fi

# ── Criterion 9 & 10 on the live cluster ──────────────────────────────────────
# Ports match tests/kvm/cluster/grow.sh (SSH_BASE=2310, API_BASE=17490).
SSH_BASE=2310
API_BASE=17490
CP_NODES=(1 2 3)
CP_NAMES=("" gr-cp-1 gr-cp-2 gr-cp-3 gr-worker-1)
etcd_tls='--cacert /etc/artisan/pki/cluster-ca.crt --cert /etc/artisan/pki/node.crt --key /etc/artisan/pki/node.key'

gn() { # gn N COMMAND
  local n=$1; shift
  timeout 60 ssh -q -i "$GROW/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null     -o ConnectTimeout=15 -p "$((SSH_BASE + n))" tester@127.0.0.1 "$@" </dev/null 2>/dev/null
}
gn_in() { # gn_in N COMMAND (reads stdin)
  local n=$1; shift
  timeout 60 ssh -q -i "$GROW/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null     -o ConnectTimeout=15 -p "$((SSH_BASE + n))" tester@127.0.0.1 "$@" 2>/dev/null
}

for n in 1 2 3 4; do
  name="${CP_NAMES[$n]}"
  check "$name runs the upstream kernel" "$(gn "$n" 'uname -r')" "^$EXPECTED_KERNEL_RELEASE$"
  check "$name SELinux enforcing" "$(gn "$n" 'getenforce')" '^Enforcing$'
  check "$name no AVC denials" "$(gn "$n" 'sudo ausearch -m avc -ts boot 2>/dev/null | grep -c "avc: *denied"')" '^0$'
  check "$name booted the upstream image" "$(gn "$n" 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" "^$expected_digest$"
done

TOKEN="$(gn 1 'sudo cat /var/lib/podraft/bootstrap-admin.token')"
[[ "$TOKEN" == pba.* && -s "$GROW/ca.crt" ]] || { note "FAIL cannot read cluster admin token or CA"; exit 1; }

hive_api() { # hive_api METHOD PATH [BODY]
  local m=$1 p=$2 b=${3:-} port out
  for port in $((API_BASE + 1)) $((API_BASE + 2)) $((API_BASE + 3)); do
    out="$(curl -sS --max-time 15 --cacert "$GROW/ca.crt" -X "$m" "https://127.0.0.1:$port/api/v1$p"       -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' ${b:+--data-binary "$b"} 2>/dev/null)" || continue
    [[ -n "$out" ]] && { printf '%s' "$out"; return 0; }
  done
  return 1
}

note "Configuring disposable control-plane guests for lab registry ($ROLLOUT_REPO)"
broker_json="$(jq -nc --arg r "$ROLLOUT_REPO" '{policy:{allowed_repositories:[$r]},allowed_users:["artisan-os-agent"],timeout:"30m"}')"
for n in "${CP_NODES[@]}"; do
  name="${CP_NAMES[$n]}"
  gn "$n" "grep -q 'host18.example.internal' /etc/hosts || echo '198.19.9.2 host18.example.internal' | sudo tee -a /etc/hosts >/dev/null"
  gn_in "$n" 'sudo install -d -m 0755 /etc/containers/certs.d/host18.example.internal && sudo install -m 0644 /dev/stdin /etc/containers/certs.d/host18.example.internal/ca.crt' <"$LAB_CA_FILE"
  gn_in "$n" 'sudo install -m 0644 /dev/stdin /etc/pki/ca-trust/source/anchors/artisan-lab-registry.crt && sudo update-ca-trust' <"$LAB_CA_FILE"
  gn_in "$n" 'sudo install -m 0644 /dev/stdin /etc/artisan/broker.json && sudo systemctl restart artisan-host-broker.service' <<<"$broker_json"
  check "$name broker active with lab override" "$(gn "$n" 'systemctl is-active artisan-host-broker.service')" '^active$'
  check "$name policy enforces sigstoreSigned with lab key" "$(gn "$n" 'jq -r '"'"'.transports.docker["host18.example.internal/artisan"][0] | "\(.type) \(.keyPaths | join(","))"'"'"' /etc/containers/policy.json')" '^sigstoreSigned /usr/lib/artisan/release-keys/.*\.pub$'
done

boots_of() { gn "$1" 'sudo journalctl --list-boots -q --no-pager | wc -l'; }
worker_secrets() { gn 4 'for c in $(sudo podman ps -q); do sudo podman exec $c cat /run/secrets/password 2>/dev/null; echo " $c"; done' | sort | xargs; }
etcd_voters() {
  local n=$1
  gn "$n" "sudo etcdctl $etcd_tls --command-timeout=60s --endpoints https://127.0.0.1:2379 member list -w json 2>/dev/null" |
    jq -r '[.members[] | "\(.name // "unstarted"):\(if .isLearner then "learner" else "voter" end)"] | sort | join(" ")'
}

run_rollout() { # run_rollout NAME DIGEST VERSION NODES_JSON [POLICY_OVER]
  local name=$1 digest=$2 ver=$3 nodes_json=$4 over=${5:-"{}"}
  local rel_body pol_body ans last="" now body end=$((SECONDS + 1800))
  rel_body="$(jq -nc --arg i "$ROLLOUT_REPO@$digest" --arg v "$ver"     '{api_version:"os.artisan.io/v1alpha1",os_version:$v,rocky_version:"10.3",architecture:"x86_64",image:$i,min_protocol:1,max_protocol:1,rollback_safe:true,channel:"dev"}')"
  ans="$(hive_api PUT "/os/releases/$name" "$rel_body")"
  jq -e .name <<<"$ans" >/dev/null 2>&1 || { note "FAIL register release $name: $ans"; fails=$((fails + 1)); return 1; }
  pol_body="$(jq -nc --arg r "$name" --argjson n "$nodes_json" --argjson over "$over"     '{release:$r,nodes:$n,policy:({max_unavailable:1,observation_window:"30s",auto_rollback:true,canary_approval:false,stage_timeout:"15m",drain_timeout:"5m",reboot_timeout:"10m",validate_timeout:"3m"} + $over)}')"
  ans="$(hive_api PUT "/os/rollouts/$name" "$pol_body")"
  jq -e .name <<<"$ans" >/dev/null 2>&1 || { note "FAIL create rollout $name: $ans"; fails=$((fails + 1)); return 1; }
  note "Started rollout $name ($ver, $digest)"
  while (( SECONDS < end )); do
    body="$(hive_api GET "/os/rollouts/$name")" || { sleep 3; continue; }
    now="$(jq -r '"\(.phase) | " + ([.nodes[] | "\(.node):\(.phase)"] | join(" "))' <<<"$body" 2>/dev/null)" || { sleep 3; continue; }
    if [[ "$now" != "$last" ]]; then
      note "  $name: $now"
      last="$now"
    fi
    case "$now" in
      Completed*|Halted*|Paused*|Aborted*) return 0 ;;
    esac
    sleep 3
  done
  note "FAIL rollout $name timed out"
  fails=$((fails + 1))
  return 1
}

rollout_summary() {
  hive_api GET "/os/rollouts/$1" | jq -r '"\(.phase) " + ([.nodes[] | "\(.node):\(.phase):\(.message // "")"] | join(" | "))'
}

boots1_before="$(boots_of 1)"

if [[ -n "$UNSIGNED_DIGEST" ]]; then
  note "Negative test 1: unsigned image ($UNSIGNED_DIGEST)"
  run_rollout k6-unsigned "$UNSIGNED_DIGEST" 0.2.2 '["gr-cp-1"]'
  check "unsigned rollout halted on signature refusal" "$(rollout_summary k6-unsigned)" '^Halted gr-cp-1:Halted:.*([Ss]ignature|staging failed)'
  check "unsigned rollout left gr-cp-1 uncordoned" "$(hive_api GET /nodes/gr-cp-1 | jq -r .unschedulable)" '^false$'
  check "unsigned rollout did not reboot gr-cp-1" "$(boots_of 1)" "^$boots1_before$"
  hive_api POST /os/rollouts/k6-unsigned/abort >/dev/null
fi

if [[ -n "$WRONGKEY_DIGEST" ]]; then
  note "Negative test 2: wrong-key image ($WRONGKEY_DIGEST)"
  run_rollout k6-wrongkey "$WRONGKEY_DIGEST" 0.2.2 '["gr-cp-1"]'
  check "wrong-key rollout halted on signature refusal" "$(rollout_summary k6-wrongkey)" '^Halted gr-cp-1:Halted:.*([Ss]ignature|staging failed)'
  check "wrong-key rollout left gr-cp-1 uncordoned" "$(hive_api GET /nodes/gr-cp-1 | jq -r .unschedulable)" '^false$'
  check "wrong-key rollout did not reboot gr-cp-1" "$(boots_of 1)" "^$boots1_before$"
  hive_api POST /os/rollouts/k6-wrongkey/abort >/dev/null
fi

note "Positive test: three-node Hive OS rollout ($ROLLOUT_VERSION, $ROLLOUT_DIGEST)"
run_rollout k6-upgrade "$ROLLOUT_DIGEST" "$ROLLOUT_VERSION" '["gr-cp-1","gr-cp-2","gr-cp-3"]'
check "three-node rollout completed" "$(rollout_summary k6-upgrade)" '^Completed gr-cp-1:Completed:.*gr-cp-2:Completed:.*gr-cp-3:Completed:'

for n in "${CP_NODES[@]}"; do
  name="${CP_NAMES[$n]}"
  check "$name booted rollout digest (bootc)" "$(gn "$n" 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" "^$ROLLOUT_DIGEST$"
  check "$name reported rollout digest to Hive" "$(hive_api GET "/os/nodes/$name" | jq -r .status.booted.digest)" "^$ROLLOUT_DIGEST$"
  check "$name runs upstream kernel after rollout" "$(gn "$n" 'uname -r')" "^$EXPECTED_KERNEL_RELEASE$"
  check "$name SELinux enforcing after rollout" "$(gn "$n" 'getenforce')" '^Enforcing$'
  check "$name no AVC denials after rollout" "$(gn "$n" 'sudo ausearch -m avc -ts boot 2>/dev/null | grep -c "avc: *denied"')" '^0$'
  check "$name no failed units after rollout" "$(gn "$n" 'systemctl --failed --no-legend --plain | wc -l')" '^0$'
  check "$name Ready and uncordoned after rollout" "$(hive_api GET "/nodes/$name" | jq -r '"\(.status) \(.unschedulable)"')" '^Ready false$'
done
check "etcd keeps all three voters after rollout" "$(etcd_voters 1)" '^gr-cp-1:voter gr-cp-2:voter gr-cp-3:voter$'
check "worker workloads survived three-node rollout" "$(worker_secrets)" '^value-of-after .* value-of-before '

if [[ -n "$BROKEN_DIGEST" ]]; then
  note "Rollback test: broken signed image ($BROKEN_VERSION, $BROKEN_DIGEST)"
  run_rollout k6-broken "$BROKEN_DIGEST" "$BROKEN_VERSION" '["gr-cp-1","gr-cp-2","gr-cp-3"]' '{"validate_timeout":"2m"}'
  check "broken rollout halted and rolled back gr-cp-1" "$(rollout_summary k6-broken)" '^Halted gr-cp-1:Halted:.*rolled back'
  # Wait for gr-cp-1 to finish rebooting back to the previous deployment.
  end=$((SECONDS + 300))
  until [[ "$(gn 1 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" == "$ROLLOUT_DIGEST" ]]; do
    (( SECONDS < end )) || break
    sleep 5
  done
  check "gr-cp-1 rolled back to previous digest" "$(gn 1 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" "^$ROLLOUT_DIGEST$"
  check "gr-cp-1 stays cordoned after rollback" "$(hive_api GET /nodes/gr-cp-1 | jq -r .unschedulable)" '^true$'
  check "gr-cp-2 stayed on good digest" "$(gn 2 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" "^$ROLLOUT_DIGEST$"
  check "gr-cp-3 stayed on good digest" "$(gn 3 'sudo bootc status --json | jq -r .status.booted.image.imageDigest')" "^$ROLLOUT_DIGEST$"
  check "etcd keeps three voters after rollback" "$(etcd_voters 2)" '^gr-cp-1:voter gr-cp-2:voter gr-cp-3:voter$'
  check "worker workloads survived rollback" "$(worker_secrets)" '^value-of-after .* value-of-before '
fi

(cd "$GROW" 2>/dev/null && sha256sum base.raw >"$LAB/base.sha256" 2>/dev/null)
note "DONE failures=$fails"
(( fails == 0 ))
