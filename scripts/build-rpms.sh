#!/usr/bin/env bash
# Build the Artisan host RPM (bootstrap, broker, OS agent) from a source
# tarball of this tree, then sign it when an RPM signing key is configured.
source "$(dirname "$0")/lib.sh"
require_tool rpmbuild
require_tool go

topdir="$OUT/rpmbuild"
rm -rf "$topdir" && mkdir -p "$topdir"/{SOURCES,SPECS,RPMS,SRPMS,BUILD}
tarball="$topdir/SOURCES/artisan-os-$OS_VERSION.tar.gz"
git -C "$ROOT" archive --format=tar.gz --prefix="artisan-os-$OS_VERSION/" -o "$tarball" HEAD
rpmbuild --define "_topdir $topdir" --define "version $OS_VERSION" \
  --define "source_revision $SOURCE_REVISION" -ba "$ROOT/rpm/artisan-os.spec"

mkdir -p "$OUT/rpms"
find "$topdir/RPMS" -name '*.rpm' -exec cp {} "$OUT/rpms/" \;
if [[ -n "${RPM_SIGNING_KEY_ID:-}" ]]; then
  rpmsign --define "_gpg_name $RPM_SIGNING_KEY_ID" --addsign "$OUT"/rpms/*.rpm
else
  log "WARNING: RPM_SIGNING_KEY_ID unset; RPMs are unsigned (development only)"
fi
ls -1 "$OUT/rpms"
