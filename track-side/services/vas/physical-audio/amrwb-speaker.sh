#!/usr/bin/env bash
# Physical VAS AMR-WB playback sink for a controlled HIL campaign.
#
# Receives only RTP packets that the VAS has already parsed and forwarded,
# depacketises and decodes AMR-WB, plays the PCM through the selected ALSA
# speaker, and records the same decoded samples for evidence correlation.
set -euo pipefail
umask 077

listen_host="${VAS_AUDIO_LISTEN_HOST:-0.0.0.0}"
listen_port="${VAS_AUDIO_LISTEN_PORT:-40100}"
output_device="${VAS_AUDIO_OUTPUT_DEVICE:-}"
output_serial="${VAS_AUDIO_OUTPUT_SERIAL:-}"
payload_type="${VAS_AMRWB_PAYLOAD_TYPE:-97}"
duration="${VAS_AUDIO_DURATION:-45}"
evidence_root="${VAS_AUDIO_EVIDENCE_ROOT:-/var/lib/frmcs/evidence/physical-amrwb}"
campaign_id="${VAS_AUDIO_CAMPAIGN_ID:-}"
challenge="${VAS_AUDIO_WITNESS_PHRASE:-}"

usage() {
  sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
  cat <<'USAGE'

Environment/arguments:
  --listen-host ADDRESS      VAS_AUDIO_LISTEN_HOST (default 0.0.0.0)
  --listen-port PORT         VAS_AUDIO_LISTEN_PORT; use in -vas-amrwb-forward-addr
  --output ALSA_DEVICE       VAS_AUDIO_OUTPUT_DEVICE, e.g. hw:CARD=PCH,DEV=0
  --output-serial SERIAL     VAS_AUDIO_OUTPUT_SERIAL (required physical identity)
  --duration SECONDS         VAS_AUDIO_DURATION (default 45)
  --campaign-id ID           same identifier as the cab-radio capture
  --challenge PHRASE         same unique spoken phrase as the capture
  --output-root DIR          evidence root
USAGE
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --listen-host) listen_host="${2:-}"; shift 2 ;;
    --listen-port) listen_port="${2:-}"; shift 2 ;;
    --output) output_device="${2:-}"; shift 2 ;;
    --output-serial) output_serial="${2:-}"; shift 2 ;;
    --duration) duration="${2:-}"; shift 2 ;;
    --campaign-id) campaign_id="${2:-}"; shift 2 ;;
    --challenge) challenge="${2:-}"; shift 2 ;;
    --output-root) evidence_root="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

[ -n "$output_device" ] || { printf 'VAS_AUDIO_OUTPUT_DEVICE is required\n' >&2; exit 2; }
[ -n "$output_serial" ] || { printf 'VAS_AUDIO_OUTPUT_SERIAL is required\n' >&2; exit 2; }
[ -n "$campaign_id" ] || { printf 'VAS_AUDIO_CAMPAIGN_ID is required\n' >&2; exit 2; }
[ -n "$challenge" ] || { printf 'VAS_AUDIO_WITNESS_PHRASE is required\n' >&2; exit 2; }
[ "$output_device" != default ] ||
  { printf 'a controlled ALSA speaker must be selected; "default" is not evidence\n' >&2; exit 2; }
case "$campaign_id" in
  *[!A-Za-z0-9._-]*|'') printf 'campaign ID may contain only letters, digits, dot, underscore, and hyphen\n' >&2; exit 2 ;;
esac
case "$listen_port:$payload_type:$duration" in
  *[!0-9:]*|'') printf 'listen port, payload type, and duration must be unsigned integers\n' >&2; exit 2 ;;
esac
[ "$listen_port" -ge 1 ] && [ "$listen_port" -le 65535 ] ||
  { printf 'playback listen port must be 1..65535\n' >&2; exit 2; }
[ "$payload_type" -ge 96 ] && [ "$payload_type" -le 127 ] ||
  { printf 'dynamic RTP payload type must be 96..127\n' >&2; exit 2; }
[ "$duration" -gt 0 ] || { printf 'duration must be greater than zero\n' >&2; exit 2; }

for tool in gst-launch-1.0 gst-inspect-1.0 python3 timeout; do
  command -v "$tool" >/dev/null 2>&1 || { printf 'missing runtime: %s\n' "$tool" >&2; exit 1; }
done
for element in udpsrc rtpjitterbuffer rtpamrdepay avdec_amrwb audioconvert audioresample alsasink wavenc tee queue filesink; do
  gst-inspect-1.0 "$element" >/dev/null 2>&1 ||
    { printf 'missing GStreamer element: %s\n' "$element" >&2; exit 1; }
done

run_dir="$evidence_root/$campaign_id/vas-speaker"
[ ! -e "$run_dir" ] ||
  { printf 'refusing to overwrite controlled campaign directory: %s\n' "$run_dir" >&2; exit 1; }
mkdir -p "$run_dir"
decoded="$run_dir/amrwb-speaker-decoded.wav"
session="$run_dir/playback-session.json"
inspect="$run_dir/avdec-amrwb-inspect.txt"
log="$run_dir/gstreamer-playback.log"
started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
gst-inspect-1.0 avdec_amrwb >"$inspect"
codec_version="$(awk -F: '/^[[:space:]]*Version[[:space:]]*:/ {sub(/^[[:space:]]*/, "", $2); print $2; exit}' "$inspect")"
[ -n "$codec_version" ] || { printf 'cannot determine avdec_amrwb plugin version\n' >&2; exit 1; }
rtp_caps="application/x-rtp,media=(string)audio,clock-rate=(int)16000,encoding-name=(string)AMR-WB,encoding-params=(string)1,octet-align=(string)1,payload=(int)$payload_type"

printf 'Campaign %s: listen for exactly: %s\n' "$campaign_id" "$challenge"
pipeline=(
  gst-launch-1.0 -e
  udpsrc "address=$listen_host" "port=$listen_port" "caps=$rtp_caps"
  ! rtpjitterbuffer latency=80 drop-on-latency=true
  ! rtpamrdepay
  ! avdec_amrwb
  ! audioconvert
  ! audioresample
  ! "audio/x-raw,format=(string)S16LE,layout=(string)interleaved,rate=(int)16000,channels=(int)1"
  ! tee name=decoded
  decoded. ! queue ! alsasink "device=$output_device" sync=true
  decoded. ! queue ! wavenc ! filesink "location=$decoded"
)

set +e
timeout --signal=INT --kill-after=5s "${duration}s" "${pipeline[@]}" >"$log" 2>&1
rc=$?
set -e
case "$rc" in
  0|124|130) ;;
  *) printf 'AMR-WB speaker pipeline failed (rc=%s, log=%s)\n' "$rc" "$log" >&2; exit "$rc" ;;
esac
[ -s "$decoded" ] || { printf 'speaker pipeline produced no decoded WAV (log=%s)\n' "$log" >&2; exit 1; }
ended_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

python3 - "$session" "$decoded" "$inspect" "$started_at" "$ended_at"   "$campaign_id" "$challenge" "$listen_host" "$listen_port" "$output_device"   "$output_serial" "$codec_version" "$payload_type" <<'PY'
import hashlib
import json
import os
import sys

(session, decoded, inspect, started, ended, campaign, challenge, host, port,
 output_device, output_serial, codec_version, pt) = sys.argv[1:]

def digest(path):
    h = hashlib.sha256()
    with open(path, "rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()

doc = {
    "schema": "frmcs-physical-amrwb-session/v1",
    "role": "speaker-playback",
    "campaignId": campaign,
    "witnessPhrase": challenge,
    "listen": {"host": host, "port": int(port)},
    "outputDevice": output_device,
    "outputDeviceSerial": output_serial,
    "codecImplementation": "GStreamer rtpamrdepay + avdec_amrwb",
    "codecVersion": codec_version,
    "sampleRate": 16000,
    "channels": 1,
    "payloadType": int(pt),
    "playbackStartedAt": started,
    "playbackEndedAt": ended,
    "decodedAudio": {
        "path": os.path.basename(decoded),
        "sha256": digest(decoded),
        "bytes": os.path.getsize(decoded),
    },
    "codecInspector": {
        "path": os.path.basename(inspect),
        "sha256": digest(inspect),
    },
}
with open(session, "w", encoding="utf-8", newline="\n") as stream:
    json.dump(doc, stream, indent=2)
    stream.write("\n")
os.chmod(session, 0o600)
PY

printf 'Physical AMR-WB speaker session: %s\n' "$session"
printf 'A named witness must now finalize the campaign; command completion alone is not acoustic evidence.\n'
