#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Feed the on-board CCTV service from a real Linux camera or a deterministic
# ffmpeg test source. The service reads the FIFO named by FRMCS_CCTV_FIFO.
set -euo pipefail

SOURCE="${FRMCS_CCTV_SOURCE:-/dev/video0}"
FIFO="${FRMCS_CCTV_FIFO:-/run/frmcs/cctv-camera.h264}"
CODEC="${FRMCS_CCTV_CODEC:-h264}"
SIZE="${FRMCS_CCTV_SIZE:-1280x720}"
FPS="${FRMCS_CCTV_FPS:-25}"
BITRATE="${FRMCS_CCTV_BITRATE:-2M}"
MODE="${1:-run}"
CREATED=0
CHILD=""

die() { printf 'cctv-capture: %s\n' "$*" >&2; exit 1; }
command -v ffmpeg >/dev/null 2>&1 || die "ffmpeg is required"
case "$CODEC" in h264|h265|hevc) ;; *) die "FRMCS_CCTV_CODEC must be h264 or h265" ;; esac

if [ "$SOURCE" != testsrc ] && [ ! -r "$SOURCE" ]; then
  die "camera source is not readable: $SOURCE"
fi
if [ "$MODE" = check ]; then
  printf 'source=%s codec=%s size=%s fps=%s fifo=%s\n' "$SOURCE" "$CODEC" "$SIZE" "$FPS" "$FIFO"
  exit 0
fi
[ "$MODE" = run ] || die "usage: $0 [check|run]"

install -d -m 0750 "$(dirname "$FIFO")"
if [ -e "$FIFO" ] && [ ! -p "$FIFO" ]; then
  die "refusing to replace non-FIFO path: $FIFO"
fi
if [ ! -p "$FIFO" ]; then
  mkfifo -m 0640 "$FIFO"
  CREATED=1
fi

cleanup() {
  [ -z "$CHILD" ] || kill "$CHILD" >/dev/null 2>&1 || true
  [ "$CREATED" = 0 ] || rm -f -- "$FIFO"
}
trap cleanup EXIT INT TERM

if [ "$SOURCE" = testsrc ]; then
  INPUT=(-f lavfi -re -i "testsrc2=size=$SIZE:rate=$FPS")
else
  INPUT=(-f v4l2 -framerate "$FPS" -video_size "$SIZE" -i "$SOURCE")
fi

if [ "$CODEC" = h264 ]; then
  FORMAT=h264
  if ffmpeg -hide_banner -encoders 2>/dev/null | grep -q '[[:space:]]h264_nvenc[[:space:]]'; then
    ENCODER=(h264_nvenc -preset p4 -tune ll -rc cbr -b:v "$BITRATE")
  else
    ENCODER=(libx264 -preset veryfast -tune zerolatency -b:v "$BITRATE")
  fi
else
  FORMAT=hevc
  if ffmpeg -hide_banner -encoders 2>/dev/null | grep -q '[[:space:]]hevc_nvenc[[:space:]]'; then
    ENCODER=(hevc_nvenc -preset p4 -tune ll -rc cbr -b:v "$BITRATE")
  else
    ENCODER=(libx265 -preset veryfast -tune zerolatency -b:v "$BITRATE")
  fi
fi

printf 'cctv-capture: %s -> %s (%s %s@%sfps)\n' "$SOURCE" "$FIFO" "$CODEC" "$SIZE" "$FPS"
ffmpeg -nostdin -hide_banner -loglevel warning "${INPUT[@]}" -an \
  -c:v "${ENCODER[@]}" -f "$FORMAT" -y "$FIFO" &
CHILD=$!
wait "$CHILD"
