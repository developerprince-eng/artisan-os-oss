#!/usr/bin/env bash
# Growing a cluster to three control-plane nodes (ADR 0004, sections 6 and 7)
# with four disposable guests, TLS everywhere.
#   guest 1  creates the cluster
#   guest 4  joins as a worker while guest 1 is the only control-plane node
#   guest 2  joins as a control-plane node
#   guest 3  is quarantined for a bad token first; then it joins, and loses
#            power when etcd knows it but its own etcd has not started
#   Then guest 1 loses power. Hive, every OS agent and the worker must go on
#   without it, also when the worker reboots, until guest 1 is back.
#
# Run it like run.sh, which says what it needs:
#   IMAGE=host18.example.internal/artisan/os:0.1.0-candidate \
#     bash tests/kvm/cluster/grow.sh
set -uo pipefail
: "${IMAGE:?}"
LAB="${LAB:-/var/tmp/artisan-grow-test}"
CLUSTER_NET="${CLUSTER_NET:-198.19.47.2:17810}"
SSH_BASE=2310 API_BASE=17490
NAMES=("" gr-cp-1 gr-cp-2 gr-cp-3 gr-worker-1)
ips=("" 198.19.22.11 198.19.22.12 198.19.22.13 198.19.22.21)
# More than this, and four guests starve each other on a 16-thread host.
VCPUS=("" 4 2 2 2)
# How long the worker may take to start a container after node 1 loses power.
# Calls to the dead node that only end with the TCP connection take 15 minutes.
OUTAGE_LIMIT="${OUTAGE_LIMIT:-300}"
# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
use_api 1

etcd_tls='--cacert /etc/artisan/pki/cluster-ca.crt --cert /etc/artisan/pki/node.crt --key /etc/artisan/pki/node.key'
members() { # members N: "name learner" of every etcd member, as guest N's member sees them
  q "$1" "sudo etcdctl $etcd_tls --command-timeout=60s --endpoints https://127.0.0.1:2379 member list -w json 2>/dev/null" |
    jq -r '[.members[] | "\(.name // "unstarted"):\(if .isLearner then "learner" else "voter" end)"] | sort | join(" ")'
}
three='^gr-cp-1:voter gr-cp-2:voter gr-cp-3:voter$'
add() { q 1 "sudo artisan-bootstrap add-node --node ${NAMES[$1]} --address ${ips[$1]} --role $2 --out /root/$1.json; sudo stat -c %a:%U /root/$1.json"; } # add N ROLE
give() { # give N [JQ-FILTER]: move guest N's join file there over SSH
  (umask 077; on 1 "sudo cat /root/$1.json" </dev/null | jq "${2:-.}" >"$LAB/join.json")
  on "$1" 'sudo install -m 0600 /dev/stdin /etc/artisan/join.json' <"$LAB/join.json"
  rm -f "$LAB/join.json"
}
deploy() { # deploy PROJECT: a web server on the worker that gets the project's secret
  hive PUT "/api/v1/deployments/$1" 'services:
  web:
    image: docker.io/library/nginx:alpine
    labels:
      podraft.node.selector: "gr-worker-1"
    secrets: [password]
secrets:
  password:
    external: true
    name: db/password
' application/yaml
}
put_secret() { hive PUT "/api/v1/projects/$1/secrets/db" "{\"data\":{\"password\":\"value-of-$1\"}}"; }
secrets_seen() { q 4 'for c in $(sudo podman ps -q); do sudo podman exec $c cat /run/secrets/password 2>/dev/null; echo " $c"; done'; }
container_of() { secrets_seen | awk -v v="value-of-$1" '$1 == v {print $2}'; }
worker_etcd() { q 4 'grep ^PODRAFT_ETCD_ENDPOINTS= /etc/artisan/cluster.env'; }
reported() { osnode "$1" '.status.observed_at | sub("\\.[0-9]+"; "") | fromdateiso8601'; }
reported_after() { local at; at="$(reported "$1" 2>/dev/null)"; [[ "$at" =~ ^[0-9]+$ ]] && (( at > $2 )); } # reported_after NODE EPOCH
took() { note "INFO $1 after $((SECONDS - $2)) s"; }

# Each guest boots when its turn comes: an idle one costs more than a CPU.
install_image
first_boot 1

# ── One control-plane node and a worker ──────────────────────────────────────
create="sudo artisan-bootstrap create-cluster --name grow --node gr-cp-1 --address ${ips[1]} --timeout ${WAIT}s"
# A slow first Hive can miss the 30 seconds a request has. Repeating the command
# is what the runbook says to do then.
for _ in 1 2 3; do
  out="$(T=$((WAIT + 600)) q 1 "$create")"
  grep -q 'is running at' <<<"$out" && break
  note "INFO create-cluster has to be repeated: $(tail -n 1 <<<"$out" | cut -c1-300)"
done
check "the cluster is created" "$out" "Cluster grow is running at https://${ips[1]}:7480"
TOKEN="$(q 1 'sudo cat /var/lib/podraft/bootstrap-admin.token')"
q 1 'cat /etc/artisan/pki/cluster-ca.crt' >"$LAB/ca.crt"
[[ "$TOKEN" == pba.* && -s "$LAB/ca.crt" ]] || { note "FAIL no cluster to continue with"; exit 1; }
eventually "node 1 is Ready" '^Ready$' node_status gr-cp-1
first_boot 4
check "a worker's join file is written" "$(add 4 worker)" '^600:root$'
give 4
eventually "the worker is Ready" '^Ready$' node_status gr-worker-1
check "the etcd peer port is closed" "$(ports_open 4 1)" '^open open closed$'
check "the worker uses the only etcd there is" "$(worker_etcd)" "^PODRAFT_ETCD_ENDPOINTS=https://${ips[1]}:2379\$"
eventually "Hive stores a secret" '"name":"db"' put_secret before
eventually "Hive accepts a deployment" '"project":"before"' deploy before
eventually "its container runs on the worker" '^value-of-before ' secrets_seen
container="$(container_of before)"

# ── The second control-plane node ────────────────────────────────────────────
first_boot 2
check "two voters are announced as a risk" "$(add 2 control-plane)" 'etcd will have 2 members and tolerate the loss of only 0'
check "add-node opened the etcd peer port" "$(ports_open 4 1)" '^open open open$'
start=$SECONDS
give 2
until_ok "$WAIT" eval '[[ "$(members 1)" == "gr-cp-1:voter gr-cp-2:voter" ]]'
check "the second node votes in etcd" "$(members 1)" '^gr-cp-1:voter gr-cp-2:voter$'
took "second voter" "$start"
eventually "its services run" '^active active active$' q 2 'systemctl is-active etcd podraft-daemon artisan-os-agent | xargs'
eventually "it is Ready" '^Ready$' node_status gr-cp-2
eventually "it passes its health gates" "$healthy" gates gr-cp-2
check "its Hive uses its own etcd member" "$(q 2 'grep ^PODRAFT_ETCD_ENDPOINTS= /etc/artisan/cluster.env')" "=https://${ips[2]}:2379\$"
check "no join file and no authority's key arrived" "$(q 2 'sudo find /etc/artisan /etc/etcd /var/lib/artisan -name join.json -o -name "*ca.key" | wc -l')" '^0$'
check "its keys are private" "$(q 2 'sudo stat -c "%a %U:%G" /etc/podraft/secrets.key /etc/artisan/pki/node.key /etc/etcd/pki/peer.key /etc/etcd/pki/server.key' | xargs)" '^600 root:root 600 root:root 640 root:etcd 640 root:etcd$'
check "an address in etcd is not given away" "$(q 1 "sudo artisan-bootstrap add-node --node gr-cp-9 --address ${ips[2]} --role control-plane --out /root/9.json")" 'belongs to etcd member gr-cp-2'

# ── The third, with a refused token and a power cut ──────────────────────────
first_boot 3
check "the third node's join file is written" "$(add 3 control-plane)" '^600:root$'
give 3 '.token = "aet.refused"'
eventually "a refused token quarantines the node" 'enrollment refused' q 3 'sudo cat /var/lib/artisan/quarantine.json'
check "before it got anywhere near etcd" "$(members 1) / $(q 3 'systemctl is-active etcd; sudo ls -A /var/lib/etcd' | xargs)" '^gr-cp-1:voter gr-cp-2:voter / inactive$'
give 3
# Masked until the next boot, etcd cannot start here: the join stops after etcd
# was told about the new member, and that is where the power goes.
q 3 'sudo systemctl mask --runtime etcd; sudo rm /var/lib/artisan/quarantine.json; sudo systemctl restart --no-block artisan-bootstrap' >/dev/null
start=$SECONDS
until_ok "$WAIT" eval '[[ "$(members 1)" == *unstarted:learner* ]]'
check "the third node is a learner that has not started" "$(members 1)" '^gr-cp-1:voter gr-cp-2:voter unstarted:learner$'
check "its Hive waits" "$(q 3 'systemctl is-active podraft-daemon; systemctl is-enabled podraft-daemon' | xargs)" '^inactive disabled$'
power_off 3 -KILL
power_on 3
until_ok "$BOOT_TIMEOUT" up 3 || die "guest 3 did not come back"
until_ok "$WAIT" eval '[[ "$(members 1)" =~ $three ]]'
check "the third node finishes joining" "$(members 1)" "$three"
took "third voter, power cut included" "$start"
eventually "it is Ready" '^Ready$' node_status gr-cp-3
eventually "it passes its health gates" "$healthy" gates gr-cp-3
for n in 1 2 3; do eventually "member $n is healthy" 'is healthy' q "$n" "sudo etcdctl $etcd_tls --command-timeout=60s --endpoints https://127.0.0.1:2379 endpoint health"; done

# ── Everyone learns about them ───────────────────────────────────────────────
all="https://${ips[1]}:2379,https://${ips[2]}:2379,https://${ips[3]}:2379"
eventually "the worker's Hive gets all etcd endpoints" "^PODRAFT_ETCD_ENDPOINTS=$all\$" worker_etcd
for n in "${GUESTS[@]}"; do
  eventually "node $n knows three Hives" "^https://${ips[1]}:7480 https://${ips[2]}:7480 https://${ips[3]}:7480\$" q "$n" "jq -r '.hive_urls | join(\" \")' /var/lib/artisan/control-plane.json"
done
eventually "the worker is Ready with them" '^Ready$' node_status gr-worker-1
check "its container was not touched" "$(container_of before)" "^${container:-none}\$"

# ── The first node loses power ───────────────────────────────────────────────
for n in 2 3; do use_api "$n"; eventually "node $n's Hive answers" '^Ready$' node_status gr-cp-1; done
use_api 2
note "cutting the power of node 1"
power_off 1 -KILL
cut="$(date +%s)" start=$SECONDS
eventually "etcd has a quorum without it" "$three" members 2
eventually "Hive accepts a secret without it" '"name":"db"' put_secret after
took "a write through node 2" "$start"
eventually "Hive accepts a deployment without it" '"project":"after"' deploy after
eventually "its container runs on the worker" '^value-of-after ' secrets_seen
took "a new container on the worker" "$start"
check "within $OUTAGE_LIMIT s" "$((SECONDS - start <= OUTAGE_LIMIT))" '^1$'
check "the first container still runs" "$(container_of before)" "^${container:-none}\$"
until_ok "$WAIT" eval '[[ "$(node_status gr-cp-1)" =~ ^(NotReady|Unknown) ]]'
check "Hive notices that node 1 is gone" "$(node_status gr-cp-1)" '^(NotReady|Unknown)'
for name in gr-cp-2 gr-cp-3 gr-worker-1; do
  until_ok "$WAIT" reported_after "$name" $((cut + 60))
  check "$name's OS agent reports to another Hive" "$(reported_after "$name" $((cut + 60)) && echo yes)" '^yes$'
  took "a status of $name" "$start"
  eventually "$name passes its health gates" "$healthy" gates "$name"
  eventually "$name is Ready" '^Ready$' node_status "$name"
done
use_api 3
eventually "node 3's Hive answers too" '^Ready$' node_status gr-worker-1

note "rebooting the worker while node 1 is off"
boot="$(boot_id 4)"
q 4 'sudo systemctl reboot' >/dev/null
until_ok "$BOOT_TIMEOUT" rebooted 4 "$boot" || die "the worker did not come back"
boot="$(boot_id 4)"
eventually "the worker reports its new boot" "${healthy/\[^ ]+/$boot}" gates gr-worker-1
eventually "the worker is Ready" '^Ready$' node_status gr-worker-1
eventually "both containers are back with their secrets" '^value-of-after .* value-of-before ' eval 'secrets_seen | sort | xargs'

# ── It comes back ────────────────────────────────────────────────────────────
power_on 1
until_ok "$BOOT_TIMEOUT" up 1 || die "guest 1 did not come back"
boot="$(boot_id 1)"
use_api 1
eventually "node 1 is healthy again" "${healthy/\[^ ]+/$boot}" gates gr-cp-1
eventually "node 1 is Ready again" '^Ready$' node_status gr-cp-1
eventually "etcd has the same three voters" "$three" members 1
check "its etcd caught up" "$(q 1 "sudo etcdctl $etcd_tls --command-timeout=60s --endpoints https://127.0.0.1:2379 endpoint health")" 'is healthy'
check "a worker added now gets all endpoints, and no peer certificate" \
  "$(q 1 "sudo artisan-bootstrap add-node --node gr-worker-2 --address 198.19.22.22 --role worker --out /root/w2.json; sudo jq -r '[(.etcd_endpoints | join(\",\")), has(\"etcd_peer_cert\")] | join(\" \")' /root/w2.json")" "^$all false\$"
for n in "${GUESTS[@]}"; do eventually "node $n has no failed units" '^0$' failed_units "$n"; done

note "DONE failures=$fails"
(( fails == 0 ))
