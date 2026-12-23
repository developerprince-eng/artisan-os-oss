# Security material

| Path | Purpose |
| --- | --- |
| `containers/policy.json` | Node and CI image trust policy: Artisan images must carry a sigstore signature from the release key; everything else is rejected by default. `artisan-image-trust.service` makes `/etc/containers/policy.json` from it at every boot ([ADR 0005](../docs/adr/0005-release-trust.md)). |
| `keys/` | Public release keys built into the image. |
| `containers/registries.d/` | Tells containers/image to read sigstore attachments from the registry. |
| `hardening/sysctl.d/` | Kernel hardening baseline. |
| `vulnerability-exceptions.json` | High and Critical findings the [vulnerability gate](#vulnerability-gate) lets through, each with a reason, evidence and an expiry date. |
| `grype.yaml` | Scanner settings. Nothing is ignored there. |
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

## Vulnerability gate

`make sbom scan` lists every package of the candidate and matches it against the
vulnerability databases. `cmd/artisan-vulngate` then fails on every High or
Critical finding that `vulnerability-exceptions.json` does not cover, and writes
`build/vulnerability-gate.txt`: what is open, by package, and what is excused and
until when. There is no switch for the threshold.

**What is compared.** The scan reads syft's own SBOM (`sbom.syft.json`). The SPDX
one, which a release publishes and attests, has the same packages but loses two
things that decide whether a finding is real:

* which RPM owns a file. Without it the kernel is matched twice: once as the
  `kernel-core` RPM against Red Hat's data, and once as a file against NVD, which
  goes by the upstream version (6.12.0) and does not know what Red Hat backported.
  Grype drops the second when the RPM's vendor also lists what is *not* fixed, as
  Red Hat does. Of the 2023 High and Critical findings that came only from this,
  1921 were CVEs Red Hat lists for the kernel too, most with a lower severity. For
  the other 102, Red Hat has a fix for one, is still looking at three, and names no
  RHEL 10 package for 94; four are not in its database;
* which functions are linked into a Go binary. With them, grype leaves out a Go
  advisory when none of its vulnerable functions is in the binary. GitHub's
  advisories name no functions, so those still match on the module alone.

**When the gate fails**, in this order:

1. *A fix exists*: rebuild. `make base-image` takes Rocky's newest packages; etcd and
   Hive are pinned in `manifests/components.env`. A Go module inside `podman` or
   `skopeo` is fixed only once Rocky rebuilds that package.
2. *It does not apply to this image*: add a `not-affected` entry. Give the evidence, so
   that somebody else can repeat the check. Name at least one condition; the gate checks
   it on every scan, and the entry stops counting when it no longer holds:

   | Field | Counts only while |
   | --- | --- |
   | `version` | exactly this version is installed |
   | `absent_modules` | the image has none of these kernel modules, loadable or built in |
   | `only_on_arch` | the image is for another architecture |
   | `requires` | a file of this repository contains this text, such as a setting |

   For a Go module, `paths` names the binary. `govulncheck` on the source, with the
   package's build tags, shows whether the code is called. For the kernel, the CVE
   record names the source files, and the Makefiles in `kernel-devel` the module they
   are built into.
3. *It is real and has no fix*: whoever answers for the release decides. The scan writes
   `build/accepted-risk-proposal.json` with everything that is left. It is not accepted
   as it is: each entry needs a `reason`, `evidence` and the name of the person in
   `approved_by`. An `accepted-risk` entry lasts at most 60 days, and ends at once when a
   fix comes out or the vulnerability is listed as exploited.

A `not-affected` entry lasts at most 180 days. The scan names entries that match nothing
any more; delete them.
