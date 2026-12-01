#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
set -euo pipefail

usage() {
  echo "usage: $0 --output DIR" >&2
  exit 2
}

output_dir=""
while (($#)); do
  case "$1" in
    --output) output_dir=${2:-}; shift 2 ;;
    *) usage ;;
  esac
done
[[ -n "$output_dir" ]] || usage

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/../../.." && pwd)
common="$repo_root/third_party/mmt-mcx"
mkdir -p "$output_dir"
output_dir=$(realpath "$output_dir")

(
  cd "$common"
  go test ./sakke ./mikey ./srtp ./cmd/sakke-check ./cmd/sakke-keygen -count=1
  go vet ./sakke ./mikey ./srtp ./cmd/sakke-check ./cmd/sakke-keygen
  CGO_ENABLED=1 go test -race ./sakke ./mikey ./srtp -count=1
  go test ./sakke -run='^$' -fuzz=FuzzParsePoint -fuzztime=10s
  CGO_ENABLED=0 go build -buildvcs=false -trimpath -o "$output_dir/sakke-check" ./cmd/sakke-check
  CGO_ENABLED=0 go build -buildvcs=false -trimpath -o "$output_dir/sakke-keygen" ./cmd/sakke-keygen
)
(
  cd "$repo_root/track-side/services/kms"
  go test ./... -count=1
  go vet ./...
  CGO_ENABLED=1 go test -race ./... -count=1
)
(
  cd "$repo_root/on-board/services/cctv"
  go test ./... -count=1
  go vet ./...
  CGO_ENABLED=1 go test -race ./... -count=1
)
chmod 0755 "$output_dir/sakke-check" "$output_dir/sakke-keygen"
"$output_dir/sakke-check" -self-test-only

revision=$(git -C "$repo_root" rev-parse HEAD 2>/dev/null || printf unknown)
check_sha=$(sha256sum "$output_dir/sakke-check" | awk '{print $1}')
keygen_sha=$(sha256sum "$output_dir/sakke-keygen" | awk '{print $1}')
printf '%s\n' \
  '{' \
  '  "schemaVersion": 1,' \
  '  "implementation": "MMT pure-Go RFC 6508",' \
  '  "parameterSet": 1,' \
  '  "rfc6508AppendixA": true,' \
  "  \"sourceRevision\": \"$revision\"," \
  "  \"sakkeCheckSHA256\": \"$check_sha\"," \
  "  \"sakkeKeygenSHA256\": \"$keygen_sha\"" \
  '}' > "$output_dir/sakke-runtime.provenance.json"
chmod 0644 "$output_dir/sakke-runtime.provenance.json"
printf 'sakke-check=%s\nsakke-keygen=%s\nprovenance=%s\n' \
  "$output_dir/sakke-check" "$output_dir/sakke-keygen" "$output_dir/sakke-runtime.provenance.json"