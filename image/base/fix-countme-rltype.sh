#!/usr/bin/env bash
# Remove Rocky's $rltype from the repo metalink URLs of a composed base rootfs.
# Used by both image/base/Containerfile (default Rocky) and
# image/base/Containerfile.upstream (experimental upstream kernel).
#
# rpm-ostree countme replaces only $releasever and $basearch in metalink URLs
# and never reads /etc/dnf/vars/rltype, so Rocky's $rltype (empty for stable)
# stays literal and the metalink answers 404. Because the variable is empty for
# stable, dropping it gives the URL dnf resolves. The countme timer is not
# masked or disabled.
#
# After the edit, every enabled repo with countme=1 and a metalink is checked
# the same way rpm-ostree substitutes it, and the build fails if any '$'
# variable is still unresolved (for example if a later rocky-repos release
# introduces a new variable).
#
#   fix-countme-rltype.sh ROOTFS
set -euo pipefail
root="${1:?usage: fix-countme-rltype.sh ROOTFS}"
shopt -s nullglob
repos=("$root"/etc/yum.repos.d/*.repo)
if (( ${#repos[@]} == 0 )); then
  echo "fix-countme-rltype: no repo files under $root/etc/yum.repos.d" >&2
  exit 1
fi
sed -i 's/\$rltype//g' "${repos[@]}"
if grep -q '\$rltype' "${repos[@]}"; then
  echo "fix-countme-rltype: \$rltype remains under $root/etc/yum.repos.d" >&2
  exit 1
fi
version_id="$(. "$root/usr/lib/os-release" && echo "$VERSION_ID")"
python3 - "$root/etc/yum.repos.d" "$version_id" <<'PY'
import configparser, glob, os, sys
d, version_id = sys.argv[1:3]
basearch = os.uname().machine
bad = seen = 0
for path in sorted(glob.glob(os.path.join(d, "*.repo"))):
    cp = configparser.ConfigParser(interpolation=None, strict=False)
    cp.read(path)
    for sec in cp.sections():
        enabled = cp.get(sec, "enabled", fallback="1").strip().lower() in ("1", "yes", "true", "on")
        countme = cp.get(sec, "countme", fallback="0").strip().lower() in ("1", "yes", "true", "on")
        metalink = cp.get(sec, "metalink", fallback="").strip()
        if not (enabled and countme and metalink):
            continue
        seen += 1
        url = metalink.replace("$releasever", version_id).replace("$basearch", basearch)
        if "$" in url:
            bad += 1
            print(f"fix-countme-rltype: UNRESOLVED {sec} {url}", file=sys.stderr)
        else:
            print(f"fix-countme-rltype: ok {sec} {url}")
if seen == 0:
    print("fix-countme-rltype: no enabled repository with countme=1 and a metalink", file=sys.stderr)
    sys.exit(1)
sys.exit(1 if bad else 0)
PY
