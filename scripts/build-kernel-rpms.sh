#!/usr/bin/env bash
# Build the experimental upstream Linux kernel RPMs + SRPM inside the pinned
# EL10 builder container into an isolated directory ($OUT/kernel-rpms/),
# never colliding with scripts/build-rpms.sh ($OUT/rpms/).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${OUT:-$ROOT/build}"
KERNEL_MANIFEST="${KERNEL_MANIFEST:-$ROOT/manifests/kernel.env}"

# shellcheck source=/dev/null
source "$KERNEL_MANIFEST"

die() { echo "error: $*" >&2; exit 1; }
log() { echo "==> $*" >&2; }
require_tool() { command -v "$1" >/dev/null 2>&1 || die "$1 is required"; }

require_tool podman
require_tool jq
require_tool sha256sum

[[ -n "${KERNEL_BUILDER_BASE_IMAGE:-}" && "$KERNEL_BUILDER_BASE_IMAGE" == *@sha256:* ]] || \
  die "KERNEL_BUILDER_BASE_IMAGE must be digest-pinned in $KERNEL_MANIFEST"

# 1. Always verify source tarball + GPG signature and kernel config first
cache_dir="${KERNEL_CACHE_DIR:-$OUT/upstream-$KERNEL_VERSION/cache}"
KERNEL_CACHE_DIR="$cache_dir" bash "$ROOT/scripts/fetch-kernel.sh"
bash "$ROOT/scripts/kernel-config.sh"

# 2. Build (or reuse) pinned EL10 kernel builder container
builder_hash="$(printf "%s\n" "$KERNEL_BUILDER_BASE_IMAGE" | cat - "$ROOT/kernel/Containerfile.builder" | sha256sum | cut -c1-12)"
builder_tag="${KERNEL_BUILDER_IMAGE:-localhost/artisan/kernel-builder:el10-$builder_hash}"
net_args=()
if [[ "${KERNEL_BUILDER_NETWORK:-host}" != "default" ]]; then
  net_args=(--network="${KERNEL_BUILDER_NETWORK:-host}")
fi
if ! podman image exists "$builder_tag"; then
  log "Building pinned EL10 kernel builder image: $builder_tag"
  podman build "${net_args[@]}" \
    --platform "linux/${KERNEL_ARCH/x86_64/amd64}" \
    --security-opt=label=disable \
    --build-arg KERNEL_BUILDER_BASE_IMAGE="$KERNEL_BUILDER_BASE_IMAGE" \
    -f "$ROOT/kernel/Containerfile.builder" -t "$builder_tag" "$ROOT/kernel"
else
  log "Using cached kernel builder image: $builder_tag"
fi
builder_digest="$(podman image inspect --format "{{.Digest}}" "$builder_tag")"

# 3. Stage rpmbuild tree in isolated scratch dir (outside Git)
rpm_out="$OUT/kernel-rpms"
srpm_out="$OUT/kernel-srpms"
topdir="${KERNEL_RPMBUILD_DIR:-$OUT/upstream-$KERNEL_VERSION/rpmbuild}"
rm -rf "$topdir" "$rpm_out" "$srpm_out"
mkdir -p "$topdir"/{SOURCES,SPECS,RPMS,SRPMS,BUILD,BUILDROOT} "$rpm_out" "$srpm_out"

cp "$cache_dir/$KERNEL_TARBALL" "$topdir/SOURCES/"
cp "$ROOT/$KERNEL_CONFIG_FILE" "$topdir/SOURCES/artisan-$KERNEL_ARCH.config"
cp "$ROOT/$KERNEL_PATCH_SERIES" "$topdir/SOURCES/series"
cp "$ROOT/rpm/artisan-kernel.spec" "$topdir/SPECS/artisan-kernel.spec"

# Copy any patch files referenced in kernel/patches/series
while IFS= read -r p || [[ -n "$p" ]]; do
  p="${p%%#*}"
  p="${p#"${p%%[![:space:]]*}"}"
  p="${p%"${p##*[![:space:]]}"}"
  [[ -z "$p" ]] && continue
  [[ -f "$ROOT/kernel/patches/$p" ]] || die "patch listed in series not found: kernel/patches/$p"
  cp "$ROOT/kernel/patches/$p" "$topdir/SOURCES/"
done < "$ROOT/$KERNEL_PATCH_SERIES"

stage="${KERNEL_RPM_STAGE:-all}"
case "$stage" in
  all)  rpmbuild_flag="-ba" ;;
  srpm) rpmbuild_flag="-bs" ;;
  prep) rpmbuild_flag="-bp" ;;
  *) die "invalid KERNEL_RPM_STAGE=$stage (expected all, srpm, or prep)" ;;
esac

ncpus="${KERNEL_BUILD_JOBS:-$(nproc 2>/dev/null || echo 4)}"
log "Running rpmbuild $rpmbuild_flag for Linux $KERNEL_VERSION-$KERNEL_RELEASE_SUFFIX ($KERNEL_ARCH, -j$ncpus)"
podman run --rm --security-opt=label=disable \
  -v "$topdir:/rpmbuild" \
  "$builder_tag" bash -ec '
    gcc --version | head -n1 > /rpmbuild/compiler.txt
    pahole --version > /rpmbuild/pahole.txt
    exec rpmbuild "$1" \
      --define "_topdir /rpmbuild" \
      --define "kernel_version $2" \
      --define "kernel_release $3" \
      --define "_smp_build_ncpus $4" \
      /rpmbuild/SPECS/artisan-kernel.spec
  ' _ "$rpmbuild_flag" "$KERNEL_VERSION" "$KERNEL_RELEASE_SUFFIX" "$ncpus"

# 4. Collect RPMs & SRPMs into isolated output directories
find "$topdir/RPMS" -name "*.rpm" -exec cp {} "$rpm_out/" \;
find "$topdir/SRPMS" -name "*.src.rpm" -exec cp {} "$srpm_out/" \;

signing_status="unsigned-dev-only"
if [[ "$stage" == "all" ]]; then
  if [[ -n "${KERNEL_RPM_SIGNING_KEY_ID:-}" ]]; then
    require_tool rpmsign
    log "Signing kernel RPMs with lab key $KERNEL_RPM_SIGNING_KEY_ID"
    rpmsign --define "_gpg_name $KERNEL_RPM_SIGNING_KEY_ID" --addsign "$rpm_out"/*.rpm
    signing_status="signed-lab-key:$KERNEL_RPM_SIGNING_KEY_ID"
  else
    log "WARNING: KERNEL_RPM_SIGNING_KEY_ID unset; kernel RPMs are unsigned-dev-only"
  fi
  # Generate local DNF repo metadata inside the builder container
  podman run --rm --security-opt=label=disable -v "$rpm_out:/repo" "$builder_tag" createrepo_c -q /repo
fi

# 5. Record provenance JSON
config_sha="$(sha256sum "$ROOT/$KERNEL_CONFIG_FILE" | awk '{print $1}')"
compiler_ver="$(cat "$topdir/compiler.txt" 2>/dev/null || echo unknown)"
pahole_ver="$(cat "$topdir/pahole.txt" 2>/dev/null || echo unknown)"
pkgs_json="[]"
for f in "$rpm_out"/*.rpm "$srpm_out"/*.src.rpm; do
  [[ -f "$f" ]] || continue
  fname="$(basename "$f")"
  fsha="$(sha256sum "$f" | awk '{print $1}')"
  fnevra="$(podman run --rm --security-opt=label=disable -v "$(dirname "$f"):/pkg:ro" "$builder_tag" rpm -qp --qf "%{NEVRA}" "/pkg/$fname" 2>/dev/null || echo "$fname")"
  pkgs_json="$(jq --arg file "$fname" --arg nevra "$fnevra" --arg sha256 "$fsha" '. + [{file: $file, nevra: $nevra, sha256: $sha256}]' <<<"$pkgs_json")"
done

jq -n \
  --arg version "$KERNEL_VERSION" \
  --arg release "$KERNEL_RELEASE_SUFFIX" \
  --arg kver "${KERNEL_VERSION}-${KERNEL_RELEASE_SUFFIX}.${KERNEL_ARCH}" \
  --arg arch "$KERNEL_ARCH" \
  --arg stage "$stage" \
  --arg src_sha "$KERNEL_TAR_XZ_SHA256" \
  --arg gpg_fpr "$KERNEL_GPG_FINGERPRINT" \
  --arg cfg_sha "$config_sha" \
  --arg base_img "$KERNEL_BUILDER_BASE_IMAGE" \
  --arg builder_digest "$builder_digest" \
  --arg compiler "$compiler_ver" \
  --arg pahole "$pahole_ver" \
  --arg signing "$signing_status" \
  --arg built_at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --argjson packages "$pkgs_json" \
  '{kernel_version: $version, kernel_release: $release, uname_r: $kver, arch: $arch, stage: $stage, source_tar_xz_sha256: $src_sha, source_gpg_fingerprint: $gpg_fpr, config_sha256: $cfg_sha, builder_base_image: $base_img, builder_image_digest: $builder_digest, compiler_version: $compiler, pahole_version: $pahole, signing_status: $signing, built_at: $built_at, packages: $packages}' \
  >"$rpm_out/provenance.json"

log "Kernel RPM build ($stage) complete -> $rpm_out (provenance: $rpm_out/provenance.json)"
ls -lh "$rpm_out"/*.rpm "$srpm_out"/*.src.rpm 2>/dev/null || true
