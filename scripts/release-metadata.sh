#!/usr/bin/env bash
# Write release metadata (blueprint §4.3) for the built candidate.
source "$(dirname "$0")/lib.sh"
ref="$(candidate_ref)"
require_tool podman
require_tool jq

kernel="$(podman run --rm --entrypoint /bin/sh "$ref" -c 'ls /usr/lib/modules | head -n1')"
podman_v="$(podman run --rm --entrypoint /usr/bin/podman "$ref" --version | awk '{print $3}')"
artifacts="$({ cat "$OUT"/*/artifact.json 2>/dev/null || true; } | jq -s .)" # none: []
jq -n \
  --arg os "$OS_VERSION" --arg rocky "$ROCKY_VERSION" --arg arch "$ARCH" --arg image "$ref" \
  --arg kernel "$kernel" --arg podman "$podman_v" --arg created "$BUILD_TIME" \
  --arg sbom "$(cat "$OUT/sbom.digest" 2>/dev/null || true)" \
  --arg signer "${SIGNING_IDENTITY:-}" \
  --argjson upgrade_from "${UPGRADE_FROM:-[]}" \
  --argjson rollback_safe "${ROLLBACK_SAFE:-true}" \
  --argjson artifacts "$artifacts" \
  '{api_version: "os.artisan.io/v1alpha1", os_version: $os, rocky_version: $rocky, architecture: $arch,
    image: $image, kernel_version: $kernel, podman_version: $podman, min_protocol: 1, max_protocol: 1,
    upgrade_from: $upgrade_from, rollback_safe: $rollback_safe, signing_identity: $signer,
    sbom_digest: (if $sbom == "" then null else $sbom end), channel: "candidate",
    artifacts: $artifacts, created_at: $created} | with_entries(select(.value != null))' \
  >"$OUT/release.json"
cat "$OUT/release.json"
