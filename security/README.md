# Security material

| Path | Purpose |
| --- | --- |
| `containers/policy.json` | Node and CI image trust policy: Artisan images must carry a sigstore signature from the release key; everything else is rejected by default. `artisan-image-trust.service` makes `/etc/containers/policy.json` from it at every boot ([ADR 0005](../docs/adr/0005-release-trust.md)). |
| `keys/` | Public release keys built into the image. |
| `containers/registries.d/` | Tells containers/image to read sigstore attachments from the registry. |
| `hardening/sysctl.d/` | Kernel hardening baseline. |
| `grype.yaml` | Vulnerability gate (High+ fails) with expiring, justified exceptions. |
| `selinux/` | SELinux work for the host components (see below). |

## Trust roots

`/usr/lib/artisan/release-keys/*.pub` (the **public** release keys, from
[`keys/`](keys/README.md)) are the only key material in the image. Never put a
private key, node identity, token or credential there. An image signed by any of
them is accepted, so a key is replaced by shipping one release that holds both.

## SELinux status

All host components run with SELinux **enforcing** and under systemd
hardening (`rootfs/usr/lib/systemd/system/*.service`). A dedicated confined
domain for `artisan-host-broker` (allowing only bootc, `systemctl reboot` and
its socket) is Phase 6 work: `selinux/` holds the file contexts it will use.
Until then the broker runs as `unconfined_service_t`, protected by its
allowlist, peer-UID check and systemd sandboxing.
