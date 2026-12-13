#!/usr/bin/env bash
# Verify the base image: pinned by digest, right architecture, and really a
# bootable Rocky image. An ordinary rockylinux container image fails here:
# it has no kernel, bootloader or bootc.
source "$(dirname "$0")/lib.sh"
require_pinned BASE_IMAGE
require_tool podman
require_tool jq

podman image exists "$BASE_IMAGE" || podman pull -q "$BASE_IMAGE"
inspect="$(podman image inspect "$BASE_IMAGE" | jq '.[0]')"
arch="$(jq -r .Architecture <<<"$inspect")"
[[ "$arch" == "${ARCH/x86_64/amd64}" || "$arch" == "${ARCH/aarch64/arm64}" ]] || die "base architecture $arch does not match $ARCH"
[[ "$(jq -r '.Labels["containers.bootc"] // empty' <<<"$inspect")" == "1" ]] || die "$BASE_IMAGE is not a bootc image (label containers.bootc=1 missing)"
podman run --rm "$BASE_IMAGE" sh -ec '
  . /usr/lib/os-release
  [ "$ID" = rocky ] || { echo "base is $ID, not rocky" >&2; exit 1; }
  ls /usr/lib/modules/*/vmlinuz /usr/lib/modules/*/initramfs.img >/dev/null
  ls /usr/lib/bootupd/updates/*.json >/dev/null
  bootc --version' >&2 || die "$BASE_IMAGE is not a bootable Rocky image"

if [[ -n "${BASE_SIGNING_KEY:-}" ]]; then
  require_tool cosign
  cosign verify --key "$BASE_SIGNING_KEY" "$BASE_IMAGE" >/dev/null || die "base signature does not verify"
else
  log "WARNING: BASE_SIGNING_KEY unset; base signature not verified (required for release builds)"
fi
jq '{digest: .Digest, created: .Created, labels: .Labels}' <<<"$inspect" >"$OUT/base-provenance.json"
log "Base verified: $BASE_IMAGE"
