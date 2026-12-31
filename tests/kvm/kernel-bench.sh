#!/usr/bin/env bash
# Experimental K7 benchmark and vulnerability-delta harness (ADR 0008).
# Compares a digest-pinned default Rocky OS image against a digest-pinned
# upstream-kernel candidate in the same WSL QEMU/KVM lab:
#   A. Vulnerability delta with the same Grype DB + known kernel CVE proof
#   B. Benchmarks (RUNS=3 each): UEFI/BIOS boot time, idle memory, local
#      container start time, disk sequential write/read, guest<->host TCP.
#
# Lab evidence only (WSL QEMU/KVM lab evidence, not a Rocky 10 host gate).
# Never signs, pushes, publishes, promotes or adds vulnerability exceptions.
set -uo pipefail
# shellcheck source=../../scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../../scripts/lib.sh"
set +e

[[ "$KERNEL_FLAVOR" == upstream ]] || die "kernel-bench.sh is for KERNEL_FLAVOR=upstream only (got $KERNEL_FLAVOR)"
BASELINE_IMAGE="${BASELINE_IMAGE:-}"
UPSTREAM_IMAGE="${UPSTREAM_IMAGE:-}"
[[ "$BASELINE_IMAGE" =~ ^[a-z0-9./_-]+@sha256:[0-9a-f]{64}$ ]] || die "BASELINE_IMAGE must be a digest-pinned reference (name@sha256:<64 hex>)"
[[ "$UPSTREAM_IMAGE" =~ ^[a-z0-9./_-]+@sha256:[0-9a-f]{64}$ ]] || die "UPSTREAM_IMAGE must be a digest-pinned reference (name@sha256:<64 hex>)"
LAB="${LAB:-/var/tmp/artisan-kernel-bench}"
[[ "$LAB" != /mnt/* ]] || die "LAB must be on a Linux filesystem, not $LAB"
RUNS="${RUNS:-3}"
[[ "$RUNS" =~ ^[1-9][0-9]*$ ]] || die "RUNS must be a positive integer (got $RUNS)"
KEEP_DISKS="${KEEP_DISKS:-0}"
[[ "$KEEP_DISKS" == 0 || "$KEEP_DISKS" == 1 ]] || die "KEEP_DISKS must be 0 or 1 (got $KEEP_DISKS)"
MIN_FREE_GB="${MIN_FREE_GB:-30}"
[[ "$MIN_FREE_GB" =~ ^[0-9]+$ ]] || die "MIN_FREE_GB must be a whole number of GiB (got $MIN_FREE_GB)"
SKIP_VULN="${SKIP_VULN:-0}"
SKIP_BENCH="${SKIP_BENCH:-0}"
[[ "$SKIP_VULN" == 0 || "$SKIP_VULN" == 1 ]] || die "SKIP_VULN must be 0 or 1 (got $SKIP_VULN)"
[[ "$SKIP_BENCH" == 0 || "$SKIP_BENCH" == 1 ]] || die "SKIP_BENCH must be 0 or 1 (got $SKIP_BENCH)"

CONTAINER_IMAGE="${CONTAINER_IMAGE:-docker.io/library/alpine:3.22}"
BOOT_WAIT="${BOOT_WAIT:-300}"
OVMF="${OVMF:-/usr/share/edk2/ovmf}"
DISK_SIZE="${DISK_SIZE:-20G}"
SSH_PORT="${SSH_PORT:-2350}"
NET_PORT="${NET_PORT:-17550}"

for t in podman qemu-system-x86_64 qemu-img ssh ssh-keygen scp sha256sum jq syft grype go python3; do
  require_tool "$t"
done
[[ "$(podman info --format '{{.Host.Security.Rootless}}')" == false ]] || die "disk installation needs rootful podman"
[[ -w /dev/kvm ]] || die "/dev/kvm is not writable"

check_image() {
  local label="$1" ref="$2" want_upstream="$3"
  local want_digest="sha256:${ref##*@sha256:}"
  local actual flv
  actual="$(podman image inspect --format '{{.Digest}}' "$ref" 2>/dev/null)"
  [[ "$actual" == "$want_digest" ]] || die "$label ($ref) is not in local storage with that digest (found: ${actual:-none})"
  flv="$(podman image inspect --format '{{index .Labels "io.artisan.os.kernel-flavor"}}' "$ref" 2>/dev/null)"
  if [[ "$want_upstream" == 1 ]]; then
    [[ "$flv" == upstream ]] || die "$label ($ref) must be labeled io.artisan.os.kernel-flavor=upstream (found: ${flv:-none})"
  else
    [[ "$flv" != upstream ]] || die "$label ($ref) must not be labeled io.artisan.os.kernel-flavor=upstream"
  fi
}

check_image BASELINE_IMAGE "$BASELINE_IMAGE" 0
check_image UPSTREAM_IMAGE "$UPSTREAM_IMAGE" 1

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

mkdir -p "$LAB/vuln" "$LAB/bench"
: >"$LAB/.artisan-kernel-bench"
: >"$LAB/results.txt"
fails=0
note() { printf '%s %s\n' "$(date +%H:%M:%S)" "$*" | tee -a "$LAB/results.txt"; }

stop_guest() {
  local pidfile="$1" pid
  pid="$(cat "$pidfile" 2>/dev/null)" || return 0
  if [[ -r "/proc/$pid/cmdline" ]] && grep -q "artisan-kernel-bench-" < <(tr '\0' ' ' <"/proc/$pid/cmdline"); then
    kill "$pid" 2>/dev/null || true
    while kill -0 "$pid" 2>/dev/null; do sleep 1; done
  fi
  rm -f "$pidfile"
}

cleanup_all() {
  local pf
  for pf in "$LAB"/bench/*.pid; do
    [[ -e "$pf" ]] && stop_guest "$pf"
  done
  if [[ "$KEEP_DISKS" == 0 && -e "$LAB/.artisan-kernel-bench" ]]; then
    find "$LAB/bench" -type f \( -name '*.raw' -o -name '*.qcow2' -o -name '*.vars' -o -name 'container.tar' \) -delete 2>/dev/null || true
  fi
}
trap cleanup_all EXIT

# ---- Stage A: Vulnerability delta and kernel CVE matching proof ----
if [[ "$SKIP_VULN" == 0 ]]; then
  export GRYPE_DB_AUTO_UPDATE=false
  note "Stage A: recording Grype DB status"
  grype db status >"$LAB/vuln/grype-db-status.txt" 2>&1 || { note "FAIL grype db status"; fails=$((fails + 1)); }
  if ! systemctl is-active --quiet podman.socket 2>/dev/null; then
    systemctl start podman.socket 2>/dev/null || true
  fi

  note "Stage A: known kernel CVE proof (6.6.1-artisan.1.x86_64 -> CVE-2024-1086)"
  cat >"$LAB/vuln/proof-raw.syft.json" <<'JSON'
{
  "artifacts": [
    {
      "id": "proof-kcore-rpm",
      "name": "artisan-kernel-core",
      "version": "6.6.1-artisan.1",
      "type": "rpm",
      "purl": "pkg:rpm/rocky/artisan-kernel-core@6.6.1-artisan.1?arch=x86_64&distro=rocky-10.3",
      "cpes": [{"cpe": "cpe:2.3:a:artisan:artisan-kernel-core:6.6.1-artisan.1:*:*:*:*:*:*:*", "source": "syft-generated"}]
    },
    {
      "id": "proof-lk",
      "name": "linux-kernel",
      "version": "6.6.1-artisan.1.x86_64",
      "type": "linux-kernel",
      "purl": "pkg:generic/linux-kernel@6.6.1-artisan.1.x86_64",
      "cpes": [{"cpe": "cpe:2.3:o:linux:linux_kernel:6.6.1-artisan.1.x86_64:*:*:*:*:*:*:*", "source": "nvd-cpe-dictionary"}]
    }
  ],
  "artifactRelationships": [
    {
      "parent": "proof-kcore-rpm",
      "child": "proof-lk",
      "type": "ownership-by-file-overlap",
      "metadata": {"files": ["/usr/lib/modules/6.6.1-artisan.1.x86_64/vmlinuz"]}
    }
  ],
  "distro": {"prettyName": "Rocky Linux 10.3", "name": "Rocky Linux", "id": "rocky", "idLike": ["rhel", "centos", "fedora"], "versionID": "10.3"},
  "schema": {"version": "16.0.29", "url": "https://raw.githubusercontent.com/anchore/syft/main/schema/json/schema-16.0.29.json"}
}
JSON
  grype "sbom:$LAB/vuln/proof-raw.syft.json" --config "$ROOT/security/grype.yaml" -o json >"$LAB/vuln/proof-raw-vuln.json" 2>"$LAB/vuln/proof-raw.err"
  raw_n="$(jq '.matches | length' "$LAB/vuln/proof-raw-vuln.json")"
  (cd "$ROOT" && go run ./cmd/artisan-kernel-delta prepare-sbom -in "$LAB/vuln/proof-raw.syft.json" -out "$LAB/vuln/proof-prepared.syft.json") >>"$LAB/results.txt" 2>&1
  grype "sbom:$LAB/vuln/proof-prepared.syft.json" --config "$ROOT/security/grype.yaml" -o json >"$LAB/vuln/proof-prepared-vuln.json" 2>"$LAB/vuln/proof-prepared.err"
  prep_n="$(jq '.matches | length' "$LAB/vuln/proof-prepared-vuln.json")"
  has_cve="$(jq '[.matches[] | select(.vulnerability.id == "CVE-2024-1086")] | length' "$LAB/vuln/proof-prepared-vuln.json")"
  printf 'raw_matches=%s prepared_matches=%s CVE-2024-1086_matches=%s\n' "$raw_n" "$prep_n" "$has_cve" >"$LAB/vuln/kernel-cve-proof.txt"
  if [[ "$raw_n" == 0 && "$prep_n" -gt 0 && "$has_cve" -gt 0 ]]; then
    note "PASS kernel CVE proof: raw=$raw_n prepared=$prep_n CVE-2024-1086=$has_cve"
  else
    note "FAIL kernel CVE proof: raw=$raw_n prepared=$prep_n CVE-2024-1086=$has_cve"
    fails=$((fails + 1))
  fi

  note "Stage A: generating Syft SBOMs for Rocky and Upstream"
  SYFT_GOLANG_CAPTURE_SYMBOLS=all syft scan "podman:$BASELINE_IMAGE" -o "syft-json=$LAB/vuln/rocky.syft.json" 2>"$LAB/vuln/rocky-syft.err" || { note "FAIL syft rocky"; fails=$((fails + 1)); }
  SYFT_GOLANG_CAPTURE_SYMBOLS=all syft scan "podman:$UPSTREAM_IMAGE" -o "syft-json=$LAB/vuln/upstream.syft.json" 2>"$LAB/vuln/upstream-syft.err" || { note "FAIL syft upstream"; fails=$((fails + 1)); }
  (cd "$ROOT" && go run ./cmd/artisan-kernel-delta prepare-sbom -in "$LAB/vuln/upstream.syft.json" -out "$LAB/vuln/upstream-scan.syft.json") >>"$LAB/results.txt" 2>&1 || { note "FAIL prepare-sbom upstream"; fails=$((fails + 1)); }

  note "Stage A: scanning both images with the same Grype DB"
  grype "sbom:$LAB/vuln/rocky.syft.json" --config "$ROOT/security/grype.yaml" -o json >"$LAB/vuln/rocky-vuln.json" 2>"$LAB/vuln/rocky-grype.err" || { note "FAIL grype rocky"; fails=$((fails + 1)); }
  grype "sbom:$LAB/vuln/upstream-scan.syft.json" --config "$ROOT/security/grype.yaml" -o json >"$LAB/vuln/upstream-vuln.json" 2>"$LAB/vuln/upstream-grype.err" || { note "FAIL grype upstream"; fails=$((fails + 1)); }

  note "Stage A: computing vulnerability delta"
  if (cd "$ROOT" && go run ./cmd/artisan-kernel-delta delta -rocky "$LAB/vuln/rocky-vuln.json" -upstream "$LAB/vuln/upstream-vuln.json" -out-json "$LAB/vuln/delta.json" -out-txt "$LAB/vuln/delta.txt") >"$LAB/vuln/delta-stdout.txt" 2>&1; then
    note "PASS vulnerability delta written to $LAB/vuln/delta.txt"
  else
    note "FAIL vulnerability delta"
    fails=$((fails + 1))
  fi
fi

# ---- Stage B: Benchmarks ----
if [[ "$SKIP_BENCH" == 0 ]]; then
  ssh-keygen -q -t ed25519 -N "" -f "$LAB/bench/key" <<<y >/dev/null 2>&1 || true
  ssh_opts=(-o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o ConnectTimeout=5 -i "$LAB/bench/key" -p "$SSH_PORT")
  q() { ssh "${ssh_opts[@]}" root@127.0.0.1 "$@"; }


  install_disk() {
    local flavor="$1" ref="$2" dir="$LAB/bench/$1"
    mkdir -p "$dir"
    note "Stage B [$flavor]: installing $ref to $DISK_SIZE raw disk"
    truncate -s "$DISK_SIZE" "$dir/disk.raw"
    podman run --rm --privileged --pid=host --security-opt label=type:unconfined_t \
      -v /dev:/dev -v /var/lib/containers:/var/lib/containers \
      -v "$dir:/out" -v "$LAB/bench/key.pub:/key.pub:ro" \
      "$ref" bootc install to-disk --via-loopback --generic-image --wipe \
      --filesystem ext4 --karg console=tty0 --karg console=ttyS0,115200n8 --root-ssh-authorized-keys /key.pub /out/disk.raw >"$dir/install.log" 2>&1 || return 1
    qemu-img convert -f raw -O qcow2 "$dir/disk.raw" "$dir/disk.qcow2"
    sha256sum "$dir/disk.raw" "$dir/disk.qcow2" >"$dir/disk.sha256"
    if [[ "$KEEP_DISKS" == 0 ]]; then rm -f "$dir/disk.raw"; fi
  }

  start_vm() {
    local flavor="$1" fw="$2" run_id="$3" dir="$LAB/bench/$1"
    local overlay="$dir/${fw}-run${run_id}.qcow2" pidfile="$LAB/bench/${flavor}-${fw}-run${run_id}.pid"
    local fw_args=()
    qemu-img create -q -f qcow2 -F qcow2 -b "$dir/disk.qcow2" "$overlay"
    if [[ "$fw" == uefi ]]; then
      cp "$OVMF/OVMF_VARS.fd" "$dir/${fw}-run${run_id}.vars"
      fw_args=(-machine q35 -drive "if=pflash,format=raw,readonly=on,file=$OVMF/OVMF_CODE.fd" -drive "if=pflash,format=raw,file=$dir/${fw}-run${run_id}.vars")
    else
      fw_args=(-machine pc)
    fi
    # shellcheck disable=SC2054
    local cmd=(qemu-system-x86_64 -name "artisan-kernel-bench-${flavor}-${fw}-${run_id}" -enable-kvm "${fw_args[@]}" -cpu host -m 4096 -smp 4
      -drive "file=$overlay,if=virtio,format=qcow2"
      -netdev "user,id=user,hostfwd=tcp:127.0.0.1:${SSH_PORT}-:22" -device virtio-net-pci,netdev=user
      -display none -serial "file:$dir/${fw}-run${run_id}.console"
      -daemonize -pidfile "$pidfile")
    "${cmd[@]}" >"$dir/${fw}-run${run_id}-qemu.out" 2>&1
  }

  wait_ssh() {
    local deadline=$((SECONDS + BOOT_WAIT))
    while (( SECONDS < deadline )); do
      if q true 2>/dev/null; then return 0; fi
      sleep 2
    done
    return 1
  }

  wait_boot_complete() {
    local deadline=$((SECONDS + 120)) out
    while (( SECONDS < deadline )); do
      out="$(q 'systemd-analyze 2>&1' </dev/null)"
      if grep -q 'Startup finished in' <<<"$out"; then
        printf '%s\n' "$out"
        return 0
      fi
      sleep 2
    done
    return 1
  }

  run_net_host_server() {
    local port="$1" bytes="$2"
    python3 - "$port" "$bytes" >/dev/null 2>&1 <<'PY' &
import socket, sys
port, total = int(sys.argv[1]), int(sys.argv[2])
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", port))
s.listen(2)
s.settimeout(60)
c1, _ = s.accept()
c1.settimeout(60)
rem = total
while rem > 0:
    d = c1.recv(min(262144, rem))
    if not d:
        break
    rem -= len(d)
c1.sendall(b"OK")
c1.close()
c2, _ = s.accept()
c2.settimeout(60)
chunk = b"\0" * 262144
rem = total
while rem > 0:
    n = min(len(chunk), rem)
    c2.sendall(chunk[:n])
    rem -= n
c2.close()
s.close()
PY
    NET_SRV_PID="$!"
  }

  bench_flavor() {
    local flavor="$1" ref="$2" dir="$LAB/bench/$1"
    install_disk "$flavor" "$ref" || { note "FAIL install_disk $flavor"; fails=$((fails + 1)); return; }

    local i sa_out selinux uname_r srv_pid net_bytes=134217728
    for ((i = 1; i <= RUNS; i++)); do
      note "Stage B [$flavor]: UEFI run $i/$RUNS"
      start_vm "$flavor" uefi "$i"
      if ! wait_ssh; then
        note "FAIL $flavor uefi run $i SSH timeout"; fails=$((fails + 1))
        stop_guest "$LAB/bench/${flavor}-uefi-run${i}.pid"
        continue
      fi
      sa_out="$(wait_boot_complete)" || sa_out="TIMEOUT"
      printf '%s\n' "$sa_out" >"$dir/uefi-run${i}-boot.txt"
      selinux="$(q getenforce </dev/null)"
      uname_r="$(q 'uname -r' </dev/null)"
      if [[ "$selinux" != Enforcing ]]; then
        note "FAIL $flavor uefi run $i SELinux=$selinux"; fails=$((fails + 1))
      fi
      sleep 5
      q 'grep -E "^(MemTotal|MemFree|MemAvailable):" /proc/meminfo' </dev/null >"$dir/uefi-run${i}-mem.txt"

      q "podman pull -q $CONTAINER_IMAGE >/dev/null && podman run --rm $CONTAINER_IMAGE /bin/true && python3 -c 'import subprocess,time; t0=time.monotonic(); subprocess.check_call([\"podman\",\"run\",\"--rm\",\"$CONTAINER_IMAGE\",\"/bin/true\"]); print(f\"{(time.monotonic()-t0)*1000:.2f}\")'" </dev/null >"$dir/uefi-run${i}-container.txt"

      q 'python3 - <<PY
import os, subprocess, time
p = "/var/tmp/bench.bin"
t0 = time.monotonic()
subprocess.check_call(["dd", "if=/dev/zero", f"of={p}", "bs=1M", "count=256", "conv=fdatasync"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
w_sec = time.monotonic() - t0
subprocess.check_call(["sync"])
with open("/proc/sys/vm/drop_caches", "w") as f:
    f.write("3\n")
t1 = time.monotonic()
subprocess.check_call(["dd", f"if={p}", "of=/dev/null", "bs=1M"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
r_sec = time.monotonic() - t1
os.remove(p)
print(f"write_mibs={256.0/w_sec:.2f} read_mibs={256.0/r_sec:.2f} write_s={w_sec:.3f} read_s={r_sec:.3f}")
PY' </dev/null >"$dir/uefi-run${i}-disk.txt"

      run_net_host_server "$NET_PORT" "$net_bytes"
      srv_pid="$NET_SRV_PID"
      sleep 1
      q "python3 - $NET_PORT $net_bytes <<'PY'
import socket, sys, time
port, total = int(sys.argv[1]), int(sys.argv[2])
chunk = b'\0' * 262144
s1 = socket.create_connection(('198.19.9.2', port), timeout=30)
t0 = time.monotonic()
rem = total
while rem > 0:
    n = min(len(chunk), rem)
    s1.sendall(chunk[:n])
    rem -= n
s1.recv(2)
up_s = time.monotonic() - t0
s1.close()
s2 = socket.create_connection(('198.19.9.2', port), timeout=30)
t1 = time.monotonic()
rem = total
while rem > 0:
    d = s2.recv(min(262144, rem))
    if not d:
        break
    rem -= len(d)
dn_s = time.monotonic() - t1
s2.close()
print(f'tx_mbps={(total*8/1e6)/up_s:.2f} rx_mbps={(total*8/1e6)/dn_s:.2f} tx_s={up_s:.3f} rx_s={dn_s:.3f}')
PY" </dev/null >"$dir/uefi-run${i}-net.txt"
      wait "$srv_pid" 2>/dev/null || true

      printf 'uname=%s selinux=%s\n' "$uname_r" "$selinux" >"$dir/uefi-run${i}-meta.txt"
      stop_guest "$LAB/bench/${flavor}-uefi-run${i}.pid"
      if [[ "$KEEP_DISKS" == 0 ]]; then
        rm -f "$dir/uefi-run${i}.qcow2" "$dir/uefi-run${i}.vars"
      fi
    done

    for ((i = 1; i <= RUNS; i++)); do
      note "Stage B [$flavor]: BIOS run $i/$RUNS"
      start_vm "$flavor" bios "$i"
      if ! wait_ssh; then
        note "FAIL $flavor bios run $i SSH timeout"; fails=$((fails + 1))
        stop_guest "$LAB/bench/${flavor}-bios-run${i}.pid"
        continue
      fi
      sa_out="$(wait_boot_complete)" || sa_out="TIMEOUT"
      printf '%s\n' "$sa_out" >"$dir/bios-run${i}-boot.txt"
      selinux="$(q getenforce </dev/null)"
      uname_r="$(q 'uname -r' </dev/null)"
      if [[ "$selinux" != Enforcing ]]; then
        note "FAIL $flavor bios run $i SELinux=$selinux"; fails=$((fails + 1))
      fi
      printf 'uname=%s selinux=%s\n' "$uname_r" "$selinux" >"$dir/bios-run${i}-meta.txt"
      stop_guest "$LAB/bench/${flavor}-bios-run${i}.pid"
      if [[ "$KEEP_DISKS" == 0 ]]; then
        rm -f "$dir/bios-run${i}.qcow2"
      fi
    done

    if [[ "$KEEP_DISKS" == 0 ]]; then rm -f "$dir/disk.qcow2"; fi
  }

  bench_flavor rocky "$BASELINE_IMAGE"
  bench_flavor upstream "$UPSTREAM_IMAGE"

  python3 - "$LAB/bench" "$RUNS" <<'PY' >"$LAB/bench/summary.txt"
import json, pathlib, re, statistics, sys
root = pathlib.Path(sys.argv[1])
runs = int(sys.argv[2])
def parse_sec(s):
    m = re.match(r"(?:(\d+)min\s+)?([\d.]+)(ms|s)", s.strip())
    if not m:
        return None
    mins = int(m.group(1) or 0)
    val = float(m.group(2))
    if m.group(3) == "ms":
        val /= 1000.0
    return round(mins * 60.0 + val, 3)
def parse_boot(txt):
    m = re.search(r"=\s*([^\n]+)", txt)
    return parse_sec(m.group(1)) if m else None
summary = {}
for flv in ("rocky", "upstream"):
    d = root / flv
    metrics = {
        "uefi_boot_s": [], "bios_boot_s": [], "idle_mem_used_mib": [],
        "container_start_ms": [], "disk_write_mibs": [], "disk_read_mibs": [],
        "net_tx_mbps": [], "net_rx_mbps": []
    }
    for i in range(1, runs + 1):
        p = d / f"uefi-run{i}-boot.txt"
        if p.exists():
            t = parse_boot(p.read_text())
            if t is not None: metrics["uefi_boot_s"].append(t)
        p = d / f"bios-run{i}-boot.txt"
        if p.exists():
            t = parse_boot(p.read_text())
            if t is not None: metrics["bios_boot_s"].append(t)
        p = d / f"uefi-run{i}-mem.txt"
        if p.exists():
            kv = dict(line.split()[:2] for line in p.read_text().splitlines() if line.strip())
            if "MemTotal:" in kv and "MemAvailable:" in kv:
                used = (int(kv["MemTotal:"]) - int(kv["MemAvailable:"])) / 1024.0
                metrics["idle_mem_used_mib"].append(round(used, 2))
        p = d / f"uefi-run{i}-container.txt"
        if p.exists() and p.read_text().strip():
            metrics["container_start_ms"].append(float(p.read_text().strip().splitlines()[-1]))
        p = d / f"uefi-run{i}-disk.txt"
        if p.exists():
            kv = dict(tok.split("=") for tok in p.read_text().strip().split() if "=" in tok)
            if "write_mibs" in kv: metrics["disk_write_mibs"].append(float(kv["write_mibs"]))
            if "read_mibs" in kv: metrics["disk_read_mibs"].append(float(kv["read_mibs"]))
        p = d / f"uefi-run{i}-net.txt"
        if p.exists():
            kv = dict(tok.split("=") for tok in p.read_text().strip().split() if "=" in tok)
            if "tx_mbps" in kv: metrics["net_tx_mbps"].append(float(kv["tx_mbps"]))
            if "rx_mbps" in kv: metrics["net_rx_mbps"].append(float(kv["rx_mbps"]))
    summary[flv] = {
        k: {"raw": v, "median": round(statistics.median(v), 3) if v else None}
        for k, v in metrics.items()
    }
(root / "summary.json").write_text(json.dumps(summary, indent=2) + "\n")
print("WSL QEMU/KVM lab benchmark summary (not a Rocky 10 host gate)")
for k in ("uefi_boot_s", "bios_boot_s", "idle_mem_used_mib", "container_start_ms", "disk_write_mibs", "disk_read_mibs", "net_tx_mbps", "net_rx_mbps"):
    r = summary["rocky"][k]
    u = summary["upstream"][k]
    print(f"{k:20s} | rocky median={r['median']} raw={r['raw']} | upstream median={u['median']} raw={u['raw']}")
PY
  note "PASS benchmark summary written to $LAB/bench/summary.txt"
fi

note "DONE failures=$fails"
(( fails == 0 ))
