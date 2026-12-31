# Artisan OS build contract (blueprint §4.2). Every image target uses the
# pinned inputs in manifests/base.env and fails while gate G0 is open.
SHELL := /usr/bin/env bash
VERSION ?= $(shell cat VERSION)
GO ?= go
LDFLAGS := -s -w -X main.version=$(VERSION)
BINARIES := artisan-bootstrap artisan-host-broker artisan-os-agent

.PHONY: all build test vet lint coverage base-image verify-base rpm kernel-source kernel-config kernel-rpm os-image sbom scan sign qcow2 installer metadata test-disks test-kvm test-kernel-boot test-kernel-cluster test-kernel-bench test-kernel-soak dist publish-gitlab publish-github promote clean

all: test build

build:
	@mkdir -p build/bin
	@for b in $(BINARIES); do \
	  CGO_ENABLED=0 GOOS=linux $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o build/bin/$$b ./cmd/$$b || exit 1; \
	done

test:
	$(GO) test ./...

vet:
	$(GO) vet ./... && GOOS=linux $(GO) vet ./...

coverage:
	$(GO) test -coverprofile=build/coverage.out ./internal/... ./api/...
	$(GO) tool cover -func=build/coverage.out | tail -n1

lint:
	shellcheck -x -P SCRIPTDIR -S warning scripts/*.sh tests/kvm/*.sh tests/kvm/milestone/*.sh tests/kvm/e2e/*.sh tests/kvm/cluster/*.sh tests/kvm/rollout/*.sh tests/kvm/kernel-boot.sh

verify-base:          ## Verify provenance, architecture, bootc label and digest
	bash scripts/verify-base.sh

base-image:           ## Compose the Rocky 10 bootable base (rootful podman)
	bash scripts/build-base.sh

rpm:                  ## Build (and sign) the Artisan host RPM
	bash scripts/build-rpms.sh

kernel-source:        ## Fetch and GPG-verify the pinned upstream Linux kernel tarball
	bash scripts/fetch-kernel.sh

kernel-config:        ## Validate the upstream Linux kernel config against required symbols
	bash scripts/kernel-config.sh

kernel-rpm:           ## Build experimental upstream Linux kernel RPMs and SRPM
	bash scripts/build-kernel-rpms.sh

os-image: verify-base ## Build the bootable OCI candidate from pinned inputs
	bash scripts/build-image.sh

sbom:
	bash scripts/sbom-scan-sign.sh sbom
scan:
	bash scripts/sbom-scan-sign.sh scan
sign:
	bash scripts/sbom-scan-sign.sh sign

qcow2:                ## QCOW2 through the pinned image-builder adapter
	bash scripts/disk-image.sh qcow2

installer:            ## Installer ISO that asks for the disk and the users
	bash scripts/disk-image.sh iso

metadata:
	bash scripts/release-metadata.sh

test-disks:           ## Boot the QCOW2, and install from the ISO, in VMs
	bash tests/kvm/disk-images.sh

dist:                 ## Collect the image, QCOW2 and ISO with checksums
	bash scripts/publish.sh dist

publish-gitlab:       ## Upload build/dist to the GitLab package registry
	bash scripts/publish.sh gitlab

publish-github:       ## Push build/dist to GitHub Packages (ghcr.io)
	bash scripts/publish.sh github

test-kvm:             ## Boot, enroll, upgrade and roll back real VMs
	bash tests/kvm/run.sh

test-kernel-boot:      ## Experimental upstream-kernel boot test in disposable QEMU guests (KERNEL_FLAVOR=upstream IMAGE=...@sha256:...)
	bash tests/kvm/kernel-boot.sh

test-kernel-cluster:   ## Experimental upstream-kernel three-node Hive lifecycle and failure test (KERNEL_FLAVOR=upstream IMAGE=...@sha256:...)
	bash tests/kvm/kernel-cluster.sh

test-kernel-bench:     ## Experimental upstream-kernel K7 benchmarks and vulnerability delta (KERNEL_FLAVOR=upstream BASELINE_IMAGE=... UPSTREAM_IMAGE=...)
	bash tests/kvm/kernel-bench.sh

test-kernel-soak:      ## Experimental upstream-kernel K8a 1-hour three-node Hive soak test (KERNEL_FLAVOR=upstream IMAGE=...@sha256:...)
	bash tests/kvm/kernel-soak.sh

promote:              ## Promote the tested digest (CHANNEL=canary|stable) without rebuilding
	bash scripts/promote.sh $(CHANNEL)

clean:
	rm -rf build
