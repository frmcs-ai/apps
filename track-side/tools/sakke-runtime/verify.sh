#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
set -euo pipefail

usage() {
  echo "usage: $0 --bin-dir DIR [--key-file FILE]" >&2
  exit 2
}

bin_dir=""
key_file=""
while (($#)); do
  case "$1" in
    --bin-dir) bin_dir=${2:-}; shift 2 ;;
    --key-file) key_file=${2:-}; shift 2 ;;
    *) usage ;;
  esac
done
[[ -n "$bin_dir" ]] || usage
check="$bin_dir/sakke-check"
[[ -x "$check" ]] || { echo "missing executable: $check" >&2; exit 1; }
"$check" -self-test-only
if [[ -n "$key_file" ]]; then
  [[ -f "$key_file" ]] || { echo "missing key file: $key_file" >&2; exit 1; }
  "$check" -key-file "$key_file"
fi
echo "native SAKKE verification passed"