#!/usr/bin/env bash
# Convert the signed candidate into a QCOW2 or installer ISO with the unified
# image-builder CLI (bootc-image-builder is deprecated upstream). The CLI
# surface is version specific: verify `image-builder list` for the pinned
# IMAGE_BUILDER_IMAGE before changing the type names below.
# Usage: disk-image.sh qcow2|iso
source "$(dirname "$0")/lib.sh"
require_pinned IMAGE_BUILDER_IMAGE
require_tool podman
ref="$(candidate_ref)"
type="${1:-qcow2}"
case "$type" in
  qcow2) ib_type=qcow2 ;;
  iso)   ib_type=bootc-installer ;;
  *) die "usage: $0 qcow2|iso" ;;
esac

out="$OUT/$type"
rm -rf "$out" && mkdir -p "$out"
# Pull with the node's signature policy so the builder converts only a
# trusted image.
podman pull --signature-policy "$ROOT/security/containers/policy.json" "$ref"
podman run --rm --privileged --pull=newer \
  --security-opt label=type:unconfined_t \
  -v /var/lib/containers/storage:/var/lib/containers/storage \
  -v "$ROOT/image/config.toml:/config.toml:ro" \
  -v "$out:/output" \
  "$IMAGE_BUILDER_IMAGE" \
  build "$ib_type" --bootc-ref "$ref" --blueprint /config.toml --output-dir /output

artifact="$(find "$out" -type f \( -name '*.qcow2' -o -name '*.iso' \) | head -n1)"
[[ -n "$artifact" ]] || die "image-builder produced no $type artifact"
jq -n --arg type "$type" --arg file "$(basename "$artifact")" \
  --arg sha "$(sha256sum "$artifact" | cut -d' ' -f1)" --arg src "${ref#*@}" \
  '{type: $type, file: $file, sha256: $sha, source_digest: $src}' >"$out/artifact.json"
log "$type: $artifact"
