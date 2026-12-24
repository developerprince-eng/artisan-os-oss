# 0003 Node enrollment and identity

* Status: Accepted (bearer tokens now; mTLS later)
* Date: 2026-12-05

## Decision

* An administrator issues a **one-time enrollment token** in Hive/Hub
  (`POST /api/v1/os/enrollment-tokens`): role, optional node name, TTL
  (1 min–7 days). Only a SHA-256 of the token is stored.
* The provisioning system (cloud-init, kickstart `%post`) writes it to
  `/etc/artisan/enrollment.token`. **Never in an image.**
* On first boot `artisan-bootstrap` generates the node's ed25519 key, and
  sends name, machine ID and public key with the token to the unauthenticated
  `POST /api/v1/os/enroll`.
* Hive consumes the token and claims the node name **in one etcd
  transaction**, refuses a machine ID that is already enrolled (cloned disks
  and VM templates), then creates the service account `artisan-node-<node>`
  bound to the built-in role `artisan-os-node` (get `os/nodes/maintenance`,
  update `os/nodes/status`). The API additionally confines a node identity
  to its own node.
* Every refusal answers the same `401`; a refused node writes
  `/var/lib/artisan/quarantine.json` and starts no role services. Transient
  failures are retried.
* Decommissioning (`DELETE /api/v1/os/nodes/{node}`) revokes the identity;
  the machine must enroll again with a new token.
* **Enrolling again is an operator's command,** `artisan-bootstrap enroll-again` (2026-12-24), not something the
  service does at boot when it finds a token. A restore of etcd voids every node's token, and reinstalling was the
  only other way; the first control-plane node, which holds the certificate authorities, had none. The command asks
  Hive with the present identity first and goes on only when that is refused. It writes the new identity after Hive
  accepted the token, keeps the node's key and role, never quarantines, and restarts only the OS agent, the one
  user of the identity. A token found by the service on an enrolled node is logged as an error; the
  service does not fail, so a forgotten file cannot stop a node from starting.

## Consequences and follow-ups

* TLS server trust is established out of band (`ca_file`); plaintext HTTP to a
  non-loopback Hive is refused unless explicitly allowed for development.
* The node key is registered but not yet used to authenticate: moving the
  agents to mTLS with certificates issued against that key is Phase 6 work.
* Control-plane membership (etcd learner → voter) stays a separate,
  quorum-aware operator workflow; enrollment only assigns the role.
