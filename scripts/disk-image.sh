#!/usr/bin/env bash
# Turn the built candidate into a QCOW2 or an installer ISO with the unified
# image-builder CLI (bootc-image-builder is deprecated upstream). Needs rootful
# Podman and loop devices.
# Usage: disk-image.sh qcow2|iso
source "$(dirname "$0")/lib.sh"
require_pinned IMAGE_BUILDER_IMAGE
require_tool podman
require_tool jq
type="${1:-}"
[[ "$type" == qcow2 || "$type" == iso ]] || die "usage: $0 qcow2|iso"
[[ "$(podman info --format '{{.Host.Security.Rootless}}')" == "false" ]] || die "disk images need rootful podman (run as root)"

# The candidate as `make os-image` left it in local storage, or else from the
# registry; either way exactly the digest that was recorded.
digest="$(cat "$OUT/image.digest" 2>/dev/null)" || die "no candidate built yet (run make os-image)"
image="$RELEASE_REPOSITORY:$OS_VERSION-candidate"
if ! podman image exists "$image"; then
  podman pull -q "$(candidate_ref)" && podman tag "$(candidate_ref)" "$image"
fi
[[ "$(podman image inspect --format '{{.Digest}}' "$image")" == "$digest" ]] || die "$image is not the recorded candidate $digest"
# What an installed machine follows for updates, not where this image came from.
target="${UPDATE_REF:-$RELEASE_REPOSITORY:$OS_VERSION}"

out="$OUT/$type"
rm -rf "$out" && mkdir -p "$out" "$OUT/cache/image-builder"
name="artisan-os-$OS_VERSION-$ARCH"
config="$ROOT/image/config.toml"
args=(--blueprint /config.toml --output-dir /output --output-name "$name" --cache /cache --progress verbose)
case "$type" in
  qcow2)
    args=(qcow2 --bootc-ref "$image" --bootc-target-ref "$target" --bootc-default-fs ext4 --image-size "20 GiB" "${args[@]}") ;;
  iso)
    require_pinned BASE_IMAGE
    config="$ROOT/image/installer/config.toml"
    installer="localhost/artisan/installer:$OS_VERSION"
    log "Building the installer environment from $BASE_IMAGE"
    podman build --security-opt=label=disable --build-arg BASE_IMAGE="$BASE_IMAGE" \
      -f "$ROOT/image/installer/Containerfile" -t "$installer" "$ROOT/image/installer"
    # An installed machine follows the name its payload had here.
    podman tag "$image" "$target"
    args=(bootc-installer --bootc-ref "$installer" --bootc-installer-payload-ref "$target" "${args[@]}") ;;
esac
log "Building $type from $digest, following $target"
podman run --rm --privileged --security-opt label=type:unconfined_t \
  -v /var/lib/containers/storage:/var/lib/containers/storage \
  -v "$config:/config.toml:ro" \
  -v "$OUT/cache/image-builder:/cache" -v "$out:/output" \
  "$IMAGE_BUILDER_IMAGE" build "${args[@]}"

artifact="$(find "$out" -type f -name "*.$type" | head -n1)"
[[ -n "$artifact" ]] || die "image-builder produced no $type artifact"
[[ "$artifact" == "$out/$name.$type" ]] || mv "$artifact" "$out/$name.$type"
if [[ "$type" == iso ]]; then
  log "Theming the installer's boot menu"
  podman run --rm --security-opt=label=disable -v "$ROOT:/src:ro" -v "$out:/work" "$installer" \
    bash /src/scripts/theme-iso.sh "/work/$name.iso" "$OS_VERSION" /src/rootfs/usr/share/artisan/grub-theme
fi
jq -n --arg type "$type" --arg file "$name.$type" --argjson size "$(stat -c %s "$out/$name.$type")" \
  --arg sha "$(sha256sum "$out/$name.$type" | cut -d' ' -f1)" --arg src "$digest" \
  '{type: $type, file: $file, size: $size, sha256: $sha, source_digest: $src}' >"$out/artifact.json"
log "$type: $out/$name.$type"
