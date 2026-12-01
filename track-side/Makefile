# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
# MMT Studio Railway Apps (Go) — Top-level Makefile

SHELL      := /bin/bash
SCRIPT_DIR := $(shell pwd)

# Trackside FRMCS applications per UIC FRMCS FIS Fig 2 (v2.1.0 §1.2).
# Order: Tier 1 (security) → Tier 2 (ops/voice) → Tier 3 (video) → Tier 4 (train control).
SERVICES   := pki kms vas mcdata gms tcms pis trackside-warning advisory-messaging cctv ato atp frmcs-bridge incident-bridge mciwf
MODULES    := oam db webservice libs/railway-common $(addprefix services/,$(SERVICES))

export CGO_ENABLED := 0

.PHONY: all build test clean install run package $(SERVICES)

all: build

# ── Build every service binary into dist/ ──
build:
	@mkdir -p dist
	@for s in $(SERVICES); do \
		echo "Building $$s..."; \
		(cd services/$$s && go build -o $(SCRIPT_DIR)/dist/$$s ./cmd) || exit 1; \
	done
	@echo "Built: $(SERVICES) -> dist/"

# ── Per-service target: make pki, make kms, ... ──
$(SERVICES):
	@mkdir -p dist
	@cd services/$@ && go build -o $(SCRIPT_DIR)/dist/$@ ./cmd
	@echo "Built: dist/$@"

# ── Tests across every module ──
test:
	@for m in $(MODULES); do \
		echo "Testing $$m..."; \
		(cd $$m && go test ./...) || exit 1; \
	done
	@echo "All tests passed."

# ── Clean ──
clean:
	rm -rf dist/*

# ── Install (first-time setup) ──
install:
	./install.sh

# ── Run ──
run:
	./run.sh

# ── Package (tarball for deployment) ──
package: build
	@mkdir -p dist
	@TAR_NAME=mmt-studio-railway-apps-$$(date +%Y%m%d).tar.gz; \
	tar czf dist/$$TAR_NAME \
		$(addprefix dist/,$(SERVICES)) \
		run.sh install.sh Makefile README.md docs/ \
		--exclude='.git' 2>/dev/null || true; \
	echo "Package: dist/$$TAR_NAME"
