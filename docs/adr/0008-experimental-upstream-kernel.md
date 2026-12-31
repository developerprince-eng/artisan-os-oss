# 0008 Experimental upstream kernel beside the Rocky default

* Status: Proposed, experimental only
* Date: 2026-12-30

## Context

Artisan OS is an image-based system composed from Rocky Linux 10.3 packages
([ADR 0001](0001-image-based-lifecycle-bootc.md)). `image/base/artisan-base.yaml`
includes the Rocky kernel through the upstream `minimal-plus` manifest, and
`image/base/Containerfile` builds that root filesystem.
`scripts/build-rpms.sh` builds the existing `artisan-os`, `artisan-hive` and
`artisan-etcd` packages.

The local images inspected on 2026-12-30 contain Rocky kernel
`6.12.0-264.29.1.el10_3.x86_64`. A newer upstream kernel may improve security
remediation, hardware support and performance, but Rocky backports its own fixes,
and a custom kernel adds maintenance and trust work. The repository's
vulnerability gate already fails for the Rocky image
([security](../../security/README.md)), and G0 is not closed.

Release metadata currently takes the first entry under `/usr/lib/modules`
(`scripts/release-metadata.sh`), and the SBOM and scanning flow in
`scripts/sbom-scan-sign.sh` inventories a single module directory.

## Decision

* **Add an isolated, opt-in experiment.** `KERNEL_FLAVOR=upstream` selects a
  kernel built for x86_64 from verified upstream Linux 7.3.11 source.
  `KERNEL_FLAVOR=rocky` remains the default, and the default build and the
  existing Rocky kernel release path stay unchanged.
* **Keep the platform.** Both flavors use Rocky Linux 10.3 userspace, RPM,
  systemd, Podman and bootc, and the existing Artisan Hive, etcd and Artisan Hub
  integrations. Component pins in `manifests/components.env` and the existing
  three-RPM build stay as they are. Initial scope is x86_64; aarch64 needs
  separate validation.
* **Separate the build.** The upstream flavor uses its own source manifest,
  configuration, kernel RPMs, composition manifest, output directories, image
  references and builder inputs. Each image contains exactly one kernel, and
  metadata and security inventories verify that exact kernel.
* **Keep existing security controls.** SELinux stays enforcing. Container
  seccomp, namespaces, firewall, bootc trust, etcd TLS, quorum protections and
  the typed host broker remain intact.
* **Separate trust ([ADR 0005](0005-release-trust.md)).** Experimental artifacts
  use a lab-only registry, lab-only signing keys and an isolated lab Hive.
  Production registries, `rootfs/usr/lib/artisan/broker.json`, release keys,
  signature policies and publishing jobs are not changed. Experimental images
  cannot be promoted to canary or stable, and experimental CI runs are manual.
* **Do not waive the security gate.** Rocky-specific vulnerability exceptions do
  not carry over to the upstream kernel. Every upstream finding and exception
  needs its own evidence.
* **Update only as whole images.** Test on disposable guests and an isolated lab.
  Preserve `/etc`, `/var` and the previous bootc deployment for rollback. Never
  upgrade the kernel package by package on an enrolled host.
* **Approve one slice at a time.** No production migration is authorized.
  Adopting the upstream kernel requires a separate, explicit decision after all
  gates in the [tracker](../tracking/artisan-kernel-adoption.md).

## Consequences

* Two kernel paths need maintenance while the experiment runs. Developer Prince
  would be responsible for upstream kernel advisories, patches, configuration,
  module compatibility and source distribution for the experimental kernel.
* The upstream kernel is not covered by Rocky's kernel support. Signing an RPM
  or an OCI image does not establish Secure Boot support.
* A successful image build does not prove that the image boots. Boot, security,
  upgrade and rollback results must come from real guests.

## Alternatives

* **Keep only the Rocky kernel.** No additional maintenance, but it does not
  answer whether upstream Linux improves the system. This remains the fallback.
* **Replace the default Rocky kernel.** Mixes an unvalidated kernel into the
  existing release path and removes the simplest comparison and fallback.
* **Replace Rocky userspace as well.** Far larger than needed and changes the
  platform that Hive and the host services depend on.

## Verification

Track each gate from K0 to K8 in
[docs/tracking/artisan-kernel-adoption.md](../tracking/artisan-kernel-adoption.md).
