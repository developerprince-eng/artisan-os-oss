#!/usr/bin/env bash
# Registers a release with Hive, rolls it out and follows it, one line per change.
#   HIVE=https://127.0.0.1:7491 CA=ca.crt TOKEN_FILE=admin.token \
#     bash tests/kvm/rollout/rollout.sh NAME DIGEST VERSION NODE...
# HIVES (space-separated) lists more API addresses: the one in use restarts too.
# POLICY overrides parts of the policy (JSON). REGISTER=0 uses a release that
# exists, NAME being its name. A rollout that exists is only followed. Ends with 0 when the rollout completed, 3 when it
# halted, 4 when it paused, 5 when it waits for approval.
set -uo pipefail
name=$1 digest=$2 version=$3; shift 3
: "${CA:?}" "${TOKEN_FILE:?}"
HIVES=${HIVES:-$HIVE}
T="$(cat "$TOKEN_FILE")"
api() { # METHOD PATH [BODY]: the first Hive that answers
  local h
  for h in $HIVES; do
    curl -sS --max-time 8 --cacert "$CA" -X "$1" "$h/api/v1$2" -H "Authorization: Bearer $T" -H 'Content-Type: application/json' ${3:+--data-binary "$3"} 2>/dev/null && return
  done
  return 1
}
note() { echo "$(date -u +%T) $*"; }
run=${ROLLOUT:-$name}
if api GET "/os/rollouts/$run" | jq -e .name >/dev/null 2>&1; then
  note "$run exists; following it"
else
  if [ "${REGISTER:-1}" = 1 ]; then
    answer=$(api PUT "/os/releases/$name" "$(jq -n --arg i "host18.example.internal/artisan/os@$digest" --arg v "$version" \
      '{api_version:"os.artisan.io/v1alpha1",os_version:$v,rocky_version:"10.3",architecture:"x86_64",image:$i,min_protocol:1,max_protocol:1,rollback_safe:true,channel:"dev"}')")
    jq -e .name <<<"$answer" >/dev/null 2>&1 || { note "release $name was refused: $answer"; exit 1; }
  fi
  nodes=$(printf '%s\n' "$@" | jq -R . | jq -sc .)
  policy=$(jq -nc --argjson over "${POLICY:-{\}}" '{max_unavailable:1,observation_window:"30s",auto_rollback:true,canary_approval:false,stage_timeout:"20m",drain_timeout:"5m",reboot_timeout:"10m",validate_timeout:"3m"} + $over')
  answer=$(api PUT "/os/rollouts/$run" "$(jq -nc --arg r "$name" --argjson n "$nodes" --argjson p "$policy" '{release:$r,nodes:$n,policy:$p}')")
  jq -e .name <<<"$answer" >/dev/null 2>&1 || { note "rollout $run was refused: $answer"; exit 1; }
  note "$run: started on $*"
fi
last='' end=$((SECONDS + ${LIMIT:-3000}))
while [ $SECONDS -lt $end ]; do
  body=$(api GET "/os/rollouts/$run") || { sleep 1; continue; }
  now=$(jq -r '"\(.phase) | " + ([.nodes[] | "\(.node):\(.phase)"] | join(" "))' <<<"$body" 2>/dev/null) || { sleep 1; continue; }
  if [ "$now" != "$last" ]; then note "$now"; last=$now; fi
  case "$now" in
    Completed*) exit 0 ;;
    Halted*|Aborted*) note "$(jq -r ".message // .phase" <<<"$body")"; exit 3 ;;
    Paused*) note "$(jq -r .message <<<"$body")"; exit 4 ;;
    AwaitingApproval*) exit 5 ;;
  esac
  sleep 1
done
note "timed out"; exit 1
