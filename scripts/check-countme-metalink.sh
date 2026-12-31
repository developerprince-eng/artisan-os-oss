#!/usr/bin/env bash
# Check that rpm-ostree countme would request metalink URLs without unresolved
# dnf variables (ADR 0008, upstream kernel flavor).
#
# rpm-ostree countme (rust/src/countme/repo.rs) replaces only $releasever and
# $basearch in each enabled repo's metalink= URL. It does not read
# /etc/dnf/vars, so any other variable such as $rltype stays literal and the
# Rocky metalink answers 404. This check applies the same substitution to the
# repo files of an image and fails if a '$' remains.
#
#   bash scripts/check-countme-metalink.sh IMAGE
#   bash scripts/check-countme-metalink.sh --dir REPO_DIR   (repo files on disk)
set -uo pipefail
# shellcheck source=scripts/lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

analyze() { # analyze DIR VERSION_ID BASEARCH
  python3 - "$1" "$2" "$3" <<'PY'
import configparser, glob, os, sys
d, version_id, basearch = sys.argv[1:4]
bad = 0
seen = 0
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
        url = metalink.replace("$releasever", version_id).replace("$basearch", basearch) + "&countme=1"
        status = "UNRESOLVED" if "$" in url else "ok"
        if "$" in url:
            bad += 1
        print(f"{status} {sec} {url}")
if seen == 0:
    print("no enabled repository with countme=1 and a metalink")
    sys.exit(1)
sys.exit(1 if bad else 0)
PY
}

if [[ "${1:-}" == "--dir" ]]; then
  [[ -d "${2:-}" ]] || die "usage: check-countme-metalink.sh --dir REPO_DIR"
  analyze "$2" "${VERSION_ID:-10.3}" "${BASEARCH:-x86_64}"
  exit $?
fi

image="${1:-}"
[[ -n "$image" ]] || die "usage: check-countme-metalink.sh IMAGE | --dir REPO_DIR"
require_tool podman
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
version_id="$(podman run --rm --network none --entrypoint /bin/sh "$image" -c '. /usr/lib/os-release; echo "$VERSION_ID"')" || die "cannot read VERSION_ID from $image"
basearch="$(podman run --rm --network none --entrypoint /bin/sh "$image" -c 'rpm --eval %{_arch}')" || die "cannot read basearch from $image"
cid="$(podman create --network none "$image")" || die "cannot create container from $image"
podman cp "$cid:/etc/yum.repos.d/." "$tmp/" >/dev/null || { podman rm -f "$cid" >/dev/null; die "cannot copy /etc/yum.repos.d from $image"; }
podman rm -f "$cid" >/dev/null
echo "image=$image version_id=$version_id basearch=$basearch"
analyze "$tmp" "$version_id" "$basearch"
rc=$?
if (( rc == 0 )); then log "countme metalink URLs resolve without literal variables"; else log "countme metalink URLs contain unresolved variables"; fi
exit $rc
