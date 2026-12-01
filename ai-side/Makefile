# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
# MMT Studio Railway Apps (Go) — ai-side Makefile
#
# AI acceleration sidecars. Same shape as ../track-side/Makefile;
# binaries land in dist/ where the apps tester's aiapps suite finds
# them.

SHELL      := /bin/bash
SCRIPT_DIR := $(shell pwd)

SERVICES   := cctv-analytics crowd-analytics voice-ai wayside-ml
MODULES    := libs/aibridge $(addprefix services/,$(SERVICES))

export CGO_ENABLED := 0

.PHONY: all build test vet clean $(SERVICES)

all: build

# ── Build every sidecar binary into dist/ ──
build:
	@mkdir -p dist
	@for s in $(SERVICES); do \
		echo "Building $$s..."; \
		(cd services/$$s && go build -o $(SCRIPT_DIR)/dist/$$s ./cmd) || exit 1; \
	done
	@echo "Built: $(SERVICES) -> dist/"

# ── Per-service target: make cctv-analytics, ... ──
$(SERVICES):
	@mkdir -p dist
	@cd services/$@ && go build -o $(SCRIPT_DIR)/dist/$@ ./cmd
	@echo "Built: dist/$@"

# ── Tests + vet across every module ──
test:
	@for m in $(MODULES); do \
		echo "Testing $$m..."; \
		(cd $$m && go test ./...) || exit 1; \
	done
	@echo "All tests passed."

vet:
	@for m in $(MODULES); do \
		(cd $$m && go vet ./...) || exit 1; \
	done
	@echo "Vet clean."

clean:
	rm -rf dist/*
