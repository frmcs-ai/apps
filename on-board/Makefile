# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
# MMT Studio Railway Apps (Go) — On-board Makefile

SHELL      := /bin/bash
SCRIPT_DIR := $(shell pwd)

# On-board FRMCS applications per UIC FRMCS FIS Fig 2 (v2.1.0 §1.2).
# Order: VAS (blue pills) → Tier-1 critical → Tier-2 performance.
# No trackside-warning on this side — it is trackside-only.
SERVICES   := rec voice shunting safety-device atp kms pki ato tcms pis cctv advisory-messaging
MODULES    := oam db webservice libs/railway-common infrastructure/obapp-gateway $(addprefix services/,$(SERVICES))

export CGO_ENABLED := 0

.PHONY: all build test clean install run package $(SERVICES)

all: build

# ── Build every service binary into dist/ ──
build:
	@mkdir -p dist
	@echo "Building OB_APP gateway..."
	@cd infrastructure/obapp-gateway && go build -o $(SCRIPT_DIR)/dist/obapp-gateway .
	@for s in $(SERVICES); do \
		echo "Building $$s..."; \
		(cd services/$$s && go build -o $(SCRIPT_DIR)/dist/$$s ./cmd) || exit 1; \
	done
	@echo "Built: obapp-gateway $(SERVICES) -> dist/"

# ── Per-service target: make rec, make voice, ... ──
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
	@TAR_NAME=mmt-studio-railway-apps-onboard-$$(date +%Y%m%d).tar.gz; \
	tar czf dist/$$TAR_NAME \
		dist/obapp-gateway $(addprefix dist/,$(SERVICES)) \
		run.sh install.sh Makefile README.md docs/ scripts/ \
		--exclude='.git' 2>/dev/null || true; \
	echo "Package: dist/$$TAR_NAME"
