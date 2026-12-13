# 0001 Image-based OS lifecycle with bootc, behind gate G0

* Status: Accepted; route (b) chosen and under validation, G0 not closed
* Date: 2026-12-05

## Context

Hive nodes must take OS updates without disturbing running workloads during
download, and must be able to return to the previous OS when an update fails.
Package-by-package `dnf` upgrades of a live host give neither a single tested
artifact nor a cheap rollback. bootc deploys a whole OCI image as the next
boot entry and keeps the previous one, which gives both.

There is no confirmed, project-supported Rocky Linux 10 bootc base image: the
Rocky project documents fresh installation as the major-version path, OSBuild
can build from bootc inputs, CIQ offers subscription bootc images, and an
upstream request for official images was unanswered when checked.

## Decision

1. Artisan OS is an image-based derivative deployed with bootc. Every node
   runs a digest-pinned, signed image; nodes enforce the signature policy
   (`/etc/containers/policy.json`, `bootc switch --enforce-container-sigpolicy`).
2. **Gate G0** must pick, before any image is built, one of:
   a. a supported Rocky 10 bootc base (e.g. CIQ) after checking entitlement,
      redistribution rights and cost; or
   b. an Artisan-composed bootable base built from Rocky packages, which we
      then maintain.
   G0 also validates kernel, bootloader, SELinux, signature enforcement,
   filesystem semantics, installer, rollback and update behaviour, and pins
   the base and builder digests in `manifests/base.env`.
3. If neither route is viable, run a conventional Kickstart pilot
   (`installer/conventional-fallback.ks`) and update by rolling node
   replacement. That path must not claim transactional rollback.
4. Minor updates: staged deployment + controlled reboot coordinated by Hive.
   Major updates: blue-green node replacement, never an in-place major upgrade.
5. Disk images come from the unified `image-builder` CLI with `--bootc-ref`
   (bootc-image-builder is deprecated upstream).

## Update 2026-12-12: route (b), our own Rocky base

* Checked again: no `rockylinux-bootc` image is published on quay.io or
  docker.io. An ordinary image such as `rockylinux/rockylinux:10.3-ubi` has no
  kernel, bootloader or bootc and cannot be used; `make verify-base` rejects it.
* Rocky 10.3 packages the whole stack itself (bootc 1.17.1, ostree,
  rpm-ostree, bootupd, composefs), so `make base-image` (`image/base`) composes
  a bootable base inside a Rocky container, using the upstream CentOS compose
  tool and manifests (pinned by digest) for the layout only. First result: 286
  packages, all from the Rocky Enterprise Software Foundation and signed with
  one key (`5b106c736fedfc85`).
* Findings to carry forward:
  - `etcd` is not packaged in Rocky 10. The image installs our own RPMs of the
    upstream etcd release and of the Hive daemon, both pinned in
    `manifests/components.env`. We own their security updates.
  - `/` is a read-only composefs image that always reports 0% free. Anything
    that measures free space on `/` is wrong here: Hive did, and tainted every
    node `disk-pressure`. `rpm/patches/hive-disk-pressure-var.patch` makes it
    measure `/var` until Hive itself does.
  - cloud-init on Rocky prefers the FQDN, so user data with only `hostname`
    leaves the machine called `localhost`. Bootstrap waits for a real name.
  - Signature lookup (`registries.d`) uses the *physical* pull location, so a
    mirror needs its own entry or every image is rejected.
  - A node installed from local container storage reports a different image
    digest than the registry. Updates and rollbacks are unaffected (Hive uses
    the digest the node reports), but a new node is not recognised as already
    running the release until its first update.
* Still needed to close G0: Secure Boot, the installer ISO and bare metal, xfs
  root, a real release key and registry, trademark/redistribution review, and
  an owner for rebuilding the base when Rocky ships fixes.

## Consequences

* `make os-image` needs a base: run `make base-image`, or pin `BASE_IMAGE`.
* `/var` is shared across deployments and never reverted: application data
  and Artisan state survive rollbacks, so a release that changes persistent
  state irreversibly must be marked `rollback_safe: false`.
* bootc CLI behaviour is version specific; `internal/bootc` is the single
  adapter to revalidate when the base changes.
