#!/usr/bin/env bash
# Release evidence: SBOM, vulnerability gate, signature and provenance.
# Usage: sbom-scan-sign.sh sbom|scan|sign
source "$(dirname "$0")/lib.sh"
ref="$(candidate_ref)"

case "${1:-}" in
  sbom)
    require_tool syft
    syft scan "registry:$ref" -o spdx-json="$OUT/sbom.spdx.json"
    sha256sum "$OUT/sbom.spdx.json" | awk '{print "sha256:"$1}' >"$OUT/sbom.digest"
    ;;
  scan)
    require_tool grype
    # Fails on High or worse unless an exception is listed (with expiry and
    # justification) in security/vulnerability-exceptions.yaml.
    grype "sbom:$OUT/sbom.spdx.json" --fail-on high \
      --config "$ROOT/security/grype.yaml" -o json >"$OUT/vulnerabilities.json"
    ;;
  sign)
    require_tool cosign
    [[ -n "${COSIGN_KEY:-}" ]] || die "COSIGN_KEY (KMS URI or key file) is required to sign"
    cosign sign --yes --key "$COSIGN_KEY" "$ref"
    cosign attest --yes --key "$COSIGN_KEY" --type spdxjson --predicate "$OUT/sbom.spdx.json" "$ref"
    if [[ -s "$OUT/provenance.json" ]]; then
      cosign attest --yes --key "$COSIGN_KEY" --type slsaprovenance --predicate "$OUT/provenance.json" "$ref"
    fi
    ;;
  *) die "usage: $0 sbom|scan|sign" ;;
esac
