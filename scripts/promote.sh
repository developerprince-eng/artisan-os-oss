#!/usr/bin/env bash
# Promote an already tested digest to a channel without rebuilding, and
# register it with Hive so rollouts can target it. Usage:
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
  cosign verify --key "$COSIGN_PUBLIC_KEY" "$image" >/dev/null || die "refusing to promote an unsigned image"
else
  die "COSIGN_PUBLIC_KEY is required: unsigned releases are never promoted"
fi

repo="${image%@*}"
skopeo copy --all --preserve-digests "docker://$image" "docker://$repo:$channel"
skopeo copy --all --preserve-digests "docker://$image" "docker://$repo:$(jq -r .os_version "$meta")"

if [[ -n "${HIVE_URL:-}" && -n "${HIVE_TOKEN_FILE:-}" ]]; then
  name="$(jq -r '.os_version | gsub("[^a-z0-9-]"; "-")' "$meta")"
  jq --arg ch "$channel" '.channel = $ch' "$meta" |
    curl --fail-with-body -sS -X PUT "$HIVE_URL/api/v1/os/releases/$name" \
      -H "Authorization: Bearer $(cat "$HIVE_TOKEN_FILE")" -H 'Content-Type: application/json' --data-binary @-
  log "Registered release $name ($channel) with Hive"
fi
