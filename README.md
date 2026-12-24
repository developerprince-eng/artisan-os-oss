# Artisan OS

A purpose-built, image-based Rocky Linux 10 derivative that runs
[Artisan Hive](../golang/developerprince-podman-hive) nodes without Kubernetes.
Nodes boot a signed, digest-pinned bootc image; OS updates are **staged while
workloads run** and **activated one node at a time** by the Hive leader, which
cordons, drains, reboots and validates each node and rolls it back when it
fails. [Artisan Hub](../nodejs/developerprince-artisan-hub) shows the fleet and
drives rollouts.

> **Status (13 Dec 2026): a three-control-plane cluster works in VMs, G0 not closed.**
> The image is composed from Rocky 10.3 packages and includes the Hive daemon
> and etcd. In KVM a fresh node enrolls with a real Hive, runs a container, and
> Hive updates it and rolls back a broken release. A first node can also start
> its own cluster, workers can join it, and with three control-plane nodes it
> survives the loss of one. Not production-ready: see
> [what is not verified](#what-is-not-verified-yet) and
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
| `artisan-bootstrap` | this repo, `cmd/` | First boot: preflight (clock, SELinux, x86-64-v3, disk, machine ID), node key, one-time-token enrollment, role services. Quarantines on refusal. Operators also run it to [create a cluster and add nodes](docs/runbooks/enrollment.md#first-control-plane-node). |
| `artisan-os-agent` | this repo, `cmd/` | Unprivileged reconciler: reports booted/staged/rollback digests, boot ID and health; executes Stage / Activate / Rollback **at most once** per operation via a durable journal. |
| `artisan-host-broker` | this repo, `cmd/` | The only root service after enrollment. Five typed methods; digest-pinned refs from allowlisted repositories only; peer UID checked with `SO_PEERCRED`. |
| OS Lifecycle Manager | Hive, `internal/oslm` | Releases, rollouts, enrollment, node identities; leader-run state machine with disruption budget, etcd quorum guard and fencing. `--enable-os-lifecycle`. |
| OS Lifecycle page | Hub, `src/pages/OSLifecycle.tsx` | Node OS state, rollouts (approve/pause/resume/abort), releases, enrollment tokens. |

## Repository layout

```text
api/v1alpha1/      wire contract shared with Hive (mirrored in internal/oslm/domain)
cmd/               artisan-bootstrap, artisan-host-broker, artisan-os-agent
internal/          agent, broker, bootc adapter, bootstrap, cluster, pki, journal, health, hiveclient, …
Containerfile      bootable image composition (needs the G0 base)
manifests/         pinned base digest, packages, Hive and etcd versions, compatibility matrix
rootfs/            image-owned units, presets, sysusers, tmpfiles, vendor config, rendered branding
branding/          Artisan logo masters, boot menu theme notes and the script that renders them
security/          image trust policy, registries.d, sysctl hardening, vuln gate, SELinux plan
installer/         bootc kickstart (explicit target disk) and conventional fallback
rpm/               specs for artisan-os, artisan-hive and artisan-etcd
scripts/           build wrappers behind the Makefile contract
tests/kvm/         KVM validation harness (blueprint §10)
docs/              ADRs and runbooks
```

## Build contract

```bash
make test vet          # works anywhere Go 1.24+ runs
make build             # linux binaries in build/bin
make base-image        # compose the Rocky 10 bootable base (rootful podman)
make rpm os-image      # the three RPMs built on Rocky, then the bootable OCI candidate
make sbom scan sign    # SBOM (SPDX), vulnerability gate (security/README.md), cosign signature + attestations
make qcow2 installer   # QCOW2 and installer ISO (unified image-builder, rootful podman)
make test-disks        # boot the QCOW2 and install from the ISO in VMs
make dist              # collect image, QCOW2 and ISO with checksums in build/dist
make publish-gitlab publish-github   # upload build/dist (see scripts/publish.sh)
make metadata          # release.json (blueprint §4.3)
make test-kvm          # boot, enroll, upgrade and roll back real VMs
make promote CHANNEL=canary   # same digest, no rebuild; registers it with Hive
```

For a local development build, as root on a Linux host (WSL 2 works; build on
a Linux filesystem, not `/mnt/c`):

```bash
make base-image
ALLOW_DIRTY=1 make rpm
PUSH=0 make os-image
```

`make rpm` also builds the Hive daemon from the commit pinned in
`manifests/components.env` (set `HIVE_SOURCE=/path/to/hive` to use a local
clone instead of fetching it) and packages the upstream etcd release after
checking its SHA-256. To move Hive forward, change `HIVE_REF` there. `make
base-image` always installs Rocky's newest packages, never cached ones: that is
how a rebuild picks up security updates.

Every image target reads pinned inputs from `manifests/base.env` and refuses
placeholders and floating tags. Tags are discovery pointers only; rollouts
always use the digest in the release metadata.

## Published images

[.gitlab-ci.yml](.gitlab-ci.yml) builds the bootable image, the QCOW2 and the
installer ISO for every push to `main` (channel `latest`) and every tag `vX.Y.Z`,
and publishes them. Its header lists the runner, permissions and variables it
needs.

| | GitLab | GitHub |
| --- | --- | --- |
| Bootable image | `artisan-os-*.oci.tar` in the package; the container registry if the project has one | `ghcr.io/developerprince-eng/artisan-os:latest` |
| QCOW2, ISO | package `artisan-os/latest` | `ghcr.io/developerprince-eng/artisan-os/qcow2:latest`, `…/iso:latest` (`podman artifact pull`, then `podman artifact extract`) |

* **QCOW2**: import it in a hypervisor (UEFI) with cloud-init user data that
  creates a user. It has no login of its own.
* **ISO**: boot it (UEFI). It asks for the disk, the root password and a user, and
  erases nothing before you begin the installation. Create a user or set the root
  password: without either nobody can log in.

Then [create a cluster or join one](docs/runbooks/enrollment.md). These images
are unsigned, and installed machines look for updates at
`host18.example.internal/artisan/os`, which only exists where you provide it.

## Filesystem contract

| Path | Owner | Notes |
| --- | --- | --- |
| `/usr` | image | Replaced by each deployment. Units, binaries, `/usr/lib/artisan/*.json` defaults. |
| `/etc/artisan` | node | Overrides of the vendor JSON; `bootstrap.json`, `node.env`, one-time `enrollment.token` or `join.json` (deleted after use). `cluster.env` and `pki/`: this node's certificates, and how it reaches Hive and etcd. |
| `/etc/podraft` | node | `podraft-daemon.env` (etcd endpoints, TLS, flags) and `secrets.key`, over the defaults in `/usr/lib/podraft`. |
| `/etc/etcd` | node | `etcd.env` (membership and TLS, over the single-member loopback defaults in `/usr/lib/etcd`) and `pki/`. |
| `/var/lib/artisan` | node | `enrollment.json`, `identity/node.key` (0600), `credentials/hive.token` (0640, agent group), `maintenance/journal.json`, `quarantine.json`; `control-plane.json`, the Hive and etcd members the node knows, refreshed every five minutes; `hostport-peers.json`, the nodes that may reach published ports; `cluster/member.json` on a control-plane node that joined, its progress; on the node that created the cluster, `cluster/` with its certificate authorities. Never reverted by a rollback. |
| `/run/artisan` | runtime | Broker socket. |

## Operating it

* [Create a cluster, enroll or remove a node](docs/runbooks/enrollment.md)
* [Roll out an OS release](docs/runbooks/rollout.md)
* [A rollout halted, or a node is in Recovery](docs/runbooks/recovery.md)
* [Compatibility matrix](manifests/compatibility.json)

## Decisions

* [0001 Image-based lifecycle with bootc, behind gate G0](docs/adr/0001-image-based-lifecycle-bootc.md)
* [0002 Pull-based maintenance protocol and at-most-once reboots](docs/adr/0002-pull-maintenance-protocol.md)
* [0003 Node enrollment and identity](docs/adr/0003-node-enrollment-and-identity.md)
* [0004 Cluster creation](docs/adr/0004-cluster-creation.md)
* [0005 Release trust: versions, keys and registries](docs/adr/0005-release-trust.md)
* [0006 Host-port firewall](docs/adr/0006-host-port-firewall.md)
* [0007 Certificates by enrolling, and copied disks](docs/adr/0007-certificates-by-enrolling.md)

## What has been verified

On 2026-12-12 with one KVM guest (UEFI, ext4 root, 2 vCPU) and a throwaway
signing key.

[tests/kvm/milestone](tests/kvm/milestone/run.sh), the host alone (run before
the Hive daemon and etcd were added to the image):

* the guest boots with SELinux enforcing, no failed units and its own machine ID;
* the host broker refuses other users, unknown methods, foreign repositories,
  tags and an unsigned image, and stages a signed one;
* reboot into the update and rollback to the previous image both work, through
  the broker, and data in `/var` survives both.

[tests/kvm/e2e](tests/kvm/e2e/run.sh), with a real Hive control plane running
from the same image in containers, from a clean install (23 checks):

* the guest enrolls by itself as a worker, becomes Ready, passes its health
  gates, and the one-time token is gone from both sides;
* Hive runs a container on it and removes it again;
* an unsigned release halts while staging: no cordon, no reboot;
* a good release completes with exactly one reboot;
* a release that boots without its Hive daemon is rolled back by Hive, and the
  node stays cordoned for review.

[tests/kvm/cluster](tests/kvm/cluster/run.sh), two guests and no other Hive, TLS
throughout, from a clean install on 2026-12-14 (48 checks):

* nothing happens until an operator acts, and `create-cluster` refuses a wrong
  host name, a foreign address and a node provisioned to join;
* an interrupted creation finishes when the command is repeated, with the same
  keys, and a second cluster is refused;
* the first node enrolls with its own Hive; a worker joins with a join file;
* etcd refuses clients without a certificate, and its peer port refuses a
  worker's certificate;
* the worker runs a container with a Hive secret, and Hive returns its logs;
* both nodes come back healthy from a reboot, with the same identities.

[tests/kvm/cluster/grow.sh](tests/kvm/cluster/grow.sh), four guests, from a
clean install on 2026-12-14 (68 checks):

* a cluster with one worker grows to three etcd members; the worker's container
  keeps running and every node learns the new addresses;
* a refused token stops a node before it touches etcd, and a node that loses
  power halfway through joining finishes by itself;
* with the first node's power cut, Hive takes changes, the worker starts a new
  container (82 seconds after the cut) and survives a reboot, and every OS agent
  reports to another Hive;
* the first node comes back as the same etcd member.

[tests/kvm/disk-images.sh](tests/kvm/disk-images.sh), one guest at a time,
18 checks on 2026-12-14:

* the QCOW2 boots with cloud-init and its root grows with the disk;
* the ISO, booted and left alone, waits and leaves the disk untouched;
* a machine installed from the ISO boots into Artisan OS, with SELinux enforcing
  and no failed units.

[tests/kvm/rollout](tests/kvm/rollout/rollout.sh), three guests that are each a
control-plane member and run workloads, with three routed apps from Artisan Cloud
answering through every gateway, on 2026-12-22:

* the release path from `make sbom` to `make promote` runs, **except that the
  vulnerability gate fails**; it was overridden for the lab (see
  [below](#what-is-not-verified-yet));
* a release signed with the first key, then one signed with the second, rolled
  out across all three nodes, one at a time. An app was away only while it moved,
  1.1 to 3.1 seconds each time, for clients that try another gateway. A gateway
  was away for 24 to 28 seconds while its node restarted;
* in the second rollout every app moved only after the next node had downloaded its
  image;
* no signature, a wrong key, an older version, and a version that differs from the
  release record each halt the rollout, without a cordon or a restart;
* a release whose gateway cannot start is rolled back by Hive after
  `validate_timeout`, and the node stays cordoned for review;
* the host firewall rules, the allowed registries and the trust policy survive.

One restart of the eight hung in the guest's kernel after the OS had shut down, and
the machine had to be reset by hand: `50-artisan.conf` now has the hardware watchdog
do that after two minutes ([runbook](docs/runbooks/rollout.md)).

The vulnerability gate, on 2026-12-22, on an image built from scratch: every High and
Critical finding was checked, those of the kernel by comparing the source files in the
CVE records with the modules in the image. 62 are excused in
[security/vulnerability-exceptions.json](security/vulnerability-exceptions.json) with
evidence, and the rest fail the gate (see below).

The same base and RPMs, with a newer kernel, GRUB and etcd 3.5.37, then went through the
rollout lab as version 0.5.0, on a copy of the cluster above, on 2026-12-22:

* it rolled out to all three nodes in 10 minutes, one at a time, etcd going from 3.5.36
  to 3.5.37 in the running cluster. Each app was away once, for 3.3 to 7.4 seconds,
  longer than in the first lab; a gateway for 29 to 38 seconds;
* a broken build of it was rolled back on a node of the old release, back to the old
  kernel and etcd 3.5.36, and on a node of the new one;
* no signature, a wrong key, an older version and a version that differs from the release
  record were each refused, without a cordon or a restart;
* all three nodes lost power at once and came back by themselves, with their data and apps;
* etcd's JSON gateway is off, and GRUB on the disk is the new version.

Staged images that only Hive's restart boots, on 2026-12-23, on another copy of that
cluster, with this agent, broker and Hive put in place of the image's own:

* a release whose version differs from the record was halted, the rollout aborted and the
  node restarted by hand: it came back on 0.5.0, with its rollback deployment. The same
  steps had booted the refused release the day before;
* a node restarted while its rollout waited in *Preflight* came back on 0.5.0, and Hive
  staged the release again. Aborted and restarted once more, it stayed on 0.5.0;
* a release Hive did activate booted, failed its gateway check and was rolled back.

[tests/kvm/cluster/hostports.sh](tests/kvm/cluster/hostports.sh), four nodes and a
machine outside the cluster, on 2026-12-23 (132 checks):

* on an image without the host-port firewall, that machine opens the apps' published
  ports. After Hive updates the nodes to one with it, every port on every node refuses
  it, and every gateway serves every app;
* that holds with a node added, after a second update, after a restart while no etcd
  answers, and with a node removed;
* containers reach no published port on any node, nor on a machine the node does not
  know, and still reach other ports;
* rules installed by hand, with a wrong list of nodes, are replaced; so are a deleted
  table and a damaged list. Hive does not run without the firewall;
* a node that is only off stays in the list, and one deleted from Hive leaves it.

On the same image, the 48 and 68 checks of the two cluster tests above passed again on
2026-12-22.

`artisan-bootstrap enroll-again`, on 2026-12-24, with this change's two binaries laid over an image:

* [tests/kvm/cluster/run.sh](tests/kvm/cluster/run.sh) without its container part (56 checks): the first
  node and a worker enroll again while they run, Hive does not restart, and both identities survive a reboot;
* in Hive's three-node lab, after a restore of etcd: each node, the first one included, had its OS health back in
  5 to 6 seconds. None of 24,810 requests failed and every container stayed. A missing token, a token
  for another role, a node that was not decommissioned and one that Hive still accepts changed nothing.

## What is not verified yet

* **The vulnerability gate fails**, so no release can be promoted. It went from 3541
  matches to 243 findings that are real or not disproved, on 2026-12-22 with everything
  up to date. No update fixes any of them yet:
  * the kernel, 221 CVEs that Red Hat rates Important and has not fixed, about half of
    them in networking. New ones come out every week, so this will never be zero;
  * in what runs containers: `crun` (CVE-2026-133553, a way out of a container that shares
    a writable volume), `aardvark-dns` (2, a container can stop the DNS of its networks),
    `podman` (2) and `skopeo` (11), which can be stalled or crashed by a hostile registry;
  * `cryptsetup` (2), `expat`, `shim`, `qemu-guest-agent` and, on OpenStack only,
    `cloud-init` (1 each).

  Somebody has to decide which of these risks to accept and for how long
  ([how](security/README.md#vulnerability-gate)).
* **A refused release can still boot on a node that runs an older Artisan OS.** Nodes now hold a
  staged image, and only the restart Hive asks for boots it. A node from before that boots it at
  its next restart, also when the rollout was halted or aborted. That includes the rollout that
  brings this change: if it ends early, discard the image by hand
  ([how](docs/runbooks/recovery.md#discard-a-staged-image)). No image with the change has been
  built and rolled out yet.
* **Hive shows a node as Ready although a health check fails.** Ready only means that Hive's own
  daemon answers. The agent reports a gateway that is down, but Hive looks at that only during a
  rollout, so it keeps placing workloads there.
* The watchdog resetting a node that hangs while restarting.
* Updating a cluster with one etcd member: Hive never rolls out to it; update that
  node by hand with `bootc switch`.
* Certificate renewal (node certificates last two years): it does not exist yet.
* Secure Boot, bare metal, aarch64, and an xfs root.
* The three-node suite in `tests/kvm/run.sh`, and the signed release path of the
  GitLab pipeline.
* Release signing: the RPMs are unsigned, and the image ships no release key yet
  (`security/keys/README.md`), so it trusts no Artisan image.
