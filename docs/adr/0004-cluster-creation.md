# 0004 Cluster creation

* Status: Accepted
* Date: 2026-12-12

## Context

`artisan-bootstrap` only joins: it needs a running Hive to trade a token with.
A first control-plane node has none. It also needs things no component creates
or delivers today:

* **TLS.** Hive refuses plaintext to a non-loopback etcd, and the image's etcd
  listens on loopback only.
* **etcd access on every node, workers included.** Each Hive daemon talks to
  etcd directly, so a worker needs an etcd client certificate.
* **The secrets key**, the same 32 bytes on every node. Without it Hive runs
  with secrets switched off.

Hive already does the rest. On an empty etcd its daemon generates a bootstrap
admin and writes the token to `/var/lib/podraft/bootstrap-admin.token`, and that
admin can issue enrollment tokens. This design needs **no change in Hive**.

## Decision

### 1. An explicit command

```bash
sudo artisan-bootstrap create-cluster --name prod --node cp-1 --address 198.19.7.11
```

`--role` is `control-plane` (default) or `combined`. Nothing else creates a
cluster: no unit, configuration key or file triggers it, and
`artisan-bootstrap.service` keeps only joining. `--node` must match the host's
own node name, so a provisioning script copied to other machines fails there
instead of creating more clusters. `--address` must be a non-loopback address
of this host.

### 2. When it refuses

Before writing anything it takes the lock that `artisan-bootstrap.service` will
also take, runs the normal preflight, and refuses when it finds any of these.
It names what it found, and there is no `--force`.

| Found | Means |
| --- | --- |
| `enrollment.json` | already a cluster member |
| `quarantine.json` | an operator has not resolved an earlier failure |
| `enrollment.token` or `join.json` in `/etc/artisan` | provisioned to join |
| anything in `/var/lib/etcd`, or `/etc/etcd/etcd.env` | has, or is configured for, an etcd member |
| `/etc/podraft/secrets.key` | holds another cluster's key |
| `node.env` or `cluster.env` in `/etc/artisan` | configured for a cluster |
| `etcd` or `podraft-daemon` running | in use |

**Interrupted runs.** Its first write is `/var/lib/artisan/cluster/cluster.json`
(cluster ID, arguments, machine ID, phase `creating`). Running the same command
again continues from there and keeps every key already made. Only that record,
on the same machine with the same arguments, excuses what creation itself made.
A token, join file or quarantine is still refused. Until it finishes, `artisan-bootstrap.service` refuses to enroll.

### 3. Steps

1. Create the certificate authorities, this node's certificates and the secrets key.
2. Write the etcd, Hive and node settings.
3. Start etcd as a new one-member cluster, then Hive. Neither is enabled yet, so
   a reboot halfway starts nothing.
4. **Enroll this node through its own Hive.** With the bootstrap admin token,
   issue a 10-minute token bound to this node and role, then run the existing
   enrollment code against `https://<address>:7480`. The first node gets its
   OS-agent identity exactly like every other node. If an earlier run lost the
   reply, it first decommissions its own record (same machine ID and key).
5. Open 7480/tcp and 2379/tcp in firewalld, which the image enables and which
   blocks both today. Enable the role's services and mark the cluster `created`.

It prints where the admin token is, not the token.

### 4. Certificates

Two ECDSA P-256 authorities, generated on the first node. Their keys stay there,
in `/var/lib/artisan/cluster/pki` (root, 0600).

| Authority | Signs | Given to |
| --- | --- | --- |
| Cluster CA | One certificate per node: CN = node ID, address in the SANs, server and client use. Serves the Hive API, and etcd clients on 2379; authenticates the node to both. | every node |
| etcd peer CA | etcd peer certificates (2380) | control-plane and combined nodes |

The separate peer CA stops a worker's certificate from being used to join etcd
replication. etcd requires client certificates on loopback too; the image's
plaintext default would give any local process full control of the cluster.
Authorities last 10 years and node certificates 2 years. `artisan-bootstrap`
warns at every boot in the last 90 days.

The Hive unit gains `/etc/artisan/cluster.env` and a separate
`$ARTISAN_CLUSTER_ARGS`. An operator who overrides `PODRAFT_EXTRA_ARGS` then
cannot drop the TLS flags by accident and fall back to plain HTTP.

### 5. How later nodes get certificates and keys: a join file

```bash
sudo artisan-bootstrap add-node --node worker-1 --role worker --address 198.19.7.21 --out worker-1.json
```

Run on the node that holds the authorities. It writes one 0600 file with the
Hive URL, the cluster CA, a one-time enrollment token bound to the node, the
node's certificate and key, the etcd endpoints and the secrets key, plus the
peer certificate for control-plane nodes. Copied to `/etc/artisan/join.json` on
the new node, it is picked up by `artisan-bootstrap.service`, which installs the
contents, enrolls and deletes it. Today's `bootstrap.json` plus
`enrollment.token` keeps working.

**The join file is more sensitive than a token.** A used token is worthless; a
used join file still opens etcd and every Hive secret. Copy it over SSH. Do not
put it in cloud-init user data, which stays on the seed disk and in
`/var/lib/cloud`.

### 6. Later control-plane nodes

```bash
sudo artisan-bootstrap add-node --node cp-2 --role control-plane --address 198.19.7.12 --out cp-2.json
```

Run on the first node, like every `add-node`. It refuses when etcd already has
a member with that name or address, opens the etcd peer port (2380/tcp) on the
first node, and adds the peer CA certificate and the node's own peer
certificate to the join file. `combined` works the same way.

The new node then, from `artisan-bootstrap.service`:

1. Installs the join file and opens 7480, 2379 and 2380.
2. **Enrolls with Hive**, then deletes the join file.
3. Asks etcd for its members and joins as a learner (`member add --learner`),
   which does not affect quorum. Asking at that moment means a join file cannot
   carry a stale member list.
4. Writes that membership to `/etc/etcd/etcd.env`, enables and starts etcd.
5. Retries `member promote` until etcd accepts that the learner has caught up.
6. Enables and starts its other services. Its Hive talks only to its own etcd
   member, and a learner does not answer Hive, so Hive must not start earlier.

The order matters. A refused or expired token quarantines the node. If it were
an etcd voter by then, with etcd not yet enabled, its next reboot would leave
one of two voters off and stop the whole cluster. For the same reason etcd is
enabled before the promotion, not after it.

Progress is kept in `/var/lib/artisan/cluster/member.json`, written before
anything else, so an interrupted join continues at the next retry or boot.

It refuses, and names what to do, when

* it holds etcd data that is not from this join,
* its name or address belongs to a member that has run before: a lost node must
  be removed from etcd first,
* the member at its address is a voter that never started, or
* its own member was removed from the cluster while it was away.

etcd allows one learner at a time, so a second node joining meanwhile waits.
Two voters tolerate no failure: go from one to three in one sitting.

### 7. Existing nodes learn about new control-plane nodes

`artisan-control-plane.timer` runs `artisan-bootstrap refresh-control-plane` on
every enrolled node after boot and every five minutes. It asks etcd for its
voters and writes `/var/lib/artisan/control-plane.json`, which holds no secret.

* **The OS agent** reads it on every request and tries each control-plane
  node's Hive until one answers. It stays with that one until it fails. A 401
  is tried elsewhere too: a Hive cut off from etcd cannot verify any token and
  answers the same.
* **Workers and operators** get the new etcd endpoints in `cluster.env`, and
  `podraft-daemon` is restarted when they changed. Containers keep running.
* **Control-plane nodes** keep using only their own etcd member.

An unreachable etcd changes nothing. Nodes that do not come from a join file or
`create-cluster` have no `cluster.env` and are left alone.

## Alternatives

* **Hive signs certificates during enrollment.** The node would send a signing
  request with its token and get its certificates and the secrets key back over
  TLS, so provisioning would carry only a one-time token and the CA. Better in
  the long run, but it changes Hive's enrollment API and gives Hive the CA key.
  It could replace the join file later without changing `create-cluster`.
* **Write the first node's records straight into etcd.** Duplicates Hive's
  storage format here.
* **Create a cluster whenever no Hive is configured.** One typo in
  provisioning would split the fleet into separate clusters.

## Consequences

* The first node holds the authorities, and until there are three control-plane
  nodes the only etcd copy that counts. The runbook must say to back up
  `/var/lib/artisan/cluster` and `/etc/podraft/secrets.key` off the node.
  Without the first, no node can be added; without the second, stored secrets
  are lost.
* **Hive cannot roll out OS updates to the only control-plane node.** Its
  quorum guard never allows a sole etcd voter to go down, so that node's rollout
  waits forever. It must be updated by hand until there are three.
* A join file for a control-plane node also opens etcd replication. It is as
  sensitive as a worker's, which already opens all of etcd.
* Hive restarts on every worker each time the control plane changes, spread over
  a minute.
* **Unauthorized is not proof.** Hive answers 401 both for a revoked token and
  when it cannot reach etcd to check one, so a revoked agent asks every Hive.
* **A member that loses power closes no connections.** A worker spreads its etcd
  calls over all members, and calls already sent to the dead one hung until
  Linux dropped the connection: in a test it started nothing for 15 minutes,
  while its lease lived on through the others and it looked `Ready`. Hive's etcd
  client now checks its connections and drops a silent one after 15 seconds.
  `rpm/patches/hive-etcd-keepalive.patch` carries that until the pinned Hive
  commit contains it.
* Hive's scheduler ignores the node role, so it may place workloads on a
  `control-plane` node, which has no gateway. Use `combined` or cordon the node.
* Not covered, each needing its own work: certificate renewal (due within two
  years), etcd snapshots and restore, and replacing the first node for good: it
  holds the authorities, and its record names its own address.

## Verification

* Unit tests: every refusal, resuming after each step, certificate contents and
  that each role receives only its own material, join file handling, and that
  the service never creates a cluster.
* `tests/kvm/cluster/run.sh`: two VMs on a private network with TLS throughout.
  VM 1 stays idle until `create-cluster`, then becomes Ready with a healthy
  agent; a second `create-cluster` refuses; VM 2 joins as a worker from its join
  file and runs a container that uses a Hive secret; both survive a reboot; a
  worker's certificate is refused on the etcd peer port.
* Unit tests for section 6: resuming after a power cut behind each change to
  etcd, lost replies, a refused token that must not touch etcd, and each refusal.
* `tests/kvm/cluster/grow.sh`: four VMs. A worker joins a one-node cluster,
  which then grows to three control-plane nodes; the third gets a refused token
  first and loses power while joining. With the first node powered off, Hive
  accepts changes, the worker starts a container and survives a reboot, and
  every OS agent keeps reporting. Passed on 2026-12-13, 68 checks.
