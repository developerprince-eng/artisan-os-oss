# Enroll an Artisan OS node

There are four cases:

* [No cluster yet](#first-control-plane-node): create one on its first node.
* [A cluster made by `create-cluster`](#add-a-node-with-a-join-file): add
  nodes with a join file. A cluster you rely on needs
  [three control-plane nodes](#grow-to-three-control-plane-nodes).
* [Workers that are virtual machines, made by a program](#let-workers-get-their-certificate-by-enrolling):
  they join with a token alone, and no secret of the cluster passes through the hypervisor.
* [A Hive that runs elsewhere](#join-with-an-enrollment-token), set up by other
  means: join with an enrollment token and your own etcd settings.

## Join with an enrollment token

1. **Issue a token** — Hub → *OS Lifecycle* → *Enrollment tokens*: pick the
   role (worker, combined, control-plane, operator), optionally bind it to the
   node name, and a lifetime. Or:
   `curl -X POST $HIVE/api/v1/os/enrollment-tokens -d '{"role":"worker","node":"node-4","ttl":"1h"}'`
   The token is shown once.
2. **Provision the machine** with the QCOW2 or the installer ISO
   (`artisan.disk=/dev/disk/by-id/<target>` is mandatory on bare metal) and
   give it, through cloud-init or the kickstart `%post`:
   * `/etc/artisan/bootstrap.json` → `{"hive_url": "https://hive:7480", "ca_file": "/etc/artisan/hive-ca.pem"}`
   * `/etc/artisan/enrollment.token` (mode 0600)
   * a hostname, which becomes the node name (or set `"node"` in
     `bootstrap.json`). With cloud-init, set `local-hostname` in the metadata
     or `fqdn` in the user data: `hostname` alone leaves Rocky at `localhost`,
     and a node called `localhost` waits instead of enrolling.
   * `/etc/podraft/podraft-daemon.env` (mode 0640) → how the Hive daemon
     reaches the cluster's etcd, for example
     `PODRAFT_ETCD_ENDPOINTS=https://198.19.7.1:2379`. Setting
     `PODRAFT_EXTRA_ARGS` here replaces the image's default, so repeat
     `--authorization-mode=RBAC --enable-os-lifecycle`.
3. **Boot.** `artisan-bootstrap.service` validates the host, enrolls and
   enables the role's services. Check with
   `journalctl -u artisan-bootstrap` and Hub → *OS Lifecycle* → *Nodes*.

## First control-plane node

Boot a machine from the Artisan OS image with a host name and a fixed IP
address, and without `enrollment.token` or `join.json`. It stays idle until you
run, on that machine:

```bash
sudo artisan-bootstrap create-cluster --name prod --node cp-1 --address 198.19.7.11
```

* `--node` must be the machine's own node name (its host name, or `"node"` in
  `bootstrap.json`). It guards against running the command on the wrong machine.
* `--address` is where the other nodes will reach this one. It ends up in
  certificates and cannot be changed later.
* `--role combined` also runs the workload gateway on this node. The default,
  `control-plane`, does not, but Hive's scheduler ignores the role and may still
  place workloads there: use `combined`, or cordon the node.

The command creates the certificate authorities and the secrets key, starts etcd
and Hive with TLS, enrolls the node with its own Hive, and opens TCP ports 7480
(Hive) and 2379 (etcd) in firewalld. Then:

1. **Back up** `/var/lib/artisan/cluster` and `/etc/podraft/secrets.key` to
   storage off the node. Without the first you cannot add nodes; without the
   second, stored secrets are lost. Nothing backs up etcd itself yet.
2. Read the administrator token from `/var/lib/podraft/bootstrap-admin.token`.
   Clients trust the CA in `/etc/artisan/pki/cluster-ca.crt`:

   ```bash
   curl --cacert cluster-ca.crt -H "Authorization: Bearer $TOKEN" https://198.19.7.11:7480/api/v1/nodes
   ```

`podraftctl` talks to etcd and needs the node's certificate, on the node:

```bash
sudo bash -c 'set -a; . /etc/artisan/cluster.env; podraftctl node list --endpoints=$PODRAFT_ETCD_ENDPOINTS'
```

**It refuses** when the node already has an enrollment, a token or join file,
etcd data or settings, a secrets key, or a quarantine, and says which. There is
no override: if the node really is to start over, reinstall it.

**It was interrupted**, or Hive did not come up in time: look at
`journalctl -u etcd -u podraft-daemon`, then run the same command again. It
continues with the keys it already made. Until then the node enrolls nowhere.

**With one control-plane node** the cluster stops when that node does
(containers keep running), so [grow to three](#grow-to-three-control-plane-nodes).
Until then Hive never approves an OS rollout for that node: its quorum check
would have to allow etcd to go down. Update it by hand:

```bash
sudo bootc switch host18.example.internal/artisan/os@sha256:<digest>
sudo systemctl reboot
```

## Add a node with a join file

Give the new machine a host name and a fixed IP address, then on the first
node, for a worker:

```bash
sudo artisan-bootstrap add-node --node worker-1 --address 198.19.7.21 --out /root/worker-1.json
```

Copy the file to `/etc/artisan/join.json` on the new node within an hour (or the
`--ttl` you gave), owned by root with mode 0600, and delete every other copy:

```bash
sudo install -m 0600 worker-1.json /etc/artisan/join.json
```

`artisan-bootstrap.service` retries every 30 seconds, so the node enrolls by
itself; check `journalctl -u artisan-bootstrap`. It deletes the file afterwards.

**Treat the file like a root password of the whole cluster**, also after it was
used: it holds an etcd client certificate and the secrets key, and for a
control-plane node also an etcd peer certificate. Use SSH. Never put it in
cloud-init user data or a kickstart, where copies stay behind.

The node certificate is valid for two years, and nothing renews it yet. During
the last 90 days `artisan-bootstrap` logs a warning at every boot.

## Grow to three control-plane nodes

Add two nodes the same way, with `--role control-plane`, or `--role combined`
to also run the workload gateway there:

```bash
sudo artisan-bootstrap add-node --node cp-2 --role control-plane --address 198.19.7.12 --out /root/cp-2.json
```

**Do both in one sitting.** With two members etcd needs both, so a cluster of
two stops when *either* node does: that is worse than one. With three it goes on
without any one of them. Wait until the second node is in before you start the
third; if you do not, it waits by itself.

The new node enrolls, joins etcd without a vote, copies the data, gets its vote
and only then starts Hive. Follow it with `journalctl -fu artisan-bootstrap`.
After a reboot or an error it continues where it was. The members, from any
control-plane node:

```bash
sudo etcdctl --cacert /etc/artisan/pki/cluster-ca.crt --cert /etc/artisan/pki/node.crt \
  --key /etc/artisan/pki/node.key --endpoints https://127.0.0.1:2379 member list
```

Control-plane nodes must reach each other on TCP 2380 as well as on 7480 and
2379. `add-node` opens it in firewalld on the first node and the new node opens
all three on itself. Firewalls in between are yours to open.

The other nodes find out by themselves within about five minutes
(`artisan-control-plane.timer`; the result is in
`/var/lib/artisan/control-plane.json`). Workers restart their Hive daemon once
for each new node; containers keep running. Clients of yours, such as Hub or a
load balancer, still need the new addresses from you.

**The first node stays special in one way:** it holds the certificate
authorities, so `add-node` works only there. The cluster runs without it.

**It refuses** to join etcd, and `journalctl -u artisan-bootstrap` says what to
do, when a member with its name or address has run before, or when the machine
holds etcd data from elsewhere. It keeps trying, so it continues once that is
solved.

### When a control-plane node loses power

With three of them the cluster goes on by itself: containers keep running,
another node takes over as leader, and workers drop their connections to the
dead node after about 15 seconds. A request to Hive at that very moment can hang
for up to a minute; send it again. When the node is back it rejoins by itself.

### Replace a lost control-plane node

For any but the first node. While one of three is lost, the other two must stay
up, so do not put this off.

If the machine still runs and only its OS agent is refused, [enroll it again](#enroll-a-running-node-again) instead.

1. On a running control-plane node, look up the lost member's ID with the
   command above and remove it: the same command with `member remove <ID>`
   instead of `member list`.
2. Decommission the node in Hub → *OS Lifecycle* → *Nodes*. If its address will not be
   used again, also delete it from Hive's nodes ([step 4](#remove-a-node)).
3. Reinstall the machine and add it again with `add-node`. It may keep its name
   and address.

## Let workers get their certificate by enrolling

A join file opens the whole cluster, so it must not go into a virtual machine's seed or task. Workers can
do without one ([ADR 0007](../adr/0007-certificates-by-enrolling.md)). Once, on the node that ran
`create-cluster`:

```bash
sudo artisan-bootstrap enable-signer
journalctl -u artisan-cert-signer
```

It lets the certificate authority answer enrolled workers by itself. For each worker:

1. Issue a token with a `setup` that has the node's `address`, and the machine's `system_uuid` (Hive's
   [os-lifecycle.md](https://github.com/developerprince-eng/artisan-hive-container-cluster-solution/blob/main/docs/os-lifecycle.md#nodes-set-up-by-their-token)).
   Keep its life short: 15 minutes is enough for a boot.
2. Give the machine a host name, that fixed address, and in `/etc/artisan`: `bootstrap.json` with
   `hive_url` and `ca_file`, the cluster's CA certificate, and `enrollment.token` (mode 0600).
3. Boot it. It enrolls, makes its own key, and waits for its certificate: `journalctl -u artisan-bootstrap`.

The node has 30 minutes from enrolling to get its certificate. After that, remove it and start again with a new
machine or a reinstalled one.

## Let a node run images from another registry

A node pulls workload images only from the registries its image lists. Allow more
with their host, or host and path, on every node that runs workloads:

```bash
echo '{"registries": ["registry.example.com/apps"]}' | sudo tee /etc/artisan/registries.json
sudo systemctl restart artisan-image-trust
```

A registry with its own CA also needs `/etc/containers/certs.d/<host>/ca.crt`. Do
not edit `/etc/containers/policy.json`: it is written again at every boot.

## Before customers' workloads run on it

Open the gateway in firewalld on every node that has one:

```bash
sudo firewall-cmd --permanent --add-service=http --add-service=https && sudo firewall-cmd --reload
```

Ports that containers publish, 30000 to 30999, need nothing: the image lets only the cluster's nodes
reach them ([ADR 0006](../adr/0006-host-port-firewall.md)). A node follows Hive's list of nodes by itself,
within about a minute. To see whom it lets in, and why a refresh failed:

```bash
sudo nft list table inet artisan_hostports
journalctl -u artisan-hostport-peers
```

If a gateway times out only for apps on one other node, that node may not know this one. Look at both there.

**A node that got the rules by hand**, from Hive's `install.sh`, before its image had them: the image's rules
and list replace them about a minute after a restart. Remove what is left:

```bash
sudo rm /etc/systemd/system/artisan-hostports.service /etc/podraft/hostports.nft
sudo systemctl daemon-reload
sudo systemctl reenable artisan-hostports
```

## Enroll a running node again

After [a restore of etcd](https://github.com/developerprince-eng/artisan-hive-container-cluster-solution/blob/main/docs/backup-restore.md),
or when a node was decommissioned by mistake, Hive refuses the node's OS agent: `journalctl -u artisan-os-agent` says
`hive rejected the node credentials`, and its OS health is `Unknown`. Everything else on the node goes on. Give it a new
identity in place, also on the first node. One node at a time:

1. Decommission it in Hub → *OS Lifecycle* → *Nodes*, or `DELETE /api/v1/os/nodes/<node>`. A restored Hive
   still knows the node and refuses to enroll it otherwise.
2. Issue a token bound to the node's name, with the role it has (`role` in `/var/lib/artisan/enrollment.json`).
3. On the node:

   ```bash
   sudo install -m 0600 /dev/stdin /etc/artisan/enrollment.token   # paste the token, then Ctrl-D
   sudo artisan-bootstrap enroll-again
   ```

The node keeps its name, role, key, certificates and etcd membership. Only the OS agent restarts; containers, the gateway,
Hive and etcd do not. Its OS health is back within a minute.

**It refuses** while Hive still accepts the node, when no Hive answers, for a token of another role, and on a
copied disk. The identity files are then as they were. When Hive refused the token, or the answer got
lost, start again at step 1: a token works once.

A new token alone does nothing: `artisan-bootstrap.service` only checks an enrolled node, and logs an error
that the token was not used.

## Remove a node

1. Drain it, and wait until its workloads run elsewhere: Hub, or `podraftctl node drain <node>`.
2. Decommission it in Hub → *OS Lifecycle* → *Nodes*. This revokes its identity.
3. Turn the machine off. A control-plane node must also
   [leave etcd](#replace-a-lost-control-plane-node).
4. Delete it from Hive's nodes: `podraftctl node delete <node>`, or `DELETE /api/v1/nodes/<node>`. Only
   then do the others stop letting its address reach published ports. If it still runs, it registers again.

## If it is quarantined

`/var/lib/artisan/quarantine.json` holds the reason (failed preflight,
refused token, cloned machine ID, a disk that was restored or copied to another machine). The service has stopped retrying and has
failed with status 77. Fix the cause, issue a new token if the
old one was used or expired (for a node with a join file: delete the node's
`join.json` and make a new one with `add-node`), then remove the file and `systemctl restart
artisan-bootstrap`. A cloned VM needs a fresh machine ID
(`rm /etc/machine-id && systemd-machine-id-setup`) and a reboot first.
