#!/usr/bin/env bash
# Compose the bootable OCI candidate from pinned inputs and push it by digest.
source "$(dirname "$0")/lib.sh"
require_pinned BASE_IMAGE

[[ "$OS_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]] || die "OS_VERSION=$OS_VERSION is not MAJOR.MINOR.PATCH; nodes compare it"
# Public keys the image accepts later releases from (security/keys/README.md).
if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
  keys="${RELEASE_KEYS_DIR:-$ROOT/security/keys-upstream}"
  [[ -d "$keys" ]] || die "upstream release keys directory does not exist: $keys"
  if [[ "$(cd "$keys" && pwd -P)" == "$(cd "$ROOT/security/keys" && pwd -P)" ]]; then
    die "upstream flavor refuses production release keys directory ($ROOT/security/keys)"
  fi
else
  keys="${RELEASE_KEYS_DIR:-$ROOT/security/keys}"
fi
if grep -rqs "PRIVATE KEY" "$keys"; then die "$keys holds a private key; only public keys go into an image"; fi
if ! compgen -G "$keys/*.pub" >/dev/null; then log "WARNING: no release key in $keys; nodes running this image refuse every OS update"; fi

require_tool podman
[[ -d "$OUT/rpms" ]] && compgen -G "$OUT/rpms/*.rpm" >/dev/null || die "no RPMs in $OUT/rpms (run make rpm)"

net_args=()
if [[ -n "${PODMAN_NETWORK:-}" ]]; then
  net_args=(--network="$PODMAN_NETWORK")
fi

if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
  tag="$RELEASE_REPOSITORY:$OS_VERSION-upstream-k${KERNEL_VERSION}-candidate"
  default_push=0
else
  tag="$RELEASE_REPOSITORY:$OS_VERSION-candidate"
  default_push=1
fi

log "Building $tag (flavor=$KERNEL_FLAVOR) from $BASE_IMAGE"
podman build "${net_args[@]}" \
  --pull=missing \
  --platform "linux/${ARCH/x86_64/amd64}" \
  --build-context rpms="$OUT/rpms" \
  --build-context release-keys="$keys" \
  --build-arg BASE_IMAGE="$BASE_IMAGE" \
  --build-arg ARTISAN_OS_VERSION="$OS_VERSION" \
  --build-arg ROCKY_VERSION="$ROCKY_VERSION" \
  --build-arg BUILD_TIME="$BUILD_TIME" \
  --build-arg SOURCE_REVISION="$SOURCE_REVISION" \
  --build-arg KERNEL_FLAVOR="$KERNEL_FLAVOR" \
  --build-arg KERNEL_RELEASE="$EXPECTED_KERNEL_RELEASE" \
  --build-arg KERNEL_SOURCE_SHA256="$KERNEL_SOURCE_SHA256" \
  --build-arg KERNEL_CONFIG_SHA256="$KERNEL_CONFIG_SHA256" \
  --build-arg RPMS_SHA256="$(cat "$OUT"/rpms/*.rpm | sha256sum | cut -d' ' -f1)" \
  --build-arg RELEASE_KEYS_SHA256="$(find "$keys" -maxdepth 1 -name '*.pub' -print0 | sort -z | xargs -0r cat | sha256sum | cut -d' ' -f1)" \
  --security-opt=label=disable \
  -f "$ROOT/Containerfile" -t "$tag" "$ROOT"

if [[ "${PUSH:-$default_push}" == "1" ]]; then
  podman push --digestfile "$OUT/image.digest" "$tag"
  log "Candidate: $(candidate_ref)"
else
  podman image inspect --format '{{.Digest}}' "$tag" >"$OUT/image.digest"
  log "Built locally (not pushed): $tag"
fi
