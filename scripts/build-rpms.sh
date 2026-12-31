#!/usr/bin/env bash
# Build every RPM the image installs besides Rocky's own, on Rocky Linux 10:
# natively when already running there (CI), otherwise in a container.
#   artisan-os    this repository (bootstrap, broker, OS agent)
#   artisan-hive  podraft-daemon and podraftctl, from the pinned Hive commit
#   artisan-etcd  upstream etcd binaries, checked against a pinned SHA-256
# Signs them when an RPM signing key is configured.
source "$(dirname "$0")/lib.sh"
# shellcheck source=/dev/null
source "$ROOT/manifests/components.env"
require_tool curl

topdir="$OUT/rpmbuild"
sources="$topdir/SOURCES"
rm -rf "$topdir" "$OUT/rpms" && mkdir -p "$topdir"/{SOURCES,SPECS,RPMS,SRPMS,BUILD} "$OUT/rpms" "$OUT/cache"

# archive REPO TREEISH PREFIX FILE: file modes and line endings come from Git,
# whatever the checkout's filesystem.
archive() { git -C "$1" -c core.autocrlf=false -c core.eol=lf archive --format=tar.gz --prefix="$3/" -o "$4" "$2"; }

# This repository. Uncommitted changes are included only when asked for.
tree=HEAD
if [[ -n "$(git -C "$ROOT" status --porcelain)" ]]; then
  [[ "${ALLOW_DIRTY:-0}" == "1" ]] || die "uncommitted changes; commit them or set ALLOW_DIRTY=1 for a development build"
  # A temporary index: tracked, changed and new files, without touching yours.
  index="$(mktemp -u)"
  GIT_INDEX_FILE="$index" git -C "$ROOT" read-tree HEAD
  GIT_INDEX_FILE="$index" git -C "$ROOT" add -A
  tree="$(GIT_INDEX_FILE="$index" git -C "$ROOT" write-tree)"
  rm -f "$index"
  SOURCE_REVISION="$SOURCE_REVISION-dirty"
fi
archive "$ROOT" "$tree" "artisan-os-$OS_VERSION" "$sources/artisan-os-$OS_VERSION.tar.gz"
for spec in artisan-os artisan-hive artisan-etcd; do
  git -C "$ROOT" show "$tree:rpm/$spec.spec" >"$topdir/SPECS/$spec.spec"
done
# Patches a spec carries until its pinned source contains them, if there are any.
if git -C "$ROOT" cat-file -e "$tree:rpm/patches" 2>/dev/null; then
  git -C "$ROOT" archive "$tree" rpm/patches | tar -x -C "$sources" --strip-components=2
fi

# Hive, at exactly the pinned commit.
hive_commit="${HIVE_REF:0:12}"
if [[ -z "${HIVE_SOURCE:-}" ]]; then
  HIVE_SOURCE="$OUT/cache/hive.git"
  [[ -d "$HIVE_SOURCE" ]] || git init -q --bare "$HIVE_SOURCE"
  git -C "$HIVE_SOURCE" cat-file -e "$HIVE_REF^{commit}" 2>/dev/null ||
    git -C "$HIVE_SOURCE" fetch -q --depth 1 "$HIVE_REPO" "$HIVE_REF"
fi
git -C "$HIVE_SOURCE" cat-file -e "$HIVE_REF^{commit}" || die "$HIVE_SOURCE has no commit $HIVE_REF"
archive "$HIVE_SOURCE" "$HIVE_REF" "artisan-hive-$hive_commit" "$sources/artisan-hive-$hive_commit.tar.gz"

# etcd: fetched once, checked here and again by the spec.
etcd_tar="etcd-v$ETCD_VERSION-linux-$([[ "$ARCH" == aarch64 ]] && echo arm64 || echo amd64).tar.gz"
etcd_sha="ETCD_SHA256_$ARCH"; etcd_sha="${!etcd_sha}"
[[ -s "$OUT/cache/$etcd_tar" ]] ||
  curl -fsSL -o "$OUT/cache/$etcd_tar" "https://github.com/etcd-io/etcd/releases/download/v$ETCD_VERSION/$etcd_tar"
echo "$etcd_sha  $OUT/cache/$etcd_tar" | sha256sum -c --quiet - || { rm -f "$OUT/cache/$etcd_tar"; die "$etcd_tar does not match its pinned SHA-256"; }
cp "$OUT/cache/$etcd_tar" "$sources/"

defines=(
  --define "version $OS_VERSION" --define "source_revision $SOURCE_REVISION"
  --define "hive_version $HIVE_VERSION" --define "hive_commit $hive_commit"
  --define "etcd_version $ETCD_VERSION" --define "etcd_sha256 $etcd_sha"
)
if grep -qs '^PLATFORM_ID="platform:el10"' /etc/os-release && command -v rpmbuild >/dev/null; then
  for spec in "$topdir"/SPECS/*.spec; do rpmbuild "${defines[@]}" --define "_topdir $topdir" -ba "$spec"; done
else
  require_tool podman
  require_pinned ROCKY_IMAGE
  net_args=()
  if [[ -n "${PODMAN_NETWORK:-}" ]]; then
    net_args=(--network="$PODMAN_NETWORK")
  fi
  podman run --rm "${net_args[@]}" --security-opt=label=disable -v "$topdir:/rpmbuild" "$ROCKY_IMAGE" bash -ec '
    dnf -y -q --setopt=install_weak_deps=False install rpm-build systemd-rpm-macros golang git-core
    for spec in /rpmbuild/SPECS/*.spec; do rpmbuild "$@" --define "_topdir /rpmbuild" -ba "$spec"; done' build "${defines[@]}"
fi

find "$topdir/RPMS" -name '*.rpm' ! -name '*-debug*' -exec cp {} "$OUT/rpms/" \;
[[ "$(find "$OUT/rpms" -name '*.rpm' | wc -l)" == 3 ]] || die "expected 3 RPMs in $OUT/rpms"
if [[ -n "${RPM_SIGNING_KEY_ID:-}" ]]; then
  rpmsign --define "_gpg_name $RPM_SIGNING_KEY_ID" --addsign "$OUT"/rpms/*.rpm
else
  log "WARNING: RPM_SIGNING_KEY_ID unset; RPMs are unsigned (development only)"
fi
ls -1 "$OUT/rpms"
