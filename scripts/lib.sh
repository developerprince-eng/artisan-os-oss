#!/usr/bin/env bash
# Shared helpers for the build wrappers. Every wrapper reads pinned inputs
# from manifests/base.env and refuses placeholders or floating tags.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${OUT:-$ROOT/build}"
mkdir -p "$OUT"

die() { echo "error: $*" >&2; exit 1; }
log() { echo "==> $*" >&2; }

# Capture caller overrides BEFORE sourcing manifests so env vars take precedence.
_artisan_caller_flavor="${KERNEL_FLAVOR:-rocky}"
_artisan_caller_base_repo="${BASE_REPOSITORY:-}"
_artisan_caller_release_repo="${RELEASE_REPOSITORY:-}"
_artisan_caller_base_image="${BASE_IMAGE:-}"

case "$_artisan_caller_flavor" in
  rocky|upstream) ;;
  *) die "invalid KERNEL_FLAVOR=$_artisan_caller_flavor (expected rocky or upstream)" ;;
esac

# shellcheck source=/dev/null
source "$ROOT/manifests/base.env"

# Preserve the default Rocky repository coordinates so upstream-flavor scripts
# can refuse any attempt to target the production/default Rocky repositories.
# shellcheck disable=SC2034
ROCKY_BASE_REPOSITORY="$BASE_REPOSITORY"
# shellcheck disable=SC2034
ROCKY_RELEASE_REPOSITORY="$RELEASE_REPOSITORY"

KERNEL_FLAVOR="$_artisan_caller_flavor"
EXPECTED_KERNEL_RELEASE=""
KERNEL_SOURCE_SHA256=""
KERNEL_CONFIG_SHA256=""

if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
  # shellcheck source=/dev/null
  source "$ROOT/manifests/kernel.env"
  BASE_REPOSITORY="${_artisan_caller_base_repo:-localhost/artisan/rocky-bootc-upstream}"
  RELEASE_REPOSITORY="${_artisan_caller_release_repo:-localhost/artisan/os-upstream}"
  if [[ "$BASE_REPOSITORY" == "$ROCKY_BASE_REPOSITORY" ]]; then
    die "upstream flavor refuses Rocky BASE_REPOSITORY ($ROCKY_BASE_REPOSITORY); use an isolated lab repository"
  fi
  if [[ "$RELEASE_REPOSITORY" == "$ROCKY_RELEASE_REPOSITORY" ]]; then
    die "upstream flavor refuses Rocky RELEASE_REPOSITORY ($ROCKY_RELEASE_REPOSITORY); use an isolated lab repository"
  fi
  # shellcheck disable=SC2034
  EXPECTED_KERNEL_RELEASE="${KERNEL_VERSION}-${KERNEL_RELEASE_SUFFIX}.${ARCH}"
  # shellcheck disable=SC2034
  KERNEL_SOURCE_SHA256="${KERNEL_TAR_XZ_SHA256:-}"
  if [[ -s "$ROOT/${KERNEL_CONFIG_FILE:-}" ]]; then
    # shellcheck disable=SC2034
  KERNEL_CONFIG_SHA256="$(sha256sum "$ROOT/$KERNEL_CONFIG_FILE" | awk '{print $1}')"
  fi
else
  [[ -n "$_artisan_caller_base_repo" ]] && BASE_REPOSITORY="$_artisan_caller_base_repo"
  [[ -n "$_artisan_caller_release_repo" ]] && RELEASE_REPOSITORY="$_artisan_caller_release_repo"
fi

# `make base-image` records the base it composed here; it wins over the
# pinned BASE_IMAGE so a local build uses the local base, while failing closed
# if the recorded flavor does not match KERNEL_FLAVOR.
if [[ -s "$OUT/base.env" ]]; then
  BASE_KERNEL_FLAVOR=""
  # shellcheck source=/dev/null
  source "$OUT/base.env"
  _recorded_flavor="${BASE_KERNEL_FLAVOR:-rocky}"
  if [[ "$_recorded_flavor" != "$KERNEL_FLAVOR" ]]; then
    die "flavor collision in $OUT/base.env: recorded BASE_KERNEL_FLAVOR=$_recorded_flavor does not match KERNEL_FLAVOR=$KERNEL_FLAVOR (use an isolated OUT directory per flavor)"
  fi
fi

# Explicit caller BASE_IMAGE always wins if provided.
[[ -n "$_artisan_caller_base_image" ]] && BASE_IMAGE="$_artisan_caller_base_image"

OS_VERSION="${OS_VERSION:-$(cat "$ROOT/VERSION")}"
SOURCE_REVISION="${SOURCE_REVISION:-$(git -C "$ROOT" rev-parse HEAD 2>/dev/null || echo unknown)}"
BUILD_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"

# require_pinned NAME: the variable must be set and digest-pinned.
require_pinned() {
  local name="$1" value="${!1:-}"
  [[ -n "$value" ]] || die "$name is not set in manifests/base.env (gate G0 is open; see docs/adr/0001)"
  [[ "$value" == *@sha256:* ]] || die "$name=$value is not pinned by digest"
}

require_tool() { command -v "$1" >/dev/null 2>&1 || die "$1 is required"; }

# How releases are signed and verified; see sbom-scan-sign.sh.
# shellcheck disable=SC2034
COSIGN_ATTACH=(--new-bundle-format=false --use-signing-config=false --tlog-upload=false)

# candidate_ref prints the digest-pinned reference of the built candidate.
candidate_ref() {
  [[ -s "$OUT/image.digest" ]] || die "no candidate built yet (run make os-image)"
  echo "${RELEASE_REPOSITORY}@$(cat "$OUT/image.digest")"
}
