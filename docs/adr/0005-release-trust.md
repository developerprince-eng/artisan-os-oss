# 0005 Release trust: versions, keys and registries

* Status: Accepted, implemented
* Date: 2026-12-21

## Context

A node installed only signed images, but three things were missing before customers' apps can run on it:

* A signature never expires. Whoever controlled the rollout could take a node back to an old, signed
  release with known holes. The version in a release record is typed in and proved nothing.
* The image trusted one key at one path, so replacing a key meant a moment in which nodes trusted either
  too little or nothing.
* The trust policy rejected every registry but a few public ones, and the only way to add one was to edit
  `/etc/containers/policy.json`. bootc keeps a changed file in `/etc`, so that node would never again get
  a new key or rule from an update.

## Decision

* **Version floor.** Before staging, the host broker reads `org.opencontainers.image.version` from the
  digest-pinned image, which the digest and so the signature cover, and refuses a version older than the
  booted one, or one it cannot compare. The same version is accepted: a freshly installed node reports
  another digest than the registry for the same release. So a version must never be used twice, and
  `promote.sh` refuses to. Returning to the deployment that ran before is still possible (`Rollback`).
* **Any of several keys.** The image carries public keys in `/usr/lib/artisan/release-keys/*.pub`
  (`security/keys/README.md`), and a signature by any of them counts. With no key, every OS update is
  refused.
* **The policy is generated.** `artisan-image-trust.service` writes `/etc/containers/policy.json` at every
  boot from the image's template and keys and from the node's `/etc/artisan/registries.json`. That file can
  add registries for workloads. It cannot touch a scope that requires signatures: such an entry, or a file
  that cannot be read, leaves the image's own policy and fails the unit.
* **Signing.** `cosign` 3 writes its new bundle format by default, which containers/image does not read:
  every node would call the image unsigned. The scripts ask for the attachment format. Nothing is sent to
  the public transparency log, since the images are private and nodes trust the key alone.
* **Health.** A node is healthy only if its role's gateway (`nginx.service`) and etcd run too.

## Consequences

* A node cannot return to a release older than its current one, except the one it ran just before. For a
  bad release, publish a newer version with the old content.
* Registries added by an operator are not asked for signatures. Whoever submits workloads must pin and
  check them, as Artisan Cloud does.
