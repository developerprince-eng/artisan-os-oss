# Security material

| Path | Purpose |
| --- | --- |
| `containers/policy.json` | Node and CI image trust policy: Artisan images must carry a sigstore signature from the release key; everything else is rejected by default. Installed as `/etc/containers/policy.json`. |
| `containers/registries.d/` | Tells containers/image to read sigstore attachments from the registry. |
| `hardening/sysctl.d/` | Kernel hardening baseline. |
| `grype.yaml` | Vulnerability gate (High+ fails) with expiring, justified exceptions. |
| `selinux/` | SELinux work for the host components (see below). |

## Trust roots

`/etc/pki/containers/artisan-release.pub` (the **public** release key) is the
only key material in the image; add it at G0 through the image build, never a
private key, node identity, token or credential. Rotating the release key is a
two-release change: first ship an image that trusts both keys, then sign with
the new key, then drop the old one.

## SELinux status

All host components run with SELinux **enforcing** and under systemd
hardening (`rootfs/usr/lib/systemd/system/*.service`). A dedicated confined
domain for `artisan-host-broker` (allowing only bootc, `systemctl reboot` and
its socket) is Phase 6 work: `selinux/` holds the file contexts it will use.
Until then the broker runs as `unconfined_service_t`, protected by its
allowlist, peer-UID check and systemd sandboxing.
