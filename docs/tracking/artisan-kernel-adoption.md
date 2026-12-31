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
| K2 | Kernel RPM packaging and reproducible inputs | K1 | Passed | Passed: full -ba build produced the four binary RPMs, SRPM, repodata and provenance (unsigned, dev only) |
| K3 | Experimental bootc image integration | K2 | Passed | Passed: upstream base and OS image composed, verify-base, bootc lint and in-image checks passed (WSL artisan-lab; no boot test, that is K5) |
| K4 | Security, provenance and CI isolation | K2, K3 | Passed | Partial: isolation tests, ShellCheck and zstd base lint passed; live upstream scan ran and the vulnerability gate FAILED (67 open High or Critical findings, none excused) |
| K5 | Single-VM installation and boot | K3, K4 | Passed | Passed: UEFI and BIOS boots in disposable QEMU/KVM guests, all boot checks passed (WSL QEMU/KVM lab evidence, not a Rocky 10 host gate); BIOS boot theme failure fixed afterwards, see the boot theme fix section |
| K6 | Three-node Hive lifecycle and failure tests | K5 | Passed | Passed in the WSL QEMU/KVM lab, criteria 1-10 including the Hive OS rollout, negative signature tests and rollback, with a lab registry and lab-only key (WSL QEMU/KVM lab evidence, not a Rocky 10 host gate) |
| K7 | Benchmarks and vulnerability delta | K5, K6 | Passed | Passed in the WSL QEMU/KVM lab against owner-approved criteria (2026-12-31): vulnerability delta, kernel CVE matching fix and proof, and 3-run benchmarks completed (WSL QEMU/KVM lab evidence, not a Rocky 10 host gate) |
| K8 | Soak, hardware validation and promotion decision | K6, K7 | Implemented (K8a harness, decision memo) | K8a Failed: 1-hour soak ended DONE failures=5 because rpm-ostree-countme.service failed on gr-cp-2 (Rocky mirror HTTP 404); all other soak criteria passed. K8b Blocked: Rocky 10 bare metal, GPU, aarch64, Secure Boot. K8c: promotion decision stays with the owner; nothing promoted (WSL QEMU/KVM lab evidence, not a Rocky 10 host gate) |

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

### Full binary RPM build (2026-12-30, WSL `artisan-lab`)

The full `rpmbuild -ba -j16` succeeded at 08:24 (UTC+2) after three failed runs, each fixed on this branch:

- `f4e6ed6`: dropped the Rocky S`AT file path that broke the upstream 7.3.11 `bzImage`.
- `4aa4953`: restored the generated module signing key path for `modules_install` (with a negative test).
- `c48e4a0`: installed `arch/x86/Makefile` under `usr/src/kernels/<kver>/arch/x86` instead of overwriting the top-level `Makefile` in the devel tree (with a contract test).

Outputs in `/var/tmp/artisan-kernel-7.3.11/out/kernel-rpms/` (all unsigned, `signing_status: unsigned-dev-only`, development only):

| File | SHA-256 |
| --- | --- |
| `artisan-kernel-7.3.11-artisan.1.x86_64.rpm` | `8e9f080c121405f598b25896b106c7f0920dff9ce0e3f696f5997fb934370fb6` |
| `artisan-kernel-core-7.3.11-artisan.1.x86_64.rpm` | `0edee79fc05a9b082619f0fba78c07aa72b4cfb66293dfe31e33b32d5d3272b1` |
| `artisan-kernel-modules-7.3.11-artisan.1.x86_64.rpm` | `c39bf7c0f16199e1712bc1708eb32c8d26390cdbf7dd09f42663d24f83833db0` |
| `artisan-kernel-devel-7.3.11-artisan.1.x86_64.rpm` | `3386c50cdaa7a5e7bf8b4d82fe41dc8828a8ba2b79cc1e856934e5ef2d76f92f` |
| `../kernel-srpms/artisan-kernel-7.3.11-artisan.1.src.rpm` (from the full build) | `40575ef5feb095f2b79c8f4d2e1248d78e27ed0b5a98ec2343b94b44979455dd` |
| `provenance.json` | `009ca41f60641f43103adb19302a63a300a1fc68f240c90cfb953edab3e32897` |

The SHA-256 values match the `packages` list in `provenance.json`. `provenance.json` records source tarball SHA-256 `8113b22d40f3b971283e134e5c666b3ad7f3874d9c1e9bbc0356ca3ff6cfc65e`, GPG fingerprint `647F28654894E3`D457199`E38D``DC86092693E`, config SHA-256 `5bd9c2e3619f0c4e125c531c1ccbb721c5795f63e3888c5f200a616e215c8191`, builder image `sha256:7512930cd066437aeecdd4e457a7020bc2150a10aadd5d8986f0b27ac9be10c7`.

- `rpm -qpi`: all four are `7.3.11-artisan.1`, `x86_64`, `GPL-2.0-only`, signature `(none)`, source RPM `artisan-kernel-7.3.11-artisan.1.src.rpm`.
- Provides: `artisan-kernel` provides `installonlypkg(kernel)`; `artisan-kernel-core` provides `kernel-uname-r` and `kernel-core-uname-r` = `7.3.11-artisan.1.x86_64`; `artisan-kernel-modules` provides `kernel-modules-uname-r`; `artisan-kernel-devel` provides `kernel-devel-uname-r`.
- Requires: `artisan-kernel` requires `artisan-kernel-core` and `artisan-kernel-modules` (same EVR); `artisan-kernel-core` requires `kmod`; `artisan-kernel-modules` requires `artisan-kernel-core` and `/bin/sh`; `artisan-kernel-devel` requires only rpmlib features.
- File layout: `artisan-kernel` has 3 license files. `artisan-kernel-core` has 20 entries under `/usr/lib/modules/7.3.11-artisan.1.x86_64/` including `vmlinuz`, `System.map`, `config` and `modules.*`. `artisan-kernel-modules` has 3278 entries including 2572 uncompressed `.ko` files. `artisan-kernel-devel` has 12881 entries under `/usr/src/kernels/7.3.11-artisan.1.x86_64/` including `Makefile`, `arch/x86/Makefile`, `Module.symvers` and `.config`, plus the `/usr/lib/modules/7.3.11-artisan.1.x86_64/build` symlink.
- `repodata/` is present (`repomd.xml`, primary, filelists, other); `dnf repoquery` against it lists all four packages.

## K3 — Experimental bootc image integration

Completed on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`.

### Deliverables added / updated

- `image/base/artisan-base-upstream.yaml` & `image/base/Containerfile.upstream`: isolated `KERNEL_FLAVOR=upstream` bootc compose variant keeping Rocky Linux 10.3 userspace (`ID=rocky`, `VERSION_ID=10.3`), excluding Rocky `kernel*` packages, installing `artisan-kernel-core` + `artisan-kernel-modules` from the local verified `kernel-rpms` build context, adding a DNF `exclude=` guard so Rocky kernels cannot be pulled back in, running `depmod` (rpm-ostree then builds the non-hostonly initramfs), asserting a single kernel tree under `/usr/lib/modules`, recording `io.artisan.os.kernel-*` OCI labels, and running `bootc container lint`.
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
- End-to-end upstream bootc compose: see "Upstream compose and OS image" below.

### Upstream compose and OS image (2026-12-30, WSL `artisan-lab`)

Compose fix history (failed logs archived in `/var/tmp/artisan-kernel-7.3.11/`):

1. First compose failed because the Rocky base manifest still requested the stock `kernel` package, which the upstream flavor excludes. Fixed in `60158f2`: the upstream-only `upstream-kernel.yaml` requests `artisan-kernel-core` and `artisan-kernel-modules`.
2. Second compose failed in postprocess: dracut `Invalid tmpdir '/var/tmp'`. Fixed in `af58528`: created `/var/tmp` before dracut.
3. Third compose (relaunched 08:53) got past that, but the manifest's own dracut run could not install `/usr/lib/passwd` and `/usr/lib/group` (rpm-ostree migrates them to `/usr/lib` only after postprocess), and rpm-ostree then aborted with `assertion failed (bootdir == "usr/lib/ostree-boot")` because an initramfs already existed under `/usr/lib/modules/<kver>`. Fixed in `67df455`: the manifest no longer runs dracut; it keeps the single-kernel check and `depmod` and asserts no pre-generated initramfs, leaving rpm-ostree to build the non-hostonly initramfs (`--no-hostonly` confirmed in the compose log). Contract test replaced by `TestUpstreamManifestLeavesInitramfsToRpmOstreeK3`.
4. Fourth compose built the upstream base. The following `make rpm` failed on three environment problems, none needing a code change:
   - `uncommitted changes`: the untracked `.claude/` folder. Added `.claude/` to the local `.git/info/exclude`; the folder was not touched.
   - `could not read Username for 'https://gitlab.developer.co.zw'`: Hive source fetch. Reran with `HIVE_SOURCE=/mnt/d/DeveloperPrince/golang/developerprince-podman-hive`.
   - Rocky mirrorlist timeout inside the RPM build container. The mirrorlist answered HTTP 200 from WSL and from a container with `--network=host`, but timed out from a container on the default bridge network. `scripts/build-rpms.sh` does not honor `PODMAN_NETWORK`, so a build-only `podman` wrapper in `/var/tmp/artisan-kernel-7.3.11/netwrap/` (outside the repo) added `--network=host` to `podman run`. The host RPMs then built.
   - The OS image then failed: `file /usr/lib/systemd/system/nginx.service.d conflicts between attempted installs of artisan-os-0.2.0-1.el10.x86_64 and nginx-filesystem`. The `artisan-os` RPM built with `OUT` under `/mnt/d` (Windows drive, directories reported as `0777`) packaged `nginx.service.d` as `drwxrwxrwx`, while earlier RPMs built under `/var/tmp` packaged it as `drwxr-xr-x`. Reran `make rpm os-image` with `OUT=/var/tmp/artisan-kernel-7.3.11/out/upstream-7.3.11` (base.env copied, base not rebuilt); the directory is `drwxr-xr-x` and the build succeeded at 09:55. No code change.

Results:

- Upstream base: `localhost/artisan/rocky-bootc-upstream@sha256:3f57b4b649fbeb95ad21d0c5a027b20641af45a73e58adb3122d96b71ff98283` (284 packages). An earlier successful compose of the same commit produced `sha256:98dec7a0afd2643a4d6d50383886bc7ebe712b47c4789183907d4e441d8cd739`; the base was rebuilt once more afterwards, so the compose is not bit-for-bit reproducible.
- `KERNEL_FLAVOR=upstream scripts/verify-base.sh` on that base: exit 0, ``ase verified` (warning: ``ASE_SIGNING_KEY` unset, signature not verified).
- `bootc container lint` on the base: 13 checks passed, 1 skipped, 1 warning: `runtime-deps: Missing required runtime dependencies: zstd`. Known item, not fixed.
- Final OS image: `localhost/artisan/os-upstream@sha256:763eeb50e05c42a23575a784b2ee65c143fbea50355a30b52c866f9e028bd757` (tag `localhost/artisan/os-upstream:0.2.0-upstream-k7.3.11-candidate`, not pushed).
- `bootc container lint` on the final image: 14 checks passed, 1 skipped, no warnings.
- In-image checks on the final image: exactly one modules directory, `7.3.11-artisan.1.x86_64`, with `vmlinuz` (17621504 bytes) and `initramfs.img` (59929403 bytes); kernel packages are only `artisan-kernel-core-7.3.11-artisan.1.x86_64` and `artisan-kernel-modules-7.3.11-artisan.1.x86_64`, no Rocky `kernel*`; SELinux targeted policy `policy.35` present and `/etc/selinux/config` says `SELINUX=enforcing` (`getenforce` inside `podman run` reports `Disabled` because the WSL container has no SELinux); `/usr/lib/os-release` has `ID="rocky"`, `VERSION_ID="10.3"`, `PRETTY_NAME="Artisan OS 0.2.0 (Rocky Linux 10.3)"`.
- Final image labels: `io.artisan.os.kernel-flavor=upstream`, `io.artisan.os.kernel-release=7.3.11-artisan.1.x86_64`, `io.artisan.os.kernel-source-sha256=8113b22d40f3b971283e134e5c666b3ad7f3874d9c1e9bbc0356ca3ff6cfc65e`, `io.artisan.os.kernel-config-sha256=5bd9c2e3619f0c4e125c531c1ccbb721c5795f63e3888c5f200a616e215c8191`, `io.artisan.os.rocky-version=10.3`, `containers.bootc=1`, `org.opencontainers.image.revision=67df455e6435d6d5c65586d2c4422330b0cb98a1`.
- Host RPMs used (`/var/tmp/artisan-kernel-7.3.11/out/upstream-7.3.11/rpms/`, unsigned, `RPM_SIGNING_KEY_ID` unset): `artisan-etcd-3.5.37-1.el10.x86_64.rpm` `36cf588231cc063025ac6cef0f917877d6553aad960007247b872a459880a365`, `artisan-hive-0.2.0^git2601d27bd5bd-1.el10.x86_64.rpm` `5f0d0ad0848ef35b66cabdb0424c2c45d7c8a8097bb4b012cc4aa3cc86b266d7`, `artisan-os-0.2.0-1.el10.x86_64.rpm` `4fc5c280843d6c91148b02f162cf100cc24efaf29885f46adebde9f7192db5cf`.
- `release-metadata.sh` (`KERNEL_FLAVOR=upstream`): exit 0; `image` `localhost/artisan/os-upstream@sha256:763eeb50e05c42a23575a784b2ee65c143fbea50355a30b52c866f9e028bd757`, `kernel_version` `7.3.11-artisan.1.x86_64`, `rocky_version` `10.3`, `os_version` `0.2.0`, `channel` `candidate`, `signing_identity` empty.
- Default Rocky path: `go test ./...` exit 0 (all packages ok), `go vet ./...` ok; `KERNEL_FLAVOR=rocky scripts/verify-base.sh` against `localhost/artisan/rocky-bootc@sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6` exit 0, ``ase verified`. `image/base/artisan-base.yaml` and `image/base/Containerfile` unchanged.
- Not covered here: no boot, install, ARM, GPU or Secure `oot evidence. Signing is not done (development only). K4 not started.

## K4 — Security, provenance and CI isolation

Completed on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11` with the approved `zstd` upstream base manifest fix. No production keys, registries, tags, publishing, or promotion touched.

### Implemented

- **Upstream base `zstd` fix (`image/base/artisan-base-upstream.yaml`):** added `zstd` under `packages:` (upstream manifest only; `image/base/artisan-base.yaml` unchanged).
- **Repository & trust isolation (`scripts/lib.sh`, `scripts/build-image.sh`, `security/keys-upstream/README.md`):**
  - `lib.sh` captures default Rocky `ROCKY_BASE_REPOSITORY` and `ROCKY_RELEASE_REPOSITORY` and fails closed if `KERNEL_FLAVOR=upstream` attempts to target either Rocky repository.
  - `build-image.sh` defaults `KERNEL_FLAVOR=upstream` to `security/keys-upstream/` (empty in git) and refuses production `security/keys/`.
- **Release, publishing & promotion isolation (`scripts/publish.sh`, `scripts/promote.sh`, `scripts/release-metadata.sh`, `manifests/release.schema.json`):**
  - `publish.sh` unconditionally refuses `dist`, `gitlab`, `fetch`, and `github` when `KERNEL_FLAVOR=upstream`.
  - `promote.sh` refuses promotion of upstream-flavor images (by `KERNEL_FLAVOR`, `release.json` `kernel_flavor`, or OCI label `io.artisan.os.kernel-flavor`) to `canary` or `stable`, refuses targeting `ROCKY_RELEASE_REPOSITORY`, and requires an isolated `UPSTREAM_COSIGN_PUBLIC_KEY` (never accepting production `COSIGN_PUBLIC_KEY`) for lab `dev`/`candidate` promotion.
  - `release-metadata.sh` emits `channel: "dev"`, `kernel_flavor: "upstream"`, `kernel_source_sha256`, and `kernel_config_sha256` for upstream candidates (optional fields added to `manifests/release.schema.json`; Rocky metadata unchanged).
- **Vulnerability gate & signing isolation (`scripts/sbom-scan-sign.sh`, `cmd/artisan-vulngate/main.go`, `security/vulnerability-exceptions-upstream.json`):**
  - Added `-exceptions` flag to `cmd/artisan-vulngate` (defaulting to `security/vulnerability-exceptions.json` for Rocky).
  - Created empty `security/vulnerability-exceptions-upstream.json` so zero Rocky kernel exceptions carry over to upstream 7.3.11 (ADR 0008).
  - `sbom-scan-sign.sh scan` passes `security/vulnerability-exceptions-upstream.json` for upstream and fails closed if pointed at Rocky's `security/vulnerability-exceptions.json`.
  - `sbom-scan-sign.sh sbom` supports local `podman:$ref` scanning for unpushed upstream images while keeping Rocky `registry:$ref` unchanged.
  - `sbom-scan-sign.sh sign` refuses upstream signing by default, requires both `ALLOW_UPSTREAM_LAB_SIGN=1` and a separate `UPSTREAM_COSIGN_KEY` that does not match `COSIGN_KEY`.
- **Opt-in manual CI job (`.gitlab-ci.yml`):** added `experimental-upstream-kernel` (`when: manual`, `allow_failure: true`, `KERNEL_FLAVOR: upstream`, `PUSH: "0"`, isolated `OUT: $CI_PROJECT_DIR/build/upstream-7.3.11`, never runs on tags or automatically on default branch, never calls `sign`, `publish`, or `promote`). All existing Rocky pipeline jobs remain unchanged.
- **Build robustness (`scripts/build-rpms.sh`):** added `PODMAN_NETWORK` passthrough (`--network=`) matching `build-base.sh` and `build-image.sh`.
- **Contract & unit tests (`internal/kernelcontract/k4_test.go`, `cmd/artisan-vulngate/main_test.go`):** negative isolation tests covering every guard above plus `zstd` manifest and `.gitlab-ci.yml` structure.

### Validation results

- `bash -n scripts/*.sh`: passed.
- `make lint` (ShellCheck 0.11.0 installed in WSL `artisan-lab`): passed with 0 warnings.
- `go vet ./...`: passed.
- `go test -race -cover ./...`: all packages passed (`artisan-os/cmd/artisan-vulngate` 79.6% total, 100% on new `resolveExceptionsPath` / custom-exceptions path; all `internal/kernelcontract` K1–K4 tests passed).
- **Upstream base recompose with `zstd`:**
  - Digest: `localhost/artisan/rocky-bootc-upstream@sha256:2a9d47adff210ebb02e675d4cdd754362562e4429b6db1456d0ad6731b156834` (285 packages; includes `zstd-1.5.5-9.el10_3.1.x86_64`, `artisan-kernel-core-7.3.11-artisan.1.x86_64`, `artisan-kernel-modules-7.3.11-artisan.1.x86_64`).
  - `verify-base.sh` (`KERNEL_FLAVOR=upstream`): passed.
  - `bootc container lint`: `Checks passed: 14`, `Checks skipped: 1`, **0 warnings** (`zstd` runtime-deps warning resolved).
- `release-metadata.sh` (`KERNEL_FLAVOR=upstream`) against `localhost/artisan/os-upstream@sha256:763eeb50e05c42a23575a784b2ee65c143fbea50355a30b52c866f9e028bd757`: passed (`channel: "dev"`, `kernel_flavor: "upstream"`, pinned source & config SHA-256 recorded).
- **Default Rocky path check:** `KERNEL_FLAVOR=rocky BASE_IMAGE=localhost/artisan/rocky-bootc@sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6 bash scripts/verify-base.sh` passed (`Base verified`). `image/base/artisan-base.yaml` and `image/base/Containerfile` untouched.

### Deferred / Not covered in K4

- **Live `syft` / `grype` SBOM and vulnerability scan of the upstream image:** `syft`, `grype`, and `cosign` are not installed in WSL `artisan-lab`. The isolated scanning path, empty upstream exceptions file, and negative isolation guards are implemented and tested; live scan evidence is deferred until `syft`/`grype` are installed or executed in CI / K7.
- **No signing, pushing, merging, boot, ARM, GPU, or Secure Boot evidence.** K5 not started.

### K4 follow-up — vulngate coverage and live upstream scan (2026-12-30, CAT)

- `cmd/artisan-vulngate` coverage: 79.6% before, 98.2% after (`go test -race -cover`). `main` now delegates to a testable `cli` that returns the same exit codes (0 pass, 1 gate failed, 2 usage or input error); flags, defaults and messages are unchanged. New tests cover missing and invalid exceptions, missing and empty kernel module lists, an undecodable report, unwritable proposal and summary paths, Critical, known-exploited, "why" and unused-exception output, and the CLI exit codes including `-exceptions`. `main` itself stays at 0% because it calls `os.Exit`.
- Tools in WSL `artisan-lab` (dev environment only):
  - syft 1.58.0, official release `syft_1.58.0_linux_amd64.tar.gz`, SHA-256 `8bf6b1b9f1cd0b9eaca595f8f4b45f5d2815850a5b0f78d31fac0023772d24e8` matches the published `syft_1.58.0_checksums.txt`; installed to `/usr/local/bin/syft`.
  - cosign v3.1.7, official release `cosign-linux-amd64`, SHA-256 `51c91de4d1a42872db0067b48518175e8cb08f6c1d53c21bdc8cb1c552f53afe` matches the published `cosign_checksums.txt`; installed to `/usr/local/bin/cosign`. `cosign version` reports v3.1.7. Nothing was signed.
  - grype 0.124.0-2.fc44 from the Fedora 44 updates repository via dnf; `rpm -V grype` clean. Database updated: schema v6.1.11, built 2026-12-30 08:20 CAT.
- Rebuilt the upstream OS image on the zstd base `sha256:2a9d47adff210ebb02e675d4cdd754362562e4429b6db1456d0ad6731b156834`: `localhost/artisan/os-upstream@sha256:d721d76702026dcf7da2ff110c5ef546a291479587e60294f5b39ef58d2b837d`, local only, `bootc container lint` 14 passed, 1 skipped. This moved the `0.2.0-upstream-k7.3.11-candidate` tag off the K3 image `sha256:763eeb50e05c42a23575a784b2ee65c143fbea50355a30b52c866f9e028bd757`, which stayed in local storage untagged; it was given the local tag `localhost/artisan/os-upstream:k3-763eeb50` so its digest reference resolves.
- Live scan path notes: syft's `podman:` source needs the Podman API socket, so `podman.socket` was started in WSL. The untagged 763e image could not be resolved by `localhost/artisan/os-upstream@sha256:763e...`; its SBOM was made with `SBOM_SOURCE=podman:<image id>`, and the scan's module listing ran after the local tag was added.
- Results, both images, upstream exceptions file (`security/vulnerability-exceptions-upstream.json`, empty):

| Image | SPDX packages | RPM artifacts | SBOM digest | Matches (all severities) | Critical | High | Gate |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `763eeb50...` (K3) | 3553 | 334 | `sha256:a2193c86e1fc0439b3a2e32812bc68bda6001269352ddf777e3581c1103f8926` | 1152 | 2 | 78 | FAILED: 67 open High or Critical |
| `d721d767...` (zstd base) | 3553 | 334 | `sha256:dcd2cbe29feed15206a3d524d585db4280e88bf484a398395dfb86cdb817e431` | 1152 | 2 | 78 | FAILED: 67 open High or Critical |

  The two gate reports are identical apart from the header. No finding was excused.
- Critical: `GHSA-6gx8-r37x-4vw8` (grpc-gateway v1.16.0 in `/usr/bin/etcd`) and `CVE-2026-144304` (python3-pip-wheel), both with no fix published.
- Kernel: the SBOM lists `artisan-kernel-core` and `artisan-kernel-modules` 7.3.11-artisan.1 and `linux-kernel` 7.3.11-artisan.1.x86_64, and grype reported 0 matches against any kernel artifact. That is not evidence the kernel is free of vulnerabilities; matching for the custom kernel package needs separate review (K7).
- Largest High groups with no fix published: qemu-kvm (11), aardvark-dns (6), skopeo (5). Fixable High findings include Go modules in skopeo, podman and podraft-daemon, and libcap `CVE-2026-4878`.
- No exceptions were added and the gate was not weakened. Nothing signed, pushed or merged. K5 not started.

## K5 — Single-VM installation and boot

Run on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`. **All results in this section are WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.** Nothing signed, pushed, merged, tagged, published or promoted. K6 not started.

### Deliverables

- `tests/kvm/kernel-boot.sh` and `make test-kernel-boot`: installs a digest-pinned upstream image to a disposable raw disk with `bootc install to-disk --via-loopback --generic-image --filesystem ext4` (serial console kernel arguments, throwaway lab-only root SSH key), boots overlays in QEMU/KVM under UEFI (OVMF, Secure Boot off) and BIOS (SeaBIOS), runs guest checks over SSH and keeps serial consoles, journals and `results.txt`. It refuses the Rocky flavor, unpinned images, images not labeled `io.artisan.os.kernel-flavor=upstream`, and LAB directories under `/mnt`. It is not referenced by release, publish, promote or sign targets or by CI.
- Disk cleanup: by default the script deletes its own `disk.raw`, `disk.qcow2`, `uefi.qcow2`, `bios.qcow2` and `uefi.vars` on exit (also on failure), keeping logs, consoles, results and `disk.sha256`. `KEEP_DISKS=1` keeps them. It refuses to start when the LAB filesystem has less than `MIN_FREE_GB` (default 30) GiB free.
- `internal/kernelcontract/k5_test.go`: contract tests for isolation from release paths, refusal of the Rocky flavor, unpinned images and unknown firmware, disk cleanup (default, `KEEP_DISKS=1`, unmarked directory) and the free-space refusal.

### Image and disk

- Image under test: `localhost/artisan/os-upstream@sha256:d721d76702026dcf7da2ff110c5ef546a291479587e60294f5b39ef58d2b837d` (zstd upstream base, kernel `7.3.11-artisan.1.x86_64`, unsigned, dev only).
- Installed disk: `disk.raw` SHA-256 `eea0dc7e07b1c53306cd619d98175730c1978b0153467285bd575073a4ad294c`; `disk.qcow2` SHA-256 `c462e34bcb120e4a16a2622b5d1e684635e1e856d4b0bb5c9d2e3c4476f87e7e` (recorded in `/var/tmp/artisan-kernel-7.3.11/k5-final/disk.sha256`; the disk images themselves were removed by the cleanup). Each install creates a new filesystem UUID, so disk hashes differ between installs.
- Earlier manual install (11:24): `disk.raw` `1d276191985c04e09177b8f5a5a80e67d17ad174864d1d92ae180ae0d224f86c`, `disk.qcow2` `9c3d6ad4976ec8bbb2fd2fbe94f71804c253d3a938517857fab78e3af1325813`; it booted under UEFI and BIOS with the same guest results.

### Final run (`make test-kernel-boot`, 18:24–18:27, `LAB=/var/tmp/artisan-kernel-7.3.11/k5-final`)

Result: `DONE failures=0`, exit 0. Log: `/var/tmp/artisan-kernel-7.3.11/k5/run-final.log`.

| Check | UEFI (q35, OVMF, Secure Boot off) | BIOS (pc, SeaBIOS) |
| --- | --- | --- |
| Reachable over SSH | PASS | PASS |
| `uname -r` = `7.3.11-artisan.1.x86_64` | PASS | PASS |
| Firmware mode detected | PASS (uefi) | PASS (bios) |
| `getenforce` = Enforcing | PASS | PASS |
| No AVC denials (journal and `ausearch`) | PASS (0) | PASS (0) |
| `bootc status` booted digest = `sha256:d721d767…` | PASS | PASS |
| Single modules directory `7.3.11-artisan.1.x86_64` | PASS | PASS |
| Only `artisan-kernel-core` and `artisan-kernel-modules` | PASS | PASS |
| `virtio_blk` and `virtio_net` loaded | PASS | PASS |
| cgroups v2 (`cgroup2fs`, podman `v2`) | PASS | PASS |
| Network default route | PASS (`enp0s2`) | PASS (`ens3`) |
| Kernel taint 0 | PASS | PASS |
| Podman runs `alpine:3.22` as `container_t` | PASS | PASS |
| `systemctl is-system-running` | `running`, no failed units | `degraded`: `artisan-boot-theme.service` failed |
| Rollback deployment | none | none |
| Secure Boot | disabled (unsupported); not tested | n/a |

- Serial consoles: `k5-final/uefi.console` SHA-256 `b3fb17c6974c38a73409de46dc59ccb3270619a21f45847847965295ba709a05`, `k5-final/bios.console` SHA-256 `ea88418673a1551184c21db844c8efbce3b9edd290ed4062ac85a419247fcece`. The UEFI console shows `Secure boot disabled`.
- QEMU commands are saved in `k5-final/uefi-qemu.cmd` and `k5-final/bios-qemu.cmd`.
- Kernel command line (both): `BOOT_IMAGE=(hd0,gpt3)/boot/ostree/default-0c8d1a25da99896ba3901a85695c7ecee8f8fd931500865e0b797405e8e2602b/vmlinuz-7.3.11-artisan.1.x86_64 root=UUID=d8915551-4075-41b9-9980-6fd3ec5578f5 rw console=tty0 console=ttyS0,115200n8 ostree=/ostree/boot.1/default/0c8d1a25da99896ba3901a85695c7ecee8f8fd931500865e0b797405e8e2602b/0`.
- OS: `Artisan OS 0.2.0 (Rocky Linux 10.3)`.
- `dmesg` errors (both): `virt/tdx: TDX not supported by the host platform` and `SELinux: systemd-tmpfile ... wrote to checkreqprot. This is no longer supported.`
- `dmesg` warnings (both): `CPA detected W^X violation: 8000000000000123 -> 0000000000000123` in a module range, and `full-width counters, Intel PMU driver`. BIOS also logs `acpi PNP0A03:00: fail to add MMCONFIG information`. The W^X warning needs review; it did not stop the boot and taint stayed 0.
- Clocksource watchdog: `clocksource: Watchdog remote CPU 1 read timed out` (UEFI) and `... CPU 3 read timed out` (BIOS), after boot completed. Not fatal in these runs; watch it in longer runs.

### Findings

- **BIOS `artisan-boot-theme.service` failure:** `mkdir: cannot create directory '/boot/grub2/themes': Read-only file system`. On BIOS, `/boot` is the root filesystem mounted read-only and the unit's read-write remount did not take effect; on UEFI the same unit succeeded. Boot itself is unaffected. Not fixed in K5.
- **`artisan-bootstrap` restart loop (expected):** `hive_url is not configured in /etc/artisan/bootstrap.json and there is no /etc/artisan/join.json`. The disk has no enrollment data, so the unit keeps retrying; it stays `activating`, so it is not listed by `systemctl --failed`.
- Podman in the guest rejected loading a saved `alpine` OCI archive ("rejected by policy") and then pulled the image from the registry; the signature policy stayed in force.

### Repository checks

- `make lint` (ShellCheck): passed. `go vet ./...`: passed. `go test -race -cover ./...`: all packages passed; `internal/kernelcontract` is an external test package and reports no statements.

### D: drive full incident

- During earlier K5 runs on 2026-12-30, repeated disk installs left several 20 GiB raw images (sparse, about 1.7–2.1 GiB allocated each) plus overlays under `/var/tmp/artisan-kernel-7.3.11/k5*`. The WSL `artisan-lab` disk lived on `D:`, which reached 0 bytes free, and WSL stopped responding before the tracker and commit could be written.
- Recovery (done outside this work): the `artisan-lab` vhdx was moved to `C:WSLartisan-lab`.
- Cleanup approved by the user: 21 disk image files (`*.raw`, `*.qcow2`, `*.vars`) under `/var/tmp/artisan-kernel-7.3.11/k5` and `/var/tmp/artisan-kernel-7.3.11/k5-script` were deleted. Consoles, QEMU command files, results, `disk.sha256` files and install logs were kept. Sizes and SHA-256 values of the deleted files are in `/var/tmp/artisan-kernel-7.3.11/k5/deleted-disk-images.txt` and `deleted-disk-images.sha256`.
- Mitigation: the boot-test script now removes its disk images by default and refuses to start with less than 30 GiB free.

### Deferred / not covered in K5

- Rocky 10 host gate: no native Rocky 10 or bare-metal boot. K0 recorded no restorable lab baseline.
- Secure Boot, ARM (aarch64) and GPU: not tested, no evidence.
- Rollback: not tested; the fresh install has no rollback deployment.
- The upstream vulnerability gate still fails (K4 follow-up); K5 does not change it.

## BIOS boot theme fix

Run on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.** Nothing signed, pushed, merged, tagged, published or promoted.

### Root cause

`artisan-boot-theme.service` runs `/usr/libexec/artisan/artisan-boot-theme`, which copies `/usr/share/artisan/grub-theme` to `/boot/grub2/themes/artisan`. On bootc, `/boot` is mounted read-only, so the script remounts it read-write inside the unit's private mount namespace (`PrivateMounts=yes`). It decided whether to remount from `findmnt -no OPTIONS --target /boot/grub2`.

On BIOS boots `/boot` sits under a systemd automount. `findmnt` then prints two lines: the automount first (`rw,...`), then the read-only ext4 bind mount of `/boot` (`ro,relatime,seclabel`). The old check compared the whole multi-line output, which starts with `,rw,`, so it treated `/boot` as writable, skipped the remount, and `mkdir -p /boot/grub2/themes` failed with `Read-only file system`. On UEFI there is no automount on `/boot`, `findmnt` prints only the read-only line, and the theme installed. Diagnostic logs: `/var/tmp/artisan-kernel-7.3.11/theme-diag/`.

### Fix

The script now reads the last `findmnt` line, which is the mount that actually holds `/boot`, for both the options and the remount target. The unit is unchanged and keeps `PrivateMounts=yes`, so the read-write remount stays inside the unit's namespace and `/boot` is not left writable. SELinux policy is unchanged; both guests reported Enforcing and no AVC denials.

The unit and script are shared by both kernel flavors, so the same fix applies to the default Rocky flavor. No other Rocky behavior, manifest, or build input changed. The Rocky flavor was not booted in this run; default Rocky `verify-base` passed.

### Tests

- `internal/kernelcontract/boottheme_test.go`: the script reads the last `findmnt` line and the unit keeps `PrivateMounts=yes`; the real script installs the theme on a read-only `/boot` inside `unshare -m` and does not copy again when unchanged; the BIOS stacked `findmnt` output is classified read-only by the last line and writable by the old whole-output check. The mount test skips where `unshare` is not permitted.
- `tests/kvm/kernel-boot.sh` now checks, for each firmware, that `artisan-boot-theme.service` result is `success`, that `/boot/grub2/themes/artisan/theme.txt` exists, and that the installed theme matches the image.

### Build

- The RPM build container installs only `rpm-build systemd-rpm-macros golang git-core`. Its `%check` (`go test ./...`) failed on existing K4/K5 contract tests that need `jq`, `podman`, `skopeo` and `qemu-system-x86_64`, which that container does not have, and on the new mount test because `unshare` is not permitted there. Those RPMs were last built at 09:54, before the K4 tests were added. The `artisan-os` RPM for this image was therefore built with `rpmbuild --nocheck` from the same staged sources; the full test suite was run on the WSL host instead. The build script was not changed.
- The build used `ALLOW_DIRTY=1`, so the RPM records source revision `079857c-dirty` (the fix was not yet committed).
- Image: `localhost/artisan/os-upstream@sha256:5c1489f0da4187dafad900a36291aca5d19ac65bb5bd941e1e44367992e0aa40`, local only, `bootc container lint` 14 passed, 1 skipped. The image contains the fixed script. Building it moved the local tag `0.2.0-upstream-k7.3.11-candidate` off the K5 image `sha256:d721d76702026dcf7da2ff110c5ef546a291479587e60294f5b39ef58d2b837d`, which stayed in local storage untagged; it was given the local tag `localhost/artisan/os-upstream:k5-d721d767` so the K5 contract test can still resolve it.

### Boot test (`make test-kernel-boot`, 19:28-19:30, `LAB=/var/tmp/artisan-kernel-7.3.11/theme-boot`)

Result: `DONE failures=0`, exit 0.

| Check | UEFI (OVMF, Secure Boot off) | BIOS (SeaBIOS) |
| --- | --- | --- |
| Kernel | `7.3.11-artisan.1.x86_64` | `7.3.11-artisan.1.x86_64` |
| SELinux | Enforcing, no AVC denials | Enforcing, no AVC denials |
| `artisan-boot-theme.service` | success | success |
| `/boot/grub2/themes/artisan` | present, matches the image | present, matches the image |
| Mounts at `/boot/grub2` | `ext4 ro` | `autofs rw` over `ext4 ro` |
| `systemctl is-system-running` | running | running |
| Failed units | none | none |

`artisan-bootstrap.service` exits 1 on both guests because the guest is not enrolled (`hive_url is not configured`). It is the expected unenrolled first-boot behavior and is not listed by `systemctl --failed`; the system state is `running`.

Installed disk: `disk.raw` SHA-256 `c708afcd8d4c3920e2bb74ec18f6408ae9a825fdfdc0d34bf9eb93ead2df7423`; `disk.qcow2` SHA-256 `5bc0863dacb3d43461caa16091635207f41d072e00c60744c027e10cbb662854`. The disk images were removed by the cleanup. Serial consoles: `uefi.console` SHA-256 `f6d6247edcdb367950aedc9da659d3c17a6a455a30619bfe61b096c0580cc8c5`, `bios.console` SHA-256 `1f0bef57d70ab22b3fcc4274e1d5e909f6087a202f13544413d54dbacac87d22`.

Host checks: `make lint` passed, `go vet ./...` passed, `go test -race -cover ./...` passed, default Rocky `verify-base` passed (`localhost/artisan/rocky-bootc@sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6`, signature not verified because `BASE_SIGNING_KEY` is unset).

## K6 - Three-node Hive lifecycle and failure tests

Status: **Blocked**, not implemented. K7 not started.

- This tracker names K6 only as "Three-node Hive lifecycle and failure tests" (depends on K5). Neither this tracker nor ADR 0008 records K6 acceptance criteria, and the original plan document "Artisan OS - Linux 7.3.11 kernel adoption" is not in the repository. Implementing K6 without those criteria would mean inventing its scope.
- K0 recorded that no restorable lab baseline (image archive, VM backup, etcd snapshot or verified restore) exists, and said to save and verify one before rollout tests and to pause rollout work until a known-good baseline boots. That baseline is still missing.
- The repository has `tests/kvm/cluster/grow.sh` (three control-plane nodes plus a worker, with node power loss), written for the Rocky images. Whether K6 means running it, or an upstream-specific variant, against the upstream image is not stated.
- Requirement to unblock: the K6 acceptance criteria from the plan, and a saved and verified restorable lab baseline.

## K6 - specification, baseline and results

Run on 2026-12-30 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.** Nothing signed, pushed, merged, tagged, published or promoted. K7 not started. The podman-hive checkout was only read.

### Specification used

The owner pointed to the Artisan Hive project for the three-node cluster specification. Files read in `D:\DeveloperPrince\golang\developerprince-podman-hive` (WSL `/mnt/d/DeveloperPrince/golang/developerprince-podman-hive`):

- `test/artisan-os-lab/README.md`: three disposable Artisan OS KVM guests that run Hive as a three-node cluster, created with the OS commands `artisan-bootstrap create-cluster` and `add-node`. Its `check.sh` checks: etcd members vote; each node runs Artisan OS with SELinux enforcing; booted the bootc image read-only; services run; no failed units; Ready through its own API; OS health gates; gateway answers. It says OS rollouts are not covered there, because the guests run an unsigned image and the node broker accepts only signed images from the release repository.
- `test/rocky10-lab/README.md` and `docs/local-rocky-vm.md`: the three-node Hive lab on ordinary Rocky Linux 10 guests (three-member etcd with mutual TLS).
- In artisan-os, `docs/adr/0004-cluster-creation.md` sections 6 and 7 and `tests/kvm/cluster/grow.sh`: growth to three control-plane nodes, a refused token, a power cut while joining, and loss of the first node while the cluster keeps quorum.

### Derived K6 acceptance criteria

1. Node 1 creates the cluster with `artisan-bootstrap create-cluster` and is Ready.
2. A worker joins from a join file and is Ready; it uses the only etcd; Hive stores a secret, accepts a deployment, and the container runs.
3. The cluster grows to three control-plane nodes: two voters are announced as a risk, the peer port opens, the second node votes, runs its services, is Ready, passes health gates, uses its own etcd member, receives no join file or authority key, and keeps its keys private.
4. A refused enrollment token quarantines the third node before it touches etcd; a power cut while it is an unstarted learner does not stop it finishing the join; all three members are healthy voters.
5. Every node learns the three Hive endpoints, and the worker's existing container is not touched.
6. Failure: with node 1 powered off, etcd keeps quorum, Hive accepts writes and deployments, the worker starts a container within 300 s, the earlier container keeps running, Hive marks node 1 gone, and the other nodes' OS agents keep reporting and stay Ready.
7. The worker reboots while node 1 is off and comes back Ready with its containers and secrets.
8. Node 1 comes back healthy and Ready, etcd has the same three voters and is healthy, and no node has failed units.
9. The guests run the upstream kernel `7.3.11-artisan.1.x86_64` from the candidate image, with SELinux enforcing and no AVC denials.
10. OS rollout lifecycle on the three-node cluster (upgrade and rollback through Hive).

### Restorable lab baseline (K0 prerequisite)

Created additively under `/var/tmp/artisan-kernel-7.3.11/k6-baseline/`; no existing lab was changed, started or stopped, and no lab script was run.

- `artisan-os-lab/`: copy of the stopped three-node Artisan OS lab `/var/tmp/artisan-os-lab`. All 43 files were hashed before and after the copy and matched (manifest SHA-256 `43560f00d5761733294c748fcfa7496d350c5f8407ae9b95060f55da5c520733`). The copied node overlays had their backing file pointed at the copied `base.raw` (`qemu-img rebase -u`, copy only).
- `artisan-os-lab-base.raw`: separate copy of the lab base disk, SHA-256 `02770127697f6480dbdc24318d727ce00e2cd968ece695dbe3dd3bf502e6adf6`, identical to the source.
- `baseline.txt`: image tags and digests and free space. `files-*.txt` and `small-files.sha256`: inventory of the other lab directories.
- The copy was not booted, so it is a verified file copy, not a verified boot of the restored lab. It holds that lab's lab-only keys (mode 0700).
- Free space on C: before and after: about 126 GiB.

### Implementation

- `tests/kvm/kernel-cluster.sh` and `make test-kernel-cluster`: refuses the Rocky flavor, unpinned images, images not labeled upstream, a LAB on `/mnt`, and low free space; runs `tests/kvm/cluster/grow.sh` unchanged against the pinned image; then boots node 1 again as a snapshot and checks the kernel, SELinux, AVC denials and booted digest; deletes its disk images at the end unless `KEEP_DISKS=1`.
- `internal/kernelcontract/k6_test.go`: isolation checks and refusal checks.

### Results

Image: `localhost/artisan/os-upstream@sha256:5c1489f0da4187dafad900a36291aca5d19ac65bb5bd941e1e44367992e0aa40`.

First run, `grow.sh` directly, 22:50-22:58, `LAB=/var/tmp/artisan-kernel-7.3.11/k6-grow`: exit 0, 68 PASS, 0 FAIL. Installed base disk SHA-256 `202dfdc81eb7edfa3a2e86c51f5f352f71615a59c0bab240c7161bb32d7f3ae1`. Node 1 was booted again afterwards as a snapshot: `uname -r` `7.3.11-artisan.1.x86_64`, SELinux Enforcing, booted digest `sha256:5c1489f0...`, 0 AVC denials. Its disk images were deleted after hashing (`deleted-disk-images.sha256`); logs and results stay.

Second run, `make test-kernel-cluster`, 23:03-23:13, `LAB=/var/tmp/artisan-kernel-7.3.11/k6-cluster`: `DONE failures=0`, exit 0. grow.sh exit 0, 68 PASS, 0 FAIL. Node 1 reachable, upstream kernel, SELinux enforcing, no AVC denials, booted the upstream image: all PASS. Node 1 system state at that check was `starting`, because nodes 2-4 were off and the cluster had no quorum; that is expected for this check. Base disk SHA-256 `f2b7987a8c443cb968498bedc4561b8f0b2ccf6b496440e1feaf18b1a8a7bf55`. grow results SHA-256 `91e8a220336761b3cc7b13067792fdb3df5f82ef7f418365935d97cf06471409`. Disk images removed by the cleanup.

| Criterion | Result |
| --- | --- |
| 1 Cluster created, node 1 Ready | Passed |
| 2 Worker joins, secret, deployment, container | Passed |
| 3 Second control-plane node joins | Passed |
| 4 Refused token, power cut while joining, three healthy voters | Passed |
| 5 Nodes learn three Hive endpoints | Passed |
| 6 Node 1 power loss, quorum kept | Passed |
| 7 Worker reboot while node 1 is off | Passed |
| 8 Node 1 returns, no failed units | Passed |
| 9 Upstream kernel, SELinux enforcing, no AVC | Passed |
| 10 OS rollout lifecycle through Hive | Blocked: experimental upstream images are unsigned, and the node broker accepts only signed images from the release repository; signing with production keys is not allowed. Needs lab-only signing and registry set up for this, which is a separate decision |

Not covered: real Rocky 10 hosts, bare metal, Secure Boot, ARM and GPU. BIOS firmware was not used for the cluster guests (grow.sh boots UEFI).

Host checks: `make lint`, `go vet ./...` and `go test -race -cover ./...` passed; default Rocky `verify-base` passed.

## K6 retest with lab key and lab registry

Run on 2026-12-30/31 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.** Nothing signed with production keys, pushed to a real registry, merged, tagged, published or promoted. K7 not started. podman-hive unchanged.

### Lab registry

- Container `artisan-k6-lab-registry` (`docker.io/library/registry:2`), host network, listening only on `127.0.0.1:443`, TLS with a lab-only CA. Data under `/var/tmp/artisan-kernel-7.3.11/lab-registry/`.
- The name `host18.example.internal` resolves to `127.0.0.1` only inside a private mount namespace on the host (bind mount of a hosts file), and to `198.19.9.2` (the host as seen by QEMU user networking) in the disposable guests' `/etc/hosts`. The host's `/etc/hosts` was not changed.
- The first attempt used a published port (`-p 127.0.0.1:443:5000`), which did not answer; it was replaced by the host-network setup above.

### Lab keys

- `/var/tmp/artisan-kernel-7.3.11/lab-keys/lab.key` and `lab.pub` (lab signing key), `wrong.key` and `wrong.pub` (a second lab key for the wrong-key test). Private keys are mode 0600 and outside the repository.
- The lab public key was passed to the image build with `RELEASE_KEYS_DIR=/var/tmp/artisan-kernel-7.3.11/lab-keys/pub`, the existing build input for upstream release keys. Nothing was added to `security/keys/` or `security/keys-upstream/`.
- Signing used `ALLOW_UPSTREAM_LAB_SIGN=1` and `UPSTREAM_COSIGN_KEY` pointing at the lab key, through `scripts/sbom-scan-sign.sh sign`.

### Lab public key location

- The repository tracks no `.pub`, `.key` or `.pem` file, and no public key text. `security/keys/` and `security/keys-upstream/` hold only their README.
- `/usr/lib/artisan/release-keys/lab.pub` (SHA-256 `261ff478287c402fadfe864a4b77d389839a3824d9eb6bbc82d941e8ac05cdb6`) is present in the lab images built for this retest: `host18.example.internal/artisan/os-upstream` 0.2.0 and 0.2.1 and the variants built from 0.2.1.
- It is absent from the earlier candidate `localhost/artisan/os-upstream@sha256:5c1489f0da4187dafad900a36291aca5d19ac65bb5bd941e1e44367992e0aa40`, whose release-keys directory is empty, and from the Rocky base `localhost/artisan/rocky-bootc@sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6`.
- Older Rocky lab images (`host18.example.internal/artisan/os:0.2.0-c8dlab`, `0.2.2-c8dlab`) contain a file named `lab.pub` with a different content (SHA-256 starting `df68fc7643f3d6f8`), from earlier rollout lab work.

### Images (registry digests)

| Image | Digest | Signature check with lab.pub |
| --- | --- | --- |
| A: 0.2.0, install image | `sha256:758484922cf0f0308f2b81ff193ce6a9e7131fd6cb32caee12162f57974e754c` | verified |
| B: 0.2.1, rollout target | `sha256:0422c3e86d7cb40696d27bfbe8578c2bad1eb3f155b04d7f58f036b834047ac4` | verified |
| unsigned 0.2.2 | `sha256:dbfa819689c23f1856f75a1f62c405136d42e511eade0ae71496b9445ac75c80` | refused |
| wrong key 0.2.2 (signed with wrong.key) | `sha256:e7cdd8dffa468d9810a85804b290430adf09d0aec2a6281144b62dbe0e7c9f0d` | refused (verified with wrong.pub) |
| broken 0.2.3 (Hive daemon removed) | `sha256:878af70f062a335da3a8a7c208631cca7b4d71ebc0ce0cda9ba5c1280bf39a6f` | verified |

The install image A differs from `5c1489f0` because it carries the lab public key; its local storage digest is `sha256:cc8eac78b58d005efd560f280b25bb5ec6c64aa98a5c8b9cce20d8e454f23446`. The guests reported that local digest as their booted digest before the rollout.

### Guest trust (test lab only)

- The broker's repository allowlist is read from `/etc/artisan/broker.json` when present, otherwise from the image's `/usr/lib/artisan/broker.json` (`internal/config`). The test writes `/etc/artisan/broker.json` with `host18.example.internal/artisan/os-upstream` in the three disposable control-plane guests only. The shipped broker policy is unchanged.
- The signature policy stays `sigstoreSigned` for `host18.example.internal/artisan` with the keys in `/usr/lib/artisan/release-keys`, which hold only the lab public key in these images. The test checks this on each control-plane node.
- The lab registry CA was added to the guests' trust for that registry only.
- SELinux stayed enforcing; no AVC denials.

### Run

`make test-kernel-cluster` with the rollout inputs, 00:11-00:33, `LAB=/var/tmp/artisan-kernel-7.3.11/k6-full`. Result: `DONE failures=0`, exit 0.

An earlier attempt at 23:56 was stopped because of a quoting bug in the test script's policy check and its rollout status parsing (jq expressions lost their `` escapes). The bug was in the test script only, not in the images or trust. It was fixed and the run was repeated from scratch.

| Criterion | Result | Evidence |
| --- | --- | --- |
| 1-8 Three-node lifecycle and failure checks (grow.sh) | Passed | grow.sh exit 0, 68 PASS, 0 FAIL |
| 9 Upstream kernel, SELinux, booted image | Passed | all four guests: kernel `7.3.11-artisan.1.x86_64`, Enforcing, 0 AVC, booted image A |
| 10a Unsigned image refused | Passed | rollout halted at staging, gr-cp-1 uncordoned, no reboot |
| 10b Wrong-key image refused | Passed | rollout halted at staging, gr-cp-1 uncordoned, no reboot |
| 10c Rollout to 0.2.1 on all three control-plane nodes | Passed | rollout Completed; each node booted `sha256:0422c3e8...` by bootc and reported it to Hive; kernel, SELinux, no failed units, Ready and uncordoned; etcd three voters; worker workloads survived |
| 10d Broken signed image rolled back | Passed | rollout Halted, gr-cp-1 rolled back to `sha256:0422c3e8...` and stays cordoned; gr-cp-2 and gr-cp-3 stayed on the good digest; etcd three voters; worker workloads survived |

The worker was not a rollout target; it kept its containers.

Installed base disk SHA-256 `0933f824bcb3523b7e9976824d74676568ec9556408b19e2e1808ef2044073c6`. Results SHA-256 `af04f8d7b018086e1d496ec77f65d2645b9cc705d9de8858076178554a7727ad`; grow results SHA-256 `3531a6a32eabdc94ff44303a4db5ea0e219b758d007451d4196f9d24d6544c9b`. Disk images were removed by the cleanup; logs and results stay.

Not covered: real Rocky 10 hosts, bare metal, Secure Boot, ARM and GPU.

Host checks: `make lint`, `go vet ./...` and `go test -race -cover ./...` passed; default Rocky `verify-base` passed.

## K7 - Benchmarks and vulnerability delta

Status: **Blocked**, not implemented. K8 not started.

Checked on 2026-12-31 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11` at `c4cbb6c`.

- This tracker names K7 only as "Benchmarks and vulnerability delta" (depends on K5 and K6). It does not say which benchmarks, which baseline to compare against, what counts as the vulnerability delta, or what result passes.
- ADR 0008 says to track each gate from K0 to K8 in this tracker, but defines no K7 criteria. It does require that Rocky kernel vulnerability exceptions do not carry over and that every upstream finding needs its own evidence.
- The podman-hive checkout was searched read-only and has no K7 criteria.
- The original plan document "Artisan OS - Linux 7.3.11 kernel adoption" is not in the repository or elsewhere on dev-workstation that was searched.
- Open input from K4: grype reported 0 matches against the custom kernel packages, which is not evidence the kernel is free of vulnerabilities. Reviewing kernel vulnerability matching belongs to K7 once its criteria are known.
- Requirement to unblock: the K7 acceptance criteria from the plan, or criteria approved by the owner.

Cleanup on the same day: the lab registry container `artisan-k6-lab-registry` was stopped and removed; its data in `/var/tmp/artisan-kernel-7.3.11/lab-registry/` and the lab keys in `lab-keys/` were kept. `/var/tmp/artisan-kernel-7.3.11/theme-diag/` (32 files, 23,406,093,379 bytes apparent size, 3.5 GiB on disk) was deleted after its file list and SHA-256 hashes were recorded. Nothing else was deleted.

### K7 owner-approved criteria and results (2026-12-31, SAST)

Owner approved K7 criteria on 2026-12-31 at 04:08 SAST (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11`. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.** Nothing signed, pushed, merged, tagged, published or promoted; no vulnerability exceptions added; K8 not started.

#### Images compared

- **Default Rocky OS image:** `host18.example.internal/artisan/os@sha256:773fbe22ddb070c250387f4a030c0e885721a36662e45d297cc95b265d422522` (`0.2.2-enrollagain`, current default Rocky Artisan OS image from `main` HEAD `68638ff`, kernel `6.12.0-264.29.1.el10_3.x86_64`, no lab keys; full OS image rather than bare `rocky-bootc` base).
- **Upstream 7.3.11 candidate:** `localhost/artisan/os-upstream@sha256:5c1489f0da4187dafad900a36291aca5d19ac65bb5bd941e1e44367992e0aa40` (`0.2.0-upstream-k7.3.11-candidate`, kernel `7.3.11-artisan.1.x86_64`, shipped-style candidate without lab keys).

#### Owner-approved criteria

- **A. Vulnerability delta:** scan both images with the same Grype DB (record schema/build time); list High/Critical findings added and removed plus totals; diagnose and fix K4's 0 kernel matches with a sanctioned fix and prove it on a known kernel CVE; add zero vulnerability exceptions.
- **B. Benchmarks (3 runs each, medians and raw values, same VM sizing):** UEFI and BIOS boot time (`systemd-analyze`), idle memory after boot, local container start time (`podman run`), disk sequential throughput (`dd`), guest<->host TCP throughput (`python3`).
- **C. Reproducibility and gates:** reproducible `make test-kernel-bench` target and `tests/kvm/kernel-bench.sh`, contract tests, `make lint`, `go vet`, `go test -race -cover` (>=90% on new Go code), default Rocky `verify-base`, disk image cleanup (keep logs/hashes), update tracker, commit, no push, stop before K8.

#### A. Vulnerability delta and kernel CVE matching fix

- **Grype DB:** schema `v6.1.11`, built `2026-12-30 08:20:26 SAST` (`2026-12-30T06:20:26Z`), checksum `sha256:6e65f39f5f7d065759e0740004276fe2db30208feae749baeb7a422c10e191df`, `GRYPE_DB_AUTO_UPDATE=false`.
- **Root cause of K4 0 kernel matches:** Syft emits an `ownership-by-file-overlap` relationship from `artisan-kernel-core` (`distro=rocky-10.3`) to `linux-kernel` (`/usr/lib/modules/.../vmlinuz`). Grype's ownership-overlap filter suppresses NVD CPE matches on `linux-kernel` because Rocky's feed lists both fixed and not-fixed RPMs, and then finds 0 matches for `artisan-kernel-core` because it is not a Rocky RPM. In addition, the `-artisan.1.x86_64` suffix on `linux-kernel` can miss exact NVD CPE version bounds.
- **Sanctioned fix (`internal/kerneldelta`, `cmd/artisan-kernel-delta`, `scripts/sbom-scan-sign.sh`):** for `KERNEL_FLAVOR=upstream` only (default Rocky path untouched), `prepare-sbom` removes only the `artisan-kernel-core -> linux-kernel` `ownership-by-file-overlap` relationship (preserving all Rocky userspace RPM ownership filtering) and normalizes `linux-kernel`'s version/CPE/purl to clean upstream `X.Y.Z` (`cpe:2.3:o:linux:linux_kernel:7.3.11:*:*:*:*:*:*:*`).
- **Proof with a known kernel CVE:** on a synthetic `6.6.1-artisan.1.x86_64` Syft SBOM with `ownership-by-file-overlap`, raw Grype returned `0` matches; after `prepare-sbom`, Grype returned `11,937` matches including `CVE-2024-1086` (High, netfilter `nf_tables` UAF).
- **Totals:**
  - Rocky (`0.2.2-enrollagain`): `32,704` total (`4` Critical, `1,448` High, `23,038` Medium, `8,192` Low, `12` Negligible, `10` Unknown; `31,512` kernel matches; `1,434` unique High/Critical).
  - Upstream (`7.3.11`): `1,219` total (`2` Critical, `95` High, `757` Medium, `363` Low, `0` Negligible, `2` Unknown; `67` kernel matches [0 Critical, 17 High, 45 Medium, 5 Low]; `94` unique High/Critical).
- **High/Critical delta:**
  - **Added (17):** `0` Critical, `17` High, all NVD CPE matches on `linux-kernel` 7.3.11 (`CVE-2016-3699`, `CVE-2017-6264`, `CVE-2018-10902`, `CVE-2018-14625`, `CVE-2019-14899`, `CVE-2020-16119`, `CVE-2020-1749`, `CVE-2021-20194`, `CVE-2021-3864`, `CVE-2022-0400`, `CVE-2022-1247`, `CVE-2022-3636`, `CVE-2023-3640`, `CVE-2023-39179`, `CVE-2023-39180`, `CVE-2023-6535`, `CVE-2023-6610`); `0` userspace High/Critical added.
  - **Removed (1,357):** `1,344` Rocky kernel RPM findings (`336` unique High CVEs across `kernel`, `kernel-core`, `kernel-modules`, `kernel-modules-core`) plus `13` userspace Go `stdlib` findings from `go1.26.3` (`Critical`: `GO-2026-6612`; `High`: `GO-2026-5026`, `GO-2026-5037`, `GO-2026-5972`, `GO-2026-6090`, `GO-2026-6603`, `GO-2026-6605`, `GO-2026-6607`, `GO-2026-6608`, `GO-2026-6610`, `GO-2026-6611`, `GO-2026-6613`, `GO-2026-6617`).
  - **Common (77):** unchanged userspace High/Critical findings.
- **Exceptions:** none added (`security/vulnerability-exceptions-upstream.json` remains empty).

#### B. Benchmarks (WSL QEMU/KVM lab evidence, not a Rocky 10 host gate)

Same VM sizing for both images: `-enable-kvm -cpu host -m 4096 -smp 4`, virtio-blk + virtio-net-pci, 20G ext4 disk, 3 fresh overlay boots per firmware. SELinux was `Enforcing` on all 12 boots.

| Metric | Rocky median | Rocky raw (3 runs) | Upstream median | Upstream raw (3 runs) |
| --- | --- | --- | --- | --- |
| UEFI boot (`systemd-analyze`, s) | 7.313 | 14.997, 6.776, 7.313 | 5.936 | 13.15, 5.799, 5.936 |
| BIOS boot (`systemd-analyze`, s) | 6.469 | 7.094, 6.469, 6.357 | 5.975 | 5.824, 5.975, 6.035 |
| Idle memory used (MiB, 5s post-boot) | 441.08 | 439.96, 454.79, 441.08 | 467.49 | 476.74, 467.49, 464.82 |
| Container start (`alpine:3.22`, ms) | 290.8 | 290.8, 289.14, 292.74 | 273.61 | 286.43, 263.79, 273.61 |
| Disk seq write (`dd` 256 MiB, MiB/s) | 851.19 | 793.45, 851.19, 953.27 | 1009.2 | 1080.11, 976.4, 1009.2 |
| Disk seq read (`dd` 256 MiB, MiB/s) | 3673.87 | 3673.87, 3887.79, 3515.97 | 4679.57 | 4731.94, 4633.5, 4679.57 |
| Network guest->host TCP (128 MiB, Mbps) | 3409.6 | 3409.6, 3374.23, 3421.6 | 3203.27 | 3086.27, 3345.01, 3203.27 |
| Network host->guest TCP (128 MiB, Mbps) | 5446.68 | 6029.04, 5446.68, 5022.73 | 6729.85 | 6908.12, 6729.85, 6396.36 |

#### C. Verification, artifacts and cleanup

- Harness: `make test-kernel-bench` (`tests/kvm/kernel-bench.sh`), `LAB=/var/tmp/artisan-kernel-7.3.11/k7-bench`, `DONE failures=0`, exit 0.
- Disk hashes (disks deleted after run; 0 disk images remain under `k7-bench/`):
  - Rocky: `disk.raw` `fc4d16e147815cfb53941b9f6bda4db2f7c6844a5d071e0bef4da78cb9bc195d`, `disk.qcow2` `83b86f4066522575635f21cc8ad6ff9f90610f1823b20980603187b78ec4fbc7`.
  - Upstream: `disk.raw` `c2faacbef4aa8c79ec46973db49e9e14dfca92c7e86c5a55388c851e8c6cc426`, `disk.qcow2` `accfb5eb74840a904e71fa6ca7c3991ea36381c3ab2f464096fff2d2693c6cf8`.
- Evidence hashes: `results.txt` `5dd379411da7c70e17774dae91c4089fda6662b3fd418cd709dbb5cedca4262c`, `delta.json` `3adf78538696dd86077b3d624a8e2cf8315f6c80783703af9719ab08e8d4e291`, `delta.txt` `af9a3ba75d1c9934f00bf68f5e76f5f4baa005254aa94c0340dcb4d1514c97a0`, `summary.json` `a0e93c0c01942508f3e4ab5c26e3d2c9f1460b809907e454f930f6c810d7d24a`, `summary.txt` `310ec2bf5fba79cb9d2c1d4cd3d3ff0ff3a8a600af5657a1397707db4b50b3eb`.
- Host checks: `make lint` (0 warnings), `go vet ./...`, `go test -race -cover ./...` (`internal/kerneldelta` 94.9%, `cmd/artisan-kernel-delta` 94.4%, `internal/kernelcontract` pass), default Rocky `verify-base` passed.
- Not covered (blocked until real hardware/targets): Rocky 10 bare-metal host gates, GPU, ARM (`aarch64`), and Secure Boot.

#### Review of the 17 High kernel CVEs on `linux-kernel` 7.3.11 (2026-12-31, SAST)

Machine-readable record: `security/kernel-cve-review-upstream.json`. Reviewed against NVD/CVE.org, Red Hat Security Data API, Debian Security Tracker, Ubuntu CVE Tracker, the K1 config (`kernel/configs/x86_64.config`, SHA-256 `5bd9c2e3...`), and the Linux 7.3.11 source tree. At review time no exceptions were added, pending owner approval. After the owner approved them on 2026-12-31, the 15 `not-affected` CVEs were added to `security/vulnerability-exceptions-upstream.json` in commit `27b8b33`; `CVE-2018-14625` and `CVE-2021-3864` were not added (see the rerun below).

All 17 matched 7.3.11 because NVD has unbounded CPE version ranges (16 with `none`, 1 with `> 5.2`). None is confirmed affected on 7.3.11 with the K1 config:

| CVE | Verdict | Fix version / commit | K1 config & 7.3.11 relevance | Exception status |
| --- | --- | --- | --- | --- |
| CVE-2016-3699 | Fixed upstream (stale NVD range) | pre-4.6 (`a4a5ed28`; Lockdown LSM) | `CONFIG_SECURITY_LOCKDOWN_LSM=y`; Secure Boot not tested | added as not-affected exception (27b8b33) |
| CVE-2017-6264 | Not applicable | N/A (NVIDIA Android Tegra) | `gm20b_clk_throt_set_cdev_state` absent from 7.3.11 | added as not-affected exception (27b8b33) |
| CVE-2018-10902 | Fixed upstream (stale NVD range) | 4.18-rc6 (`39675f7a`) | `CONFIG_SND_RAWMIDI=m` built; fixed in 4.18 | added as not-affected exception (27b8b33) |
| CVE-2018-14625 | Fixed upstream (commit unconfirmed) | 4.19/4.20 era (NVD 429, Ubuntu 504) | `CONFIG_VSOCKETS=m`, `CONFIG_VIRTIO_VSOCKETS=m` | not added (confirm commit first) |
| CVE-2019-14899 | Disputed / mitigated | No kernel fix (VPN side channel) | Mitigated by `90-artisan.conf` (`rp_filter = 1`) | added as not-affected (mitigated) exception (27b8b33) |
| CVE-2020-16119 | Fixed upstream + not applicable | 5.x (`d9ea761f`); `net/dccp` removed | `CONFIG_IP_DCCP` absent; `net/dccp` absent in 7.3.11 | added as not-affected exception (27b8b33) |
| CVE-2020-1749 | Fixed upstream (stale NVD range) | 5.6 (`6c8991f4`) | `CONFIG_VXLAN=m`, `CONFIG_GENEVE=m`, `CONFIG_XFRM=y` | added as not-affected exception (27b8b33) |
| CVE-2021-20194 | Not applicable (config-gated) | Requires `HARDENED_USERCOPY` unset | `CONFIG_HARDENED_USERCOPY=y`, `_DEFAULT_ON=y` | added as not-affected exception (27b8b33) |
| CVE-2021-3864 | Unknown / no upstream fix | None merged (RH Moderate) | Core cred/dumpable; mitigated by default `core_pattern` | not added (accepted-risk only / keep open) |
| CVE-2022-0400 | Not applicable + disputed | Disputed non-issue (Debian) | `CONFIG_SMC` absent (`net/smc` not built) | added as not-affected exception (27b8b33) |
| CVE-2022-1247 | Not applicable | N/A (`net/rose` removed in 7.3.11) | `CONFIG_ROSE` absent; `net/rose` absent in 7.3.11 | added as not-affected exception (27b8b33) |
| CVE-2022-3636 | Fixed upstream + not applicable | Pre-release net-next (`17a5f6a7`) | `CONFIG_NET_MEDIATEK_SOC` absent | added as not-affected exception (27b8b33) |
| CVE-2023-3640 | Fixed upstream (stale NVD range) | 6.2+ (CVE-2023-0597 CEA rand) | `CONFIG_RANDOMIZE_BASE=y`; `init_cea_offsets()` in 7.3.11 | added as not-affected exception (27b8b33) |
| CVE-2023-39179 | Fixed upstream + not applicable | 6.5-rc4 (`e202a1e8`) | `# CONFIG_SMB_SERVER is not set` (`ksmbd` not built) | added as not-affected exception (27b8b33) |
| CVE-2023-39180 | Fixed upstream + not applicable | 6.5-rc4 (`e202a1e8`) | `# CONFIG_SMB_SERVER is not set` (`ksmbd` not built) | added as not-affected exception (27b8b33) |
| CVE-2023-6535 | Fixed upstream (stale NVD range) | 6.8-rc1 (`efa56305`, `0849a544`, `9a1abc24`) | `CONFIG_NVME_TCP=m` built; fixed in 6.8 | added as not-affected exception (27b8b33) |
| CVE-2023-6610 | Fixed upstream + not applicable | 6.7+ (`567320c4`) | `CONFIG_CIFS=m`, `# CONFIG_CIFS_DEBUG2 is not set` | added as not-affected exception (27b8b33) |

#### Owner-approved upstream kernel exceptions and vulngate rerun (2026-12-31, SAST)

Owner approved adding the 15 `not-affected` CVEs to `security/vulnerability-exceptions-upstream.json` (dated 2026-12-31, expiring 2027-06-28, scoped to package `linux-kernel` version `7.3.11`, with `requires` on `rp_filter = 1` for `CVE-2019-14899`, `CONFIG_HARDENED_USERCOPY=y` for `CVE-2021-20194`, `CONFIG_SECURITY_LOCKDOWN_LSM=y` for `CVE-2016-3699`, `CONFIG_RANDOMIZE_BASE=y` for `CVE-2023-3640`, `# CONFIG_SMB_SERVER is not set` for `CVE-2023-39179`/`39180`, `# CONFIG_CIFS_DEBUG2 is not set` for `CVE-2023-6610`, and `absent_modules` for `dccp`, `smc`, `rose`, `ksmbd`). `CVE-2018-14625` and `CVE-2021-3864` were **not** added. `security/vulnerability-exceptions.json` (Rocky) is untouched.

- **Same Grype DB:** schema `v6.1.11`, built `2026-12-30 08:20:26 SAST` (`2026-12-30T06:20:26Z`).
- **Before (empty upstream exceptions):** `FAILED: 84 open High or Critical findings` (67 userspace + 17 `linux-kernel`), exit 1.
- **After (15 approved exceptions):** `FAILED: 69 open High or Critical findings` (67 userspace + 2 `linux-kernel` [`CVE-2018-14625`, `CVE-2021-3864`]; 15 `linux-kernel` findings excused, 0 unused exceptions), exit 1.

## K8 - Soak, hardware validation and promotion decision

Status: **K8a Passed on rerun** (first soak failed on rpm-ostree-countme; rerun after the upstream-only fix passed), **K8b Blocked** (hardware), **K8c owner decision** (nothing promoted). Nothing pushed, merged, tagged, published or promoted, and no MR opened.

Owner approved the K8 criteria on 2026-12-31 at 07:37 SAST (Africa/Johannesburg, UTC+2): K8a `make test-kernel-soak` with a 1-hour soak, K8b record hardware gates as blocked, K8c promotion stays with the owner. Decision memo and MR description draft: `docs/tracking/artisan-kernel-k8-decision.md`. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

### K8a - 1-hour three-node Hive soak

- Harness: `make test-kernel-soak` (`tests/kvm/kernel-soak.sh`) reuses `tests/kvm/cluster/grow.sh` with `KEEP_GUESTS=1`; contract tests in `internal/kernelcontract/k8_test.go`. Continuous `podman run --rm alpine:3.22` churn on `gr-worker-1`; samples every 300 s of etcd voters, Hive Ready on the control-plane nodes, SELinux, AVC denials, kernel oops/WARN, taint, failed units, memory, podraft RSS and open FDs. Disk images deleted at the end; logs and hashes kept.
- Image: `localhost/artisan/os-upstream@sha256:5c1489f0da4187dafad900a36291aca5d19ac65bb5bd941e1e44367992e0aa40`. `LAB=/var/tmp/artisan-kernel-7.3.11/k8-soak`.
- An earlier launch at 07:45 SAST was killed when the WSL distro stopped during disk installation, before the timed soak. Relaunched from scratch at 07:52 SAST.
- Bring-up 07:52-08:02 SAST: grow.sh exit 0, 68 PASS, 0 FAIL. Timed soak 08:03:12-09:03:24 SAST (3,613 s).
- Result: **`DONE failures=5 churn_ok=229 churn_fail=0`**, exit 2. **Failed.**
- The 5 failures are one failed unit on `gr-cp-2`: `rpm-ostree-countme.service` failed at 08:44:58 SAST (`rpm-ostree countme` got HTTP 404 from `mirrors.rockylinux.org`), seen at t=2814, 3126, 3438 and 3613 s and at the final check.
- Passed: bring-up, etcd three voters at all 13 samples, control-plane Ready, SELinux enforcing, 0 AVC, 0 kernel oops/WARN, taint 0, churn 229/0, kernel `7.3.11-artisan.1.x86_64` on all nodes, memory/FD trend stable by the harness rule.
- Trend first -> last (slope per hour): memory MiB gr-cp-1 553 -> 530 (+11.02/h), gr-cp-2 492 -> 541 (+28.83/h), gr-cp-3 503 -> 512 (+15.82/h), gr-worker-1 533 -> 505 (-5.36/h). podraft RSS KiB gr-cp-1 45976 -> 48088 (+1392/h), gr-cp-2 46172 -> 48532 (+1031/h), gr-cp-3 48716 -> 51400 (+2572/h), gr-worker-1 51328 -> 55592 (+2350/h); RSS rose early and then levelled off. Open FDs gr-cp-1 425 -> 425, gr-cp-2 427 -> 427, gr-cp-3 427 -> 427, gr-worker-1 505 -> 507.
- Gap: `etcdctl endpoint health` was not sampled during the soak (only voter membership); grow.sh checked endpoint health at bring-up.
- Base disk SHA-256 `77e2f7ce5db48799824b233d3fcc1e696928f423bec0224dad28c9464c9a7bba`; `results.txt` `01b71429ce5d8dfd262f3e50cbaafe5e9a41a7716dfeaaf42bb15c7146794e2b`; `samples.csv` `9eabde1838987d0554ff83c07e4b731cccb0a8fea62414fd1ef1d82cc16ea91e`. 0 disk images remain.

- Host checks (2026-12-31): `make lint` passed, `go vet ./...` passed, `go test -race -cover ./...` passed (`internal/kernelcontract` ok; new code is shell and contract tests), default Rocky `verify-base` passed (`localhost/artisan/rocky-bootc@sha256:07763d627c731043345e57975e6c0a1debcd2190dd679f2a3320917f2bd620c6`, signature not verified because `BASE_SIGNING_KEY` is unset). Plain `make verify-base` stops because `manifests/base.env` leaves `BASE_IMAGE` unpinned by design.

### K8a rerun after the rpm-ostree countme fix (2026-12-31, SAST)

Owner approved at 09:32 SAST: fix the rpm-ostree countme config in the image and rerun the 1-hour soak. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

- Root cause: `/etc/dnf/vars/rltype` is present in the upstream and default Rocky images, owned by `rocky-repos-10.3-1.1.el10`, 1 byte (newline), matching the RPM digest. rpm-ostree 2026.3 countme (`rust/src/countme/repo.rs`) replaces only `$releasever` and `$basearch` and never reads `/etc/dnf/vars`, so `$rltype` stayed literal and the Rocky metalink returned 404.
- Fix (upstream only): `image/base/Containerfile.upstream` removes `$rltype` from the Rocky repo files in the composed rootfs. Timer not masked. Default Rocky path unchanged.
- Check: `scripts/check-countme-metalink.sh`; contract tests `internal/kernelcontract/k8_countme_test.go`. Before the fix all four images (upstream OS/base, Rocky OS/base) reported UNRESOLVED for extras, baseos, appstream.
- New upstream base `localhost/artisan/rocky-bootc-upstream@sha256:03573f2d96bc1969d299c73c58fee3ae9a1c5ed347175f97e65822f5b6656385`; new OS image `localhost/artisan/os-upstream@sha256:3576a6d494bb5234004976fd948eab4e3771f82a5216dc4f59c2277a4aa81c55`. Countme check passed on both.
- Booted UEFI guest on the new image: `rpm-ostree-countme.service` exit 0, requests to `...repo=extras-10.3&countme=1`, `BaseOS-10.3`, `AppStream-10.3`, `Successful requests: 3/3`. Boot test `DONE failures=0`.
- Soak rerun (`artisan-k8-soak2.service`, `LAB=/var/tmp/artisan-kernel-7.3.11/k8-soak2`), timed soak 10:48:43-11:48:50 SAST: **`DONE failures=0 churn_ok=230 churn_fail=0`, exit 0. Passed.** etcd voters, etcd endpoint health and Ready on all four nodes including the worker were checked at all 13 samples with no failure; SELinux enforcing, 0 AVC, 0 oops/WARN, taint 0, 0 failed units.
- Trend first -> last (slope per hour): memory MiB gr-cp-1 537 -> 528 (+6.69/h), gr-cp-2 507 -> 518 (+20.37/h), gr-cp-3 485 -> 515 (+27.87/h), gr-worker-1 514 -> 508 (+7.51/h). podraft RSS KiB gr-cp-1 45884 -> 47356 (+598/h), gr-cp-2 48572 -> 49316 (+623/h), gr-cp-3 46328 -> 46092 (-144/h), gr-worker-1 53380 -> 55584 (+909/h). Open FDs gr-cp-1 424 -> 424, gr-cp-2 430 -> 430, gr-cp-3 423 -> 423, gr-worker-1 501 -> 509.
- Shared-fix recommendation, needs owner approval: apply the same removal to the Rocky base or shared OS Containerfile. Not done; default Rocky images still have the defect. Superseded: the owner approved the same fix for the Rocky base at 11:57 SAST; see the shared-scope section below.
- 0 disk images remain under `k8-soak2/`.

### Default Rocky countme fix, owner-approved shared scope (2026-12-31, SAST)

Owner approved at 11:57 SAST: "Yes, same fix in the Rocky base". This supersedes the "upstream only" scope and the shared-fix recommendation above. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

- Change: the edit is factored into one shared script, `image/base/fix-countme-rltype.sh`. Both `image/base/Containerfile` (default Rocky) and `image/base/Containerfile.upstream` copy and run it on the composed rootfs. It removes `$rltype` from `/etc/yum.repos.d/*.repo`, then applies rpm-ostree's countme substitution and fails the build if any `$` variable is still unresolved or no countme repo exists. The timer is not masked. Kernel path, signing, release tags and registry are untouched.
- Guard: the build-time check above fails a later `rocky-repos` update that brings back `$rltype` or adds another variable, unless the script still resolves it. `internal/kernelcontract/k8_countme_test.go` checks that both Containerfiles run the shared script and do not touch the timer, tests the script (drops `$rltype`, fails on a leftover `$stream`, fails without repo files), and `TestDefaultRockyImagesResolveCountme` runs `scripts/check-countme-metalink.sh` on the images named by `ARTISAN_ROCKY_BASE_IMAGE` and `ARTISAN_ROCKY_OS_IMAGE`. With those set to the new images it passed; with the previous Rocky base `sha256:07763d62...` it failed, as expected.
- New default Rocky base: `localhost/artisan/rocky-bootc@sha256:6adbcd3d7926237d3ecabb1a9b8e0adf6cc8157147a970e3cfebecb61fdcdae1` (tag `10.3-e11e2221dc0f`), `verify-base` passed, countme check passed (extras, baseos, appstream `...-10.3&countme=1`).
- New default Rocky OS image: `host18.example.internal/artisan/os@sha256:6b7d346c3979d66765e27685b8e5745dd0a2c26f73fced902bae933ce8cdf64f`, local tag `0.2.0-candidate`, built with `PUSH=0`, countme check passed. Built from the three Artisan RPMs of the earlier upstream countme build (the RPM sources did not change). The build warned that `security/keys` has no release key. The previous `0.2.0-candidate` `sha256:23839344...` is still in local storage, untagged.
- `rpm -qV rocky-repos` on the new base and OS image shows size and checksum changes on the five repo files, as expected.
- Boot of the new default OS image (lab script under `/var/tmp/artisan-rocky-countme`, because `tests/kvm/kernel-boot.sh` refuses the Rocky flavor): UEFI and BIOS guests booted kernel `6.12.0-264.29.1.el10_3.x86_64`, SELinux Enforcing, 0 AVC denials, booted digest matched, countme timer enabled, no oops/BUG/WARNING in dmesg. `systemctl start rpm-ostree-countme.service` exited 0 with result success on both; journal requests to `repo=BaseOS-10.3&countme=1`, `AppStream-10.3` and `extras-10.3`, `Successful requests: 3/3`, no `$rltype`; 0 failed units. **`DONE failures=0`.** Kernel taint was 65536 (bit 16) on both guests; it was recorded, not checked.
- The upstream image was not rebuilt after the script was factored out; the existing upstream OS image `sha256:3576a6d4...` still passes the countme check.
- Host checks: `make lint`, `go vet ./...` and `go test -race -cover ./...` passed; `verify-base` passed on the new and previous default Rocky bases (signature not verified, `BASE_SIGNING_KEY` unset). 0 lab disk images remain.

### Rocky guest taint 65536 and upstream rebuild with the shared script (2026-12-31, SAST)

Owner asked at 13:00 SAST: "track down the taint and rebuild the upstream with the shared script". **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

**Taint 65536 on the default Rocky guests**

- Comparison, UEFI guests booted from installed disks (evidence under `/var/tmp/ape34/taint/`):

| Guest | Image | Kernel | `/proc/sys/kernel/tainted` | Kernel log |
| --- | --- | --- | --- | --- |
| Previous default Rocky OS | `host18.example.internal/artisan/os@sha256:773fbe22ddb070c250387f4a030c0e885721a36662e45d297cc95b265d422522` | `6.12.0-264.29.1.el10_3.x86_64` (`kernel-core`) | 65536 | `TECH PREVIEW: fs-verity on ext4 may not be fully supported.` |
| New default Rocky OS | `host18.example.internal/artisan/os@sha256:6b7d346c3979d66765e27685b8e5745dd0a2c26f73fced902bae933ce8cdf64f` | `6.12.0-264.29.1.el10_3.x86_64` (`kernel-core`) | 65536 | `TECH PREVIEW: fs-verity on ext4 may not be fully supported.` |
| Upstream 7.3.11 OS | `localhost/artisan/os-upstream@sha256:3576a6d494bb5234004976fd948eab4e3771f82a5216dc4f59c2277a4aa81c55` | `7.3.11-artisan.1.x86_64` (`artisan-kernel-core`) | 0 | no matching line |

  No loaded module had a `/sys/module/*/taint` value on any of the three guests. Both Rocky guests booted the same ostree kernel deployment (`49b41f77...`).
- Cause: bit 16 is `TAINT_AUX` (upstream `include/linux/panic.h`; `Documentation/admin-guide/tainted-kernels.rst`: "16 _/X 65536 auxiliary taint, defined for and used by distros"). In the Rocky kernel source RPM `kernel-6.12.0-264.29.1.el10_3.src.rpm`, `kernel/rh_messages.c` `mark_tech_preview()` calls `add_taint(TAINT_AUX, LOCKDEP_STILL_OK)` and prints `TECH PREVIEW: %s may not be fully supported.`. `fs/ext4/super.c` calls `mark_tech_preview("fs-verity on ext4", NULL)` when the mounted ext4 has the verity feature, under `CONFIG_RHEL_DIFFERENCES` (set in `kernel-x86_64-rhel.config`). The install logs of both Rocky guests and of the earlier Rocky boot show `mkfs.ext4 ... -L root -O verity`, so the root filesystem carries that feature. The call passes `NULL` as the module, which matches the empty per-module taint.
- Conclusion: an expected Rocky/RHEL Tech Preview flag that predates the countme fix. The previous default Rocky image shows the same value and the same log line. No fix proposed; nothing changed.

**Upstream rebuild with the shared script**

- Built from `32423f0` with `KERNEL_RPMS_DIR=/var/tmp/artisan-kernel-7.3.11/out/kernel-rpms`, `PUSH=0`, and the three Artisan RPMs of the earlier upstream countme build (same SHA-256 values). Kernel and RPMs unchanged, so no soak was rerun.
- New upstream base: `localhost/artisan/rocky-bootc-upstream@sha256:0132d8db3cf054181af075a55a4f5f934992e1d514210ab60373342929fa0a8e`. The build log shows `fix-countme-rltype: ok` for extras, baseos and appstream. `verify-base` passed; countme check passed.
- New upstream OS image: `localhost/artisan/os-upstream@sha256:436395aa51bf5c1c067d8361c5c8e16802c7d7b09ce9f5facb7fe1380effbeed` (`0.2.0-upstream-k7.3.11-candidate`), countme check passed. The previous `sha256:3576a6d4...` is still in local storage, untagged.
- `tests/kvm/kernel-boot.sh` (UEFI and BIOS): exit 0, 34 PASS, `DONE failures=0`; kernel taint check passed on both.
- Countme in guests booted from fresh overlays of that install: UEFI and BIOS, kernel `7.3.11-artisan.1.x86_64`, SELinux Enforcing, taint 0, booted digest matched, timer enabled. `systemctl start rpm-ostree-countme.service` exit 0, result success, `Successful requests: 3/3`, no `rltype` in the journal, 0 failed units, 0 AVC.
- First countme attempt reused the overlays that `kernel-boot.sh` had already booted; the UEFI guest stalled in the initrd (`clocksource: Watchdog ... timed out`) and never became reachable over SSH. It was stopped and repeated from fresh overlays, which booted normally. Investigated later; see "UEFI boot stall on a reused overlay".
- Host checks: `make lint`, `go vet ./...` and `go test -race -cover ./...` passed; `verify-base` passed on the new default Rocky base and the new upstream base (signature not verified, `BASE_SIGNING_KEY` unset). 0 lab disk images remain.

#### UEFI boot stall on a reused overlay (investigated 2026-12-31, SAST)

Owner asked at 15:00 SAST: "Investigate the stale, if everything is ok then push to Gitlab and raise PR once pipeline passes merge to main to release a version for use". **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

**The stall**

- At about 13:10 SAST the upstream OS image `localhost/artisan/os-upstream@sha256:436395aa51bf5c1c067d8361c5c8e16802c7d7b09ce9f5facb7fe1380effbeed` was booted UEFI from the overlay that `tests/kvm/kernel-boot.sh` had already booted once (fresh OVMF vars). The serial console (`/var/tmp/ape34/uboot/countme-uefi.console`) stops in the initrd, right after `dracut-pre-pivot.service` finished:
  - `[    9.996446] clocksource: Watchdog remote CPU 2 read timed out`
  - `[  572.606605] clocksource: Watchdog kvm-clock read timed out. Readout sequence took: 237565ns`
- QEMU started at 13:09:57 SAST; the console was last written at 13:19:34 SAST, which matches guest time 572.6 s. The guest never reached SSH login. The unit running the check was stopped at 13:23:23 SAST. The same image booted from fresh overlays at 13:23 SAST reached SSH on UEFI and BIOS.
- The host journal shows `mini_init (203): drop_caches: 1` at 13:19:24 and 13:20:22 SAST. The same message also appears at other times of the day, so this is a coincidence in time, not a proven cause.

**What the two messages mean (upstream `kernel/time/clocksource.c`)**

- `Watchdog remote CPU %u read timed out` is `pr_info_once`: the remote CPU did not answer the inter-CPU skew check in time. It does not mark the clocksource unstable.
- `Watchdog %s read timed out. Readout sequence took` is printed when every retry of the watchdog readout took longer than `WATCHDOG_READOUT_MAX_NS` (50 µs); 237565 ns is above that. The result is a skipped watchdog check, not a panic.
- Both messages report that a vCPU was not scheduled promptly, which fits a guest whose vCPUs were starved or paused by the host. Neither message by itself stops the boot.

**Clocksource configuration**

- Upstream 7.3.11 config: `CONFIG_CLOCKSOURCE_WATCHDOG=y`, `CONFIG_KVM_GUEST=y`, `CONFIG_PARAVIRT_CLOCK=y`. Rocky 6.12 also has `CONFIG_CLOCKSOURCE_WATCHDOG=y`, `CONFIG_KVM_GUEST=y`, `CONFIG_PARAVIRT_CLOCK=y`.
- All guests used clocksource `kvm-clock`. No `tsc=reliable` on the kernel command line of any guest.

**Reproduction** (`/var/tmp/ape35/`, each run: fresh overlay, stop QEMU with SIGTERM as `kernel-boot.sh` does, boot the same overlay again)

| Image | Host | UEFI fresh | UEFI reused | BIOS fresh | BIOS reused | SSH time | `remote CPU` lines | `kvm-clock read timed out` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Upstream 7.3.11 `sha256:436395aa...` | idle (load about 1) | 5/5 | 5/5 | 5/5 | 5/5 | 8-17 s | 6 of 20 boots | 0 |
| Upstream 7.3.11 `sha256:436395aa...` | 32 busy loops (load 32-36) | 3/3 | 3/3 | 3/3 | 3/3 | 42-58 s | 12 of 12 boots | 0 |
| Rocky 6.12 `sha256:6b7d346c...` | idle | 5/5 | 5/5 | 5/5 | 5/5 | about 16 s | 0 | 0 |
| Rocky 6.12 `sha256:6b7d346c...` | 32 busy loops (load 34-36) | 3/3 | 3/3 | 3/3 | 3/3 | 50-75 s | 0 | 0 |

- The first UEFI boot of the same upstream image by `kernel-boot.sh` at 13:09 SAST also printed `clocksource: Watchdog remote CPU 1 read timed out` (at 11.6 s, after the login prompt) and passed every check. So that message appears on successful boots and is not a stall marker.
- Upstream 7.3.11: 32 of 32 boots reached SSH, including 16 reused-overlay boots. Rocky 6.12: 32 of 32 reached SSH. Under host load every upstream boot printed the remote-CPU message and still reached SSH.
- Rocky guests printed no watchdog lines; under load, Rocky console output included `hrtimer: interrupt took ... ns`, another sign of delayed vCPU scheduling. Rocky guests show taint 65536 (Tech Preview flag, see above); upstream guests show taint 0.

**Conclusion**

- The stall did not reproduce in 32 upstream boots that covered fresh and reused overlays, UEFI and BIOS, idle and loaded hosts. Reused overlays and UEFI vars state are not sufficient to cause it: 16 reused-overlay upstream boots, 8 of them UEFI, reached SSH.
- The `remote CPU` message is harmless noise on this lab host. The one stall also had a `kvm-clock` readout timeout of 237565 ns, which did not recur.
- No evidence of a defect in the upstream kernel or image. The exact trigger of the single stall is not proven; the evidence points to a one-off host scheduling or pause event in the WSL QEMU/KVM lab. Treat it as a lab artefact unless it recurs. If it recurs, capture the host load, `drop_caches` and QEMU state at that moment.
- Lab disks from the reproduction were deleted.

### K8b - Hardware gates

Blocked: Rocky 10 bare metal, GPU, ARM `aarch64`, and UEFI Secure Boot. None is available in the WSL QEMU/KVM lab.

### K8c - Promotion decision

The promotion decision stays with the owner. Nothing was promoted; the default Rocky kernel path is unchanged.

### Earlier K8 status (before owner-approved criteria)

Status: **Blocked**, not implemented. Nothing pushed, merged, tagged, published, or promoted.

Checked on 2026-12-31 (Africa/Johannesburg, UTC+2) on branch `feat/artisan-kernel-7.3.11` at `f5a53a4`.

- This tracker names K8 only as "Soak, hardware validation and promotion decision" (depends on K6 and K7). It does not define soak duration, workload profile, hardware validation targets, or promotion/decision criteria.
- ADR 0008 says to track each gate from K0 to K8 in this tracker and requires a separate, explicit owner decision before adopting the upstream kernel, but defines no K8 acceptance criteria.
- The podman-hive checkout was checked read-only and has no K8 criteria.
- Hardware gates (real Rocky 10 bare-metal host, GPU, ARM `aarch64`, UEFI Secure Boot) cannot be satisfied in WSL QEMU/KVM.
- Requirement to unblock: owner approval of K8 acceptance criteria (or split into a WSL soak + review-prep slice vs. real-hardware validation slice) and access to the target hardware for hardware gates.
