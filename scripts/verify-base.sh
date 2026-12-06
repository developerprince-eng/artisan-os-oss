#!/usr/bin/env bash
# Verify the pinned base image: digest resolves, architecture matches, it is
# a bootc image, and its signature verifies against the configured key.
source "$(dirname "$0")/lib.sh"
require_pinned BASE_IMAGE
require_tool skopeo

log "Inspecting $BASE_IMAGE"
inspect="$(skopeo inspect --override-arch "${ARCH/x86_64/amd64}" "docker://$BASE_IMAGE")"
arch="$(jq -r .Architecture <<<"$inspect")"
[[ "$arch" == "amd64" && "$ARCH" == "x86_64" ]] || [[ "$arch" == "arm64" && "$ARCH" == "aarch64" ]] || die "base architecture $arch does not match $ARCH"
[[ "$(jq -r '.Labels["containers.bootc"] // empty' <<<"$inspect")" == "1" ]] || die "$BASE_IMAGE is not a bootc image (label containers.bootc=1 missing)"

if [[ -n "${BASE_SIGNING_KEY:-}" ]]; then
  require_tool cosign
  cosign verify --key "$BASE_SIGNING_KEY" "$BASE_IMAGE" >/dev/null || die "base signature does not verify"
else
  log "WARNING: BASE_SIGNING_KEY unset; base signature not verified (required for release builds)"
fi
jq '{name: .Name, digest: .Digest, created: .Created, labels: .Labels}' <<<"$inspect" >"$OUT/base-provenance.json"
log "Base verified: $(jq -r .Digest <<<"$inspect")"
