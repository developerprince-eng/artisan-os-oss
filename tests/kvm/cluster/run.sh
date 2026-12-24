#!/usr/bin/env bash
# Cluster creation (ADR 0004) with two disposable guests and nothing else: no
# Hive outside them, TLS everywhere.
#   guest 1  idles until an operator runs create-cluster, which is interrupted
#            once and then finished; it enrolls with its own Hive
#   guest 2  idles until it gets a join file, then enrolls as a worker and runs
#            a container with a Hive secret
#   both     are decommissioned and enroll again while they run
#   both     come back from a reboot
#
# As root on a Linux host with KVM, podman, qemu, OVMF and genisoimage:
#   IMAGE=host18.example.internal/artisan/os:0.1.0-candidate \
#     bash tests/kvm/cluster/run.sh
# IMAGE must be in root's container storage. The guests talk over a QEMU
# multicast segment bound to the host's loopback. Ports and addresses differ
# from the Hive lab's and grow.sh's, so they can run together. The directory
# $LAB is replaced at the start; KEEP_GUESTS=1 leaves the guests running at the
# end.
set -uo pipefail
: "${IMAGE:?}"
LAB="${LAB:-/var/tmp/artisan-cluster-test}"
CLUSTER_NET="${CLUSTER_NET:-198.19.47.1:17800}"
SSH_BASE=2300 API_BASE=17480
NAMES=("" cl-cp-1 cl-worker-1)
ips=("" 198.19.21.11 198.19.21.21)
# The control-plane guest needs more: see WAIT in lib.sh.
VCPUS=("" 4 2)
# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
use_api 1

install_image
first_boot "${GUESTS[@]}"

# ── Nothing happens by itself ────────────────────────────────────────────────
for n in 1 2; do
  check "guest $n waits for an operator" "$(q "$n" 'sudo journalctl -b -u artisan-bootstrap --no-pager')" 'to start a new cluster instead, run artisan-bootstrap create-cluster'
  check "guest $n has no cluster" "$(q "$n" 'systemctl is-active etcd podraft-daemon; sudo ls -A /var/lib/etcd /var/lib/artisan/cluster /etc/podraft' | xargs)" '^inactive inactive /etc/podraft: /var/lib/artisan/cluster: /var/lib/etcd:$'
done

# ── Creation ─────────────────────────────────────────────────────────────────
create="sudo artisan-bootstrap create-cluster --name kvm --address ${ips[1]}"
check "refuses on a host with another name" "$(q 2 "$create --node cl-cp-1")" 'run the command on the node it names'
check "refuses an address of another host" "$(q 1 "sudo artisan-bootstrap create-cluster --name kvm --node cl-cp-1 --address ${ips[2]}")" 'not configured on this host'
q 1 'sudo install -m 0600 /dev/null /etc/artisan/enrollment.token' >/dev/null
check "refuses on a node provisioned to join" "$(q 1 "$create --node cl-cp-1")" 'enrollment.token: the node is provisioned to join'
q 1 'sudo rm /etc/artisan/enrollment.token' >/dev/null
check "refusals left nothing behind" "$(q 1 'sudo ls -A /var/lib/artisan/cluster /etc/etcd /etc/podraft' | xargs)" '^/etc/etcd: /etc/podraft: /var/lib/artisan/cluster:$'

check "an interrupted creation says so" "$(q 1 "$create --node cl-cp-1 --timeout 1ms")" 'hive did not come up within 1ms'
key="$(q 1 'sudo sha256sum /etc/podraft/secrets.key /var/lib/artisan/cluster/pki/cluster-ca.key')"
q 1 'sudo systemctl restart artisan-bootstrap' >/dev/null
check "the service waits for it to finish" "$(q 1 'sudo journalctl -b -u artisan-bootstrap --no-pager | tail -n 5')" 'creation of cluster kvm did not finish'
out="$(T=$((WAIT + 600)) q 1 "$create --node cl-cp-1 --timeout ${WAIT}s")"; echo "$out" >"$LAB/create.log"
check "the same command finishes it" "$out" "Cluster kvm is running at https://${ips[1]}:7480"
check "with the same keys" "$([[ "$(q 1 'sudo sha256sum /etc/podraft/secrets.key /var/lib/artisan/cluster/pki/cluster-ca.key')" == "$key" ]] && echo same || echo changed)" '^same$'
check "a second cluster is refused" "$(q 1 "$create --node cl-cp-1")" 'already created cluster kvm'

TOKEN="$(q 1 'sudo cat /var/lib/podraft/bootstrap-admin.token')"
q 1 'cat /etc/artisan/pki/cluster-ca.crt' >"$LAB/ca.crt"
[[ "$TOKEN" == pba.* && -s "$LAB/ca.crt" ]] || { note "FAIL no cluster to continue with"; exit 1; }
check "the admin token was not printed" "$(grep -cF -- "$TOKEN" "$LAB/create.log")" '^0$'
eventually "node 1 enrolled with its own Hive" '^control-plane artisan-node-cl-cp-1$' osnode cl-cp-1 '"\(.role) \(.service_account)"'
tokens() { hive GET /api/v1/os/enrollment-tokens | jq 'if type == "array" then length else . end'; }
eventually "no enrollment token is left" '^0$' tokens
eventually "node 1 is Ready" '^Ready$' node_status cl-cp-1
eventually "node 1 passes its health gates" "$healthy" gates cl-cp-1
eventually "artisan-bootstrap.service accepts the enrollment" '^active$' q 1 systemctl is-active artisan-bootstrap

etcd_tls='--cacert /etc/artisan/pki/cluster-ca.crt --cert /etc/artisan/pki/node.crt --key /etc/artisan/pki/node.key'
check "etcd has one voter named after the node" "$(q 1 "sudo etcdctl $etcd_tls --endpoints https://127.0.0.1:2379 member list")" "started, cl-cp-1, https://${ips[1]}:2380, https://${ips[1]}:2379, false"
check "etcd refuses clients without a certificate" "$(q 1 'etcdctl --command-timeout=20s --cacert /etc/artisan/pki/cluster-ca.crt --endpoints https://127.0.0.1:2379 get / ; echo rc=$?')" 'rc=[1-9]'
check "keys are private" "$(q 1 'sudo stat -c "%a %U:%G" /etc/podraft/secrets.key /etc/artisan/pki/node.key /etc/etcd/pki/peer.key /var/lib/artisan/cluster/pki/cluster-ca.key /var/lib/artisan/cluster' | xargs)" '^600 root:root 600 root:root 640 root:etcd 600 root:root 700 root:root$'
check "podraftctl reaches etcd with cluster.env" "$(q 1 "sudo bash -c 'set -a; . /etc/artisan/cluster.env; podraftctl node list --endpoints=\$PODRAFT_ETCD_ENDPOINTS'")" 'cl-cp-1'

# ── A worker joins ───────────────────────────────────────────────────────────
check "add-node writes the join file" "$(q 1 "sudo artisan-bootstrap add-node --node cl-worker-1 --address ${ips[2]} --role worker --out /root/worker.json; sudo stat -c %a:%U /root/worker.json")" '^600:root$'
(umask 077; on 1 'sudo cat /root/worker.json' </dev/null >"$LAB/worker.json")
on 2 'sudo install -m 0600 /dev/stdin /etc/artisan/join.json' <"$LAB/worker.json"
eventually "worker is Ready" '^Ready$' node_status cl-worker-1
eventually "worker enrolled with its role" '^worker$' osnode cl-worker-1 .role
eventually "worker passes its health gates" "$healthy" gates cl-worker-1
check "join file is gone, no CA key or peer certificate arrived" "$(q 2 'sudo find /etc/artisan /etc/etcd /var/lib/artisan -name join.json -o -name "*ca.key" -o -name "peer*" | wc -l')" '^0$'
check "worker does not run etcd" "$(q 2 systemctl is-active etcd)" '^inactive$'
check "both nodes hold the same secrets key" "$( (q 1 'sudo cat /etc/podraft/secrets.key | sha256sum'; q 2 'sudo cat /etc/podraft/secrets.key | sha256sum') | sort -u | wc -l)" '^1$'

# A worker's certificate opens etcd's client port but not its peer port.
jq -r .node_cert "$LAB/worker.json" >"$LAB/w.crt"; (umask 077; jq -r .node_key "$LAB/worker.json" >"$LAB/w.key")
on 1 'sudo install -m 0600 /dev/stdin /root/w.crt' <"$LAB/w.crt"; on 1 'sudo install -m 0600 /dev/stdin /root/w.key' <"$LAB/w.key"
members="sudo curl -sS --http1.1 --max-time 60 --cacert /etc/etcd/pki/peer-ca.crt https://${ips[1]}:2380/members"
check "peer port answers a peer certificate" "$(q 1 "$members --cert /etc/etcd/pki/peer.crt --key /etc/etcd/pki/peer.key")" '"name":"cl-cp-1"'
check "peer port refuses a worker's certificate" "$(q 1 "$members --cert /root/w.crt --key /root/w.key; echo rc=\$?")" 'rc=[1-9]'
q 1 'sudo rm -f /root/w.crt /root/w.key /root/worker.json' >/dev/null
check "firewall opens 7480 and 2379, not 2380" "$(ports_open 2 1)" '^open open closed$'

# ── Enrolling a running node again ───────────────────────────────────────────
again() { q "$1" 'sudo artisan-bootstrap enroll-again; echo "rc=$?"'; }
new_token() { # new_token N NODE ROLE
  hive POST /api/v1/os/enrollment-tokens "{\"role\":\"$3\",\"node\":\"$2\",\"ttl\":\"10m\"}" | jq -r .token |
    on "$1" 'sudo install -m 0600 /dev/stdin /etc/artisan/enrollment.token'
}
since() { q "$1" 'systemctl show -p ActiveEnterTimestampMonotonic --value podraft-daemon; sudo sha256sum /var/lib/artisan/identity/node.key'; }
check "enroll-again needs a token" "$(again 1)" 'a new enrollment token is needed'
n=0
for name in cl-cp-1 cl-worker-1; do
  n=$((n+1)); role="$(osnode "$name" .role)"; was="$(since "$n")"; enrolled="$(osnode "$name" .enrolled_at)"
  new_token "$n" "$name" "$role"
  check "$name is not enrolled again while Hive accepts it" "$(again "$n")" 'hive still accepts the identity'
  q "$n" 'sudo systemctl restart artisan-bootstrap' >/dev/null
  check "the service says that $name's token was not used" "$(q "$n" 'systemctl is-active artisan-bootstrap; sudo journalctl -b -u artisan-bootstrap -p err -o cat --no-pager' | xargs)" '^active .*was NOT used'
  hive DELETE "/api/v1/os/nodes/$name" >/dev/null
  check "$name enrolls again" "$(again "$n")" 'rc=0'
  eventually "$name passes its health gates again" "$healthy" gates "$name"
  check "$name has a new identity in Hive" "$([[ "$(osnode "$name" .enrolled_at)" != "$enrolled" ]] && echo new || echo old)" '^new$'
  check "$name kept its key, and Hive did not restart" "$([[ "$(since "$n")" == "$was" ]] && echo same || echo changed)" '^same$'
done

# ── Work for the worker, with a secret ───────────────────────────────────────
put_secret() { hive PUT /api/v1/projects/shop/secrets/db '{"data":{"password":"kvm-secret-value"}}'; }
eventually "Hive stores secrets" '"name":"db"' put_secret
deploy() {
  hive PUT /api/v1/deployments/shop 'services:
  web:
    image: docker.io/library/nginx:alpine
    labels:
      podraft.node.selector: "cl-worker-1"
    secrets: [password]
secrets:
  password:
    external: true
    name: db/password
' application/yaml
}
eventually "Hive accepts the deployment" '"project":"shop"' deploy
container() { q 2 'sudo podman exec $(sudo podman ps -q --filter ancestor=docker.io/library/nginx:alpine | head -n1) cat /run/secrets/password'; }
eventually "the worker's container reads the secret" '^kvm-secret-value' container
logs() { hive GET /api/v1/deployments/shop/services/web/logs; }
eventually "Hive returns the container's logs" 'start worker process' logs

# ── Reboot ───────────────────────────────────────────────────────────────────
ids() { for n in cl-cp-1 cl-worker-1; do osnode "$n" '"\(.machine_id) \(.public_key) \(.enrolled_at)"'; done | xargs; }
two_ids='^[0-9a-f]{32} [^ ]{44} [0-9TZ:.-]+ [0-9a-f]{32} [^ ]{44} [0-9TZ:.-]+$'
eventually "both nodes have an identity" "$two_ids" ids
have_ids() { ids0="$(ids)"; grep -qE -- "$two_ids" <<<"$ids0"; }
until_ok "$WAIT" have_ids || die "could not read the identities"
boots=(""); for n in 1 2; do boots[n]="$(q "$n" cat /proc/sys/kernel/random/boot_id)"; done
note "rebooting both guests"
q 1 'sudo systemctl reboot' >/dev/null; q 2 'sudo systemctl reboot' >/dev/null
for n in 1 2; do until_ok "$BOOT_TIMEOUT" rebooted "$n" "${boots[$n]}" || die "guest $n did not come back"; done
same_ids() { local now; now="$(ids)"; [[ "$now" == "$ids0" ]] && echo same || echo "$now"; }
n=0
for name in cl-cp-1 cl-worker-1; do
  n=$((n+1))
  boot="$(q "$n" cat /proc/sys/kernel/random/boot_id)"
  eventually "$name is healthy after a reboot" "${healthy/\[^ ]+/$boot}" gates "$name"
  eventually "$name is Ready after a reboot" '^Ready$' node_status "$name"
  check "$name has no failed units" "$(failed_units "$n")" '^0$'
done
eventually "identities did not change" '^same$' same_ids
eventually "the container is back with its secret" '^kvm-secret-value' container
check "still refuses a second cluster" "$(q 1 "$create --node cl-cp-1")" 'already created cluster kvm'
check "artisan-bootstrap has no warnings" "$(q 1 'sudo journalctl -b -u artisan-bootstrap --no-pager | grep -ci warning')" '^0$'

note "DONE failures=$fails"
(( fails == 0 ))
