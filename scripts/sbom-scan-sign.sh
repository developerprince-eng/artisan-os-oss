#!/usr/bin/env bash
# Release evidence: SBOM, vulnerability gate, signature and provenance.
# Usage: sbom-scan-sign.sh sbom|scan|sign
source "$(dirname "$0")/lib.sh"
ref="$(candidate_ref)"

case "${1:-}" in
  sbom)
    require_tool syft
    # SPDX is what a release publishes and attests. The scan reads syft's own
    # format, which also says which RPM owns a file (see security/README.md).
    # With the functions linked into each Go binary, grype drops a Go advisory
    # when none of its vulnerable functions is there.
    sbom_target="${SBOM_SOURCE:-registry:$ref}"
    if [[ "$KERNEL_FLAVOR" == "upstream" && -z "${SBOM_SOURCE:-}" ]] && command -v podman >/dev/null 2>&1 && podman image exists "$ref"; then
      sbom_target="podman:$ref"
    fi
    SYFT_GOLANG_CAPTURE_SYMBOLS=all syft scan "$sbom_target" -o spdx-json="$OUT/sbom.spdx.json" -o syft-json="$OUT/sbom.syft.json"
    sha256sum "$OUT/sbom.spdx.json" | awk '{print "sha256:"$1}' >"$OUT/sbom.digest"
    ;;
  scan)
    # Refuse a wrong exceptions file before looking for tools, so the refusal
    # does not depend on what the host has installed.
    if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
      exceptions_file="${VULN_EXCEPTIONS_FILE:-$ROOT/security/vulnerability-exceptions-upstream.json}"
      [[ -f "$exceptions_file" ]] || die "upstream vulnerability exceptions file not found: $exceptions_file"
      if [[ "$(realpath "$exceptions_file")" == "$(realpath "$ROOT/security/vulnerability-exceptions.json")" ]]; then
        die "upstream flavor refuses Rocky vulnerability exceptions file ($ROOT/security/vulnerability-exceptions.json); evaluate upstream findings with their own evidence (ADR 0008)"
      fi
    fi
    require_tool grype
    require_tool go
    require_tool podman
    [[ -s "$OUT/sbom.syft.json" ]] || die "no SBOM to scan (run make sbom)"
    vulngate_args=(-root "$ROOT" -out "$OUT" -arch "$ARCH")
    scan_sbom="$OUT/sbom.syft.json"
    if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
      vulngate_args+=(-exceptions "$exceptions_file")
      # Remove only the artisan-kernel-core -> linux-kernel ownership overlap so
      # Grype matches the custom upstream kernel against NVD CPEs while keeping
      # Rocky userspace RPM ownership filtering intact.
      scan_sbom="$OUT/sbom.upstream-scan.syft.json"
      (cd "$ROOT" && go run ./cmd/artisan-kernel-delta prepare-sbom -in "$OUT/sbom.syft.json" -out "$scan_sbom")
    fi
    grype "sbom:$scan_sbom" --config "$ROOT/security/grype.yaml" -o json >"$OUT/vulnerabilities.json"
    # Every kernel module of the image, loadable or built in, for exceptions that
    # rest on one not being there. Assert exactly one kernel directory without
    # wildcard ambiguity.
    podman run --rm --entrypoint /bin/sh "$ref" -c '
      set -- /usr/lib/modules/*
      if [ "$#" -ne 1 ] || [ ! -d "$1" ]; then
        echo "error: expected exactly 1 kernel directory under /usr/lib/modules, found $#" >&2
        exit 1
      fi
      cd "$1" && cat modules.builtin && find . -name "*.ko*"' >"$OUT/kernel-modules.txt"
    # Fails on every High or Critical finding without a valid entry in
    # the flavor's vulnerability exceptions file.
    (cd "$ROOT" && go run ./cmd/artisan-vulngate "${vulngate_args[@]}")
    ;;
  sign)
    require_tool cosign
    if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
      [[ "${ALLOW_UPSTREAM_LAB_SIGN:-0}" == "1" ]] || die "upstream flavor refuses signing by default; set ALLOW_UPSTREAM_LAB_SIGN=1 with a lab-only UPSTREAM_COSIGN_KEY (ADR 0008)"
      [[ -n "${UPSTREAM_COSIGN_KEY:-}" ]] || die "UPSTREAM_COSIGN_KEY (lab-only key) is required to sign upstream images; production COSIGN_KEY is never used"
      if [[ -n "${COSIGN_KEY:-}" && "$UPSTREAM_COSIGN_KEY" == "$COSIGN_KEY" ]]; then
        die "UPSTREAM_COSIGN_KEY must not match production COSIGN_KEY"
      fi
      sign_key="$UPSTREAM_COSIGN_KEY"
    else
      [[ -n "${COSIGN_KEY:-}" ]] || die "COSIGN_KEY (KMS URI or key file) is required to sign"
      sign_key="$COSIGN_KEY"
    fi
    # Nodes check signatures with containers/image, which reads the attachment
    # format only: cosign 3 would write a bundle by default and every node would
    # call the image unsigned. Nothing goes to the public transparency log: the
    # images are private and nodes trust the key alone.
    cosign sign --yes --key "$sign_key" "${COSIGN_ATTACH[@]}" "$ref"
    cosign attest --yes --key "$sign_key" "${COSIGN_ATTACH[@]}" --type spdxjson --predicate "$OUT/sbom.spdx.json" "$ref"
    if [[ -s "$OUT/provenance.json" ]]; then
      cosign attest --yes --key "$sign_key" "${COSIGN_ATTACH[@]}" --type slsaprovenance --predicate "$OUT/provenance.json" "$ref"
    fi
    ;;
  *) die "usage: $0 sbom|scan|sign" ;;
esac
