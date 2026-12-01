#!/usr/bin/env bash
# MMT Studio Railway Apps (Go) — on-board (TOBA) first-time setup.
#
# Mirrors the track-side install.sh: checks Go, builds every on-board
# service module into dist/, then runs per-module tests.
#
# Usage:
#     ./install.sh
#
# Exit codes:
#     0  success
#     1  unsupported platform
#     2  missing system dependency
#     3  Go build failed

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

# ── Pretty output ──
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
    C_RED=$'\033[1;31m'; C_YEL=$'\033[1;33m'; C_GRN=$'\033[1;32m'
    C_CYN=$'\033[1;36m'; C_RST=$'\033[0m'
else
    C_RED=""; C_YEL=""; C_GRN=""; C_CYN=""; C_RST=""
fi
_info()  { printf '%s[install]%s %s\n' "$C_CYN" "$C_RST" "$*"; }
_ok()    { printf '%s[install]%s %s\n' "$C_GRN" "$C_RST" "$*"; }
_warn()  { printf '%s[install]%s %s\n' "$C_YEL" "$C_RST" "$*" >&2; }
_error() { printf '%s[install]%s %s\n' "$C_RED" "$C_RST" "$*" >&2; }

# ── Platform check ──
if [ "$(uname -s)" != "Linux" ]; then
    _error "Only Linux is supported."
    exit 1
fi
_info "Platform: Linux $(uname -m)"

# ── Ensure all scripts are executable ──
for _s in "$SCRIPT_DIR"/*.sh; do
    [ -f "$_s" ] && [ ! -x "$_s" ] && chmod +x "$_s"
done

# ── Check / install Go ──
if ! command -v go >/dev/null 2>&1; then
    if [ -x /usr/local/go/bin/go ]; then
        export PATH="/usr/local/go/bin:$PATH"
    else
        _error "Go not found. Install Go 1.21+ manually: https://go.dev/dl/"
        exit 2
    fi
fi
_info "Go: $(go version)"

# ── Services to build ──
# VAS blue pills, then critical green pills, then performance green pills.
SERVICES=(rec voice shunting safety-device atp kms pki ato tcms pis cctv advisory-messaging)

# ── Build each service ──
_info "[1/2] Building services..."
mkdir -p "$SCRIPT_DIR/dist"
for s in "${SERVICES[@]}"; do
    if [ -d "$SCRIPT_DIR/services/$s/cmd" ]; then
        (cd "$SCRIPT_DIR/services/$s" && go build -o "$SCRIPT_DIR/dist/$s" ./cmd) \
            || { _error "Build failed: $s"; exit 3; }
        _ok "Built dist/$s"
    else
        _warn "Skipping $s — no cmd/ yet"
    fi
done

# ── Run tests ──
_info "[2/2] Running tests..."
PASS=0; FAIL=0; FAIL_NAMES=""
for m in oam db webservice libs/railway-common "${SERVICES[@]/#/services/}"; do
    if (cd "$SCRIPT_DIR/$m" && go test -timeout 60s ./... >/dev/null 2>&1); then
        PASS=$((PASS+1))
    else
        FAIL=$((FAIL+1))
        FAIL_NAMES="$FAIL_NAMES $m"
    fi
done
if [ "$FAIL" -eq 0 ]; then
    _ok "Tests: all $PASS modules passed"
else
    _warn "Tests: $PASS passed, $FAIL failed ($FAIL_NAMES )"
fi

echo ""
_ok "Installation complete!"
_info "Run:  ./run.sh"
_info "Or:   ./dist/<service-name>"
