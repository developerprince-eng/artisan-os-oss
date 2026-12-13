#!/usr/bin/env bash
# libvirt helpers and scenarios for tests/kvm/run.sh.
WORK="${WORK:-$OUT/kvm}"
mkdir -p "$WORK"
GUESTS=()

hive() { # hive METHOD PATH [BODY]
  curl --fail-with-body -sS -X "$1" "$HIVE_URL/api/v1$2" \
    -H "Authorization: Bearer $(cat "$HIVE_TOKEN_FILE")" -H 'Content-Type: application/json' ${3:+--data-binary "$3"}
}

kvm_boot() { # kvm_boot NAME QCOW2
  local name="$1" disk="$WORK/$1.qcow2" token
  qemu-img create -q -f qcow2 -F qcow2 -b "$2" "$disk" 60G
  # A fresh one-time enrollment token per guest; never baked into the image.
  token="$(hive POST /os/enrollment-tokens "{\"node\":\"$name\",\"role\":\"combined\",\"ttl\":\"1h\"}" | jq -r .token)"
  cat >"$WORK/$name-user-data" <<UD
#cloud-config
hostname: $name
write_files:
  - path: /etc/artisan/enrollment.token
    permissions: "0600"
    content: "$token"
  - path: /etc/artisan/bootstrap.json
    content: '{"hive_url": "$HIVE_URL", "node": "$name", "allow_insecure": ${HIVE_INSECURE:-false}}'
UD
  cloud-localds "$WORK/$name-seed.iso" "$WORK/$name-user-data"
  virt-install --name "$name" --memory 8192 --vcpus 4 --cpu host-passthrough \
    --boot uefi --import --disk "$disk,bus=virtio" --disk "$WORK/$name-seed.iso,device=cdrom" \
    --network network=default,model=virtio --os-variant rocky10 --graphics none --noautoconsole
  GUESTS+=("$name")
}

kvm_cleanup() {
  [[ "${KEEP_GUESTS:-0}" == "1" ]] && return
  for g in "${GUESTS[@]}"; do virsh destroy "$g" >/dev/null 2>&1 || true; virsh undefine --nvram "$g" >/dev/null 2>&1 || true; done
}

wait_for() { # wait_for SECONDS COMMAND...
  local deadline=$((SECONDS + $1)); shift
  until "$@"; do (( SECONDS < deadline )) || return 1; sleep 10; done
}

node_status() { hive GET "/os/nodes/$1" 2>/dev/null; }
kvm_wait_enrolled() { wait_for 900 bash -c "node_status $1 | jq -e '.status.booted.digest' >/dev/null"; }
export -f hive node_status

scenario_fresh_install() {
  for g in "${GUESTS[@]}"; do
    [[ "$(node_status "$g" | jq -r .status.booted.digest)" == "$(cat "$OUT/image.digest")" ]] || return 1
  done
}

scenario_unique_identity() {
  local ids; ids="$(for g in "${GUESTS[@]}"; do node_status "$g" | jq -r .status.machine_id; done | sort | uniq -d)"
  [[ -z "$ids" ]]
}

rollout() { # rollout NAME RELEASE NODES_JSON
  hive PUT "/os/rollouts/$1" "{\"release\":\"$2\",\"nodes\":$3,\"policy\":{\"max_unavailable\":1,\"observation_window\":\"2m\",\"auto_rollback\":true}}"
}

scenario_stage_activate() {
  [[ -n "$TARGET_REF" ]] || { log "TARGET_REF unset; skipping"; return 0; }
  hive PUT /os/releases/kvm-target "{\"api_version\":\"os.artisan.io/v1alpha1\",\"os_version\":\"0.0.0-kvm\",\"rocky_version\":\"$ROCKY_VERSION\",\"architecture\":\"x86_64\",\"image\":\"$TARGET_REF\",\"min_protocol\":1,\"max_protocol\":1,\"rollback_safe\":true}" >/dev/null
  rollout kvm-upgrade kvm-target "[\"${GUESTS[0]}\"]" >/dev/null
  wait_for 1800 bash -c "hive GET /os/rollouts/kvm-upgrade | jq -e '.phase == \"Completed\"' >/dev/null"
}

scenario_rollback_retains_var() {
  # Returning to the first image is a new rollout of that release (forward
  # to the previous digest); /var must survive the deployment switch.
  [[ -n "$TARGET_REF" ]] || { log "TARGET_REF unset; skipping"; return 0; }
  local g="${GUESTS[0]}" first; first="$(candidate_ref)"
  virsh qemu-agent-command "$g" '{"execute":"guest-exec","arguments":{"path":"/usr/bin/touch","arg":["/var/lib/artisan/kvm-marker"]}}' >/dev/null || return 1
  hive PUT /os/releases/kvm-first "{\"api_version\":\"os.artisan.io/v1alpha1\",\"os_version\":\"$OS_VERSION\",\"rocky_version\":\"$ROCKY_VERSION\",\"architecture\":\"x86_64\",\"image\":\"$first\",\"min_protocol\":1,\"max_protocol\":1,\"rollback_safe\":true}" >/dev/null
  rollout kvm-back kvm-first "[\"$g\"]" >/dev/null
  wait_for 1800 bash -c "hive GET /os/rollouts/kvm-back | jq -e '.phase == \"Completed\"' >/dev/null" || return 1
  virsh qemu-agent-command "$g" '{"execute":"guest-exec","arguments":{"path":"/usr/bin/test","arg":["-f","/var/lib/artisan/kvm-marker"]}}' >/dev/null
}

scenario_untrusted_image() {
  # An image outside the broker allowlist / without a valid signature must be
  # rejected before activation: the node stays on its booted digest.
  local bad; bad="registry.invalid/unsigned/os@sha256:$(printf '0%.0s' {1..64})"
  hive PUT /os/releases/kvm-untrusted "{\"api_version\":\"os.artisan.io/v1alpha1\",\"os_version\":\"0.0.0-bad\",\"rocky_version\":\"$ROCKY_VERSION\",\"architecture\":\"x86_64\",\"image\":\"$bad\",\"min_protocol\":1,\"max_protocol\":1,\"rollback_safe\":true}" >/dev/null
  rollout kvm-untrusted kvm-untrusted "[\"${GUESTS[1]}\"]" >/dev/null
  wait_for 600 bash -c "hive GET /os/rollouts/kvm-untrusted | jq -e '.phase == \"Halted\"' >/dev/null" || return 1
  # Rejected while staging: the node was never cordoned.
  [[ "$(hive GET "/nodes/${GUESTS[1]}" | jq -r '.unschedulable')" != "true" ]]
}
