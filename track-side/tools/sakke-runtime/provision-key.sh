#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
set -euo pipefail
umask 077

usage() {
  echo "usage: $0 --keygen FILE --key-file FILE [--env-file FILE]" >&2
  exit 2
}

keygen=""
key_file=""
env_file=""
while (($#)); do
  case "$1" in
    --keygen) keygen=${2:-}; shift 2 ;;
    --key-file) key_file=${2:-}; shift 2 ;;
    --env-file) env_file=${2:-}; shift 2 ;;
    *) usage ;;
  esac
done
[[ -n "$keygen" && -n "$key_file" ]] || usage
[[ -x "$keygen" ]] || { echo "missing executable: $keygen" >&2; exit 1; }
mkdir -p "$(dirname -- "$key_file")"
"$keygen" -out "$key_file"
chmod 0600 "$key_file"
if [[ -n "$env_file" ]]; then
  mkdir -p "$(dirname -- "$env_file")"
  printf 'FRMCS_SAKKE_KEY_FILE=%s\n' "$key_file" > "$env_file"
  chmod 0600 "$env_file"
  printf 'environment-file=%s\n' "$env_file"
else
  printf 'export FRMCS_SAKKE_KEY_FILE=%q\n' "$key_file"
fi