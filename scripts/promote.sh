#!/usr/bin/env bash
# Promote an already tested digest to a channel without rebuilding, and
# register it with Hive so rollouts can target it. HIVE_CA_FILE names the CA
# of a cluster that made its own certificates. Usage:
#   promote.sh <channel> [release.json]
# Channels: dev, candidate, canary, stable. Tags are discovery pointers only;
# Hive rollouts always use the digest in release.json.
source "$(dirname "$0")/lib.sh"
channel="${1:-}"; meta="${2:-$OUT/release.json}"
[[ "$channel" =~ ^(dev|candidate|canary|stable)$ ]] || die "usage: $0 dev|candidate|canary|stable [release.json]"
require_tool skopeo
require_tool jq
image="$(jq -r .image "$meta")"
[[ "$image" == *@sha256:* ]] || die "release metadata image is not digest-pinned"

if [[ -n "${COSIGN_PUBLIC_KEY:-}" ]]; then
  cosign verify --key "$COSIGN_PUBLIC_KEY" --new-bundle-format=false --insecure-ignore-tlog=true "$image" >/dev/null || die "refusing to promote an unsigned image"
else
  die "COSIGN_PUBLIC_KEY is required: unsigned releases are never promoted"
fi

repo="${image%@*}"
version="$(jq -r .os_version "$meta")"
# Nodes compare versions, so a version belongs to one image for good.
label="$(skopeo inspect --config "docker://$image" | jq -r '.config.Labels["org.opencontainers.image.version"] // ""')"
[[ "$label" == "$version" ]] || die "release metadata says $version, the image says '$label'"
if released="$(skopeo inspect --format '{{.Digest}}' "docker://$repo:$version" 2>/dev/null)" && [[ "$released" != "${image#*@}" ]]; then
  die "$version was already released as $released; raise VERSION"
fi
skopeo copy --all --preserve-digests "docker://$image" "docker://$repo:$channel"
skopeo copy --all --preserve-digests "docker://$image" "docker://$repo:$version"

if [[ -n "${HIVE_URL:-}" && -n "${HIVE_TOKEN_FILE:-}" ]]; then
  name="$(jq -r '.os_version | gsub("[^a-z0-9-]"; "-")' "$meta")"
  jq --arg ch "$channel" '.channel = $ch' "$meta" |
    curl --fail-with-body -sS ${HIVE_CA_FILE:+--cacert "$HIVE_CA_FILE"} -X PUT "$HIVE_URL/api/v1/os/releases/$name" \
      -H "Authorization: Bearer $(cat "$HIVE_TOKEN_FILE")" -H 'Content-Type: application/json' --data-binary @-
  log "Registered release $name ($channel) with Hive"
fi
