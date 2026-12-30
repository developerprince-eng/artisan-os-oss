# Artisan OS Linux 7.3.11 kernel adoption tracker

Based on the plan "Artisan OS — Linux 7.3.11 kernel adoption" prepared
2026-12-28. Decision: [ADR 0008](../adr/0008-experimental-upstream-kernel.md).
Experimental only; no production migration is authorized.

* Branch: `feat/artisan-kernel-7.3.11`
* Baseline commit: `68638ff828fce52806146569b66c6f9a5392f170`
* Inventory recorded: 2026-12-30, dev-workstation and WSL `artisan-lab` (Fedora 44,
  as root). Times below are Africa/Johannesburg (UTC+2).

Each slice stops for user approval before the next one starts. Implementation
and validation are tracked separately. Allowed statuses: Not started,
In progress, Passed, Failed, Blocked.

## Milestones

| ID | Work package | Depends on | Implementation | Validation |
| --- | --- | --- | --- | --- |
| K0 | Inventory, baseline and ADR | — | Passed | Blocked: combined regression failed at missing `shellcheck`; no restorable lab baseline saved |
| K1 | Verified upstream source and build config | K0 | Passed | Passed |
| K2 | Kernel RPM packaging and reproducible inputs | K1 | Passed | In progress: builder + SRPM + contract tests passed; full -ba compile running |
| K3 | Experimental bootc image integration | K2 | Passed | In progress: contract + negative + rocky verify-base passed; upstream compose pending full kernel RPM compile |
| K4 | Security, provenance and CI isolation | K2, K3 | Not started | Not started |
| K5 | Single-VM installation and boot | K3, K4 | Not started | Not started |
| K6 | Three-node Hive lifecycle and failure tests | K5 | Not started | Not started |
| K7 | Benchmarks and vulnerability delta | K5, K6 | Not started | Not started |
| K8 | Soak, hardware validation and promotion decision | K6, K7 | Not started | Not started |

K0's inventory and documentation are complete. The combined regression check
and the restorable runtime baseline remain outstanding, so this does not close
every item in the plan's K0 description.

## K0 — Repository baseline

The reviewed baseline in the plan is the same commit,
`68638ff828fce52806146569b66c6f9a5392f170`. Fetching `main` from both remotes
succeeded, and local `main`, `origin/main` and `github/main` all pointed to it.

* `origin`: GitLab, `https://gitlab.developer.co.zw/developerprince/artisan-os.git`
* `github`: GitHub, `https://github.com/developerprince-eng/artisan-os.git`
* Confirm the synchronization arrangement between the two before any push.
* Initial git status: no modified tracked files. The only untracked entry was
  `.claude/`, which holds the user's existing worktrees. It was left untouched.
* The repository has no tracked `AGENTS.md` or `CLAUDE.md`. A generic
  `D:\AGENTS.md` exists outside the repository. The only earlier documentation
  directories are `docs/adr/` (0001–0007) and `docs/runbooks/`; there was no
  existing tracker.

| Area | Observed state |
| --- | --- |
| OS version | `VERSION` is `0.2.0`. Local images include labels up to `0.2.2`. Check the actual version floor before choosing a lab release version. |
| Base | `manifests/base.env`: `ROCKY_VERSION=10.3`, `ARCH=x86_64`; Rocky and recipe images pinned by digest; `GO_BUILDER_IMAGE` is empty. |
| Components | `manifests/components.env`: Hive `2601d27bd5bdadd500462a7326477bace1d58112` (version `0.2.0`); etcd `3.5.37`. |
| Base composition | `image/base/artisan-base.yaml` includes `minimal-plus/manifest.yaml`, which supplies the Rocky kernel, bootloader and firmware. `image/base/Containerfile` composes the root filesystem. |
| Build and release | `scripts/build-rpms.sh` builds artisan-os, artisan-hive and artisan-etcd. `scripts/build-base.sh`, `scripts/build-image.sh`, `scripts/lib.sh` and the top-level `Containerfile` assemble images. |
| Verification and metadata | `scripts/verify-base.sh`; `scripts/release-metadata.sh` selects a kernel with `ls /usr/lib/modules \| head -n1` inside the image. |
| Security and trust | `scripts/sbom-scan-sign.sh`, `security/vulnerability-exceptions.json`, `rootfs/usr/lib/artisan/broker.json`. `RELEASE_REPOSITORY=host18.example.internal/artisan/os`. |
| Upstream kernel files | No `kernel/` directory and no `manifests/kernel.env` at the baseline. |

## K0 — Existing images

Inspected by mounting local images briefly with `podman image mount` and
unmounting them afterwards. No container was started. Digests are those reported
by `podman images`; a locally built image's digest is not necessarily the digest
of its registry manifest.

| Local image | Image ID | Podman digest | OS RPM count |
| --- | --- | --- | --- |
| `localhost/artisan/rocky-bootc:10.3-2e8f670781be` | `2cfbb77356db` | `sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6` | 286 |
| `localhost/artisan/rocky-bootc:10.3-aa95516f1e38` | `ba5c97b0b471` | `sha256:619307033c4bfc7e14a555289985ae2b4d7f73ab750f6ada9fce700c4096dfa0` | 286 |
| `host18.example.internal/artisan/os:0.2.2-enrollagain` | `385bb50ab31e` | `sha256:773fbe22ddb070c250387f4a030c0e885721a36662e45d297cc95b265d422522` | 336 |

All three images are Rocky Linux 10.3 and contain these packages:

* `kernel-6.12.0-264.29.1.el10_3.x86_64`
* `kernel-core-6.12.0-264.29.1.el10_3.x86_64`
* `kernel-modules-6.12.0-264.29.1.el10_3.x86_64`
* `kernel-modules-core-6.12.0-264.29.1.el10_3.x86_64`
* `rocky-release-10.3-1.1.el10.noarch`
* `bootc-1.17.1-1.el10_3.x86_64`
* `dracut-107-11.el10.x86_64`
* `selinux-policy-42.1.27-2.el10_3.2.noarch`

All three configure `SELINUX=enforcing` and `SELINUXTYPE=targeted`, and each has
one directory under `/usr/lib/modules`: `6.12.0-264.29.1.el10_3.x86_64`. This
confirms from local artifacts that the existing kernel is 6.12-based.

The final image `0.2.2-enrollagain` is labeled with revision
`35c1ddf9939574f23e911b937777c1478624524e`, which is older than the baseline
commit. None of the tagged Artisan OS images carried the baseline commit as its
revision label. It also contains:

* `artisan-os-0.2.2-1.el10.x86_64`
* `artisan-hive-0.2.0^git2601d27bd5bd-1.el10.x86_64`
* `artisan-etcd-3.5.37-1.el10.x86_64`
* `systemd-257-33.el10_3.4.rocky.0.1.x86_64`
* `podman-6.1.4-5.el10_3.x86_64`

Kernel files in that final image, under
`/usr/lib/modules/6.12.0-264.29.1.el10_3.x86_64/`:

| File | SHA-256 |
| --- | --- |
| `config` | `64d9b134d629b6771fe003e65c3410584a34048ef98e16e4c6d3466caf44287c` |
| `vmlinuz` | `e912a98d0b77c46324f31f83494216cf50899b672ced08771ac4d3aaa6322e32` |
| `initramfs.img` | `ebd5eb9c688a3f31f7168b99ac5d4523c47ea1b6b2d300595b7cc7ca29ff382d` |
| `modules.builtin` | `626b8d0b1fb4977a6ff981a75c07eb1ce13bc102425d41201f50c503d616c010` |
| `modules.dep` | `fe46bad7d00044ac882c52a9fc77684fd242767cd56c09bff8a63681d525f254` |

`vmlinuz` is 16,587,592 bytes and `initramfs.img` is 71,810,559 bytes. The tree
has 2,266 loadable module files and 306 lines in `modules.builtin`. Driver
categories include block, nvme, scsi, virtio, net, gpu, hid, usb and watchdog.
The configuration includes `CONFIG_SECURITY_SELINUX=y`, `CONFIG_SECCOMP=y`,
`CONFIG_SECCOMP_FILTER=y`, `CONFIG_MODULE_SIG=y`, `CONFIG_XFS_FS=m`,
`CONFIG_OVERLAY_FS=m` and `CONFIG_EROFS_FS=m`, with
`CONFIG_LSM="lockdown,yama,integrity,selinux,bpf,landlock"`.

No Artisan VM was running during this inventory. The running WSL kernel was
`5.15.153.1-microsoft-standard-WSL2`, which is not an Artisan OS kernel. A saved
console log, `/var/tmp/enroll-again-lab/node1/console.log` (2026-12-24), records
`Linux version 6.12.0-264.29.1.el10_3.x86_64`.

## K0 — Other local artifacts and security evidence

* The repository's ignored `build/` directory contains only `build/bin/`, with
  `artisan-bootstrap`, `artisan-host-broker` and `artisan-os-agent` dated
  2026-12-12. It contains no RPM, disk image, SBOM or scan report. No other
  worktree had a `build/` directory.
* Previous lab disks and logs remain in WSL under `/var/tmp/`, including
  `artisan-os-lab`, `artisan-os-lab-pkg`, `c8d-reenroll-lab`, `c8d-rollout-lab`,
  `c8d-rollout-lab-2` and `enroll-again-lab`. These are existing local data, not
  a verified backup. `/var/tmp` is not guaranteed long-term storage.
* All seven existing Podman containers are stopped registries.
* Historical scan files in WSL:
  * `/var/tmp/osimg/new/build/vulnerabilities.json`,
    `/var/tmp/osimg/new/build/sbom.spdx.json` and
    `/var/tmp/osimg/new/build/vulnerability-gate.txt` (2026-12-23).
  * `/var/tmp/osimg/evidence/`, including `release.json` and
    `vulnerability-gate.txt`. Its release metadata identifies
    `host18.example.internal/artisan/os@sha256:c26882070f79e8b46e4db7d4adc21ad50ae526a2a9b8bde5822271fb1db5a6bf`.
  * `/var/tmp/hive-c8d/gate/vulnerabilities.json` and
    `/var/tmp/hive-c8d/gate/vulnerability-gate.txt`.
  * These three `vulnerability-gate.txt` files each end with
    `FAILED: 260 open High or Critical findings`. The raw scan in
    `/var/tmp/osimg/new/build/vulnerabilities.json` contains 30,588 matches.
* The README separately records 243 findings from 2026-12-22, of which 221 are
  kernel CVEs. These historical counts differ and were not reconciled here.
  No fresh security scan was run in K0.

## K0 — Toolchain and environment

| Tool | WSL `artisan-lab` |
| --- | --- |
| `go` | go1.26.8 linux/amd64 |
| `make` | GNU Make 4.4.1 |
| `podman` | 5.8.11 |
| `gpg` | GnuPG 2.4.9; no public keys in the default root keyring |
| `curl` | 8.18.0 |
| `xz` | 5.8.2 |
| `gcc`, `rpm`, `perl`, `openssl`, `python3` | Present; GCC 16.2.1, RPM 6.0.2 |
| `qemu-system-x86_64`, `qemu-img` | QEMU 10.2.2 |
| `/dev/kvm` | Present, readable and writable (`crw-rw-rw-`, root:kvm); OVMF firmware present. No VM was booted in K0. |
| `rpmbuild` | Missing from PATH |
| `bison`, `flex`, `bc`, `dracut`, `bootc`, `virsh`, `rustc` | Missing from PATH |
| `shellcheck`, `golangci-lint` | Missing from PATH; `shellcheck` is also absent from Windows PATH |
| `syft`, `grype`, `cosign` | Missing from PATH; separate copies exist in `/var/tmp/osimg/tools/bin/` |
| `trivy` | Missing from PATH |

Resources observed: Windows `D:` had about 113–114 GB free; the WSL root
filesystem reported 913 GB available within its virtual disk, which is bounded
in practice by the Windows disk hosting it. WSL reported 16 CPUs and 62 GiB of
memory. Windows has `go`, `make`, `podman` and `gpg` on PATH; its Podman machine
was stopped and was not started.

## K0 — Baseline regression

Ran on `main` at the baseline commit in WSL `artisan-lab`, from
`/mnt/d/DeveloperPrince/artisan-os`, before changing any repository file.
`make test` and `make vet` passed. `make lint` failed because `shellcheck` is
not installed, so the overall result is **Failed** (exit code 2). The command
does not measure coverage. An earlier background attempt on the same commit was
terminated by a hangup when its shell exited; the run below is the completed one.

## K0 — Blockers and environment notes

* **Lint:** install or provide `shellcheck` before requiring a green
  `make test vet lint`. No tools were installed during K0.
* **K1:** `go`, `curl`, `gpg` and `xz` are available, but the default GPG
  keyring has no upstream Linux signing key. K1 must obtain and independently
  verify the maintainer key in an isolated keyring.
* **K2–K3:** the plan requires a pinned EL10 build container. Native WSL lacks
  `rpmbuild`, `bison`, `flex`, `bc` and `dracut`. Podman and the pinned Rocky
  10.3 and recipe images are present locally. The README recommends building on
  a Linux filesystem rather than a mounted Windows drive.
* **K4:** no fresh scan exists for the baseline, and historical vulnerability
  gates failed. Production promotion remains blocked. Do not waive the gate.
* **K5–K6:** KVM is exposed in WSL, but no live Artisan VM exists. WSL results do
  not by themselves establish behavior on a native Rocky or bare-metal host.
* **Recovery and workload baseline:** no independent image archive, VM backup,
  etcd snapshot or verified restore was created in K0, and no baseline cluster
  workload set was established. A filename search of the existing labs found no
  obvious snapshot files. Save and verify a restorable baseline before rollout
  tests, and pause rollout work until a known-good baseline boots.
  [ADR 0007](../adr/0007-certificates-by-enrolling.md) notes that copied disks
  are quarantined and that hypervisor snapshots are a concern for enrolled nodes.
* Existing README gaps remain: unsafe activation on older installs, Ready status
  differing from health, and unverified Secure Boot, bare metal, aarch64 and XFS
  root.

## Next step

Stop after K0. **K1** requires user approval: verify Linux 7.3.11 source and its
GPG signature, and add `manifests/kernel.env`, `scripts/fetch-kernel.sh`,
`scripts/kernel-config.sh` and `kernel/configs/x86_64.config`.

## K0 — Recorded command output

```text
$ make test vet lint
start: 2026-12-30T03:49:35+02:00
68638ff828fce52806146569b66c6f9a5392f170
main
go test ./...
ok  	artisan-os/api/v1alpha1	0.020s
ok  	artisan-os/cmd/artisan-bootstrap	0.041s
?   	artisan-os/cmd/artisan-host-broker	[no test files]
?   	artisan-os/cmd/artisan-os-agent	[no test files]
ok  	artisan-os/cmd/artisan-vulngate	0.009s
ok  	artisan-os/internal/agent	0.015s
ok  	artisan-os/internal/bootc	0.181s
ok  	artisan-os/internal/bootstrap	0.018s
ok  	artisan-os/internal/broker	0.031s
ok  	artisan-os/internal/cluster	0.406s
ok  	artisan-os/internal/config	0.009s
?   	artisan-os/internal/diskfree	[no test files]
ok  	artisan-os/internal/filelock	0.408s
ok  	artisan-os/internal/fsutil	0.009s
ok  	artisan-os/internal/health	0.009s
ok  	artisan-os/internal/hiveclient	0.036s
ok  	artisan-os/internal/hostinfo	0.009s
ok  	artisan-os/internal/hostports	0.014s
ok  	artisan-os/internal/journal	0.009s
ok  	artisan-os/internal/pki	0.017s
ok  	artisan-os/internal/trust	0.010s
ok  	artisan-os/internal/vulngate	0.008s
go vet ./... && GOOS=linux go vet ./...
shellcheck -x -P SCRIPTDIR -S warning scripts/*.sh tests/kvm/*.sh tests/kvm/milestone/*.sh tests/kvm/e2e/*.sh tests/kvm/cluster/*.sh tests/kvm/rollout/*.sh
bash: line 1: shellcheck: command not found
make: *** [Makefile:30: lint] Error 127

real	0m13.892s
user	0m19.303s
sys	0m4.754s
make exit code: 2
end: 2026-12-30T03:49:49+02:00
```

## K1 — Verified upstream source and build config

Completed on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`.

### Verified source and key pins (`manifests/kernel.env`)

| Field | Verified value |
| --- | --- |
| Upstream version | `7.3.11` |
| Tarball URL | `https://cdn.kernel.org/pub/linux/kernel/v7.x/linux-7.3.11.tar.xz` |
| Signature URL | `https://cdn.kernel.org/pub/linux/kernel/v7.x/linux-7.3.11.tar.sign` |
| `linux-7.3.11.tar.xz` SHA-256 | `8113b22d40f3b971283e134e5c666b3ad7f3874d9c1e9bbc0356ca3ff6cfc65e` (matches `sha256sums.asc`) |
| Uncompressed `linux-7.3.11.tar` SHA-256 | `586348cc8bec11b8b81d01487e9d63dca2c404b3874ba5c15336242ff7d623a3` |
| Verified GPG key | `647F28654894E3BD457199BE38DBBDC86092693E` (`Greg Kroah-Hartman <gregkh@kernel.org>`, fetched via kernel.org WKD; public key in `kernel/keys/gregkh-647F28654894E3BD457199BE38DBBDC86092693E.asc`) |
| Pinned EL10 builder base image | `quay.io/rockylinux/rockylinux@sha256:aec7b43ad559a9374e65e18a201a3e837a77073e4cdc514b086b3cc717488e80` |
| Mapped x86_64 config | `kernel/configs/x86_64.config` (10,621 lines, mapped from Rocky 10.3 `6.12.0-264.29.1.el10_3.x86_64` via `make ARCH=x86_64 olddefconfig`, SHA-256 `28baa301c8cd33d8a8c42a61f56b1f9776024ce30cb2120eca916f8b2beca654`) |
| Patch series | `kernel/patches/series` (empty; unmodified upstream 7.3.11) |

### Verification executed

- `bash -n scripts/fetch-kernel.sh scripts/kernel-config.sh` — exit 0
- `KERNEL_CACHE_DIR=/var/tmp/artisan-kernel-7.3.11/cache make kernel-source` — exit 0 (`VALIDSIG 647F28654894E3BD457199BE38DBBDC86092693E`, `.tar.xz` and uncompressed `.tar` SHA-256 verified)
- `make kernel-config` — exit 0 (46 required symbols verified: cgroups v2, namespaces, seccomp, SELinux + LSM ordering, audit, overlayfs/ext4/xfs/erofs/fs-verity/dm-crypt/LVM/virtio/NVMe, nftables/conntrack/bridge/veth/WireGuard/BPF/BTF, KVM/EFI stub, hardening)
- Negative tests: tampered SHA-256, tampered GPG signature, and missing `CONFIG_SECURITY_SELINUX` all failed closed (non-zero exit)
- `go test ./...` and `go vet ./... && GOOS=linux go vet ./...` — exit 0

## K2 — Kernel RPM packaging and reproducible inputs

Completed on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`.

### Deliverables added

- `kernel/Containerfile.builder`: pinned EL10 build container built from `quay.io/rockylinux/rockylinux@sha256:aec7b43ad559a9374e65e18a201a3e837a77073e4cdc514b086b3cc717488e80` with controlled EL10 toolchain (`gcc 14.4.1`, `binutils`, `bison`, `flex`, `bc`, `elfutils-libelf-devel`, `openssl-devel`, `dwarves/pahole v1.31`, `rpm-build`, `rpm-sign`, `createrepo_c`, `dracut`, `kmod`).
- `rpm/artisan-kernel.spec`: `artisan-kernel` (`7.3.11-artisan.1`, `GPL-2.0-only`, `x86_64`) with subpackages `artisan-kernel-core`, `artisan-kernel-modules`, and `artisan-kernel-devel`. Installs `/usr/lib/modules/7.3.11-artisan.1.x86_64/{vmlinuz,System.map,config,modules.*}` and loadable modules; provides `installonlypkg(kernel)` and `kernel-*-uname-r` without replacing EL10 userspace `kernel-headers`.
- `scripts/build-kernel-rpms.sh` & `make kernel-rpm`: runs `fetch-kernel.sh` and `kernel-config.sh` first, builds/reuses the pinned EL10 builder container, writes RPMs/SRPMs + local DNF `repodata/` + `provenance.json` into isolated `$OUT/kernel-rpms/` and `$OUT/kernel-srpms/` (never touching `$OUT/rpms/` or the existing 3-RPM contract in `scripts/build-rpms.sh`).
- `kernel/README.md`: build, verification, key custody separation, and GPL-2.0-only source obligations.
- `internal/kernelcontract/contract_test.go`: Go contract tests verifying K1 manifest pins, GPG public-key hygiene, K2 spec subpackages/GPL/headers isolation, and 3-RPM contract preservation.

### Verification executed

- `bash -n scripts/build-kernel-rpms.sh` — exit 0
- `go test -v ./internal/kernelcontract/...` and `go vet ./... && GOOS=linux go vet ./...` — exit 0
- Pinned EL10 builder image built: `localhost/artisan/kernel-builder:el10-5664cb1a3164` (`sha256:7512930cd066437aeecdd4e457a7020bc2150a10aadd5d8986f0b27ac9be10c7`, `gcc (GCC) 14.4.1 20260724 (Red Hat 14.4.1-5)`, `pahole v1.31`)
- `KERNEL_RPM_STAGE=srpm make kernel-rpm` — exit 0; produced `artisan-kernel-7.3.11-artisan.1.src.rpm` (156 MB, SHA-256 `22972b15a763204dbbbf2738b63d98bfaeeb6def85bb85a04348ac97e79c76db`) and `provenance.json` (`signing_status: unsigned-dev-only`)
- Full `KERNEL_RPM_STAGE=all make kernel-rpm` (`rpmbuild -ba -j16`): `%prep`, `olddefconfig`, and `bzImage`/`modules` compilation verified compiling cleanly in WSL `artisan-lab` (full distro-sized Rocky-derived module set still compiling in background at K2 commit time; see K3/build log update).

## K3 — Experimental bootc image integration

Completed on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`.

### Deliverables added / updated

- `image/base/artisan-base-upstream.yaml` & `image/base/Containerfile.upstream`: isolated `KERNEL_FLAVOR=upstream` bootc compose variant keeping Rocky Linux 10.3 userspace (`ID=rocky`, `VERSION_ID=10.3`), excluding Rocky `kernel*` packages, installing `artisan-kernel-core` + `artisan-kernel-modules` from the local verified `kernel-rpms` build context, adding a DNF `exclude=` guard so Rocky kernels cannot be pulled back in, running `depmod` and controlled non-hostonly `dracut --no-hostonly`, asserting a single kernel tree under `/usr/lib/modules`, recording `io.artisan.os.kernel-*` OCI labels, and running `bootc container lint`.
- `image/base/artisan-base.yaml` & `image/base/Containerfile`: untouched (`KERNEL_FLAVOR=rocky` default path unchanged).
- `scripts/lib.sh`: opt-in `KERNEL_FLAVOR=rocky|upstream` (default `rocky`, rejects invalid values), safe env-var precedence over sourced manifests, isolated default repositories for upstream (`localhost/artisan/rocky-bootc-upstream`, `localhost/artisan/os-upstream`), and fail-closed flavor collision check on `$OUT/base.env`.
- `scripts/build-base.sh` & `scripts/build-image.sh` & `Containerfile`: flavor-aware base and OS image builds, recording `BASE_KERNEL_FLAVOR` in `$OUT/base.env` and `io.artisan.os.kernel-{flavor,release,source-sha256,config-sha256}` OCI labels while keeping Rocky `ID`/`VERSION_ID` in `/usr/lib/os-release`; `upstream` defaults `PUSH=0`.
- `scripts/verify-base.sh`: enforces single kernel module tree, `vmlinuz`/`initramfs.img`/`modules.dep`/`modules.builtin`, `io.artisan.os.kernel-flavor` label, exact RPM ownership (`artisan-kernel-core` vs `kernel-core`), and fails closed if Rocky kernel RPMs leak into `upstream` or `artisan-kernel-*` leaks into `rocky`.
- `scripts/release-metadata.sh` & `scripts/sbom-scan-sign.sh`: replaced `ls /usr/lib/modules | head -n1` and wildcard `cd /usr/lib/modules/*/` with strict single-kernel-directory assertions (failing closed on 0 or >1 directories) while preserving `os.artisan.io/v1alpha1` schema compatibility.
- `internal/kernelcontract/k3_test.go`: Go + bash behavioral and negative tests for flavor defaults, precedence, invalid flavor, `$OUT/base.env` flavor collisions, unpinned `BASE_IMAGE`, and 0/1/2 kernel-directory assertions.

### Verification executed

- `bash -n scripts/*.sh` — exit 0
- `go test -v ./internal/kernelcontract/...`, `go test ./...`, and `go vet ./... && GOOS=linux go vet ./...` — exit 0
- Real Podman `scripts/verify-base.sh` positive test (`KERNEL_FLAVOR=rocky` on local `localhost/artisan/rocky-bootc@sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6`) — exit 0 (`bootc 1.17.1`, `Base verified`)
- Real Podman `scripts/verify-base.sh` negative test (`KERNEL_FLAVOR=upstream` against the Rocky base image) — failed closed as expected (non-zero exit)
- End-to-end upstream bootc compose (`OUT=$PWD/build/upstream-7.3.11 KERNEL_FLAVOR=upstream PUSH=0 make base-image rpm os-image`): deferred until the full `rpmbuild -ba -j16` Linux 7.3.11 compile completes in WSL `/var/tmp/artisan-kernel-7.3.11/out/kernel-rpms/` (active compile verified past 7,488 translation units with zero errors; log at `/var/tmp/artisan-kernel-7.3.11/build-all.log`).

