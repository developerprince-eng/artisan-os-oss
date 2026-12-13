#!/usr/bin/env bash
# End-to-end check against one guest and a real Hive control plane: the guest
# enrolls by itself on first boot, then Hive drives three rollouts on it:
#   C  unsigned                    -> Halted while staging, node not disturbed
#   B  good                        -> Completed, one reboot, uncordoned
#   D  boots, Hive daemon missing  -> rolled back to B, stays cordoned
# Appends one line per check and per phase change to $RESULTS.
#
# The guest's cloud-init metadata must set local-hostname to $NODE: without it
# cloud-init on Rocky names the machine "localhost" and it never enrolls.
#
# GUEST_SSH  ssh command for the guest        HIVE, TOKEN  API URL, admin token
# NODE       the guest's node name            DIGEST_B/C/D image digests
set -uo pipefail
: "${GUEST_SSH:?}" "${HIVE:?}" "${TOKEN:?}" "${NODE:?}" "${DIGEST_B:?}" "${DIGEST_C:?}" "${DIGEST_D:?}" "${RESULTS:?}"
REPO=host18.example.internal/artisan/os
fails=0

g() { timeout "${T:-600}" $GUEST_SSH "$@" 2>/dev/null; }
hive() { # hive METHOD PATH [BODY]
  curl -sS --max-time 30 -X "$1" "$HIVE/api/v1$2" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' ${3:+--data-binary "$3"}
}
note() { echo "$(date +%T) $*" | tee -a "$RESULTS"; }
check() { # check NAME ACTUAL EXPECTED-REGEX
  if grep -qE -- "$3" <<<"$2"; then note "PASS $1"; else note "FAIL $1: got: $(tr '\n' ' ' <<<"$2" | cut -c1-500)"; fails=$((fails+1)); fi
}
osnode() { hive GET "/os/nodes/$NODE" | jq -r "$1"; }
until_ok() { # until_ok SECONDS COMMAND...: poll until the command succeeds
  local end=$((SECONDS + $1)); shift
  until "$@"; do (( SECONDS < end )) || return 1; sleep 10; done
}
enrolled() { [[ "$(osnode '.status.booted.digest // empty')" == sha256:* ]]; }
healthy() { [[ "$(osnode '[.stale, (.status.health // [] | length > 0 and all(.passed))] | @csv')" == "false,true" ]]; }
ready() { [[ "$(hive GET "/nodes/$NODE" | jq -r .status)" == "${1:-Ready}" ]]; }

# rollout NAME DIGEST VERSION: register a release, roll it out, follow it.
rollout() {
  local last="" now end=$((SECONDS + ${ROLLOUT_TIMEOUT:-9000}))
  hive PUT "/os/releases/$1" "$(jq -n --arg i "$REPO@$2" --arg v "$3" '{api_version:"os.artisan.io/v1alpha1",os_version:$v,rocky_version:"10.3",architecture:"x86_64",image:$i,min_protocol:1,max_protocol:1,rollback_safe:true,channel:"dev"}')" | jq -e .name >/dev/null || { note "FAIL register release $1"; fails=$((fails+1)); return; }
  hive PUT "/os/rollouts/$1" "$(jq -n --arg r "$1" --arg n "$NODE" '{release:$r,nodes:[$n],policy:{max_unavailable:1,observation_window:"1m",auto_rollback:true,canary_approval:false,stage_timeout:"60m",drain_timeout:"10m",reboot_timeout:"45m",validate_timeout:"10m"}}')" | jq -e .name >/dev/null || { note "FAIL create rollout $1"; fails=$((fails+1)); return; }
  while (( SECONDS < end )); do
    now="$(hive GET "/os/rollouts/$1" | jq -r '"\(.phase) / \(.nodes[0].phase)"')"
    [[ "$now" == "$last" ]] || { note "  $1: $now: $(hive GET "/os/rollouts/$1" | jq -r '.nodes[0].message' | cut -c1-260)"; last="$now"; }
    case "$now" in Completed*|Halted*|Paused*|Aborted*) return ;; esac
    sleep 5
  done
  note "FAIL rollout $1 timed out"; fails=$((fails+1))
}
result() { hive GET "/os/rollouts/$1" | jq -r '"\(.phase) \(.nodes[0].phase) \(.nodes[0].message)"'; }
cordoned() { hive GET "/nodes/$NODE" | jq -r .unschedulable; }
boots() { g 'sudo journalctl --list-boots -q --no-pager' | wc -l; }

note "waiting for $NODE to enroll by itself"
until_ok "${ENROLL_TIMEOUT:-3600}" enrolled || { note "FAIL node never enrolled"; exit 1; }
check "node enrolled as worker" "$(osnode .role)" '^worker$'
check "enrollment token is used up" "$(hive GET /os/enrollment-tokens | jq length)" '^0$'
until_ok 900 ready; check "node is Ready in Hive" "$(hive GET "/nodes/$NODE" | jq -r .status)" '^Ready$'
until_ok 900 healthy; check "all health gates pass" "$(osnode '[.status.health[] | "\(.name)=\(.passed)"] | join(" ")')" '^([^ ]+=true ?)+$'
check "token file removed from the node" "$(g 'sudo ls /etc/artisan')" '^bootstrap.json'
check "no token left on the node" "$(g 'sudo test -e /etc/artisan/enrollment.token && echo present || echo absent')" '^absent$'
check "agent runs unprivileged" "$(g 'ps -o user= -C artisan-os-agent')" '^artisan'
start="$(osnode .status.booted.digest)"; boots0="$(boots)"

# The control-plane role is not exercised by a worker: start etcd by hand.
g 'sudo systemctl start etcd' >/dev/null
check "etcd runs, named after the node" "$(g 'etcdctl member list; etcdctl endpoint health 2>&1; systemctl is-active etcd' | xargs)" "$NODE.*is healthy.*active"
g 'sudo systemctl stop etcd; sudo find /var/lib/etcd -mindepth 1 -delete' >/dev/null

# An image-based root filesystem is always full; that must not taint the node.
check "node has no taints" "$(hive GET "/nodes/$NODE" | jq -c '.taints // []')" '^\[\]$'

# Hive runs a container here. It is removed again before the rollouts: this
# cluster has nowhere else to move it, so a drain would rightly pause.
curl -sS --max-time 30 -X PUT "$HIVE/api/v1/deployments/e2e" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/yaml' --data-binary @- >/dev/null <<YAML
services:
  web:
    image: docker.io/library/nginx:alpine
    labels:
      podraft.node.selector: "$NODE"
YAML
running() { [[ "$(g 'sudo podman ps --format "{{.Image}}"')" == *nginx* ]]; }
gone() { [[ "$(g 'sudo podman ps -q | wc -l')" == 0 ]]; }
until_ok 900 running || note "  deployment: $(hive GET /deployments/e2e | jq -c .status)"
check "Hive runs a container on the node" "$(g 'sudo podman ps --format "{{.Image}} {{.Status}}"')" 'nginx.*Up'
hive DELETE /deployments/e2e >/dev/null; until_ok 600 gone
check "Hive removes it again" "$(hive GET "/nodes/$NODE/workloads" | jq length)" '^0$'

note "rollout C: unsigned image"
rollout unsigned "$DIGEST_C" 0.3.0
check "unsigned release halts while staging" "$(result unsigned)" '^Halted Halted staging failed.*[Ss]ignature'
check "node was not cordoned" "$(cordoned)" '^false$'
check "node did not reboot" "$(boots)" "^$boots0\$"
hive POST /os/rollouts/unsigned/abort >/dev/null

note "rollout B: good release"
rollout good "$DIGEST_B" 0.2.0
check "good release completes" "$(result good)" '^Completed Completed'
check "node booted B" "$(osnode .status.booted.digest)" "^$DIGEST_B\$"
check "exactly one reboot" "$(boots)" "^$((boots0 + 1))\$"
check "node is uncordoned" "$(cordoned)" '^false$'
check "identity survived the update" "$(osnode .status.machine_id)" "^$(osnode .machine_id)\$"
(( fails == 0 )) || { note "STOP before the failure test: failures=$fails"; exit 1; }

note "rollout D: boots, but the Hive daemon is missing"
rollout broken "$DIGEST_D" 0.4.0
check "broken release is rolled back" "$(result broken)" '^Halted Halted rolled back'
check "node is back on B" "$(osnode .status.booted.digest)" "^$DIGEST_B\$"
check "node stays cordoned for review" "$(cordoned)" '^true$'
check "two more reboots, no loop" "$(boots)" "^$((boots0 + 3))\$"
note "started on $start"
note "DONE failures=$fails"
(( fails == 0 ))
