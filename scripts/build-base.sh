#!/usr/bin/env bash
# Compose the Rocky 10 bootable base (image/base) and record its digest in
# $OUT/base.env, which lib.sh reads after manifests/base.env. Needs rootful
# Podman: rpm-ostree builds a root filesystem with its own mounts.
source "$(dirname "$0")/lib.sh"
require_pinned ROCKY_IMAGE
require_pinned RECIPE_IMAGE
require_tool podman
[[ "$(podman info --format '{{.Host.Security.Rootless}}')" == "false" ]] || die "make base-image needs rootful podman (run as root)"

net_args=()
if [[ -n "${PODMAN_NETWORK:-}" ]]; then
  net_args=(--network="$PODMAN_NETWORK")
fi

if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
  kernel_rpms_dir="${KERNEL_RPMS_DIR:-$OUT/kernel-rpms}"
  [[ -d "$kernel_rpms_dir/repodata" ]] || die "no local kernel RPM repo at $kernel_rpms_dir/repodata (run make kernel-rpm first)"
  compgen -G "$kernel_rpms_dir/artisan-kernel-core-*.rpm" >/dev/null || die "artisan-kernel-core RPM missing in $kernel_rpms_dir"
  compgen -G "$kernel_rpms_dir/artisan-kernel-modules-*.rpm" >/dev/null || die "artisan-kernel-modules RPM missing in $kernel_rpms_dir"
  tag="$BASE_REPOSITORY:$ROCKY_VERSION-k${KERNEL_VERSION}-${SOURCE_REVISION:0:12}"
  log "Composing upstream-kernel base $tag ($EXPECTED_KERNEL_RELEASE) from $ROCKY_IMAGE"
  podman build --no-cache "${net_args[@]}" \
    --platform "linux/${ARCH/x86_64/amd64}" \
    --cap-add=all --security-opt=label=disable --device /dev/fuse \
    --build-context kernel-rpms="$kernel_rpms_dir" \
    --build-arg ROCKY_IMAGE="$ROCKY_IMAGE" \
    --build-arg RECIPE_IMAGE="$RECIPE_IMAGE" \
    --build-arg KERNEL_RELEASE="$EXPECTED_KERNEL_RELEASE" \
    --build-arg KERNEL_SOURCE_SHA256="$KERNEL_SOURCE_SHA256" \
    --build-arg KERNEL_CONFIG_SHA256="$KERNEL_CONFIG_SHA256" \
    -f "$ROOT/image/base/Containerfile.upstream" -t "$tag" "$ROOT/image/base"
else
  tag="$BASE_REPOSITORY:$ROCKY_VERSION-${SOURCE_REVISION:0:12}"
  log "Composing $tag from $ROCKY_IMAGE"
  # --no-cache: the build steps do not change when Rocky publishes updates, so a
  # cached layer would keep shipping the packages of the day it was made.
  podman build --no-cache "${net_args[@]}" \
    --platform "linux/${ARCH/x86_64/amd64}" \
    --cap-add=all --security-opt=label=disable --device /dev/fuse \
    --build-arg ROCKY_IMAGE="$ROCKY_IMAGE" \
    --build-arg RECIPE_IMAGE="$RECIPE_IMAGE" \
    -f "$ROOT/image/base/Containerfile" -t "$tag" "$ROOT/image/base"
fi

if [[ "${PUSH:-0}" == "1" ]]; then
  podman push --digestfile "$OUT/base.digest" "$tag"
else
  podman image inspect --format '{{.Digest}}' "$tag" >"$OUT/base.digest"
fi
podman run --rm "$tag" rpm -qa --qf '%{NEVRA}\n' | sort >"$OUT/base-packages.txt"
{
  echo "BASE_IMAGE=$BASE_REPOSITORY@$(cat "$OUT/base.digest")"
  echo "BASE_KERNEL_FLAVOR=$KERNEL_FLAVOR"
  if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
    echo "BASE_KERNEL_RELEASE=$EXPECTED_KERNEL_RELEASE"
  fi
} >"$OUT/base.env"
log "Base: $(head -n1 "$OUT/base.env") (flavor=$KERNEL_FLAVOR, $(wc -l <"$OUT/base-packages.txt") packages)"
