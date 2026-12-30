#!/usr/bin/env bash
# Validate the Artisan OS experimental upstream kernel configuration against
# kernel/configs/required-<arch>.txt. Fails hard if any required security,
# container, storage, networking, or boot symbol is missing or mismatched.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KERNEL_MANIFEST="${KERNEL_MANIFEST:-$ROOT/manifests/kernel.env}"
# shellcheck source=/dev/null
source "$KERNEL_MANIFEST"

die() { echo "error: $*" >&2; exit 1; }
log() { echo "==> $*" >&2; }

config_file="${KERNEL_CONFIG_PATH:-$ROOT/$KERNEL_CONFIG_FILE}"
req_file="${KERNEL_REQUIRED_SYMBOLS_PATH:-$ROOT/$KERNEL_REQUIRED_SYMBOLS_FILE}"

[[ -s "$config_file" ]] || die "kernel config missing: $config_file"
[[ -s "$req_file" ]] || die "required symbols list missing: $req_file"

# Guard against accidental vendor private signing key paths in config
if grep -Eq '^CONFIG_SYSTEM_TRUSTED_KEYS=".+"' "$config_file"; then
  die "CONFIG_SYSTEM_TRUSTED_KEYS must be empty in $config_file (no vendor key paths)"
fi
# certs/signing_key.pem is the upstream default: the build generates an
# ephemeral key there. An empty value makes modules_install call sign-file
# with "./" and fail. Any other path may point at a private key.
sig_key="$(grep -E '^CONFIG_MODULE_SIG_KEY=' "$config_file" | cut -d= -f2- | tr -d '"')"
if [[ -n "$sig_key" && "$sig_key" != "certs/signing_key.pem" ]]; then
  die "CONFIG_MODULE_SIG_KEY=$sig_key in $config_file is not the generated certs/signing_key.pem"
fi

# Rocky's config embeds SBAT metadata from a distribution file (kernel.sbat)
# that upstream Linux does not ship. A non-empty path fails the bzImage link
# ("No rule to make target 'kernel.sbat'"). Upstream defines no SBAT policy.
if grep -Eq '^CONFIG_EFI_SBAT_FILE=".+"' "$config_file"; then
  die "CONFIG_EFI_SBAT_FILE must be empty in $config_file (upstream ships no SBAT file)"
fi

checked=0
failed=0

while IFS= read -r line || [[ -n "$line" ]]; do
  line="${line%%#*}"
  line="${line#"${line%%[![:space:]]*}"}"
  line="${line%"${line##*[![:space:]]}"}"
  [[ -z "$line" ]] && continue

  sym="${line%%=*}"
  expected="${line#*=}"
  checked=$((checked + 1))

  actual_line="$(grep -E "^${sym}=" "$config_file" || true)"
  if [[ -z "$actual_line" ]]; then
    echo "FAIL: missing required symbol $sym (expected $expected)" >&2
    failed=$((failed + 1))
    continue
  fi
  actual="${actual_line#*=}"

  case "$expected" in
    "y|m")
      if [[ "$actual" != "y" && "$actual" != "m" ]]; then
        echo "FAIL: $sym=$actual (expected y or m)" >&2
        failed=$((failed + 1))
      fi
      ;;
    *)
      if [[ "$actual" != "$expected" ]]; then
        echo "FAIL: $sym=$actual (expected $expected)" >&2
        failed=$((failed + 1))
      fi
      ;;
  esac
done < "$req_file"

if (( failed > 0 )); then
  die "kernel config validation failed: $failed of $checked required symbols did not match ($config_file)"
fi

cfg_sha="$(sha256sum "$config_file" | awk '{print $1}')"
log "Kernel config verified: $config_file ($checked required symbols OK, sha256:$cfg_sha)"
