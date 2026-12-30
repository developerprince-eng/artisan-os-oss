# Artisan OS Experimental Upstream Kernel (`KERNEL_FLAVOR=upstream`)

See [ADR 0008](../docs/adr/0008-experimental-upstream-kernel.md) and the
[adoption tracker](../docs/tracking/artisan-kernel-adoption.md). The Rocky
Linux 10.3 kernel (`KERNEL_FLAVOR=rocky`) remains the default and is unchanged.

## Build & Verification

```bash
# 1. Fetch and cryptographically verify upstream Linux 7.3.11 source
make kernel-source

# 2. Validate kernel/configs/x86_64.config against required symbols
make kernel-config

# 3. Build kernel RPMs + SRPM inside the pinned EL10 builder container
OUT=$PWD/build/upstream-7.3.11 make kernel-rpm
```

Outputs are written to isolated directories (`$OUT/kernel-rpms/` and
`$OUT/kernel-srpms/`) with `$OUT/kernel-rpms/provenance.json` and local DNF
repo metadata (`repodata/`). They never collide with `scripts/build-rpms.sh`
(`$OUT/rpms/`, which continues to build `artisan-os`, `artisan-hive`, and
`artisan-etcd`).

## Key Custody Separation

- **Upstream verification key:** `kernel/keys/gregkh-647F28654894E3BD457199BE38DBBDC86092693E.asc`
  is a public key only. `scripts/fetch-kernel.sh` refuses any file containing
  private key material.
- **RPM signing:** Leave `KERNEL_RPM_SIGNING_KEY_ID` unset for unsigned
  development builds (explicitly labeled `unsigned-dev-only` in provenance),
  or pass a **lab-only** GPG key ID on the host. Never copy private keys into
  `kernel/Containerfile.builder`, OCI images, logs, or Git.
- **Production release keys** (`security/keys/`, `ADR 0005`) are strictly
  separate and must never sign experimental upstream-kernel artifacts.

## GPL-2.0-only Source Distribution Obligations

Linux is licensed under `GPL-2.0-only`. Whenever binary kernel RPMs or
bootc images containing `artisan-kernel-*` are distributed outside a private
development host, the corresponding SRPM (`$OUT/kernel-srpms/artisan-kernel-*.src.rpm`),
exact `.config`, `kernel/patches/series`, and build instructions must be
archived and made available alongside the binaries.
