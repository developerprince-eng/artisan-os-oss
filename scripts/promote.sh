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
[[ -s "$meta" ]] || die "release metadata not found: $meta"
require_tool jq

meta_flavor="$(jq -r '.kernel_flavor // empty' "$meta")"
image="$(jq -r .image "$meta")"
[[ "$image" == *@sha256:* ]] || die "release metadata image is not digest-pinned"
repo="${image%@*}"

is_upstream=0
if [[ "$KERNEL_FLAVOR" == "upstream" || "$meta_flavor" == "upstream" ]]; then
  is_upstream=1
fi

if [[ "$is_upstream" == "1" ]]; then
  if [[ "$channel" == "canary" || "$channel" == "stable" ]]; then
    die "experimental upstream kernel images cannot be promoted to $channel (ADR 0008)"
  fi
  if [[ "$repo" == "$ROCKY_RELEASE_REPOSITORY" ]]; then
    die "refusing to promote upstream kernel image into Rocky release repository ($ROCKY_RELEASE_REPOSITORY)"
  fi
fi

require_tool skopeo

if [[ "$is_upstream" == "1" ]]; then
  if [[ -n "${UPSTREAM_COSIGN_PUBLIC_KEY:-}" ]]; then
    if [[ -n "${COSIGN_PUBLIC_KEY:-}" && "$UPSTREAM_COSIGN_PUBLIC_KEY" == "$COSIGN_PUBLIC_KEY" ]]; then
      die "UPSTREAM_COSIGN_PUBLIC_KEY must not match production COSIGN_PUBLIC_KEY"
    fi
    cosign verify --key "$UPSTREAM_COSIGN_PUBLIC_KEY" --new-bundle-format=false --insecure-ignore-tlog=true "$image" >/dev/null || die "refusing to promote an unsigned upstream image"
  else
    die "UPSTREAM_COSIGN_PUBLIC_KEY is required for lab promotion of upstream kernel images (production COSIGN_PUBLIC_KEY is not accepted)"
  fi
elif [[ -n "${COSIGN_PUBLIC_KEY:-}" ]]; then
  cosign verify --key "$COSIGN_PUBLIC_KEY" --new-bundle-format=false --insecure-ignore-tlog=true "$image" >/dev/null || die "refusing to promote an unsigned image"
else
  die "COSIGN_PUBLIC_KEY is required: unsigned releases are never promoted"
fi

version="$(jq -r .os_version "$meta")"
cfg="$(skopeo inspect --config "docker://$image")"
img_flavor="$(jq -r '.config.Labels["io.artisan.os.kernel-flavor"] // ""' <<<"$cfg")"
if [[ "$img_flavor" == "upstream" ]]; then
  if [[ "$channel" == "canary" || "$channel" == "stable" ]]; then
    die "image carries io.artisan.os.kernel-flavor=upstream and cannot be promoted to $channel (ADR 0008)"
  fi
  if [[ "$repo" == "$ROCKY_RELEASE_REPOSITORY" ]]; then
    die "refusing to promote upstream-labeled image into Rocky release repository ($ROCKY_RELEASE_REPOSITORY)"
  fi
  [[ "$is_upstream" == "1" ]] || die "refusing to promote upstream-labeled image under KERNEL_FLAVOR=$KERNEL_FLAVOR"
elif [[ "$is_upstream" == "1" ]]; then
  die "expected io.artisan.os.kernel-flavor=upstream on $image, got '${img_flavor:-<unset>}'"
fi

# Nodes compare versions, so a version belongs to one image for good.
label="$(jq -r '.config.Labels["org.opencontainers.image.version"] // ""' <<<"$cfg")"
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
