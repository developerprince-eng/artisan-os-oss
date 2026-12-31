# Pinned EL10 kernel RPM builder container (ADR 0008, K2).
# Built from the digest-pinned Rocky Linux 10 base image in manifests/kernel.env.
# Never holds private signing keys.
ARG KERNEL_BUILDER_BASE_IMAGE
FROM ${KERNEL_BUILDER_BASE_IMAGE}

RUN dnf -y --setopt=install_weak_deps=False install \
      gcc \
      binutils \
      make \
      bison \
      flex \
      bc \
      perl \
      perl-interpreter \
      elfutils-libelf-devel \
      openssl \
      openssl-devel \
      dwarves \
      rpm-build \
      rpm-sign \
      createrepo_c \
      dracut \
      kmod \
      xz \
      zstd \
      tar \
      gzip \
      diffutils \
      findutils \
      cpio \
      rsync \
      python3 \
      jq \
      git-core \
      gnupg2 && \
    dnf clean all

WORKDIR /rpmbuild
