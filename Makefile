# Artisan OS build contract (blueprint §4.2). Every image target uses the
# pinned inputs in manifests/base.env and fails while gate G0 is open.
SHELL := /usr/bin/env bash
VERSION ?= $(shell cat VERSION)
GO ?= go
LDFLAGS := -s -w -X main.version=$(VERSION)
BINARIES := artisan-bootstrap artisan-host-broker artisan-os-agent

.PHONY: all build test vet lint coverage verify-base rpm os-image sbom scan sign qcow2 installer metadata test-kvm promote clean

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
	shellcheck scripts/*.sh tests/kvm/*.sh

verify-base:          ## Verify provenance, architecture, bootc label and digest
	scripts/verify-base.sh

rpm:                  ## Build (and sign) the Artisan host RPM
	scripts/build-rpms.sh

os-image: verify-base ## Build the bootable OCI candidate from pinned inputs
	scripts/build-image.sh

sbom:
	scripts/sbom-scan-sign.sh sbom
scan:
	scripts/sbom-scan-sign.sh scan
sign:
	scripts/sbom-scan-sign.sh sign

qcow2:                ## QCOW2 through the pinned image-builder adapter
	scripts/disk-image.sh qcow2

installer:            ## Installer ISO (bootc installer image type)
	scripts/disk-image.sh iso

metadata:
	scripts/release-metadata.sh

test-kvm:             ## Boot, enroll, upgrade and roll back real VMs
	tests/kvm/run.sh

promote:              ## Promote the tested digest (CHANNEL=canary|stable) without rebuilding
	scripts/promote.sh $(CHANNEL)

clean:
	rm -rf build
