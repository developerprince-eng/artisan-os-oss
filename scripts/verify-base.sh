#!/usr/bin/env bash
# Verify the base image: pinned by digest, right architecture, bootable Rocky
# image, exactly one kernel module tree, and strict flavor/RPM ownership.
source "$(dirname "$0")/lib.sh"
require_pinned BASE_IMAGE
require_tool podman
require_tool jq

podman image exists "$BASE_IMAGE" || podman pull -q "$BASE_IMAGE"
inspect="$(podman image inspect "$BASE_IMAGE" | jq '.[0]')"
arch="$(jq -r .Architecture <<<"$inspect")"
[[ "$arch" == "${ARCH/x86_64/amd64}" || "$arch" == "${ARCH/aarch64/arm64}" ]] || die "base architecture $arch does not match $ARCH"
[[ "$(jq -r '.Labels["containers.bootc"] // empty' <<<"$inspect")" == "1" ]] || die "$BASE_IMAGE is not a bootc image (label containers.bootc=1 missing)"

label_flavor="$(jq -r '.Labels["io.artisan.os.kernel-flavor"] // empty' <<<"$inspect")"
if [[ "$KERNEL_FLAVOR" == "upstream" ]]; then
  [[ "$label_flavor" == "upstream" ]] || die "$BASE_IMAGE has io.artisan.os.kernel-flavor=${label_flavor:-<unset>}, expected upstream"
else
  [[ -z "$label_flavor" || "$label_flavor" == "rocky" ]] || die "$BASE_IMAGE has io.artisan.os.kernel-flavor=$label_flavor, expected rocky"
fi

podman run --rm -e KERNEL_FLAVOR="$KERNEL_FLAVOR" -e EXPECTED_KERNEL_RELEASE="$EXPECTED_KERNEL_RELEASE" "$BASE_IMAGE" sh -ec '
  . /usr/lib/os-release
  [ "$ID" = rocky ] || { echo "base is $ID, not rocky" >&2; exit 1; }
  set -- /usr/lib/modules/*
  [ "$#" -eq 1 ] && [ -d "$1" ] || { echo "expected exactly 1 kernel directory under /usr/lib/modules, found $#" >&2; exit 1; }
  kver="$(basename "$1")"
  for f in vmlinuz initramfs.img modules.dep modules.builtin; do
    [ -s "$1/$f" ] || { echo "missing required kernel artifact: $1/$f" >&2; exit 1; }
  done
  owner="$(rpm -qf --qf "%{NAME}" "$1/vmlinuz")"
  if [ "$KERNEL_FLAVOR" = "upstream" ]; then
    [ "$kver" = "$EXPECTED_KERNEL_RELEASE" ] || { echo "kernel release mismatch: got $kver, expected $EXPECTED_KERNEL_RELEASE" >&2; exit 1; }
    [ "$owner" = "artisan-kernel-core" ] || { echo "vmlinuz owned by $owner, expected artisan-kernel-core" >&2; exit 1; }
    for bad in kernel kernel-core kernel-modules kernel-modules-core; do
      if rpm -q "$bad" >/dev/null 2>&1; then
        echo "Rocky kernel package leaked into upstream image: $bad" >&2; exit 1
      fi
    done
  else
    [ "$owner" = "kernel-core" ] || { echo "vmlinuz owned by $owner, expected kernel-core" >&2; exit 1; }
    for bad in artisan-kernel artisan-kernel-core artisan-kernel-modules; do
      if rpm -q "$bad" >/dev/null 2>&1; then
        echo "upstream kernel package leaked into rocky image: $bad" >&2; exit 1
      fi
    done
  fi
  ls /usr/lib/bootupd/updates/*.json >/dev/null
  bootc --version' >&2 || die "$BASE_IMAGE failed bootable Rocky base verification (flavor=$KERNEL_FLAVOR)"

if [[ -n "${BASE_SIGNING_KEY:-}" ]]; then
  require_tool cosign
  cosign verify --key "$BASE_SIGNING_KEY" "$BASE_IMAGE" >/dev/null || die "base signature does not verify"
else
  log "WARNING: BASE_SIGNING_KEY unset; base signature not verified (required for release builds)"
fi
jq '{digest: .Digest, created: .Created, labels: .Labels}' <<<"$inspect" >"$OUT/base-provenance.json"
log "Base verified: $BASE_IMAGE (flavor=$KERNEL_FLAVOR)"
