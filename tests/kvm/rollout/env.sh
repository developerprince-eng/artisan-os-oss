#!/usr/bin/env bash
# The release registry of the rollout lab, sourced by the other scripts or run as
#   bash tests/kvm/rollout/env.sh COMMAND...
# to run COMMAND where host18.example.internal is this host. Only that process
# sees the name and its certificate: a private mount namespace has its own
# /etc/hosts and certs.d, and the host's files stay as they are.
set -euo pipefail
R=${ROLLOUT_LAB_DIR:-/var/tmp/c8b-lab}
export PATH="$R/tools/bin:$PATH"
REGISTRY=host18.example.internal

registry_up() {
  install -d -m 0700 "$R/registry" "$R/registry/data"
  cd "$R/registry"
  if [ ! -s ca.key ]; then
    openssl ecparam -name prime256v1 -genkey -noout -out ca.key
    openssl req -x509 -new -key ca.key -sha256 -days 30 -subj "/CN=Artisan OS rollout lab CA (not for real use)" \
      -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign" -out ca.crt
    openssl ecparam -name prime256v1 -genkey -noout -out tls.key
    openssl req -new -key tls.key -subj "/CN=$REGISTRY" | openssl x509 -req -CA ca.crt -CAkey ca.key -CAcreateserial -days 30 -sha256 \
      -extfile <(printf 'basicConstraints=critical,CA:FALSE\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:%s\n' "$REGISTRY") -out tls.crt 2>/dev/null
  fi
  podman container exists c8b-registry && podman start c8b-registry >/dev/null ||
    podman run -d --name c8b-registry --pull=never --security-opt label=disable -p 127.0.0.1:443:5000 -v "$R/registry:/r:ro" -v "$R/registry/data:/var/lib/registry" \
      -e REGISTRY_HTTP_TLS_CERTIFICATE=/r/tls.crt -e REGISTRY_HTTP_TLS_KEY=/r/tls.key docker.io/library/registry:2 >/dev/null
  for _ in $(seq 1 50); do
    curl -fsS --cacert ca.crt --resolve "$REGISTRY:443:127.0.0.1" -o /dev/null "https://$REGISTRY/v2/" 2>/dev/null && return
    sleep 0.2
  done
  echo "the registry does not answer; see: podman logs c8b-registry" >&2; return 1
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  registry_up
  install -d "$R/ns/certs.d/$REGISTRY"
  cp "$R/registry/ca.crt" "$R/ns/certs.d/$REGISTRY/ca.crt"
  { cat /etc/hosts; echo "127.0.0.1 $REGISTRY"; } > "$R/ns/hosts"
  cat /etc/pki/tls/certs/ca-bundle.crt "$R/registry/ca.crt" > "$R/ns/ca-bundle.crt"
  export SSL_CERT_FILE="$R/ns/ca-bundle.crt" GRYPE_DB_CACHE_DIR="$R/tools/grype-db" GRYPE_DB_AUTO_UPDATE=false GRYPE_CHECK_FOR_APP_UPDATE=false SYFT_CHECK_FOR_APP_UPDATE=false
  cd "${WORKDIR:-$PWD}" 2>/dev/null || cd /
  exec unshare -m bash -c 'mount --bind "$0/ns/hosts" /etc/hosts && mount --bind "$0/ns/certs.d" /etc/containers/certs.d && exec "$@"' "$R" "$@"
fi
