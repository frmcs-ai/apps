#!/usr/bin/env bash
# MMT Studio Railway Apps (Go) — production launcher.
#
# Launches trackside FRMCS applications from dist/. Service list and
# boot order match UIC FRMCS FIS Fig 2 (v2.1.0 §1.2): Tier 1 (pki, kms)
# boots first because Tier 2+ depend on key material.
#
# Usage:
#     ./run.sh                    # start all built services
#     ./run.sh pki kms            # start a specific subset

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

DIST="$SCRIPT_DIR/dist"

# Tier-ordered default.
DEFAULT_ORDER=(pki kms vas tcms pis trackside-warning advisory-messaging cctv ato atp frmcs-bridge)

if [ $# -gt 0 ]; then
    SERVICES=("$@")
else
    SERVICES=("${DEFAULT_ORDER[@]}")
fi

PIDS=()
cleanup() {
    echo ""
    echo "[run] Stopping services..."
    for pid in "${PIDS[@]}"; do
        kill "$pid" 2>/dev/null || true
    done
    wait 2>/dev/null || true
}
trap cleanup INT TERM

for s in "${SERVICES[@]}"; do
    bin="$DIST/$s"
    if [ ! -x "$bin" ]; then
        echo "[run] Skipping $s — not built (run ./install.sh or make $s)"
        continue
    fi
    echo "[run] Starting $s..."
    "$bin" &
    PIDS+=($!)
done

if [ ${#PIDS[@]} -eq 0 ]; then
    echo "[run] No services started."
    exit 1
fi

echo "[run] Running ${#PIDS[@]} service(s). Ctrl-C to stop."
wait
