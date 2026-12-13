#!/usr/bin/env bash
# First-milestone check (blueprint §12) against one running guest booted from
# signed test image A, through the real host broker:
#   boot A -> refuse bad requests -> stage signed B while a container runs
#   -> reboot into B -> roll back to A -> /var data survives throughout.
# Needs: SSH ("ssh" options in $GUEST_SSH), digests of B (signed) and C
# (unsigned) in the same repository. Appends one line per check to $RESULTS.
#
# A's digest is read from the guest: bootc re-packs layers when it installs
# from local container storage, so a fresh install reports another digest than
# the registry does for the same image.
set -uo pipefail
: "${GUEST_SSH:?}" "${DIGEST_B:?}" "${DIGEST_C:?}" "${RESULTS:?}"
REPO=host18.example.internal/artisan/os
BOOT_TIMEOUT="${BOOT_TIMEOUT:-3600}"
fails=0

g() { timeout "${T:-900}" $GUEST_SSH "$@" 2>/dev/null; }
note() { echo "$(date +%T) $*" | tee -a "$RESULTS"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then note "PASS $1"; else note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-400)"; fails=$((fails+1)); fi
}
wait_up() { # wait_up OLD_BOOT_ID -> prints the new boot ID
  local id end=$((SECONDS + BOOT_TIMEOUT))
  while (( SECONDS < end )); do
    id="$(T=90 g cat /proc/sys/kernel/random/boot_id)"
    [[ -n "$id" && "$id" != "$1" ]] && { T=1200 g 'sudo cloud-init status --wait' >/dev/null; echo "$id"; return 0; }
    sleep 10
  done
  return 1
}
# rpc USER JSON: one broker request over the real socket.
rpc() { T=3600 g "sudo -u $1 python3 -c '
import socket,sys
s=socket.socket(socket.AF_UNIX); s.connect(\"/run/artisan/host-broker.sock\")
s.sendall(sys.argv[1].encode()+b\"\\n\"); print(s.makefile().readline())' '$2' 2>&1"; }
booted() { g 'sudo bootc status --format=json' | jq -r '.status.booted.image.imageDigest'; }

boot0="$(wait_up none)" || { note "FAIL guest never came up"; exit 1; }
note "guest up, boot $boot0"
check "boots Rocky 10" "$(g cat /etc/rocky-release)" 'release 10\.'
DIGEST_A="$(booted)"
check "booted image is A" "$DIGEST_A $(g cat /usr/share/artisan/test-version)" '^sha256:[0-9a-f]{64} 0\.1\.0$'
check "SELinux enforcing" "$(g getenforce)" '^Enforcing$'
note "INFO failed units: $(g 'systemctl --failed --no-legend --plain' | awk '{print $1}' | xargs)"
check "machine ID generated" "$(g cat /etc/machine-id)" '^[0-9a-f]{32}$'
check "OS agent stays off until enrolled" "$(g systemctl is-enabled artisan-os-agent)" '^disabled$'
check "bootstrap refuses to run unconfigured" "$(g 'sudo journalctl -b -u artisan-bootstrap --no-pager')" 'hive_url is not configured'

check "broker: inspect as agent" "$(rpc artisan-os-agent '{"method":"Inspect"}')" "\"ok\":true.*$DIGEST_A"
check "broker: other users cannot connect" "$(rpc nobody '{"method":"Inspect"}')" 'Permission'
check "broker: unknown method denied" "$(rpc artisan-os-agent '{"method":"Exec"}')" 'denied by host broker policy'
check "broker: foreign repository denied" "$(rpc artisan-os-agent "{\"method\":\"Stage\",\"image\":\"quay.io/evil/os@$DIGEST_B\"}")" 'not allowlisted'
check "broker: tag denied" "$(rpc artisan-os-agent "{\"method\":\"Stage\",\"image\":\"$REPO:0.2.0\"}")" 'denied by host broker policy'
# Only meaningful together with "stage signed B" below: a broken signature
# lookup rejects every image with this same message.
check "unsigned image rejected" "$(rpc artisan-os-agent "{\"method\":\"Stage\",\"image\":\"$REPO@$DIGEST_C\"}")" '[Ss]ignature'

g 'echo keep-me | sudo tee /var/lib/artisan/milestone >/dev/null'
g 'sudo loginctl enable-linger tester'
g 'podman rm -f -t 0 workload' >/dev/null
g 'podman run -d --name workload docker.io/library/alpine:3.23 sleep infinity' >/dev/null
before="$(g "podman inspect workload --format '{{.State.Running}} {{.State.StartedAt}} {{.State.Pid}}'")"
check "rootless container runs" "$before" '^true '

note "staging B"
check "stage signed B" "$(rpc artisan-os-agent "{\"method\":\"Stage\",\"operation_id\":\"ms-stage\",\"image\":\"$REPO@$DIGEST_B\"}")" '"ok":true'
(( fails == 0 )) || { note "STOP before rebooting: failures=$fails"; exit 1; }
check "B is staged" "$(g 'sudo bootc status --format=json' | jq -r '.status.staged.image.imageDigest')" "$DIGEST_B"
check "still booted on A" "$(booted)" "$DIGEST_A"
check "workload untouched by staging" "$(g "podman inspect workload --format '{{.State.Running}} {{.State.StartedAt}} {{.State.Pid}}'")" "^$(sed 's/[+.]/\\&/g' <<<"$before")\$"

note "rebooting into B"
rpc artisan-os-agent '{"method":"Reboot","operation_id":"ms-activate"}' >/dev/null
boot1="$(wait_up "$boot0")" || { note "FAIL no boot after activation"; exit 1; }
check "booted image is B" "$(booted)" "$DIGEST_B"
check "version is 0.2.0" "$(g cat /usr/share/artisan/test-version)" '^0\.2\.0$'
check "/var kept after upgrade" "$(g sudo cat /var/lib/artisan/milestone)" '^keep-me$'
g 'echo written-on-B | sudo tee /var/lib/artisan/on-b >/dev/null'

note "rolling back"
check "broker: rollback" "$(rpc artisan-os-agent '{"method":"Rollback","operation_id":"ms-rollback"}')" '"ok":true'
rpc artisan-os-agent '{"method":"Reboot","operation_id":"ms-rollback"}' >/dev/null
wait_up "$boot1" >/dev/null || { note "FAIL no boot after rollback"; exit 1; }
check "booted image is A again" "$(booted)" "$DIGEST_A"
check "/var kept after rollback" "$(g sudo cat /var/lib/artisan/milestone /var/lib/artisan/on-b)" 'keep-me'
check "data written on B survives on A" "$(g sudo cat /var/lib/artisan/on-b)" '^written-on-B$'
check "SELinux still enforcing" "$(g getenforce)" '^Enforcing$'
note "DONE failures=$fails"
(( fails == 0 ))
