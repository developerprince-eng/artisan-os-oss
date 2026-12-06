# 0001 Image-based OS lifecycle with bootc, behind gate G0

* Status: Accepted, conditional on G0 (open)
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

## Consequences

* `make os-image` fails until G0 pins `BASE_IMAGE`; this is intentional.
* `/var` is shared across deployments and never reverted: application data
  and Artisan state survive rollbacks, so a release that changes persistent
  state irreversibly must be marked `rollback_safe: false`.
* bootc CLI behaviour is version specific; `internal/bootc` is the single
  adapter to revalidate when the base changes.
