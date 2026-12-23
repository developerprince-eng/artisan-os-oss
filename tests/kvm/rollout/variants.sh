#!/usr/bin/env bash
# Test images on top of a built candidate, pushed to the rollout lab's registry.
# Run through env.sh:
#   bash tests/kvm/rollout/env.sh bash tests/kvm/rollout/variants.sh BASE NAME VERSION KEY [BREAK]
# KEY signs the image: a cosign private key, or "none". BREAK=gateway makes the
# NGINX unit fail, so only the gateway's health gate notices; BREAK=hive removes
# the Hive daemon. Prints NAME and the pushed digest.
set -euo pipefail
base=$1 name=$2 version=$3 key=$4 broken=${5:-}
R=${ROLLOUT_LAB_DIR:-/var/tmp/c8b-lab}
ctx=$(mktemp -d); trap 'rm -rf "$ctx"' EXIT
case "$broken" in
  '') step=true ;;
  gateway) step="mkdir -p /usr/lib/systemd/system/nginx.service.d && printf '[Service]\nExecStartPre=/usr/bin/false\n' > /usr/lib/systemd/system/nginx.service.d/10-broken.conf" ;;
  hive) step='rm /usr/bin/podraft-daemon' ;;
  *) echo "BREAK must be gateway or hive" >&2; exit 1 ;;
esac
cat > "$ctx/Containerfile" <<IMG
FROM $base
LABEL org.opencontainers.image.version="$version"
RUN sed -i "s/^ARTISAN_OS_VERSION=.*/ARTISAN_OS_VERSION=$version/" /usr/lib/os-release && { $step; } && echo "$name" > /usr/share/artisan/lab-variant && bootc container lint
IMG
tag=host18.example.internal/artisan/os:lab-$name
podman build -q --pull=never --security-opt label=disable -t "$tag" "$ctx" >/dev/null
podman push -q --digestfile "$ctx/digest" "$tag" >/dev/null
digest=$(cat "$ctx/digest")
if [ "$key" != none ]; then
  COSIGN_PASSWORD='' cosign sign --yes --key "$key" --new-bundle-format=false --use-signing-config=false --tlog-upload=false "host18.example.internal/artisan/os@$digest" >/dev/null 2>&1
fi
echo "$digest" > "$R/digest-$name"
echo "$name $digest"
