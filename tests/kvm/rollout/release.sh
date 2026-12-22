#!/usr/bin/env bash
# Takes a built candidate through the real release path: push, SBOM, vulnerability
# gate, signature, metadata, promotion. Run in the build's checkout through env.sh,
# with COSIGN_KEY and COSIGN_PUBLIC_KEY set.
set -euo pipefail
source scripts/lib.sh
podman push -q --digestfile "$OUT/image.digest" "$RELEASE_REPOSITORY:$OS_VERSION-candidate" >/dev/null
step() { local t=$SECONDS; echo "== $1"; shift; "$@" || { echo "   FAILED ($?) after $((SECONDS - t)) s"; return 1; }; echo "   ok, $((SECONDS - t)) s"; }
step sbom bash scripts/sbom-scan-sign.sh sbom
step scan bash scripts/sbom-scan-sign.sh scan || [ "${ACCEPT_SCAN:-0}" = 1 ]
step sign bash scripts/sbom-scan-sign.sh sign
step metadata bash scripts/release-metadata.sh
step promote bash scripts/promote.sh "${CHANNEL:-candidate}"
