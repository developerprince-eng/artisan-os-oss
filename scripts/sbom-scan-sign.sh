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
    SYFT_GOLANG_CAPTURE_SYMBOLS=all syft scan "registry:$ref" -o spdx-json="$OUT/sbom.spdx.json" -o syft-json="$OUT/sbom.syft.json"
    sha256sum "$OUT/sbom.spdx.json" | awk '{print "sha256:"$1}' >"$OUT/sbom.digest"
    ;;
  scan)
    require_tool grype
    require_tool go
    require_tool podman
    [[ -s "$OUT/sbom.syft.json" ]] || die "no SBOM to scan (run make sbom)"
    grype "sbom:$OUT/sbom.syft.json" --config "$ROOT/security/grype.yaml" -o json >"$OUT/vulnerabilities.json"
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
    # security/vulnerability-exceptions.json.
    (cd "$ROOT" && go run ./cmd/artisan-vulngate -root "$ROOT" -out "$OUT" -arch "$ARCH")
    ;;
  sign)
    require_tool cosign
    [[ -n "${COSIGN_KEY:-}" ]] || die "COSIGN_KEY (KMS URI or key file) is required to sign"
    # Nodes check signatures with containers/image, which reads the attachment
    # format only: cosign 3 would write a bundle by default and every node would
    # call the image unsigned. Nothing goes to the public transparency log: the
    # images are private and nodes trust the key alone.
    cosign sign --yes --key "$COSIGN_KEY" "${COSIGN_ATTACH[@]}" "$ref"
    cosign attest --yes --key "$COSIGN_KEY" "${COSIGN_ATTACH[@]}" --type spdxjson --predicate "$OUT/sbom.spdx.json" "$ref"
    if [[ -s "$OUT/provenance.json" ]]; then
      cosign attest --yes --key "$COSIGN_KEY" "${COSIGN_ATTACH[@]}" --type slsaprovenance --predicate "$OUT/provenance.json" "$ref"
    fi
    ;;
  *) die "usage: $0 sbom|scan|sign" ;;
esac
