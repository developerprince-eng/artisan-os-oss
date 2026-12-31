#!/usr/bin/env bash
# Experimental K8a three-node Hive soak test for the upstream kernel flavor
# (ADR 0008). Reuses tests/kvm/cluster/grow.sh (KEEP_GUESTS=1) to stand up a
# three-node control-plane + worker cluster on the digest-pinned upstream image,
# then runs a timed soak (default SOAK_SECONDS=3600 = 1 hour) with continuous
# container workload churn and periodic etcd quorum, Hive Ready/health,
# SELinux/AVC, kernel oops/WARN/taint, failed systemd unit, and memory/FD trend
# checks.
#
# WSL QEMU/KVM lab evidence only, not a Rocky 10 host gate. Never signs,
# publishes, pushes, promotes, or touches Rocky defaults.
#
#   KERNEL_FLAVOR=upstream IMAGE=localhost/artisan/os-upstream@sha256:<digest> \
#     bash tests/kvm/kernel-soak.sh
#
# Optional: LAB (default /var/tmp/artisan-kernel-soak; Linux filesystem),
# SOAK_SECONDS (default 3600), SAMPLE_INTERVAL (default 300),
# CHURN_INTERVAL (default 15), CONTAINER_IMAGE (default docker.io/library/alpine:3.22),
# KEEP_DISKS=0|1 (default 0), MIN_FREE_GB (default 30).
set -uo pipefail
# shellcheck source=../../scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../../scripts/lib.sh"
set +e

[[ "$KERNEL_FLAVOR" == upstream ]] || die "kernel-soak.sh is for KERNEL_FLAVOR=upstream only (got $KERNEL_FLAVOR)"
IMAGE="${IMAGE:-}"
[[ "$IMAGE" =~ ^[a-z0-9./_-]+@sha256:[0-9a-f]{64}$ ]] || die "IMAGE must be a digest-pinned reference (name@sha256:<64 hex>)"
expected_digest="sha256:${IMAGE##*@sha256:}"
LAB="${LAB:-/var/tmp/artisan-kernel-soak}"
[[ "$LAB" != /mnt/* ]] || die "LAB must be on a Linux filesystem, not $LAB"
SOAK_SECONDS="${SOAK_SECONDS:-3600}"
SAMPLE_INTERVAL="${SAMPLE_INTERVAL:-300}"
CHURN_INTERVAL="${CHURN_INTERVAL:-15}"
CONTAINER_IMAGE="${CONTAINER_IMAGE:-docker.io/library/alpine:3.22}"
KEEP_DISKS="${KEEP_DISKS:-0}"
MIN_FREE_GB="${MIN_FREE_GB:-30}"

[[ "$SOAK_SECONDS" =~ ^[1-9][0-9]*$ ]] || die "SOAK_SECONDS must be a positive integer (got $SOAK_SECONDS)"
[[ "$SAMPLE_INTERVAL" =~ ^[1-9][0-9]*$ ]] || die "SAMPLE_INTERVAL must be a positive integer (got $SAMPLE_INTERVAL)"
[[ "$CHURN_INTERVAL" =~ ^[1-9][0-9]*$ ]] || die "CHURN_INTERVAL must be a positive integer (got $CHURN_INTERVAL)"
[[ "$KEEP_DISKS" == 0 || "$KEEP_DISKS" == 1 ]] || die "KEEP_DISKS must be 0 or 1 (got $KEEP_DISKS)"
[[ "$MIN_FREE_GB" =~ ^[0-9]+$ ]] || die "MIN_FREE_GB must be a whole number of GiB (got $MIN_FREE_GB)"

for t in podman qemu-system-x86_64 qemu-img ssh sha256sum jq curl python3; do require_tool "$t"; done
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
  [[ -e "$LAB/.artisan-kernel-soak" ]] || die "$LAB exists and is not a kernel soak test directory"
  rm -rf "$LAB"
fi
install -d -m 0700 "$LAB" && touch "$LAB/.artisan-kernel-soak"
GROW="$LAB/grow"
RESULTS="$LAB/results.txt"
SAMPLES="$LAB/samples.csv"
fails=0

note() { echo "$(date +%T) $*" | tee -a "$RESULTS"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then
    note "PASS $1"
  else
    note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-300)"
    fails=$((fails + 1))
  fi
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
  stop_grow_guests
  [[ "$KEEP_DISKS" == 1 ]] && return 0
  rm -f -- "$GROW"/base.raw "$GROW"/*.qcow2 "$GROW"/*.vars
  echo "$(date +%T) Removed disk images from $GROW (KEEP_DISKS=1 keeps them)" | tee -a "$RESULTS"
}
trap cleanup EXIT

note "Starting K8a soak: image=$IMAGE soak_seconds=$SOAK_SECONDS sample_interval=$SAMPLE_INTERVAL churn_interval=$CHURN_INTERVAL"
KEEP_GUESTS=1 IMAGE="$IMAGE" LAB="$GROW" bash "$ROOT/tests/kvm/cluster/grow.sh" >"$LAB/grow.log" 2>&1
grow_rc=$?
grow_pass="$(grep -c ' PASS ' "$GROW/results.txt" 2>/dev/null)"
grow_fail="$(grep -c ' FAIL ' "$GROW/results.txt" 2>/dev/null)"
note "INFO grow.sh exit $grow_rc; PASS lines ${grow_pass:-0}; FAIL lines ${grow_fail:-0}"
check "grow.sh cluster bring-up" "$grow_rc ${grow_fail:-missing} $(tail -n 1 "$GROW/results.txt" 2>/dev/null)" '^0 0 .*DONE failures=0$'
if (( grow_rc != 0 )); then
  (cd "$GROW" 2>/dev/null && sha256sum base.raw >"$LAB/base.sha256" 2>/dev/null)
  note "DONE failures=$fails"
  exit 1
fi

(cd "$GROW" 2>/dev/null && sha256sum base.raw >"$LAB/base.sha256" 2>/dev/null)

SSH_BASE=2310
API_BASE=17490
READY_NODES=(1 2 3 4)
CP_NAMES=("" gr-cp-1 gr-cp-2 gr-cp-3 gr-worker-1)
etcd_tls='--cacert /etc/artisan/pki/cluster-ca.crt --cert /etc/artisan/pki/node.crt --key /etc/artisan/pki/node.key'

gn() {
  local n=$1; shift
  timeout 60 ssh -q -i "$GROW/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o ConnectTimeout=15 -p "$((SSH_BASE + n))" tester@127.0.0.1 "$@" </dev/null 2>/dev/null
}

TOKEN="$(gn 1 'sudo cat /var/lib/podraft/bootstrap-admin.token')"
[[ "$TOKEN" == pba.* && -s "$GROW/ca.crt" ]] || { note "FAIL cannot read cluster admin token or CA"; exit 1; }

hive_api() {
  local m=$1 p=$2 port out
  for port in $((API_BASE + 1)) $((API_BASE + 2)) $((API_BASE + 3)); do
    out="$(curl -sS --max-time 15 --cacert "$GROW/ca.crt" -X "$m" "https://127.0.0.1:$port/api/v1$p" \
      -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' 2>/dev/null)" || continue
    [[ -n "$out" ]] && { printf '%s' "$out"; return 0; }
  done
  return 1
}

etcd_health() {
  gn 1 "sudo etcdctl $etcd_tls --command-timeout=30s --endpoints https://127.0.0.1:2379 endpoint health --cluster 2>/dev/null"
}

etcd_voters() {
  gn 1 "sudo etcdctl $etcd_tls --command-timeout=30s --endpoints https://127.0.0.1:2379 member list -w json 2>/dev/null" |
    jq -r '[.members[] | "\(.name // "unstarted"):\(if .isLearner then "learner" else "voter" end)"] | sort | join(" ")'
}

# Pre-pull churn image on worker so churn measures container runtime stability.
gn 4 "sudo podman pull -q $CONTAINER_IMAGE >/dev/null" || { note "FAIL pre-pull $CONTAINER_IMAGE on worker"; fails=$((fails + 1)); }

printf 'elapsed_s,node,mem_used_mib,podraft_rss_kib,open_fds,avc_denials,kmsg_errors,tainted,failed_units\n' >"$SAMPLES"

sample_cluster() {
  local elapsed="$1" n name stats mem_mib rss fds avc kerr taint f_units enf voters st
  voters="$(etcd_voters)"
  if [[ "$voters" != "gr-cp-1:voter gr-cp-2:voter gr-cp-3:voter" ]]; then
    note "FAIL t=${elapsed}s etcd voters: $voters"
    fails=$((fails + 1))
  fi
  health="$(etcd_health)"
  healthy_n="$(grep -c 'is healthy' <<<"$health")"
  if [[ "$healthy_n" != 3 ]] || grep -q 'is unhealthy' <<<"$health"; then
    note "FAIL t=${elapsed}s etcd endpoint health: $(tr '\n' ' ' <<<"$health" | cut -c1-300)"
    fails=$((fails + 1))
  fi
  for n in "${READY_NODES[@]}"; do
    name="${CP_NAMES[$n]}"
    st="$(hive_api GET "/nodes/$name" | jq -r '"\(.status) \(.unschedulable)"' 2>/dev/null)"
    if [[ "$st" != "Ready false" ]]; then
      note "FAIL t=${elapsed}s $name Hive status: $st"
      fails=$((fails + 1))
    fi
  done
  for n in 1 2 3 4; do
    name="${CP_NAMES[$n]}"
    stats="$(gn "$n" '
      mt=$(awk "/^MemTotal:/{print \$2}" /proc/meminfo)
      ma=$(awk "/^MemAvailable:/{print \$2}" /proc/meminfo)
      used_mib=$(( (mt - ma) / 1024 ))
      pid=$(systemctl show -p MainPID --value podraft-daemon 2>/dev/null || echo 0)
      rss=0
      if [ -n "$pid" ] && [ "$pid" -gt 0 ] && [ -r "/proc/$pid/status" ]; then
        rss=$(awk "/^VmRSS:/{print \$2}" "/proc/$pid/status" 2>/dev/null || echo 0)
      fi
      fds=$(awk "{print \$1}" /proc/sys/fs/file-nr)
      avc=$(sudo ausearch -m avc -ts boot 2>/dev/null | grep -c "avc: *denied" || true)
      kerr=$(sudo journalctl -k -b --no-pager 2>/dev/null | grep -cE "BUG:|Oops:|WARNING:|Call Trace:" || true)
      taint=$(cat /proc/sys/kernel/tainted)
      fu=$(systemctl --failed --no-legend --plain | wc -l)
      enf=$(getenforce)
      printf "%s %s %s %s %s %s %s %s\n" "$used_mib" "${rss:-0}" "$fds" "${avc:-0}" "${kerr:-0}" "$taint" "$fu" "$enf"
    ')"
    read -r mem_mib rss fds avc kerr taint f_units enf <<<"$stats"
    printf '%s,%s,%s,%s,%s,%s,%s,%s,%s\n' "$elapsed" "$name" "${mem_mib:-0}" "${rss:-0}" "${fds:-0}" "${avc:-0}" "${kerr:-0}" "${taint:-0}" "${f_units:-0}" >>"$SAMPLES"
    if [[ "$enf" != Enforcing || "${avc:-1}" != 0 || "${kerr:-1}" != 0 || "${taint:-1}" != 0 || "${f_units:-1}" != 0 ]]; then
      note "FAIL t=${elapsed}s $name health: enf=$enf avc=$avc kerr=$kerr taint=$taint failed_units=$f_units"
      fails=$((fails + 1))
    fi
  done
  note "INFO sample t=${elapsed}s voters=OK churn_ok=$churn_ok churn_fail=$churn_fail"
}

soak_start=$SECONDS
soak_end=$((soak_start + SOAK_SECONDS))
churn_ok=0
churn_fail=0

# Initial t=0 sample
sample_cluster 0
next_sample=$((soak_start + SAMPLE_INTERVAL))

while (( SECONDS < soak_end )); do
  if gn 4 "sudo podman run --rm $CONTAINER_IMAGE /bin/sh -c 'echo soak-ok' | grep -qx soak-ok"; then
    churn_ok=$((churn_ok + 1))
  else
    churn_fail=$((churn_fail + 1))
    note "FAIL container churn cycle failed (ok=$churn_ok fail=$churn_fail)"
    fails=$((fails + 1))
  fi
  if (( SECONDS >= next_sample )); then
    sample_cluster "$((SECONDS - soak_start))"
    next_sample=$((SECONDS + SAMPLE_INTERVAL))
  fi
  sleep "$CHURN_INTERVAL"
done

# Final sample at end of soak
sample_cluster "$((SECONDS - soak_start))"

# Final kernel/SELinux/workload verification across all 4 nodes
for n in 1 2 3 4; do
  name="${CP_NAMES[$n]}"
  check "$name kernel release after soak" "$(gn "$n" 'uname -r')" "^$EXPECTED_KERNEL_RELEASE$"
  check "$name SELinux enforcing after soak" "$(gn "$n" 'getenforce')" '^Enforcing$'
  check "$name 0 AVC denials after soak" "$(gn "$n" 'sudo ausearch -m avc -ts boot 2>/dev/null | grep -c "avc: *denied"')" '^0$'
  check "$name 0 kernel oops/WARN after soak" "$(gn "$n" 'sudo journalctl -k -b --no-pager 2>/dev/null | grep -cE "BUG:|Oops:|WARNING:|Call Trace:"')" '^0$'
  check "$name 0 kernel taint after soak" "$(gn "$n" 'cat /proc/sys/kernel/tainted')" '^0$'
  check "$name 0 failed units after soak" "$(gn "$n" 'systemctl --failed --no-legend --plain | wc -l')" '^0$'
done
check "etcd keeps three voters after soak" "$(etcd_voters)" '^gr-cp-1:voter gr-cp-2:voter gr-cp-3:voter$'
check "etcd endpoints healthy after soak" "$(etcd_health | grep -c 'is healthy')" '^3$'
check "worker Ready after soak" "$(hive_api GET /nodes/gr-worker-1 | jq -r '"\(.status) \(.unschedulable)"')" '^Ready false$'
check "container churn completed with 0 failures" "$churn_ok $churn_fail" '^[1-9][0-9]* 0$'

# Trend & monotonic leak analysis
if python3 - "$SAMPLES" "$LAB/trend.json" "$LAB/trend.txt" <<'PY'
import csv, json, sys
from collections import defaultdict

samples_path, json_path, txt_path = sys.argv[1], sys.argv[2], sys.argv[3]
by_node = defaultdict(list)
with open(samples_path) as f:
    for row in csv.DictReader(f):
        by_node[row["node"]].append({
            "t": int(row["elapsed_s"]),
            "mem": int(row["mem_used_mib"]),
            "rss": int(row["podraft_rss_kib"]),
            "fds": int(row["open_fds"]),
        })

def is_monotonic_up(vals):
    if len(vals) < 4:
        return False
    return all(vals[i] < vals[i+1] for i in range(len(vals)-1))

report = {}
leak_found = False
lines = ["WSL QEMU/KVM 1-hour soak memory & FD trend (not a Rocky 10 host gate)"]
for node in sorted(by_node):
    rows = by_node[node]
    mems = [r["mem"] for r in rows]
    fds = [r["fds"] for r in rows]
    rsss = [r["rss"] for r in rows]
    mem_delta = mems[-1] - mems[0]
    fd_delta = fds[-1] - fds[0]
    mem_mono = is_monotonic_up(mems) and mem_delta > 64
    fd_mono = is_monotonic_up(fds) and fd_delta > 200
    mem_big = mem_delta > max(128, int(mems[0] * 0.25))
    fd_big = fd_delta > max(500, int(fds[0] * 0.50))
    leaked = mem_mono or fd_mono or mem_big or fd_big
    if leaked:
        leak_found = True
    report[node] = {
        "samples": len(rows),
        "mem_mib": {"start": mems[0], "end": mems[-1], "min": min(mems), "max": max(mems), "delta": mem_delta, "monotonic_leak": mem_mono or mem_big},
        "podraft_rss_kib": {"start": rsss[0], "end": rsss[-1], "min": min(rsss), "max": max(rsss), "delta": rsss[-1] - rsss[0]},
        "open_fds": {"start": fds[0], "end": fds[-1], "min": min(fds), "max": max(fds), "delta": fd_delta, "monotonic_leak": fd_mono or fd_big},
    }
    lines.append(f"{node:12s} | samples={len(rows)} | mem_mib={mems[0]}->{mems[-1]} (min={min(mems)} max={max(mems)} delta={mem_delta:+d}) | rss_kib={rsss[0]}->{rsss[-1]} | fds={fds[0]}->{fds[-1]} (delta={fd_delta:+d}) | leak={leaked}")

with open(json_path, "w") as f:
    json.dump({"leak_detected": leak_found, "nodes": report}, f, indent=2)
    f.write("\n")
with open(txt_path, "w") as f:
    f.write("\n".join(lines) + "\n")
print("\n".join(lines))
sys.exit(1 if leak_found else 0)
PY
then
  note "PASS memory and FD trend stable (no monotonic leak)"
else
  note "FAIL memory or FD monotonic leak detected (see $LAB/trend.txt)"
  fails=$((fails + 1))
fi

note "DONE failures=$fails churn_ok=$churn_ok churn_fail=$churn_fail"
(( fails == 0 ))
