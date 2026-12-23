#!/usr/bin/env bash
# Disposable guests on a private network for the cluster tests beside this file.
# Set before sourcing: IMAGE, LAB, CLUSTER_NET, SSH_BASE, API_BASE and, indexed
# from 1, NAMES, ips and VCPUS; BASES when guests differ in their image. Guest N answers SSH on port SSH_BASE+N and its
# Hive API on API_BASE+N of the host's loopback.
# shellcheck disable=SC2154
RESULTS="${RESULTS:-$LAB/results.txt}"
# Nested KVM on a busy host is slow: a boot can take an hour. WAIT is the limit
# for everything else that has to settle. Hive's leader lease is 10 seconds, so
# a starved control-plane guest keeps losing it and answers only now and then;
# such guests get more CPUs, and API checks repeat until they match.
BOOT_TIMEOUT="${BOOT_TIMEOUT:-7200}"
WAIT="${WAIT:-5400}"
OVMF="${OVMF:-/usr/share/edk2/ovmf}"
GUESTS=("${!NAMES[@]}"); GUESTS=("${GUESTS[@]:1}")
fails=0

die() { echo "error: $*" >&2; exit 1; }
for t in podman qemu-system-x86_64 qemu-img genisoimage ssh-keygen jq curl; do command -v "$t" >/dev/null || die "$t is required"; done
[[ "$(id -u)" == 0 ]] || die "must run as root"

# guest_pid N: the PID of guest N's QEMU, checked against its command line.
guest_pid() {
  local pid; pid="$(cat "$LAB/$1.pid" 2>/dev/null)" || return 1
  [[ -r "/proc/$pid/cmdline" ]] && grep -qxF "$LAB/$1.pid" < <(tr '\0' '\n' <"/proc/$pid/cmdline") && echo "$pid"
}
power_off() { # power_off N [SIGNAL]: like pulling the plug
  local pid; pid="$(guest_pid "$1")" || return 0
  kill "${2:--TERM}" "$pid"; while kill -0 "$pid" 2>/dev/null; do sleep 1; done
}
stop_guests() { local n; for n in "${GUESTS[@]}"; do power_off "$n"; done; }
stop_guests
if [[ -e "$LAB" ]]; then
  [[ -e "$LAB/.artisan-cluster-test" ]] || die "$LAB exists and is not a test directory"
  rm -rf "$LAB"
fi
install -d -m 0700 "$LAB" && touch "$LAB/.artisan-cluster-test"
: >"$RESULTS"
trap '[[ "${KEEP_GUESTS:-0}" == 1 ]] || stop_guests' EXIT

note() { echo "$(date +%T) $*" | tee -a "$RESULTS"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then note "PASS $1"; else note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-600)"; fails=$((fails+1)); fi
}
until_ok() { # until_ok SECONDS COMMAND...: poll until the command succeeds
  local end=$((SECONDS + $1)); shift
  until "$@"; do (( SECONDS < end )) || return 1; sleep 5; done
}
eventually() { # eventually NAME EXPECTED-REGEX COMMAND...: check what the command prints, once it matches or WAIT is over
  local name="$1" want="$2" got="" end=$((SECONDS + WAIT)); shift 2
  while got="$("$@" 2>&1)"; ! grep -qE -- "$want" <<<"$got" && (( SECONDS < end )); do sleep 10; done
  check "$name" "$got" "$want"
}
on() { # on N COMMAND: run a command in guest N, stdin passed through
  local n="$1"; shift
  timeout "${T:-900}" ssh -q -i "$LAB/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o ConnectTimeout=60 -p "$((SSH_BASE + n))" tester@127.0.0.1 "$@"
}
q() { on "$@" </dev/null 2>&1; }

make_disk() { # make_disk [IMAGE NAME]: install an image to the disk $LAB/NAME.raw
  local image="${1:-$IMAGE}" name="${2:-base}"
  note "installing $image to a disk"
  truncate -s 20G "$LAB/$name.raw"
  podman run --rm --privileged --pid=host --security-opt label=disable -v /dev:/dev \
    -v /var/lib/containers:/var/lib/containers -v "$LAB:/out" "$image" \
    bootc install to-disk --generic-image --via-loopback --skip-fetch-check --filesystem ext4 --wipe "/out/$name.raw" \
    >"$LAB/install.log" 2>&1 || { tail -n 20 "$LAB/install.log" >&2; die "bootc install failed"; }
}

make_guest() { # make_guest N: its disk (of ${BASES[N]}, or base), firmware variables and seed
  local n="$1" name="${NAMES[$1]}"
  qemu-img create -q -f qcow2 -F raw -b "$LAB/${BASES[$1]:-base}.raw" "$LAB/$n.qcow2" 30G
  cp "$OVMF/OVMF_VARS.fd" "$LAB/$n.vars"
  mkdir "$LAB/seed$n"
  # local-hostname: without it Rocky's cloud-init names the guest "localhost".
  printf 'instance-id: %s\nlocal-hostname: %s\n' "$name" "$name" >"$LAB/seed$n/meta-data"
  cat >"$LAB/seed$n/user-data" <<UD
#cloud-config
users:
  - name: tester
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    ssh_authorized_keys: ["$(cat "$LAB/key.pub")"]
ssh_pwauth: false
UD
  cat >"$LAB/seed$n/network-config" <<NET
version: 2
ethernets:
  user:
    match: {macaddress: "52:54:00:78:01:0$n"}
    dhcp4: true
  cluster:
    match: {macaddress: "52:54:00:78:00:0$n"}
    addresses: [${ips[$n]}/24]
NET
  genisoimage -quiet -output "$LAB/seed$n.iso" -volid cidata -joliet -rock "$LAB/seed$n"
}
power_on() { # power_on N
  local n="$1"
  qemu-system-x86_64 -name "${NAMES[$n]}" -enable-kvm -machine q35 -cpu host -m 4096 -smp "${VCPUS[$n]}" \
    -drive "if=pflash,format=raw,readonly=on,file=$OVMF/OVMF_CODE.fd" -drive "if=pflash,format=raw,file=$LAB/$n.vars" \
    -drive "file=$LAB/$n.qcow2,if=virtio,format=qcow2,cache=unsafe" -drive "file=$LAB/seed$n.iso,if=virtio,format=raw,readonly=on" \
    -netdev "user,id=user,hostfwd=tcp:127.0.0.1:$((SSH_BASE + n))-:22,hostfwd=tcp:127.0.0.1:$((API_BASE + n))-:7480" \
    -device "virtio-net-pci,netdev=user,mac=52:54:00:78:01:0$n" \
    -netdev "socket,id=cluster,mcast=$CLUSTER_NET,localaddr=127.0.0.1" -device "virtio-net-pci,netdev=cluster,mac=52:54:00:78:00:0$n" \
    -display none -vga none -serial "file:$LAB/$n.console" -daemonize -pidfile "$LAB/$n.pid"
}
boot_id() { T=90 q "$1" cat /proc/sys/kernel/random/boot_id; }
up() { [[ "$(boot_id "$1")" =~ ^[0-9a-f-]{36}$ ]]; }
rebooted() { local id; id="$(boot_id "$1")"; [[ "$id" =~ ^[0-9a-f-]{36}$ && "$id" != "$2" ]]; } # rebooted N OLD-BOOT-ID
has_address() { [[ "$(T=90 q "$1" ip -4 -br address)" == *"${ips[$1]}/24"* ]]; }

install_image() { # install the image once, for the disks of all guests
  ssh-keygen -q -t ed25519 -N '' -f "$LAB/key"
  make_disk
}
first_boot() { # first_boot N...: boot new guests together and wait for them
  local n
  for n in "$@"; do make_guest "$n"; power_on "$n"; done
  for n in "$@"; do
    until_ok "$BOOT_TIMEOUT" up "$n" || die "guest $n did not boot (its journal is on $LAB/$n.qcow2)"
    T="$BOOT_TIMEOUT" q "$n" sudo cloud-init status --wait >/dev/null
    until_ok "$WAIT" has_address "$n" || die "guest $n has no cluster address"
    note "guest $n up: $(q "$n" hostname)"
  done
}

use_api() { API="https://127.0.0.1:$((API_BASE + $1))"; } # use_api N: talk to guest N's Hive
hive() { # hive METHOD PATH [BODY [CONTENT-TYPE]]
  curl -sS --max-time 120 --cacert "$LAB/ca.crt" -X "$1" "$API$2" -H "Authorization: Bearer $TOKEN" \
    -H "Content-Type: ${4:-application/json}" ${3:+--data-binary "$3"}
}
osnode() { hive GET "/api/v1/os/nodes/$1" | jq -r "$2"; }
node_status() { hive GET "/api/v1/nodes/$1" | jq -r .status; }
gates() { osnode "$1" '"boot=\(.status.boot_id) stale=\(.stale) " + ([.status.health[]? | "\(.name)=\(.passed)"] | join(" "))'; }
# shellcheck disable=SC2034
healthy='^boot=[^ ]+ stale=false( [^ ]+=true)+$'

ports_open() { # ports_open FROM TO: whether 7480, 2379 and 2380 of guest TO answer guest FROM
  local p
  for p in 7480 2379 2380; do q "$1" "timeout 20 bash -c '</dev/tcp/${ips[$2]}/$p' 2>/dev/null && echo open || echo closed"; done | xargs
}
failed_units() { q "$1" 'systemctl --failed --no-legend --plain | wc -l; systemctl --failed --no-legend --plain'; }
