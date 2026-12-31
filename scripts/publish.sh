#!/usr/bin/env bash
# Publish a build: the bootable image, the QCOW2 and the installer ISO.
#   publish.sh dist      collect them in $OUT/dist with checksums and release.json
#   publish.sh gitlab    upload $OUT/dist to the GitLab package registry, and the
#                        image to the project's container registry if it has one
#   publish.sh fetch     download $OUT/dist again from the GitLab package registry
#   publish.sh github    push everything to GitHub Packages (ghcr.io)
#
# CHANNEL is "latest" (a build of the default branch) or "vX.Y.Z" (a release;
# it must match VERSION). In a GitLab job it follows the branch or tag.
#
# GitLab: CI_API_V4_URL, CI_PROJECT_ID and CI_JOB_TOKEN, as in every job. By
#   hand: GITLAB_TOKEN_FILE, a file with a token of scope `api`.
# GitHub: GHCR_USER and GHCR_TOKEN (scope write:packages), or a `skopeo login
#   ghcr.io` made before; GHCR_REPOSITORY and GHCR_SOURCE say where.
source "$(dirname "$0")/lib.sh"
if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
  die "experimental upstream kernel flavor cannot be published to GitLab Packages or GitHub Packages (ADR 0008)"
fi
require_tool jq
require_tool curl
[[ "$OS_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "VERSION is not X.Y.Z: $OS_VERSION"
CHANNEL="${CHANNEL:-${CI_COMMIT_TAG:-latest}}"
[[ "$CHANNEL" == latest || "$CHANNEL" == "v$OS_VERSION" ]] || die "channel $CHANNEL does not match VERSION $OS_VERSION"

dist="$OUT/dist"
name="artisan-os-$OS_VERSION-$ARCH"
archive="$name.oci.tar"
api="${CI_API_V4_URL:-https://gitlab.developer.co.zw/api/v4}/projects/${CI_PROJECT_ID:-developerprince%2Fartisan-os}"
packages="$api/packages/generic/artisan-os/$CHANNEL"
GHCR_REPOSITORY="${GHCR_REPOSITORY:-ghcr.io/developerprince-eng/artisan-os}"
GHCR_SOURCE="${GHCR_SOURCE:-https://github.com/developerprince-eng/artisan-os}"
tag="${CHANNEL#v}"

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
gitlab() { # gitlab CURL-ARGS...: the token goes through a file, never the command line
  if [[ -n "${CI_JOB_TOKEN:-}" ]]; then (umask 077; printf 'JOB-TOKEN: %s' "$CI_JOB_TOKEN" >"$tmp/header")
  elif [[ -s "${GITLAB_TOKEN_FILE:-}" ]]; then (umask 077; printf 'PRIVATE-TOKEN: %s' "$(tr -d '[:space:]' <"$GITLAB_TOKEN_FILE")" >"$tmp/header")
  else die "no GitLab token: set GITLAB_TOKEN_FILE"; fi
  curl --fail-with-body -sS --retry 3 -H "@$tmp/header" "$@"
}
verify() { (cd "$dist" && sha256sum -c --quiet SHA256SUMS) || die "$dist does not match its checksums"; }
image_digest() { jq -er .image_digest "$dist/release.json"; }
push_image() { # push_image REPOSITORY: the same digest everywhere
  skopeo copy --quiet --preserve-digests "oci-archive:$dist/$archive" "docker://$1:$tag"
  [[ "$(skopeo inspect --format '{{.Digest}}' "docker://$1:$tag")" == "$(image_digest)" ]] || die "$1:$tag has another digest"
  log "Pushed $1:$tag@$(image_digest)"
}

case "${1:-}" in
  dist)
    require_tool podman
    require_tool skopeo
    for t in qcow2 iso; do
      [[ "$(jq -r .source_digest "$OUT/$t/artifact.json" 2>/dev/null)" == "$(cat "$OUT/image.digest")" ]] ||
        die "$OUT/$t was not made from the current image (run make qcow2 installer)"
    done
    rm -rf "$dist" && mkdir -p "$dist"
    ln "$OUT/qcow2/$name.qcow2" "$OUT/iso/$name.iso" "$dist/"
    skopeo copy --quiet --dest-compress "containers-storage:$RELEASE_REPOSITORY:$OS_VERSION-candidate" "oci-archive:$dist/$archive"
    cp "$OUT/base-packages.txt" "$dist/base-packages.txt"
    (cd "$dist" && sha256sum -- * >SHA256SUMS)
    # The fields the DeveloperPrince website reads from every product, plus ours.
    (cd "$dist" && for f in *; do jq -n --arg n "$f" --argjson s "$(stat -c %s "$f")" --arg h "$(sha256sum "$f" | cut -d' ' -f1)" \
      '{name: $n, size: $s, sha256: $h}'; done) | jq -s \
      --arg version "v$OS_VERSION" --arg channel "$([[ "$CHANNEL" == latest ]] && echo edge || echo stable)" \
      --arg commit "$SOURCE_REVISION" --arg ref "${CI_COMMIT_REF_NAME:-}" --arg built "$BUILD_TIME" \
      --arg base "$packages" --arg project "${CI_PROJECT_URL:-https://gitlab.developer.co.zw/developerprince/artisan-os}" \
      --arg rocky "$ROCKY_VERSION" --arg arch "$ARCH" \
      --arg digest "$(skopeo inspect --format '{{.Digest}}' "oci-archive:$dist/$archive")" \
      '{product: "artisan-os", title: "Artisan OS", version: $version, channel: $channel, commit: $commit, ref: $ref,
        builtAt: $built, baseUrl: $base, project: $project, rocky_version: $rocky, architecture: $arch,
        image_digest: $digest, files: .}' >"$tmp/release.json"
    mv "$tmp/release.json" "$dist/release.json"
    ls -l "$dist" ;;
  gitlab)
    verify
    for f in "$dist"/*; do
      log "Uploading $(basename "$f") to artisan-os/$CHANNEL"
      gitlab --upload-file "$f" "$packages/$(basename "$f")" >/dev/null
    done
    if [[ -n "${CI_REGISTRY_IMAGE:-}" ]]; then
      require_tool skopeo
      skopeo login -u "$CI_REGISTRY_USER" --password-stdin "$CI_REGISTRY" <<<"$CI_REGISTRY_PASSWORD"
      push_image "$CI_REGISTRY_IMAGE"
    else
      log "No container registry in this GitLab project: the image is there as $archive"
    fi ;;
  fetch)
    rm -rf "$dist" && mkdir -p "$dist"
    gitlab -o "$dist/SHA256SUMS" "$packages/SHA256SUMS"
    for f in release.json $(awk '{print $2}' "$dist/SHA256SUMS"); do gitlab -o "$dist/$f" "$packages/$f"; done
    verify ;;
  github)
    verify
    require_tool podman
    require_tool skopeo
    if [[ -n "${GHCR_TOKEN:-}" ]]; then
      export REGISTRY_AUTH_FILE="$tmp/auth.json"
      skopeo login -u "${GHCR_USER:?}" --password-stdin ghcr.io <<<"$GHCR_TOKEN"
    fi
    push_image "$GHCR_REPOSITORY"
    for t in qcow2 iso; do
      ref="$GHCR_REPOSITORY/$t:$tag"
      podman artifact rm "$ref" >/dev/null 2>&1 || true
      podman artifact add --type "application/vnd.artisan-os.$t" \
        --annotation org.opencontainers.image.source="$GHCR_SOURCE" \
        --annotation org.opencontainers.image.version="$OS_VERSION" "$ref" "$dist/$name.$t" >/dev/null
      podman artifact push --quiet "$ref"
      podman artifact rm "$ref" >/dev/null
      log "Pushed $ref"
    done ;;
  *) die "usage: $0 dist|gitlab|fetch|github" ;;
esac
