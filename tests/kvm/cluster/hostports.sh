#!/usr/bin/env bash
# The host-port firewall (ADR 0006) with five disposable guests: published ports
# answer the gateways of the cluster's nodes and nobody else, while the cluster is
# updated twice and grows and shrinks.
#   guests 1-3  a cluster on BEFORE, an image without the firewall, where the ports
#               are open to anyone; Hive then rolls out IMAGE, and later the same
#               content as a newer release. Node 2 first gets the rules by hand from
#               Hive's install.sh, with a wrong list of nodes.
#   guest 4     is installed with IMAGE and joins as a worker, and leaves again
#   guest 5     is on the same network but in no cluster: the outsider
#
# Run it like run.sh, which says what it needs, with cosign as well:
#   BEFORE=host18.example.internal/artisan/os:0.3.0-candidate \
#   IMAGE=host18.example.internal/artisan/os:0.4.0-candidate \
#   HIVE_INSTALL=/path/to/hive/install.sh bash tests/kvm/cluster/hostports.sh
# It signs test images with a throwaway key and serves them on 127.0.0.1:5000,
# which the guests reach as 198.19.9.2. They pull nginx from Docker Hub.
set -uo pipefail
: "${IMAGE:?}" "${BEFORE:?}" "${HIVE_INSTALL:?}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LAB="${LAB:-/var/tmp/artisan-hostports-test}"
CLUSTER_NET="${CLUSTER_NET:-198.19.47.3:17820}"
SSH_BASE=2320 API_BASE=17500
NAMES=("" hp-1 hp-2 hp-3 hp-worker-4 hp-outsider)
ips=("" 198.19.20.11 198.19.20.12 198.19.20.13 198.19.20.14 198.19.20.99)
VCPUS=("" 4 4 4 2 1)
BASES=("" before before before image image)
REGISTRY_NAME=artisan-hostports-registry
command -v cosign >/dev/null || { echo "error: cosign is required" >&2; exit 1; }
# shellcheck source=lib.sh
source "$HERE/lib.sh"
trap '[[ "${KEEP_GUESTS:-0}" == 1 ]] || { stop_guests; podman rm -f "$REGISTRY_NAME" >/dev/null 2>&1; }' EXIT
use_api 1

# ── Test images ──────────────────────────────────────────────────────────────
repo=host18.example.internal/artisan/os
test_image() { # test_image NAME FROM VERSION: sign and push FROM as a release
  podman build -q --pull=never --security-opt label=disable --build-arg CANDIDATE="$2" --build-arg TEST_VERSION="$3" \
    -t "localhost/artisan-hostports-test:$1" "$LAB/ctx" >/dev/null &&
    podman push -q --tls-verify=false --digestfile "$LAB/$1.digest" "localhost/artisan-hostports-test:$1" 127.0.0.1:5000/artisan/os:"$1" >/dev/null &&
    COSIGN_PASSWORD='' cosign sign --yes --key "$LAB/test-key.key" --allow-http-registry --new-bundle-format=false --use-signing-config=false \
      --tlog-upload=false --sign-container-identity "$repo" "127.0.0.1:5000/artisan/os@$(cat "$LAB/$1.digest")" >/dev/null 2>"$LAB/sign-$1.log" ||
    die "could not make the test image $1"
  note "test image $1: version $3, $(cat "$LAB/$1.digest")"
}
podman rm -f "$REGISTRY_NAME" >/dev/null 2>&1
podman run -d --name "$REGISTRY_NAME" --network host -e REGISTRY_HTTP_ADDR=127.0.0.1:5000 docker.io/library/registry:2 >/dev/null || die "no registry"
(cd "$LAB" && COSIGN_PASSWORD='' cosign generate-key-pair --output-key-prefix test-key >/dev/null 2>&1) || die "no signing key"
install -d "$LAB/ctx" && cp "$HERE"/../milestone/{Containerfile,registries.conf,registries-d.yaml} "$LAB/test-key.pub" "$LAB/ctx/"
test_image before "$BEFORE" 0.90.0
test_image image "$IMAGE" 0.91.0
test_image next "$IMAGE" 0.92.0
if podman run --rm "$BEFORE" test -e /usr/lib/systemd/system/artisan-hostports.service; then die "BEFORE has the firewall already"; fi

# ── What is asked again and again ────────────────────────────────────────────
nodes=(1 2 3)
port() { echo $((30000 + $1)); }
fetch='curl -s -o /dev/null --connect-timeout 5 --max-time 10 -w "%{http_code} "'
# direct FROM: from guest FROM, every app's port on every node.
direct() { local n a c=""; for n in "${nodes[@]}"; do for a in 1 2 3; do c+="$fetch http://${ips[$n]}:$(port $a)/; "; done; done; q "$1" "$c"; }
# through FROM: every app through every node's gateway. The title tells an app from
# the test page a gateway shows for a name it has no route for.
through() {
  local n a c=""
  for n in "${nodes[@]}"; do for a in 1 2 3; do c+="curl -s --connect-timeout 5 --max-time 10 -H 'Host: app$a.hostports.test' http://${ips[$n]}/ | grep -c '<title>Welcome to nginx' | tr '\n' ' '; "; done; done
  q "$1" "$c"
}
times() { local i; for ((i = 0; i < $1; i++)); do printf '%s' "$2"; done; }
placed() { local n; for n in "${nodes[@]}"; do q "$n" "sudo podman ps --format '{{.Names}}' --filter name=hostports-app | sed 's/.*-//' | sort | xargs"; done | xargs; }
# from_container N IP PORT: whether a container on guest N gets an answer there.
from_container() { q "$1" "c=\$(sudo podman ps -q --filter name=hostports-app | head -n1); [ -n \"\$c\" ] || { echo no container; exit; }; sudo podman exec \$c wget -q -T 5 -O /dev/null http://$2:$3/ >/dev/null 2>&1 && echo answered || echo refused"; }
peers() { q "$1" 'sudo nft -j list set inet artisan_hostports peers4' | jq -r '[.nftables[].set.elem // [] | .[]] | sort | join(" ")'; }
these() { local n; for n in "$@"; do printf '%s ' "${ips[$n]}"; done | sed 's/ $//; s/\./\\./g; s/^/^/; s/$/$/'; }
dropped() { q "$1" 'sudo nft list chain inet artisan_hostports hostports' | sed -n 's/.*packets \([0-9]*\) .*everyone else.*/\1/p'; }
with_app() { local n; for n in "${nodes[@]}"; do [[ "$(from_container "$n" 127.0.0.1 1)" == refused ]] && { echo "$n"; return; }; done; } # a node that runs a container

closed_but_served() { # closed_but_served WHEN
  local count=$((${#nodes[@]} * 3)) n
  for n in "${nodes[@]}"; do eventually "$1: node $n knows the nodes" "$(these "${nodes[@]}")" peers "$n"; done
  eventually "$1: every gateway serves every app" "^($(times "$count" '1 '))\$" through 5
  check "$1: no published port answers the outsider" "$(direct 5)" "^($(times "$count" '000 '))\$"
  for n in "${nodes[@]}"; do check "$1: node $n reaches every node's apps itself" "$(direct "$n" | tr ' ' '\n' | grep -c '^200$')" '^3$'; done
  n="$(with_app)"
  local other; for other in "${nodes[@]}"; do check "$1: a container on node $n does not reach node $other" "$(for p in 1 2 3; do from_container "$n" "${ips[$other]}" "$(port $p)"; done | sort -u)" '^refused$'; done
}
rollout() { # rollout NAME VERSION NODE...: through Hive, one node after the other
  local name="$1" version="$2"; shift 2
  HIVES="https://127.0.0.1:$((API_BASE + 1)) https://127.0.0.1:$((API_BASE + 2)) https://127.0.0.1:$((API_BASE + 3))" HIVE='' \
    CA="$LAB/ca.crt" TOKEN_FILE="$LAB/admin.token" LIMIT="$WAIT" bash "$HERE/../rollout/rollout.sh" "$name" "$(cat "$LAB/$name.digest")" "$version" "$@" |
    tee -a "$RESULTS"
  check "Hive rolled out $version" "${PIPESTATUS[0]}" '^0$'
}
version_of() { q "$1" 'cat /usr/share/artisan/test-version'; }

# ── A cluster without the firewall ───────────────────────────────────────────
ssh-keygen -q -t ed25519 -N '' -f "$LAB/key"
make_disk localhost/artisan-hostports-test:before before
make_disk localhost/artisan-hostports-test:image image
first_boot 1
out="$(T=$((WAIT + 600)) q 1 "sudo artisan-bootstrap create-cluster --name hostports --node hp-1 --address ${ips[1]} --role combined --timeout ${WAIT}s")"
check "the cluster is created" "$out" 'Cluster hostports is running'
TOKEN="$(q 1 'sudo cat /var/lib/podraft/bootstrap-admin.token')"
(umask 077; printf '%s' "$TOKEN" >"$LAB/admin.token")
q 1 'cat /etc/artisan/pki/cluster-ca.crt' >"$LAB/ca.crt"
[[ "$TOKEN" == pba.* && -s "$LAB/ca.crt" ]] || { note "FAIL no cluster to continue with"; exit 1; }
join() { # join N ROLE
  q 1 "sudo artisan-bootstrap add-node --node ${NAMES[$1]} --address ${ips[$1]} --role $2 --out /root/$1.json" >"$LAB/add-$1.log"
  (umask 077; on 1 "sudo cat /root/$1.json" </dev/null >"$LAB/join.json")
  on "$1" 'sudo install -m 0600 /dev/stdin /etc/artisan/join.json' <"$LAB/join.json"; rm -f "$LAB/join.json"
  eventually "node $1 is Ready" '^Ready$' node_status "${NAMES[$1]}"
}
first_boot 2; join 2 combined
first_boot 3; join 3 combined
first_boot 5
http() { q "$1" "sudo firewall-cmd -q --permanent --add-service=http && sudo firewall-cmd -q --add-service=http && echo open"; }
for n in 1 2 3; do check "node $n opens its gateway" "$(http "$n")" '^open$'; done
deploy() {
  local a; { echo 'services:'; for a in 1 2 3; do printf '  app%s:\n    image: docker.io/library/nginx:alpine\n    ports: ["%s:80"]\n    labels:\n      podraft.ingress.domain: "app%s.hostports.test"\n' "$a" "$(port "$a")" "$a"; done; } >"$LAB/apps.yaml"
  hive PUT /api/v1/deployments/hostports "$(cat "$LAB/apps.yaml")" application/yaml
}
eventually "Hive accepts three apps" '"project":"hostports"' deploy
eventually "they run" '^app[123] app[123] app[123]$' placed
eventually "every gateway serves every app" "^($(times 9 '1 '))\$" through 5
answers() { direct 5 | tr ' ' '\n' | grep -c '^200$'; }
eventually "without the firewall, their ports answer the outsider" '^3$' answers

# By hand, as the runbook said before; the list lacks node 3 and names the outsider.
on 2 'cat >/tmp/install.sh' <"$HIVE_INSTALL"
q 2 "sudo env HOSTPORT_FIREWALL_ONLY=1 HOSTPORT_PEERS=${ips[1]},${ips[2]},${ips[5]} bash /tmp/install.sh" >"$LAB/by-hand.log"
check "node 2 has the rules by hand" "$(peers 2)" "$(these 1 2 5)"

# ── The update brings the firewall ───────────────────────────────────────────
rollout image 0.91.0 hp-1 hp-2 hp-3
for n in 1 2 3; do check "node $n runs it" "$(version_of "$n")" '^0\.91\.0$'; done
closed_but_served "after the update"
for n in 1 2 3; do
  eventually "node $n has the image's rules" 'containers, any destination' q "$n" 'sudo nft list chain inet artisan_hostports containers'
  check "node $n's unit is on" "$(q "$n" 'systemctl is-active artisan-hostports artisan-hostport-peers.timer; systemctl is-enabled artisan-hostports artisan-hostport-peers.timer' | xargs)" '^active active enabled enabled$'
  eventually "node $n reports it as healthy" 'unit:artisan-hostports.service=true' gates "hp-$n"
done
q 2 'sudo rm /etc/systemd/system/artisan-hostports.service /etc/podraft/hostports.nft; sudo systemctl daemon-reload; sudo systemctl reenable artisan-hostports' >/dev/null
check "node 2 is left with the image's unit" "$(q 2 'systemctl show -p FragmentPath --value artisan-hostports; systemctl is-enabled artisan-hostports' | xargs)" '^/usr/lib/systemd/system/artisan-hostports.service enabled$'

# ── Nobody gets in by accident ───────────────────────────────────────────────
check "a machine in no cluster has the rules" "$(q 5 'systemctl is-active artisan-hostports')" '^active$'
check "and lets nobody in" "$(peers 5)" '^$'
q 5 'for p in 29500 30500; do setsid python3 -m http.server $p >/dev/null 2>&1 </dev/null & sudo firewall-cmd -q --add-port=$p/tcp; done' >/dev/null
eventually "that machine serves two ports" '^200 200 $' q 5 "$fetch http://127.0.0.1:29500/; $fetch http://127.0.0.1:30500/"
n="$(with_app)"
check "a container on node $n reaches other ports out there" "$(from_container "$n" "${ips[5]}" 29500)" '^answered$'
check "a container on node $n does not reach a machine the node does not know" "$(from_container "$n" "${ips[5]}" 30500)" '^refused$'
q 5 'sudo nft delete table inet artisan_hostports' >/dev/null
check "not even when that one has no firewall" "$(from_container "$n" "${ips[5]}" 30500)" '^refused$'
check "though the node itself does" "$(q "$n" "$fetch http://${ips[5]}:30500/")" '^200 $'
q 5 'sudo systemctl reload artisan-hostports' >/dev/null
check "a reload brings the rules back" "$(q "$n" "$fetch http://${ips[5]}:30500/")" '^000 $'

before="$(dropped 1)"; direct 5 >/dev/null
check "refusals are counted" "$(( $(dropped 1) > before ))" '^1$'
q 1 'sudo firewall-cmd -q --reload; sudo systemctl restart firewalld' >/dev/null
check "firewalld leaves the rules alone" "$(peers 1)" "$(these 1 2 3)"
q 1 'sudo nft delete table inet artisan_hostports' >/dev/null
eventually "a table that was removed comes back by itself" "$(these 1 2 3)" peers 1
q 1 'echo junk | sudo tee /var/lib/artisan/hostport-peers.json >/dev/null; sudo systemctl reload artisan-hostports' >/dev/null
note "INFO right after a reload with a damaged list, node 1 lets in: '$(peers 1)'"
eventually "a damaged list is replaced" "$(these 1 2 3)" peers 1
check "Hive does not run without the firewall" "$(q 3 'sudo systemctl stop artisan-hostports; systemctl is-active podraft-daemon; sudo nft list table inet artisan_hostports >/dev/null && echo closed; sudo systemctl start podraft-daemon; systemctl is-active artisan-hostports' | xargs)" '^inactive closed active$'

# ── A node joins ─────────────────────────────────────────────────────────────
first_boot 4
check "a new machine lets nobody in" "$(q 4 'systemctl is-active artisan-hostports') $(peers 4)" '^active $'
start=$SECONDS
join 4 worker
check "node 4 opens its gateway" "$(http 4)" '^open$'
nodes=(1 2 3 4)
closed_but_served "with a node added"
note "INFO the added node was in every list and served within $((SECONDS - start)) s, checks included"
# One app moves to the added node, so that its own ports are tried too.
for n in 1 2 3; do hive POST "/api/v1/nodes/${NAMES[$n]}/cordon" >/dev/null; done
hive POST "/api/v1/nodes/${NAMES[$(with_app)]}/drain" >"$LAB/drain.json"
on_new() { q 4 'sudo podman ps -q --filter name=hostports-app | wc -l'; }
eventually "an app moves to the added node" '^[1-3]$' on_new
closed_but_served "with an app on it"
for n in "${nodes[@]}"; do hive POST "/api/v1/nodes/${NAMES[$n]}/uncordon" >/dev/null; done

# ── The next update, and a restart without etcd ──────────────────────────────
rollout next 0.92.0 hp-1 hp-2 hp-3 hp-worker-4
for n in "${nodes[@]}"; do check "node $n runs it" "$(version_of "$n")" '^0\.92\.0$'; done
closed_but_served "after the next update"
for n in "${nodes[@]}"; do eventually "node $n has no failed units" '^0$' failed_units "$n"; done

note "restarting node 4 while no etcd answers"
for n in 1 2 3; do q "$n" 'sudo systemctl stop etcd' >/dev/null; done
boot="$(boot_id 4)"; q 4 'sudo systemctl reboot' >/dev/null
until_ok "$BOOT_TIMEOUT" rebooted 4 "$boot" || die "node 4 did not come back"
check "it knows the nodes from before" "$(peers 4)" "$(these 1 2 3 4)"
for n in 1 2 3; do q "$n" 'sudo systemctl start --no-block etcd' >/dev/null; done
closed_but_served "with etcd back"

# ── A node leaves ────────────────────────────────────────────────────────────
hive POST /api/v1/nodes/hp-worker-4/drain >"$LAB/drain.json"
eventually "its apps move away" '^0$' on_new
power_off 4
until_ok "$WAIT" eval '[[ "$(node_status hp-worker-4)" == Unknown* ]]'
sleep 90
check "a node that is only off stays in the list" "$(peers 1)" "$(these 1 2 3 4)"
hive DELETE /api/v1/nodes/hp-worker-4 >/dev/null
nodes=(1 2 3)
closed_but_served "with a node removed"

note "DONE failures=$fails"
(( fails == 0 ))
