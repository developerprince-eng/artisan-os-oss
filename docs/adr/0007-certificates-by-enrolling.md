# 0007 Certificates by enrolling, and copied disks

* Status: Accepted, implemented
* Date: 2026-12-23

## Context

Artisan Cloud makes workers that are virtual machines. Two things in this image did not fit:

* A worker needs a certificate and the secrets key, and got them from a join file (ADR 0004). That file opens the
  whole cluster, also after use, and a hypervisor keeps what it is given: in tasks, disks, snapshots and backups.
* A restored backup of a node is a second machine with the same disk. Its machine ID, key and credentials are
  all the original's, so the check at boot passed. And although a quarantined node's OS agent stays off, its Hive
  daemon and gateway started at the next boot: they are enabled once and looked at nothing.

## Decision

* **A token is enough for a worker.** When Hive's answer to the enrollment names an address, the node makes a key,
  asks Hive for a certificate with its own identity, and installs what it gets. The private key never leaves the
  node, and the authority must be the one the node was told to trust. Hive's side is its ADR 0027.
* **The signer runs beside the certificate authority.** `artisan-cert-signer.service`, on the node that ran
  `create-cluster`, reads the waiting requests from Hive and answers them. It has an account of its own that can
  do nothing else. It never signs the name or the address of a control-plane node.
* **An operator turns it on**, with `artisan-bootstrap enable-signer`. Before that only `add-node` uses the
  authority.
* **The machine is part of the identity.** Enrolling records the DMI product UUID, and every boot compares it. A
  restored or copied disk is quarantined. Nodes enrolled earlier have no UUID on record and are compared as before.
* **Quarantine stops Hive and the gateway.** Both start after the check and only without the marker. A check
  that fails for now (no network yet, say) is no quarantine and stops nothing. etcd still starts: turning a voter
  off could cost the cluster its quorum.

## Consequences

* While that first node is off, no new worker can join. Running ones are not affected.
* A node that fails its checks at a boot, on too little free space for instance, now runs no apps until an operator
  has looked at it.
* **A snapshot that is rolled back is not noticed**: it is the same machine. The hypervisor has to refuse
  snapshots of nodes.
* A machine whose mainboard is replaced gets a new UUID, and has to be enrolled again.
* Certificates are still valid for two years, are not renewed and cannot be revoked (ADR 0004).

## Alternatives

* **Send the join file through the guest agent after the boot.** The hypervisor's task still carries it.
* **Let Hive sign.** Every node runs Hive, so the authority's key would be on every node.
