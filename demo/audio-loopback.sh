#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# audio-loopback.sh — the on-wire bench proof (level 2 of
# on-board/docs/PHYSICAL-AUDIO.md): a real AMR-WB codec + RTP round trip
# between two voice processes on one host, no microphone or speaker.
#
# It bypasses SIP: the receiver binds -voice-rtp-port and the sender is
# pointed straight at it via an env-injected media endpoint, so the
# whole media engine runs while call setup does not. Proves the codec,
# the RFC 4867 framing, and the RTP path carry audio end to end.
set -euo pipefail
PORT="${PORT:-40002}"
SECS="${SECS:-5}"
OUT="${OUT:-/tmp/loopback-rx.wav}"
VOICE="${VOICE:-./on-board/services/voice/voice}"

command -v ffmpeg >/dev/null || { echo "need ffmpeg (libvo_amrwbenc)"; exit 1; }
ffmpeg -hide_banner -encoders 2>/dev/null | grep -q libvo_amrwbenc \
  || { echo "ffmpeg lacks libvo_amrwbenc"; exit 1; }

echo "== receiver: RTP :$PORT -> AMR-WB -> $OUT"
FRMCS_MEDIA_REMOTE=127.0.0.1:$PORT "$VOICE" \
  -status-addr :8091 -voice-rtp-port "$PORT" \
  -audio-capture=off -audio-playback=wav -audio-wav-dir "$(dirname "$OUT")" &
RX=$!
sleep 1

echo "== sender: 1 kHz tone -> AMR-WB -> RTP 127.0.0.1:$PORT for ${SECS}s"
FRMCS_MEDIA_REMOTE=127.0.0.1:$PORT "$VOICE" \
  -status-addr :8092 -voice-rtp-port $((PORT+2)) \
  -audio-capture=tone -audio-tone-hz 1000 -audio-playback=off &
TX=$!
sleep "$SECS"

echo "== receiver media counters:"
curl -s :8091/status | python3 -c 'import json,sys; print(json.dumps(json.load(sys.stdin).get("media",{}),indent=1))' || true
kill $TX $RX 2>/dev/null || true
wait 2>/dev/null || true
ls -l "$(dirname "$OUT")"/voice-rx-*.wav 2>/dev/null | tail -1
echo "== audition the WAV; its 1 kHz Goertzel power is the objective check"
