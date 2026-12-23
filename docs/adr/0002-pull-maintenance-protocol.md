# 0002 Pull-based maintenance protocol and at-most-once reboots

* Status: Accepted
* Date: 2026-12-05

## Context

The OS Lifecycle Manager (in Hive) decides when a node may be disrupted; the
node performs the work. Leaders change, agents restart, networks partition,
and a reboot cut short looks exactly like a reboot that never started. A
retried request must never reboot a node twice, and a deposed leader must not
be able to drive nodes.

## Decision

* **Pull, not push.** The agent `PUT`s its status and `GET`s at most one
  pending `MaintenanceRequest` from the Hive API
  (`/api/v1/os/nodes/{node}/{status,maintenance}`). Hive never opens a
  connection into a node; a node with no Hive keeps running unchanged.
* **Typed, allowlisted actions only:** `Stage`, `Activate`, `Rollback`.
  Targets are `registry/repo@sha256:…`; the broker also enforces a
  repository allowlist and the image signature policy.
* **Only `Activate` boots a staged image.** Staging uses `bootc switch
  --download-only`, which keeps ostree from finalizing the deployment at
  shutdown; the broker releases it (`--from-downloaded`) as part of `Activate`,
  just before the restart. A rollout can end after `Stage` in many ways: another
  version than registered, a timeout, an abort, a Hive that is gone. None of
  them has to reach the node to be safe. An action that discards the image was
  the alternative: it needs a new protocol version and a node that still
  answers, and leaves a gap before it arrives.
* **Persist before acting.** The controller persists a node's operation ID in
  the rollout (compare-and-swap, fenced on the leader's election key) before
  publishing the request, and republishes from durable state every pass. The
  agent journals an accepted operation before acting, and journals
  `RebootIssued` with the current **boot ID** before asking for a reboot.
* **Evidence, not timers.** A reboot happened when the boot ID changed; it
  succeeded when the booted digest is the expected one. A reboot that does
  not happen within the timeout fails the operation; the agent never retries
  it, and Hive moves the node to Recovery.
* **Fencing.** Each request carries the leadership epoch; the agent keeps the
  highest epoch seen and refuses older ones.
* **Never uncordon on a timeout.** Only a node that passes every gate for the
  whole observation window is uncordoned. Failures stop the rollout and keep
  the node cordoned.

## Consequences

* The protocol is versioned (`os.artisan.io/v1alpha1`, protocol 1). Hive
  mirrors the wire types in `internal/oslm/domain`; releases declare the
  protocol range their agent speaks and the OSLM refuses incompatible nodes.
* Recovery from an OS that never boots is out of band (bootloader fallback,
  BMC/hypervisor console): an agent cannot help from a host that is down.
