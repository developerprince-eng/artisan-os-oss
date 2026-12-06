# Artisan OS

A purpose-built, image-based Rocky Linux 10 derivative that runs
[Artisan Hive](../golang/developerprince-podman-hive) nodes without Kubernetes.
Nodes boot a signed, digest-pinned bootc image; OS updates are **staged while
workloads run** and **activated one node at a time** by the Hive leader, which
cordons, drains, reboots and validates each node and rolls it back when it
fails. [Artisan Hub](../nodejs/developerprince-artisan-hub) shows the fleet and
drives rollouts.

> **Status (5 Dec 2026): Phase 1–5 code, G0 open.** The host components, the
> Hive OS Lifecycle Manager and the Hub page are implemented and unit tested.
> No image has been built or booted yet: gate **G0** (choosing a supported
> Rocky 10 bootc base) is open, so `make os-image` stops on purpose. See
> [ADR 0001](docs/adr/0001-image-based-lifecycle-bootc.md).

## How the pieces fit

```text
Hub (UI) ──► Hive API ──► OSLM controller (leader only, fenced)
                │                 │ one MaintenanceRequest per node
                │                 ▼
                │        etcd: /artisan/oslm/v1/{releases,rollouts,maintenance,status,…}
                ▲                 ▲
   status (PUT) │                 │ request (GET)          pull model: Hive never
                └──── artisan-os-agent (unprivileged) ◄──┘ pushes into a node
                              │ typed RPC over a Unix socket
                              ▼
                     artisan-host-broker (root, allowlisted) ──► bootc · systemctl reboot
```

| Component | Where | Role |
| --- | --- | --- |
| `artisan-bootstrap` | this repo, `cmd/` | First boot: preflight (clock, SELinux, x86-64-v3, disk, machine ID), node key, one-time-token enrollment, role services. Quarantines on refusal. |
| `artisan-os-agent` | this repo, `cmd/` | Unprivileged reconciler: reports booted/staged/rollback digests, boot ID and health; executes Stage / Activate / Rollback **at most once** per operation via a durable journal. |
| `artisan-host-broker` | this repo, `cmd/` | The only root service after enrollment. Four typed methods; digest-pinned refs from allowlisted repositories only; peer UID checked with `SO_PEERCRED`. |
| OS Lifecycle Manager | Hive, `internal/oslm` | Releases, rollouts, enrollment, node identities; leader-run state machine with disruption budget, etcd quorum guard and fencing. `--enable-os-lifecycle`. |
| OS Lifecycle page | Hub, `src/pages/OSLifecycle.tsx` | Node OS state, rollouts (approve/pause/resume/abort), releases, enrollment tokens. |

## Repository layout

```text
api/v1alpha1/      wire contract shared with Hive (mirrored in internal/oslm/domain)
cmd/               artisan-bootstrap, artisan-host-broker, artisan-os-agent
internal/          agent, broker, bootc adapter, bootstrap, journal, health, hiveclient, …
Containerfile      bootable image composition (needs the G0 base)
manifests/         pinned base digest, packages, compatibility matrix, release schema
rootfs/            image-owned units, presets, sysusers, tmpfiles, vendor config
security/          image trust policy, registries.d, sysctl hardening, vuln gate, SELinux plan
installer/         bootc kickstart (explicit target disk) and conventional fallback
rpm/               artisan-os.spec (host components as a signed RPM)
scripts/           build wrappers behind the Makefile contract
tests/kvm/         KVM validation harness (blueprint §10)
docs/              ADRs and runbooks
```

## Build contract

```bash
make test vet          # works anywhere Go 1.24+ runs
make build             # linux binaries in build/bin
make verify-base       # G0: needs BASE_IMAGE pinned in manifests/base.env
make rpm os-image      # signed RPM, then the bootable OCI candidate
make sbom scan sign    # SBOM (SPDX), vulnerability gate, cosign signature + attestations
make qcow2 installer   # unified image-builder (bootc-image-builder is deprecated)
make metadata          # release.json (blueprint §4.3)
make test-kvm          # boot, enroll, upgrade and roll back real VMs
make promote CHANNEL=canary   # same digest, no rebuild; registers it with Hive
```

Every image target reads pinned inputs from `manifests/base.env` and refuses
placeholders and floating tags. Tags are discovery pointers only; rollouts
always use the digest in the release metadata.

## Filesystem contract

| Path | Owner | Notes |
| --- | --- | --- |
| `/usr` | image | Replaced by each deployment. Units, binaries, `/usr/lib/artisan/*.json` defaults. |
| `/etc/artisan` | node | Overrides of the vendor JSON; `bootstrap.json`, `node.env`, one-time `enrollment.token` (deleted after use). |
| `/var/lib/artisan` | node | `enrollment.json`, `identity/node.key` (0600), `credentials/hive.token` (0640, agent group), `maintenance/journal.json`, `quarantine.json`. Never reverted by a rollback. |
| `/run/artisan` | runtime | Broker socket. |

## Operating it

* [Enroll a node](docs/runbooks/enrollment.md)
* [Roll out an OS release](docs/runbooks/rollout.md)
* [A rollout halted, or a node is in Recovery](docs/runbooks/recovery.md)
* [Compatibility matrix](manifests/compatibility.json)

## Decisions

* [0001 Image-based lifecycle with bootc, behind gate G0](docs/adr/0001-image-based-lifecycle-bootc.md)
* [0002 Pull-based maintenance protocol and at-most-once reboots](docs/adr/0002-pull-maintenance-protocol.md)
* [0003 Node enrollment and identity](docs/adr/0003-node-enrollment-and-identity.md)

## What is not verified yet

No Artisan image has been built, booted or upgraded; the Containerfile,
scripts, kickstarts, systemd units and KVM harness have not run on Rocky
Linux. The bootc CLI flags in `internal/bootc` (`status --format=json`,
`switch --transport registry --enforce-container-sigpolicy --retain`,
`rollback`) must be confirmed against the bootc version of the G0 base. The
Go code is unit tested on Windows and vetted for Linux.
