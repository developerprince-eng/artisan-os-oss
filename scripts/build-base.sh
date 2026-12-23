#!/usr/bin/env bash
# Compose the Rocky 10 bootable base (image/base) and record its digest in
# $OUT/base.env, which lib.sh reads after manifests/base.env. Needs rootful
# Podman: rpm-ostree builds a root filesystem with its own mounts.
source "$(dirname "$0")/lib.sh"
require_pinned ROCKY_IMAGE
require_pinned RECIPE_IMAGE
require_tool podman
[[ "$(podman info --format '{{.Host.Security.Rootless}}')" == "false" ]] || die "make base-image needs rootful podman (run as root)"

tag="$BASE_REPOSITORY:$ROCKY_VERSION-${SOURCE_REVISION:0:12}"
log "Composing $tag from $ROCKY_IMAGE"
# --no-cache: the build steps do not change when Rocky publishes updates, so a
# cached layer would keep shipping the packages of the day it was made.
podman build --no-cache \
  --platform "linux/${ARCH/x86_64/amd64}" \
  --cap-add=all --security-opt=label=disable --device /dev/fuse \
  --build-arg ROCKY_IMAGE="$ROCKY_IMAGE" \
  --build-arg RECIPE_IMAGE="$RECIPE_IMAGE" \
  -f "$ROOT/image/base/Containerfile" -t "$tag" "$ROOT/image/base"

if [[ "${PUSH:-0}" == "1" ]]; then
  podman push --digestfile "$OUT/base.digest" "$tag"
else
  podman image inspect --format '{{.Digest}}' "$tag" >"$OUT/base.digest"
fi
podman run --rm "$tag" rpm -qa --qf '%{NEVRA}\n' | sort >"$OUT/base-packages.txt"
echo "BASE_IMAGE=$BASE_REPOSITORY@$(cat "$OUT/base.digest")" >"$OUT/base.env"
log "Base: $(cat "$OUT/base.env") ($(wc -l <"$OUT/base-packages.txt") packages)"
