#!/usr/bin/env bash
# Compose the bootable OCI candidate from pinned inputs and push it by digest.
source "$(dirname "$0")/lib.sh"
require_pinned BASE_IMAGE
require_tool podman
[[ -d "$OUT/rpms" ]] && compgen -G "$OUT/rpms/*.rpm" >/dev/null || die "no RPMs in $OUT/rpms (run make rpm)"

tag="$RELEASE_REPOSITORY:$OS_VERSION-candidate"
log "Building $tag from $BASE_IMAGE"
podman build \
  --pull=missing \
  --platform "linux/${ARCH/x86_64/amd64}" \
  --build-context rpms="$OUT/rpms" \
  --build-arg BASE_IMAGE="$BASE_IMAGE" \
  --build-arg ARTISAN_OS_VERSION="$OS_VERSION" \
  --build-arg ROCKY_VERSION="$ROCKY_VERSION" \
  --build-arg BUILD_TIME="$BUILD_TIME" \
  --build-arg SOURCE_REVISION="$SOURCE_REVISION" \
  --build-arg RPMS_SHA256="$(cat "$OUT"/rpms/*.rpm | sha256sum | cut -d' ' -f1)" \
  --security-opt=label=disable \
  -f "$ROOT/Containerfile" -t "$tag" "$ROOT"

if [[ "${PUSH:-1}" == "1" ]]; then
  podman push --digestfile "$OUT/image.digest" "$tag"
  log "Candidate: $(candidate_ref)"
else
  podman image inspect --format '{{.Digest}}' "$tag" >"$OUT/image.digest"
  log "Built locally (not pushed): $tag"
fi
