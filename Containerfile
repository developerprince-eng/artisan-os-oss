# Artisan OS bootable container image.
#
# BASE_IMAGE must be the bootc base chosen at gate G0 (docs/adr/0001), pinned
# by digest in manifests/base.env. There is deliberately no default: an
# ordinary Rocky container image is not a bootable OS and must not be used.
#
# Build through `make os-image`, which reads the pinned inputs, builds the
# signed Artisan RPMs first and passes them in as the `rpms` build context.

ARG BASE_IMAGE
FROM ${BASE_IMAGE}

ARG ARTISAN_OS_VERSION
ARG ROCKY_VERSION
ARG BUILD_TIME
ARG SOURCE_REVISION
ARG KERNEL_FLAVOR=rocky
ARG KERNEL_RELEASE=""
ARG KERNEL_SOURCE_SHA256=""
ARG KERNEL_CONFIG_SHA256=""

LABEL org.opencontainers.image.title="Artisan OS" \
      org.opencontainers.image.version="${ARTISAN_OS_VERSION}" \
      org.opencontainers.image.revision="${SOURCE_REVISION}" \
      org.opencontainers.image.created="${BUILD_TIME}" \
      org.opencontainers.image.vendor="DeveloperPrince" \
      org.opencontainers.image.source="https://github.com/developerprince-eng/artisan-os" \
      containers.bootc="1" \
      io.artisan.os.rocky-version="${ROCKY_VERSION}" \
      io.artisan.os.kernel-flavor="${KERNEL_FLAVOR}" \
      io.artisan.os.kernel-release="${KERNEL_RELEASE}" \
      io.artisan.os.kernel-source-sha256="${KERNEL_SOURCE_SHA256}" \
      io.artisan.os.kernel-config-sha256="${KERNEL_CONFIG_SHA256}"

# Runtime packages, pinned by the versions in manifests/packages.lock (the
# make target verifies the lock against the repository metadata first).
COPY --chmod=0644 manifests/packages.txt /usr/share/artisan/packages.txt
RUN set -eux; \
    dnf -y --setopt=install_weak_deps=False install $(grep -Ev '^\s*(#|$)' /usr/share/artisan/packages.txt); \
    dnf clean all; \
    rm -rf /var/cache/* /var/log/* /var/lib/dnf /run/cloud-init

# RPMS_SHA256 is checked, and it invalidates the build cache when the RPMs
# change: the cache does not look inside a bind mount.
ARG RPMS_SHA256
RUN --mount=type=bind,from=rpms,target=/run/artisan-rpms \
    set -eux; \
    test "$(cat /run/artisan-rpms/*.rpm | sha256sum | cut -d' ' -f1)" = "${RPMS_SHA256}"; \
    dnf -y --setopt=install_weak_deps=False install /run/artisan-rpms/*.rpm; \
    dnf clean all; \
    rm -rf /var/cache/* /var/log/* /var/lib/dnf

# What Hive needs from the host (install.sh does the same on other systems):
# the gateway may reach workloads' published ports, and containers hardened
# with their own user namespace get IDs from the "containers" range.
RUN set -eux; \
    semanage boolean --noreload --modify --on httpd_can_network_connect; \
    for f in /etc/subuid /etc/subgid; do \
      grep -q '^containers:' $f || echo 'containers:2147483647:2147483648' >> $f; \
    done

# Units, presets, sysusers, tmpfiles and vendor configuration come with the
# artisan-os RPM above. Modes are explicit: a Windows checkout has none.
COPY --chmod=0644 security/containers/policy.json /usr/lib/artisan/containers-policy.json
COPY --chmod=0644 security/containers/registries.d/artisan.yaml /etc/containers/registries.d/artisan.yaml
COPY --chmod=0644 security/hardening/sysctl.d/90-artisan.conf /usr/lib/sysctl.d/90-artisan.conf

# The public keys OS releases are accepted from (security/keys/README.md), and
# the trust policy made from them; artisan-image-trust.service writes the
# policy again at every boot. Without a key the image accepts no OS update.
ARG RELEASE_KEYS_SHA256
RUN --mount=type=bind,from=release-keys,target=/run/release-keys \
    set -eux; \
    test -n "${RELEASE_KEYS_SHA256}"; \
    install -d -m0755 /usr/lib/artisan/release-keys; \
    find /run/release-keys -maxdepth 1 -name '*.pub' -exec install -m0644 -t /usr/lib/artisan/release-keys {} +; \
    artisan-bootstrap image-trust

RUN set -eux; \
    printf 'ARTISAN_OS_VERSION=%s\nARTISAN_ROCKY_VERSION=%s\nARTISAN_BUILD_TIME=%s\n' \
        "${ARTISAN_OS_VERSION}" "${ROCKY_VERSION}" "${BUILD_TIME}" >> /usr/lib/os-release; \
    # Name and logo the system and its boot menu entries show. ID and
    # VERSION_ID stay Rocky's: packages and tools key on them.
    sed -i -e "s|^PRETTY_NAME=.*|PRETTY_NAME=\"Artisan OS ${ARTISAN_OS_VERSION} (Rocky Linux ${ROCKY_VERSION})\"|" \
        -e 's|^LOGO=.*|LOGO="artisan-os"|' -e 's|^ANSI_COLOR=.*|ANSI_COLOR="0;36"|' /usr/lib/os-release; \
    grep -qx 'LOGO="artisan-os"' /usr/lib/os-release; \
    sed -i "s|@BUILD_TIME@|${BUILD_TIME}|" /usr/lib/artisan/bootstrap.json; \
    # Updates are coordinated by Hive; never by an unattended timer.
    systemctl mask bootc-fetch-apply-updates.timer bootc-fetch-apply-updates.service dnf-makecache.timer; \
    systemctl preset-all; \
    # No machine identity in the image: every install generates its own.
    rm -f /etc/machine-id /etc/ssh/ssh_host_*; \
    : > /etc/machine-id

RUN bootc container lint
