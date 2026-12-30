#!/usr/bin/env bash
# Fetch and cryptographically verify the pinned upstream Linux kernel tarball
# (manifests/kernel.env). Hard-fails on any missing pin, SHA-256 mismatch,
# key fingerprint mismatch, or invalid GPG signature.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${OUT:-$ROOT/build}"
KERNEL_MANIFEST="${KERNEL_MANIFEST:-$ROOT/manifests/kernel.env}"

# shellcheck source=/dev/null
source "$KERNEL_MANIFEST"

die() { echo "error: $*" >&2; exit 1; }
log() { echo "==> $*" >&2; }
require_tool() { command -v "$1" >/dev/null 2>&1 || die "$1 is required"; }

require_tool curl
require_tool gpg
require_tool xz
require_tool sha256sum

[[ -n "${KERNEL_VERSION:-}" ]] || die "KERNEL_VERSION is not set in $KERNEL_MANIFEST"
[[ -n "${KERNEL_TAR_XZ_SHA256:-}" ]] || die "KERNEL_TAR_XZ_SHA256 is not set in $KERNEL_MANIFEST"
[[ -n "${KERNEL_GPG_FINGERPRINT:-}" ]] || die "KERNEL_GPG_FINGERPRINT is not set in $KERNEL_MANIFEST"
[[ -n "${KERNEL_GPG_KEY_FILE:-}" ]] || die "KERNEL_GPG_KEY_FILE is not set in $KERNEL_MANIFEST"

key_path="$ROOT/$KERNEL_GPG_KEY_FILE"
[[ -s "$key_path" ]] || die "pinned GPG key file missing: $key_path"
if grep -qi "PRIVATE KEY" "$key_path"; then
  die "refusing to use $key_path: private key material detected"
fi

cache_dir="${KERNEL_CACHE_DIR:-$OUT/upstream-$KERNEL_VERSION/cache}"
mkdir -p "$cache_dir"

tarball="$cache_dir/$KERNEL_TARBALL"
sigfile="$cache_dir/$KERNEL_SIGN_FILE"

if [[ ! -s "$tarball" ]]; then
  log "Fetching $KERNEL_URL -> $tarball"
  curl -fsSL --retry 3 -o "$tarball.tmp" "$KERNEL_URL"
  mv -f "$tarball.tmp" "$tarball"
else
  log "Using cached tarball: $tarball"
fi

if [[ ! -s "$sigfile" ]]; then
  log "Fetching $KERNEL_SIGN_URL -> $sigfile"
  curl -fsSL --retry 3 -o "$sigfile.tmp" "$KERNEL_SIGN_URL"
  mv -f "$sigfile.tmp" "$sigfile"
else
  log "Using cached signature: $sigfile"
fi

log "Verifying SHA-256 of $KERNEL_TARBALL"
actual_xz_sha="$(sha256sum "$tarball" | awk '{print $1}')"
if [[ "$actual_xz_sha" != "$KERNEL_TAR_XZ_SHA256" ]]; then
  die "SHA-256 mismatch for $tarball: expected $KERNEL_TAR_XZ_SHA256, got $actual_xz_sha"
fi

gnupg_tmp="$(mktemp -d)"
trap 'rm -rf "$gnupg_tmp"' EXIT
chmod 0700 "$gnupg_tmp"

log "Importing pinned kernel.org public key ($KERNEL_GPG_FINGERPRINT)"
GNUPGHOME="$gnupg_tmp" gpg --batch --quiet --import "$key_path"
imported_fpr="$(GNUPGHOME="$gnupg_tmp" gpg --batch --with-colons --fingerprint | awk -F: '/^fpr:/ {print $10; exit}')"
if [[ "$imported_fpr" != "$KERNEL_GPG_FINGERPRINT" ]]; then
  die "imported GPG key fingerprint mismatch: expected $KERNEL_GPG_FINGERPRINT, got ${imported_fpr:-<none>}"
fi

log "Verifying detached GPG signature over uncompressed tar stream"
status_file="$gnupg_tmp/gpg.status"
if ! xz -cd "$tarball" | GNUPGHOME="$gnupg_tmp" gpg --batch --status-file "$status_file" --verify "$sigfile" - 2>"$gnupg_tmp/gpg.stderr"; then
  cat "$gnupg_tmp/gpg.stderr" >&2
  die "GPG signature verification failed for $tarball"
fi

if ! grep -Eq "^\[GNUPG:\] VALIDSIG ${KERNEL_GPG_FINGERPRINT} " "$status_file"; then
  cat "$status_file" >&2
  die "GPG VALIDSIG does not match pinned fingerprint $KERNEL_GPG_FINGERPRINT"
fi

if [[ -n "${KERNEL_TAR_SHA256:-}" ]]; then
  log "Verifying uncompressed tar SHA-256"
  actual_tar_sha="$(xz -cd "$tarball" | sha256sum | awk '{print $1}')"
  if [[ "$actual_tar_sha" != "$KERNEL_TAR_SHA256" ]]; then
    die "uncompressed tar SHA-256 mismatch: expected $KERNEL_TAR_SHA256, got $actual_tar_sha"
  fi
fi

cat > "$cache_dir/verified.json" << JSON
{
  "kernel_version": "$KERNEL_VERSION",
  "tarball": "$KERNEL_TARBALL",
  "tar_xz_sha256": "$actual_xz_sha",
  "tar_sha256": "${KERNEL_TAR_SHA256:-}",
  "gpg_fingerprint": "$KERNEL_GPG_FINGERPRINT",
  "verified_at": "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
}
JSON
log "Verified Linux $KERNEL_VERSION source (SHA-256: $actual_xz_sha, GPG: $KERNEL_GPG_FINGERPRINT)"
