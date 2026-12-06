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

LABEL org.opencontainers.image.title="Artisan OS" \
      org.opencontainers.image.version="${ARTISAN_OS_VERSION}" \
      org.opencontainers.image.revision="${SOURCE_REVISION}" \
      org.opencontainers.image.created="${BUILD_TIME}" \
      org.opencontainers.image.vendor="DeveloperPrince" \
      containers.bootc="1" \
      io.artisan.os.rocky-version="${ROCKY_VERSION}"

# Runtime packages, pinned by the versions in manifests/packages.lock (the
# make target verifies the lock against the repository metadata first).
COPY manifests/packages.txt /tmp/artisan/packages.txt
RUN --mount=type=bind,from=rpms,target=/tmp/artisan/rpms \
    set -eux; \
    dnf -y --setopt=install_weak_deps=False install $(grep -Ev '^\s*(#|$)' /tmp/artisan/packages.txt); \
    dnf -y --setopt=install_weak_deps=False install /tmp/artisan/rpms/*.rpm; \
    dnf clean all; \
    rm -rf /var/cache/dnf /var/log/dnf* /var/lib/dnf/history* /tmp/artisan

# Image-owned configuration, units, presets, sysusers and tmpfiles.
COPY rootfs/ /
COPY security/containers/policy.json /etc/containers/policy.json
COPY security/containers/registries.d/ /etc/containers/registries.d/
COPY security/hardening/sysctl.d/ /usr/lib/sysctl.d/

RUN set -eux; \
    printf 'ARTISAN_OS_VERSION=%s\nARTISAN_ROCKY_VERSION=%s\nARTISAN_BUILD_TIME=%s\n' \
        "${ARTISAN_OS_VERSION}" "${ROCKY_VERSION}" "${BUILD_TIME}" >> /usr/lib/os-release; \
    sed -i "s|@BUILD_TIME@|${BUILD_TIME}|" /usr/lib/artisan/bootstrap.json; \
    # Updates are coordinated by Hive; never by an unattended timer.
    systemctl mask bootc-fetch-apply-updates.timer bootc-fetch-apply-updates.service dnf-makecache.timer; \
    systemctl preset-all; \
    # No machine identity in the image: every install generates its own.
    rm -f /etc/machine-id /etc/ssh/ssh_host_*; \
    : > /etc/machine-id

RUN bootc container lint
