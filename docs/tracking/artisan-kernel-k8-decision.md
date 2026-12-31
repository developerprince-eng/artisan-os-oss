# Artisan OS Linux 7.3.11 kernel: K8 decision memo and MR description draft

Date: 2026-12-31 (Africa/Johannesburg, SAST, UTC+2). Branch `feat/artisan-kernel-7.3.11`. Local only: nothing pushed, no MR opened, nothing merged, tagged, published or promoted.

**WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

## Summary

- K0-K7 are implemented and validated in the WSL QEMU/KVM lab (K0 keeps its recorded baseline caveats; K4's gate failed on open findings).
- The 15 owner-approved `not-affected` upstream kernel CVEs are exceptions in `security/vulnerability-exceptions-upstream.json`. The upstream vulnerability gate still **FAILS**: 69 open High or Critical findings (67 userspace + 2 `linux-kernel`).
- **K8a first soak: FAILED.** The 1-hour three-node Hive soak ended `DONE failures=5`. All failures are one failed systemd unit on `gr-cp-2`: `rpm-ostree-countme.service` (weekly Rocky mirror "count me" reporting) failed at 08:44:58 SAST because `mirrors.rockylinux.org` returned HTTP 404, and it stayed failed. Every other soak criterion passed.
- **K8a rerun (after the owner-approved countme fix, new image `sha256:3576a6d4...`): PASSED.** `DONE failures=0 churn_ok=230 churn_fail=0`, with etcd endpoint health and worker Ready sampled. See the rerun section.
- **K8b:** Rocky 10 bare metal, GPU, `aarch64` and UEFI Secure Boot are **blocked** (no such hardware or target available in the WSL lab).
- **K8c:** the promotion decision stays with the owner. Nothing was promoted.

## K0-K8 evidence

| Slice | Result | Evidence |
| --- | --- | --- |
| K0 Inventory, baseline and ADR | Inventory done; combined regression and restorable baseline caveats recorded | tracker K0 sections |
| K1 Verified upstream source and build config | Passed | `manifests/kernel.env` pins |
| K2 Kernel RPM packaging | Passed: four binary RPMs, SRPM, repodata, provenance (unsigned, dev only) | tracker K2 |
| K3 Experimental bootc image integration | Passed | tracker K3 |
| K4 Security, provenance and CI isolation | Partial: gate FAILED on open High/Critical findings | tracker K4 |
| K5 Single-VM installation and boot | Passed: UEFI and BIOS boots; BIOS boot theme fixed afterwards | tracker K5 |
| K6 Three-node Hive lifecycle and failure tests | Passed, criteria 1-10 including rollout, negative signature tests and rollback, with lab registry and lab-only key (`c4cbb6c`) | tracker K6 retest |
| K7 Benchmarks and vulnerability delta | Passed against owner-approved criteria (`f06230c`); 17-CVE review (`f5a53a4`); 15 exceptions (`27b8b33`) | tracker K7 |
| K8a 1-hour soak | First run **failed**: `DONE failures=5` (one failed unit on `gr-cp-2`); rerun after the countme fix **passed**: `DONE failures=0` | this memo, K8a sections |
| K8b Hardware gates | Blocked | K8b section |
| K8c Promotion decision | Owner decision; nothing promoted | K8c section |

Candidate image for K6-K8 and the first K8a soak: `localhost/artisan/os-upstream@sha256:5c1489f0da4187dafad900a36291aca5d19ac65bb5bd941e1e44367992e0aa40` (`0.2.0-upstream-k7.3.11-candidate`, kernel `7.3.11-artisan.1.x86_64`).
Rocky baseline for K7: `host18.example.internal/artisan/os@sha256:773fbe22ddb070c250387f4a030c0e885721a36662e45d297cc95b265d422522` (`0.2.2-enrollagain`, kernel `6.12.0-264.29.1.el10_3.x86_64`).

## Vulnerability delta, CVE review and exceptions

Grype DB: schema `v6.1.11`, built `2026-12-30 08:20:26 SAST`, checksum `sha256:6e65f39f5f7d065759e0740004276fe2db30208feae749baeb7a422c10e191df`.

- Totals: Rocky 32,704 findings (4 Critical, 1,448 High; 1,434 unique High/Critical). Upstream 1,219 findings (2 Critical, 95 High; 94 unique High/Critical).
- High/Critical delta: 17 added (all High, all NVD CPE matches on `linux-kernel` 7.3.11, 0 userspace), 1,357 removed (1,344 Rocky kernel RPM findings = 336 unique High CVEs x 4 RPMs, plus 13 Go `stdlib` `go1.26.3` findings including Critical `GO-2026-6612`), 77 common.
- Kernel CVE matching fix (upstream flavor only): a synthetic `6.6.1-artisan.1.x86_64` SBOM went from 0 raw matches to 11,937 matches including `CVE-2024-1086`.
- Review of the 17 added kernel CVEs (`security/kernel-cve-review-upstream.json`): all matched because of unbounded NVD CPE ranges; none confirmed affected on 7.3.11 with the K1 config. 15 were `not-affected` candidates; `CVE-2018-14625` needs its fix commit confirmed; `CVE-2021-3864` has no upstream fix (accepted-risk only, or keep open).

Owner approved on 2026-12-31 adding exactly these 15 as `not-affected` exceptions, scoped to `packages: ["linux-kernel"]`, `version: "7.3.11"`, `added: 2026-12-31`, `expires: 2027-06-28`, `approved_by: developeprince (owner, 2026-12-31)`, each with reason, evidence URL and fix commit where one exists:

`CVE-2016-3699`, `CVE-2017-6264`, `CVE-2018-10902`, `CVE-2019-14899`, `CVE-2020-16119`, `CVE-2020-1749`, `CVE-2021-20194`, `CVE-2022-0400`, `CVE-2022-1247`, `CVE-2022-3636`, `CVE-2023-3640`, `CVE-2023-39179`, `CVE-2023-39180`, `CVE-2023-6535`, `CVE-2023-6610`.

Conditions: `rp_filter = 1` for `CVE-2019-14899`; `CONFIG_HARDENED_USERCOPY=y` for `CVE-2021-20194`; `CONFIG_SECURITY_LOCKDOWN_LSM=y` for `CVE-2016-3699`; `CONFIG_RANDOMIZE_BASE=y` for `CVE-2023-3640`; `# CONFIG_SMB_SERVER is not set` for `CVE-2023-39179`/`CVE-2023-39180`; `# CONFIG_CIFS_DEBUG2 is not set` for `CVE-2023-6610`; `absent_modules` for `dccp`, `smc`, `rose`, `ksmbd`. `CVE-2018-14625` and `CVE-2021-3864` were not added. The Rocky exceptions file `security/vulnerability-exceptions.json` is untouched.

Vulngate rerun with the same Grype DB:

- Before (no upstream exceptions): `FAILED: 84 open High or Critical findings` (67 userspace + 17 `linux-kernel`), exit 1.
- After (15 exceptions): `FAILED: 69 open High or Critical findings` (67 userspace + 2 `linux-kernel`: `CVE-2018-14625`, `CVE-2021-3864`; 15 excused, 0 unused exceptions), exit 1.

## Benchmarks (K7, medians of 3 runs, same VM sizing, SELinux enforcing)

| Metric | Rocky | Upstream 7.3.11 |
| --- | --- | --- |
| UEFI boot (s) | 7.313 | 5.936 |
| BIOS boot (s) | 6.469 | 5.975 |
| Idle memory used (MiB) | 441.08 | 467.49 |
| Container start, alpine:3.22 (ms) | 290.8 | 273.61 |
| Disk seq write, 256 MiB (MiB/s) | 851.19 | 1009.2 |
| Disk seq read, 256 MiB (MiB/s) | 3673.87 | 4679.57 |
| Network guest to host TCP, 128 MiB (Mbps) | 3409.6 | 3203.27 |
| Network host to guest TCP, 128 MiB (Mbps) | 5446.68 | 6729.85 |

Upstream booted faster, used about 26 MiB more idle memory, and was faster on disk and host-to-guest TCP, slower on guest-to-host TCP.

## K8a: 1-hour three-node Hive soak

Owner-approved criteria (2026-12-31 07:37 SAST): 3-node Hive cluster on the upstream image for 1 hour, continuous container workload churn, periodic etcd quorum, health and Ready checks; pass when SELinux is enforcing with 0 AVC denials, 0 kernel oops/WARN/taint, 0 failed units, and memory/FD use is stable with no monotonic leak.

Harness: `make test-kernel-soak` (`tests/kvm/kernel-soak.sh`), which runs `tests/kvm/cluster/grow.sh` with `KEEP_GUESTS=1`, then soaks for `SOAK_SECONDS=3600`, churning `podman run --rm docker.io/library/alpine:3.22` on `gr-worker-1` about every 15 s, and sampling every 300 s. Contract tests: `internal/kernelcontract/k8_test.go`. `LAB=/var/tmp/artisan-kernel-7.3.11/k8-soak`.

Timeline: cluster bring-up 07:52-08:02 SAST (grow.sh exit 0, 68 PASS, 0 FAIL); timed soak 08:03:12-09:03:24 SAST (3,613 s); finished 09:03:30 SAST.

An earlier launch at 07:45 SAST through a systemd unit was killed when the WSL distro stopped during disk installation, before the timed soak began. It was relaunched from scratch at 07:52 SAST as a background job, and that run completed.

Result: **`DONE failures=5 churn_ok=229 churn_fail=0`**, exit 2.

| Criterion | Result |
| --- | --- |
| Cluster bring-up (grow.sh) | Passed: exit 0, 68 PASS, 0 FAIL |
| etcd three voters at every sample (13 samples) | Passed |
| Control-plane nodes Ready and schedulable at every sample | Passed (no Ready failure recorded) |
| SELinux enforcing, 0 AVC denials, all nodes, all samples and final check | Passed |
| 0 kernel oops/WARN/BUG/Call Trace, 0 taint, all nodes | Passed |
| 0 failed systemd units | **Failed**: `gr-cp-2` had 1 failed unit at t=2814, 3126, 3438 and 3613 s and at the final check |
| Container churn | Passed: 229 successful runs, 0 failures |
| Memory and FD trend, no monotonic leak | Passed by the harness rule (see trend) |
| Kernel release `7.3.11-artisan.1.x86_64` after soak | Passed on all four nodes |

Failed unit: on `gr-cp-2`, `rpm-ostree-countme.service` (Weekly rpm-ostree Count Me reporting) failed at 08:44:58 SAST (06:44:58 UTC) with exit status 1: `rpm-ostree countme` got HTTP 404 from `https://mirrors.rockylinux.org/metalink?...&countme=1` for BaseOS, AppStream and extras, then "No request successful". It is a Rocky mirror reporting job, not a kernel or Hive service, but the approved criterion is 0 failed units, so the soak is recorded as failed. It was not reset or masked.

Gap: the harness sampled etcd membership (voters) and Hive Ready, but did not run `etcdctl endpoint health` during the soak. etcd endpoint health was checked by grow.sh at bring-up (members 1-3 healthy). Worker Ready was not sampled during the soak.

### Trend (13 samples per node, t=0 to t=3613 s; slope is least-squares per hour)

| Node | Memory used MiB first -> last (delta) | Memory slope MiB/h | podraft RSS KiB first -> last (delta) | RSS slope KiB/h | Open FDs first -> last (delta) | FD slope per h |
| --- | --- | --- | --- | --- | --- | --- |
| gr-cp-1 | 553 -> 530 (-23) | +11.02 | 45976 -> 48088 (+2112) | +1392.17 | 425 -> 425 (+0) | +0.00 |
| gr-cp-2 | 492 -> 541 (+49) | +28.83 | 46172 -> 48532 (+2360) | +1030.79 | 427 -> 427 (+0) | -4.18 |
| gr-cp-3 | 503 -> 512 (+9) | +15.82 | 48716 -> 51400 (+2684) | +2572.25 | 427 -> 427 (+0) | -0.89 |
| gr-worker-1 | 533 -> 505 (-28) | -5.36 | 51328 -> 55592 (+4264) | +2350.30 | 505 -> 507 (+2) | +7.12 |

Memory moved within about 50 MiB per node with no monotonic rise. Open FDs were flat. podraft-daemon RSS rose by 2-4 MiB per node, mostly in the first 5-15 minutes, then levelled off (for example worker 51328 -> 55568 KiB by t=626 s, then 55592 KiB from t=1563 s to the end). The harness leak rule covers memory and FDs, not RSS; the RSS rise is reported here for the owner.

### Artifacts

Disk images deleted by the cleanup; 0 disk images remain under `k8-soak/`. Installed base disk SHA-256 `77e2f7ce5db48799824b233d3fcc1e696928f423bec0224dad28c9464c9a7bba`.

- `results.txt` `01b71429ce5d8dfd262f3e50cbaafe5e9a41a7716dfeaaf42bb15c7146794e2b`
- `samples.csv` `9eabde1838987d0554ff83c07e4b731cccb0a8fea62414fd1ef1d82cc16ea91e`
- `trend.txt` `28237f3ebea0fc91773822f8e0d3212b1adc61710279a2828a3eb6e270306980`
- `trend.json` `050b05072a1ac5d9298ddcc329dfe95f2ddea8795d0476b263d4d6e071786388`
- `base.sha256` `fa6fa8343ba98b5c92b19bea83ac9853562d7cc9a79ceedc1353087e4346f7ef`
- `grow/results.txt` and `grow.log` `3369cf599f8999c5604291e5faec8a3528b7dd2a434bbdca55b472cdbc6cf859`

## Open findings

- Vulnerability gate: 69 open High or Critical findings on the upstream image (67 userspace, 2 `linux-kernel`: `CVE-2018-14625`, `CVE-2021-3864`).
- First K8a soak failed on the `rpm-ostree-countme.service` failure on `gr-cp-2`; the rerun on the fixed image passed.
- The default Rocky images carried the same countme defect. The owner approved the same fix for the Rocky base at 11:57 SAST; see the shared-scope section.


## K8a rerun after the rpm-ostree countme fix (2026-12-31, SAST)

Owner approved at 09:32 SAST: "Fix the rpm-ostree countme config in the image and rerun the 1-hour soak". **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

### Root cause

- The failed requests in the first soak were `https://mirrors.rockylinux.org/metalink?arch=x86_64&repo=BaseOS-10.3$rltype&countme=1` (and AppStream, extras): `$releasever` was replaced by `10.3`, but `$rltype` stayed literal.
- `/etc/dnf/vars/rltype` is **not missing**. It exists in the upstream OS image `sha256:5c1489f0...`, the upstream base `sha256:2a9d47ad...`, the default Rocky OS image `sha256:773fbe22...` and the Rocky base `sha256:07763d62...`. In all four it is owned by `rocky-repos-10.3-1.1.el10`, is 1 byte (a single newline), and its SHA-256 `01ba4719c80b6fe911b091a7c05124b64eeece964e09c058ef8f9805daca546b` matches the RPM's recorded digest, so it is the file Rocky ships. An empty value means the stable release type.
- The repo files and `/etc/dnf/vars/rltype` come from `rocky-repos`, which both `image/base/artisan-base.yaml` and `image/base/artisan-base-upstream.yaml` install. Nothing in the repository's rootfs or manifests writes `/etc/dnf/vars` or the repo files.
- What keeps `$rltype` literal is rpm-ostree's own countme implementation. In rpm-ostree 2026.3 (`rust/src/countme/repo.rs`), `Repo::metalink()` replaces only `$releasever` (with `VERSION_ID` from os-release) and `$basearch`. It never reads `/etc/dnf/vars`, so any other dnf variable stays as written. Upstream issue coreos/rpm-ostree#3241 records the same class of problem for `$stream`.
- `scripts/check-countme-metalink.sh` applies the same substitution to an image's repo files. Before the fix it reported `UNRESOLVED` for extras, baseos and appstream (`...repo=BaseOS-10.3$rltype&countme=1`) on all four images above, exit 1. So the default Rocky images carry the same defect.


### Fix and scope

- Change: `image/base/Containerfile.upstream` (upstream base only) removes the literal `$rltype` from `/etc/yum.repos.d/*.repo` in the composed rootfs, then fails the build if any remains. Because the variable is empty for stable, the resulting URL is the one dnf resolves. The timer is not masked or disabled.
- Scope: upstream flavor only. The shared `Containerfile`, `image/base/Containerfile`, Rocky manifests and `security/vulnerability-exceptions.json` are unchanged, so the default Rocky image is unchanged.
- Check: `scripts/check-countme-metalink.sh IMAGE` (or `--dir REPO_DIR`) fails if a countme metalink URL still contains `$` after rpm-ostree's substitution. Contract tests in `internal/kernelcontract/k8_countme_test.go` cover the failing and passing cases, an empty repo dir, and that only `Containerfile.upstream` drops `$rltype`.
- Shared-fix recommendation (needs owner approval, not done): apply the same removal in the Rocky base build (`image/base/Containerfile`) or the shared OS `Containerfile`. Effect on Rocky: the default Rocky base and OS images would stop failing `rpm-ostree-countme.service` the same way; their repo files would differ from the `rocky-repos` package (as the upstream ones now do, `rpm -qV` shows size and checksum changes), and a later `rocky-repos` update could restore `$rltype`. dnf behaviour would not change because the variable is empty.

### New images

- Upstream base: `localhost/artisan/rocky-bootc-upstream@sha256:03573f2d96bc1969d299c73c58fee3ae9a1c5ed347175f97e65822f5b6656385`, `verify-base` passed, countme check passed.
- Upstream OS image: `localhost/artisan/os-upstream@sha256:3576a6d494bb5234004976fd948eab4e3771f82a5216dc4f59c2277a4aa81c55` (`0.2.0-upstream-k7.3.11-candidate`), countme check passed: extras, baseos and appstream resolve to `...-10.3&countme=1`.
- Build note: `make rpm` runs the RPM `%check` (`go test ./...`) inside the Rocky builder container, which has no `jq` or `podman`, so it failed there. The same path was used for the previous candidate: `artisan-os` was rebuilt with `rpmbuild --nocheck` from the staged sources, and the host `go test` was run separately. `OUT=/var/tmp/artisan-kernel-7.3.11/out/upstream-7.3.11-k8-countme`, `PUSH=0`.
- The previous candidate `sha256:5c1489f0...` is still in local storage, untagged.

### Booted guest countme check

- `make test-kernel-boot` equivalent `tests/kvm/kernel-boot.sh`, UEFI, new image: `DONE failures=0`.
- Booted again from the kept overlay: kernel `7.3.11-artisan.1.x86_64`, SELinux Enforcing, booted digest `sha256:3576a6d4...`. `systemctl start rpm-ostree-countme.service` exited 0. Journal: requests to `https://mirrors.rockylinux.org/metalink?arch=x86_64&repo=extras-10.3&countme=1`, `...repo=BaseOS-10.3&countme=1` and `...repo=AppStream-10.3&countme=1`, then `Successful requests: 3/3`. No failed units, 0 AVC denials. Disk images deleted afterwards.
- An earlier guest attempt tried `runuser -u rpm-ostree`, which failed because that user does not exist (the service uses `DynamicUser=yes`); the service start above is the valid check.

### Soak rerun

- `make test-kernel-soak` as systemd unit `artisan-k8-soak2.service`, `LAB=/var/tmp/artisan-kernel-7.3.11/k8-soak2`, new image, `SOAK_SECONDS=3600`. The harness now also samples `etcdctl endpoint health --cluster` and the worker's Hive Ready state at every sample, and checks both at the end.
- Bring-up 10:37-10:48 SAST: grow.sh exit 0, 68 PASS, 0 FAIL. Timed soak 10:48:43-11:48:50 SAST (3,607 s). Finished 11:48:56 SAST, exit 0.
- Result: **`DONE failures=0 churn_ok=230 churn_fail=0`. Passed.**

| Criterion | Result |
| --- | --- |
| Cluster bring-up | Passed: exit 0, 68 PASS, 0 FAIL |
| etcd three voters, 13 samples | Passed (no failure recorded) |
| etcd endpoint health, 3 healthy, 13 samples | Passed (no failure recorded); final check PASS |
| Hive Ready on gr-cp-1, gr-cp-2, gr-cp-3 and gr-worker-1, 13 samples | Passed (no failure recorded); worker final check PASS |
| SELinux enforcing, 0 AVC, all nodes, all samples | Passed (max AVC in samples 0) |
| 0 kernel oops/WARN, taint 0 | Passed (max in samples 0) |
| 0 failed units | Passed (max in samples 0; all four final checks PASS) |
| Container churn | Passed: 230 successful, 0 failures |
| Memory and FD trend | Passed by the harness rule |

| Node | Memory MiB first -> last (delta) | Memory slope MiB/h | podraft RSS KiB first -> last (delta) | RSS slope KiB/h | Open FDs first -> last (delta) | FD slope per h |
| --- | --- | --- | --- | --- | --- | --- |
| gr-cp-1 | 537 -> 528 (-9) | +6.69 | 45884 -> 47356 (+1472) | +598.19 | 424 -> 424 (+0) | +0.00 |
| gr-cp-2 | 507 -> 518 (+11) | +20.37 | 48572 -> 49316 (+744) | +622.69 | 430 -> 430 (+0) | +0.00 |
| gr-cp-3 | 485 -> 515 (+30) | +27.87 | 46328 -> 46092 (-236) | -144.22 | 423 -> 423 (+0) | +3.60 |
| gr-worker-1 | 514 -> 508 (-6) | +7.51 | 53380 -> 55584 (+2204) | +909.19 | 501 -> 509 (+8) | +7.69 |

The spread between the lowest and highest memory sample on any node was at most 54 MiB (gr-cp-3, 485 to 539 MiB). podraft RSS on the worker rose from 53380 to 55492 KiB in the first 313 s and then stayed between 55492 and 55584 KiB; gr-cp-1 rose early and levelled near 47 MiB; gr-cp-2 rose slowly by 744 KiB; gr-cp-3 fell slightly. The harness leak rule covers memory and FDs, not RSS.

Artifacts: 0 disk images remain under `k8-soak2/`. Base disk SHA-256 `05f7222c9ee8c8dc7d4691709cdadebdaf2706dc7906859f6f5f326f12320218`. `results.txt` `541c8171905bdd57d46846ccaca2a94f880b13a954d55f69172a9dbcdeb14e62`, `samples.csv` `9795a8f473daf556995f7bd699a4a418323f91b54ac78cfd4fa5acbae56455d7`, `trend.txt` `f7ad4d05236b8e7c84494392958c457948585ac201d6a40745fe4f89362673ef`, `trend.json` `3f8eb772752138611973daa06a4fd94e69cc21dfc23356a565970e08692e148c`, `grow/results.txt` `d48d73e41411ed86d577d53a335b2b67d53fa82beb1e1e29226d85e348e0c610`.

## Default Rocky countme fix, owner-approved shared scope (2026-12-31, SAST)

Owner approved at 11:57 SAST: "Yes, same fix in the Rocky base". The countme fix is now shared by the default Rocky base and the upstream base. **WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.**

- `image/base/fix-countme-rltype.sh` holds the edit once. `image/base/Containerfile` and `image/base/Containerfile.upstream` both run it on the composed rootfs. It removes `$rltype` and fails the build if any countme metalink variable is still unresolved, which guards against a later `rocky-repos` update. The timer is not masked. Kernel path, signing, release tags and registry are unchanged.
- Contract tests check both Containerfiles and the script; `TestDefaultRockyImagesResolveCountme` checks the default Rocky images named by `ARTISAN_ROCKY_BASE_IMAGE` and `ARTISAN_ROCKY_OS_IMAGE` and passed on the new images.
- New default Rocky base `localhost/artisan/rocky-bootc@sha256:6adbcd3d7926237d3ecabb1a9b8e0adf6cc8157147a970e3cfebecb61fdcdae1`; new default Rocky OS image `host18.example.internal/artisan/os@sha256:6b7d346c3979d66765e27685b8e5745dd0a2c26f73fced902bae933ce8cdf64f` (local only, not pushed). Countme check passed on both.
- UEFI and BIOS guests of the new default OS image: SELinux Enforcing, 0 AVC, `rpm-ostree-countme.service` exit 0, `Successful requests: 3/3`, no `$rltype` in the URLs, 0 failed units, `DONE failures=0`. Kernel taint read 65536 (bit 16) on both guests.
- Effect on Rocky: repo files differ from the `rocky-repos` package (`rpm -qV` shows size and checksum changes). dnf behaviour is unchanged because the variable is empty.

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

### UEFI boot stall on a reused overlay (investigated 2026-12-31, SAST)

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

## K8b: hardware gates (blocked)

| Gate | Status |
| --- | --- |
| Rocky 10 bare-metal host | Blocked: not available in the WSL QEMU/KVM lab |
| GPU | Blocked: not tested |
| ARM `aarch64` | Blocked: only x86_64 built and tested |
| UEFI Secure Boot | Blocked: not tested; images are unsigned dev builds |

## K8c: promotion decision

The promotion decision stays with the owner. Nothing was promoted, and the default Rocky kernel path is unchanged.

## MR description draft (not opened)

**Title:** Experimental upstream Linux 7.3.11 kernel flavor for Artisan OS (K0-K8, not for promotion)

**Summary**

Adds an experimental upstream kernel flavor (`KERNEL_FLAVOR=upstream`) alongside the unchanged default Rocky kernel: verified source and config (K1), RPM packaging (K2), bootc image integration (K3), security and CI isolation (K4), single-VM boot (K5), three-node Hive lifecycle, failure and rollout tests with a lab registry and lab-only key (K6), vulnerability delta, kernel CVE matching fix and benchmarks (K7), and a 1-hour three-node soak plus this decision memo (K8).

**Security**

- 15 owner-approved `not-affected` exceptions for `linux-kernel` 7.3.11 in `security/vulnerability-exceptions-upstream.json`, with evidence, conditions and expiry 2027-06-28.
- Upstream vulngate still fails: 69 open High or Critical findings (67 userspace, 2 kernel).

**Testing**

- WSL QEMU/KVM lab evidence, not a Rocky 10 host gate.
- K5, K6 and K7 passed in the lab. K8a soak first failed: `DONE failures=5`, one failed unit (`rpm-ostree-countme.service` on `gr-cp-2`, Rocky mirror HTTP 404 caused by a literal `$rltype`). After the upstream-only fix, the rerun passed: `DONE failures=0`.
- `make lint`, `go vet ./...` and `go test -race -cover ./...` passed. Default Rocky `verify-base` passed with the pinned local Rocky base (signature not verified, `BASE_SIGNING_KEY` unset).
- One UEFI boot of the upstream image from a reused overlay stalled in the initrd with `clocksource: Watchdog ... timed out`. It did not reproduce in 32 further upstream boots (fresh and reused overlays, UEFI and BIOS, idle and loaded host; 32 of 32 reached SSH). Treated as a WSL lab artefact; no kernel or image defect found.

**Not covered / blocked**

- Rocky 10 bare metal, GPU, `aarch64`, UEFI Secure Boot.

**Decision**

Promotion is the owner's decision. This change does not promote the upstream kernel.
