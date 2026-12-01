#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Riva / NIM ASR -> voice-ai bridge adapter.

Transcribes call audio with an NVIDIA ASR endpoint and posts the
resulting segments into the bridge's /event seam. Sources:

  --wav FILE       audio to transcribe via --asr-url (tier 2, GPU/NIM)
  --hypothesis F   pre-transcribed text file, one segment per line
                   (replay: reference-model output for tier-3 eval,
                   no ASR service needed)

--asr-url accepts one of three dialects (--dialect):
  * openai — a self-hosted NIM ASR container's OpenAI-compatible
    /v1/audio/transcriptions route (multipart upload);
  * riva   — a Riva HTTP gateway exposing /v1/asr:recognize
    (JSON base64);
  * nvcf   — NVIDIA's HOSTED models on build.nvidia.com (free with
    the Developer Program): gRPC to grpc.nvcf.nvidia.com:443 with
    function-id routing, via the nvidia-riva-client package. This is
    the no-GPU-needed path:
        nim_asr_adapter.py --dialect nvcf \
            --asr-url grpc.nvcf.nvidia.com:443 \
            --api-key $NVIDIA_API_KEY \
            --function-id <id from the model page> \
            --wav call.wav --call-id rec-1 --bridge http://...:8302

Segments are posted with monotonically increasing beginMs and
final=true (offline transcription). Streaming Riva gRPC (true partial
segments) is a documented follow-on; the bridge schema already
carries final=false partials.

Production tap: the VAS media plane duplicates RTP audio per call
(observation-only) to a recorder that hands finished WAV chunks to
this adapter. The adapter is never in the call path.
"""
import argparse
import base64
import json
import mimetypes
import os
import struct
import sys
import urllib.request
import uuid


def post_json(url, obj, headers=None, timeout=60):
    req = urllib.request.Request(
        url, data=json.dumps(obj).encode(),
        headers=dict({"Content-Type": "application/json"}, **(headers or {})))
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read() or b"{}")


def transcribe_openai(asr_url, wav_path, api_key=None, model=None,
                      language=None, timeout=120):
    """NIM /v1/audio/transcriptions (multipart/form-data upload)."""
    boundary = uuid.uuid4().hex
    with open(wav_path, "rb") as f:
        audio = f.read()
    ctype = mimetypes.guess_type(wav_path)[0] or "audio/wav"
    parts = []

    def field(name, value):
        parts.append(("--%s\r\nContent-Disposition: form-data; "
                      "name=\"%s\"\r\n\r\n%s\r\n"
                      % (boundary, name, value)).encode())

    # NVIDIA Speech NIM's local HTTP contract does not require a model
    # field because each container is model-specific.  Hosted OpenAI-style
    # gateways may require it, so include it only when the caller supplied
    # one instead of sending an empty, undocumented form field to NIM.
    if model:
        field("model", model)
    if language:
        field("language", language if "-" in language else "en-US")
    parts.append(("--%s\r\nContent-Disposition: form-data; name=\"file\"; "
                  "filename=\"%s\"\r\nContent-Type: %s\r\n\r\n"
                  % (boundary, os.path.basename(wav_path), ctype)).encode())
    parts.append(audio)
    parts.append(("\r\n--%s--\r\n" % boundary).encode())
    body = b"".join(parts)

    headers = {"Content-Type": "multipart/form-data; boundary=%s" % boundary}
    if api_key:
        headers["Authorization"] = "Bearer %s" % api_key
    req = urllib.request.Request(
        asr_url.rstrip("/") + "/v1/audio/transcriptions",
        data=body, headers=headers)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        out = json.loads(r.read())
    return [out.get("text", "").strip()]


def transcribe_riva(asr_url, wav_path, language=None, timeout=120):
    """Riva HTTP gateway /v1/asr:recognize (base64 JSON)."""
    with open(wav_path, "rb") as f:
        audio64 = base64.b64encode(f.read()).decode()
    out = post_json(asr_url.rstrip("/") + "/v1/asr:recognize", {
        "audio": audio64,
        "config": {"language_code": language or "en-US",
                   "enable_automatic_punctuation": True}},
        timeout=timeout)
    texts = []
    for res in out.get("results", []):
        alts = res.get("alternatives") or []
        if alts and alts[0].get("transcript", "").strip():
            texts.append(alts[0]["transcript"].strip())
    return texts


def nvcf_audio(wav_path):
    """Return Riva-compatible raw PCM plus its rate and channel count.

    The checked-in FLEURS smoke corpus is mono IEEE-float WAV (format 3).
    Riva's LINEAR_PCM contract does not accept that sample encoding, so
    convert it to signed PCM16 without adding an ffmpeg runtime dependency.
    Riva's offline API accepts raw audio frames, so the RIFF container is
    stripped from PCM16 input as well.
    """
    with open(wav_path, "rb") as source:
        original = source.read()
    if original[:4] != b"RIFF" or original[8:12] != b"WAVE":
        raise SystemExit("nvcf input must be a RIFF/WAVE file: %s" % wav_path)

    fmt = None
    samples = None
    offset = 12
    while offset + 8 <= len(original):
        chunk_id = original[offset:offset + 4]
        chunk_size = struct.unpack_from("<I", original, offset + 4)[0]
        chunk = original[offset + 8:offset + 8 + chunk_size]
        if chunk_id == b"fmt " and len(chunk) >= 16:
            fmt = struct.unpack_from("<HHIIHH", chunk)
        elif chunk_id == b"data":
            samples = chunk
        offset += 8 + chunk_size + (chunk_size & 1)

    if fmt is None or samples is None:
        raise SystemExit("nvcf input has no fmt/data WAV chunks: %s" % wav_path)
    audio_format, channels, rate, _byte_rate, _align, bits = fmt
    if audio_format == 1 and bits == 16:
        return samples, rate, channels
    if audio_format != 3 or bits != 32:
        raise SystemExit("unsupported NVCF WAV encoding format=%d bits=%d" %
                         (audio_format, bits))

    count = len(samples) // 4
    floats = struct.unpack("<%df" % count, samples[:count * 4])
    pcm = struct.pack("<%dh" % count, *(
        max(-32768, min(32767, round(value * 32767))) for value in floats))
    return pcm, rate, channels


def transcribe_nvcf(asr_url, wav_path, api_key, function_id,
                    language=None):
    """Hosted NVCF gRPC (build.nvidia.com models, e.g. parakeet).
    Requires the nvidia-riva-client package."""
    import riva.client

    if not api_key:
        raise SystemExit("nvcf dialect needs --api-key "
                         "(build.nvidia.com API key)")
    if not function_id:
        raise SystemExit("nvcf dialect needs --function-id (shown on "
                         "the model's build.nvidia.com page)")
    auth = riva.client.Auth(
        uri=asr_url, use_ssl=True,
        metadata_args=[["function-id", function_id],
                       ["authorization", "Bearer %s" % api_key]])
    asr = riva.client.ASRService(auth)
    # NVCF/Riva wants a BCP-47 code; expand bare "en"-style tags
    lang = language if (language and "-" in language) else "en-US"
    data, sample_rate, channels = nvcf_audio(wav_path)
    config = riva.client.RecognitionConfig(
        encoding=riva.client.AudioEncoding.LINEAR_PCM,
        sample_rate_hertz=sample_rate,
        language_code=lang,
        max_alternatives=1,
        enable_automatic_punctuation=True,
        audio_channel_count=channels)
    resp = asr.offline_recognize(data, config)
    texts = []
    for res in resp.results:
        if res.alternatives and res.alternatives[0].transcript.strip():
            texts.append(res.alternatives[0].transcript.strip())
    return texts


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--bridge", required=True,
                    help="voice-ai base URL, e.g. http://127.0.0.1:8302")
    ap.add_argument("--call-id", required=True)
    ap.add_argument("--lang", default="en")
    src = ap.add_mutually_exclusive_group(required=True)
    src.add_argument("--wav", help="audio file (needs --asr-url)")
    src.add_argument("--hypothesis",
                     help="pre-transcribed text, one segment per line")
    ap.add_argument("--asr-url", default=os.environ.get("FRMCS_AI_ASR_URL"),
                    help="ASR endpoint (default: $FRMCS_AI_ASR_URL)")
    ap.add_argument("--api-key", default=os.environ.get("FRMCS_AI_ASR_KEY"))
    ap.add_argument("--model",
                    default=os.environ.get("FRMCS_AI_ASR_MODEL",
                                           "nvidia/parakeet-ctc-1.1b-asr"))
    ap.add_argument("--dialect", choices=["openai", "riva", "nvcf"],
                    default=os.environ.get("FRMCS_AI_ASR_DIALECT", "openai"))
    ap.add_argument("--function-id",
                    default=os.environ.get("FRMCS_AI_ASR_FUNCTION"),
                    help="NVCF function id from the model's "
                          "build.nvidia.com page (nvcf dialect)")
    ap.add_argument("--source", default=os.environ.get("FRMCS_AI_ASR_SOURCE"),
                    help="provenance label written to bridge segments; "
                         "defaults to the function/model identity")
    ap.add_argument("--out", help="also write segments to this text file "
                                  "(one per line — tier-3 eval hypothesis)")
    args = ap.parse_args()

    if args.hypothesis:
        with open(args.hypothesis, encoding="utf-8") as f:
            texts = [ln.strip() for ln in f if ln.strip()]
        source = "replay:hypothesis"
    else:
        if not args.asr_url:
            print("--asr-url (or FRMCS_AI_ASR_URL) required with --wav",
                  file=sys.stderr)
            return 2
        if args.dialect == "nvcf":
            texts = transcribe_nvcf(args.asr_url, args.wav, args.api_key,
                                    args.function_id, args.lang)
        elif args.dialect == "riva":
            texts = transcribe_riva(args.asr_url, args.wav, args.lang)
        else:
            texts = transcribe_openai(args.asr_url, args.wav, args.api_key,
                                      args.model, args.lang)
        source = args.source or "asr:%s" % (
            args.function_id if args.dialect == "nvcf" else args.model)
    if not texts:
        print("no transcription produced", file=sys.stderr)
        return 1

    t = 0
    for text in texts:
        seg = {"callId": args.call_id, "lang": args.lang, "text": text,
               "beginMs": t, "endMs": t + 4000, "final": True,
               "source": source}
        resp = post_json(args.bridge.rstrip("/") + "/event", seg)
        print("-> segment @%dms (%d segs total)%s" % (
            t, resp.get("segments", 0),
            " keyword=%s" % resp["keyword"] if "keyword" in resp else ""))
        t += 5000

    if args.out:
        with open(args.out, "w", encoding="utf-8") as f:
            f.write("\n".join(texts) + "\n")
    print("adapter: %d segment(s) posted for call %s" % (len(texts),
                                                         args.call_id))
    return 0


if __name__ == "__main__":
    sys.exit(main())
