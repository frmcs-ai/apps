#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Run real DeepStream inference and materialize nvmsgconv JSONL.

The default is deliberately self-contained: DeepStream 7.1's bundled
TrafficCamNet model and sample H.264 clip.  Gst-nvinfer performs GPU
inference, Gst-nvmsgconv's new API converts the resulting object metadata,
and debug-payload-dir captures the converter's exact minimal-schema JSON.
Those payload files are validated and assembled into detections.jsonl for
TC-AI-311.  No synthetic detection is created by this program.
"""
import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


IMAGE = "nvcr.io/nvidia/deepstream:7.1-triton-multiarch"
DS_ROOT = "/opt/nvidia/deepstream/deepstream"
DEFAULT_SOURCE = DS_ROOT + "/samples/streams/sample_720p.h264"
DEFAULT_PGIE = DS_ROOT + "/samples/configs/deepstream-app/config_infer_primary.txt"
DEFAULT_MODEL = DS_ROOT + "/samples/models/Primary_Detector/resnet18_trafficcamnet_pruned.onnx"
DEFAULT_LABELS = DS_ROOT + "/samples/models/Primary_Detector/labels.txt"


def capture(argv):
    return subprocess.run(argv, check=True, capture_output=True,
                          text=True).stdout.strip()


def file_sha256(path):
    digest = hashlib.sha256()
    with open(path, "rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def artifact_sha256(original, mounted, docker_args, image):
    """Hash the exact host or container artifact consumed by the run."""
    candidate = Path(original).expanduser()
    if candidate.is_file():
        return file_sha256(candidate.resolve())
    result = capture(docker_args + ["--entrypoint", "sha256sum", image,
                                    mounted])
    digest = result.split()[0] if result else ""
    if len(digest) != 64:
        raise RuntimeError("could not SHA-256 %s inside %s: %s" %
                           (mounted, image, result))
    return digest


def container_path(value, mount_name, docker_args):
    """Mount a host file when value is local; otherwise use container path."""
    candidate = Path(value).expanduser()
    if candidate.is_file():
        resolved = candidate.resolve()
        docker_args.extend(["-v", "%s:/%s:ro" %
                            (resolved.parent, mount_name)])
        return "/%s/%s" % (mount_name, resolved.name)
    return value


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--output-dir", default="/var/run/frmcs-deepstream",
                    help="host directory for JSONL, provenance, and raw payloads")
    ap.add_argument("--output-name", default="detections.jsonl")
    ap.add_argument("--crowd-output-name", default="crowd-counts.jsonl",
                    help="person counts derived from the same nvmsgconv payloads")
    ap.add_argument("--image", default=IMAGE)
    ap.add_argument("--source", default=DEFAULT_SOURCE,
                    help="host video file or path already inside the container")
    ap.add_argument("--pgie-config", default=DEFAULT_PGIE,
                    help="host nvinfer config or path already inside the container")
    ap.add_argument("--decode-mode", choices=("hardware", "software"),
                    default="hardware",
                    help="use CPU H.264 decode when fractional/vGPU hardware "
                         "decode is unavailable; inference remains on nvinfer")
    ap.add_argument("--frame-interval", type=int, default=15,
                    help="nvmsgconv payload interval (frames)")
    ap.add_argument("--timeout", type=int, default=900)
    args = ap.parse_args()

    if args.frame_interval < 1:
        ap.error("--frame-interval must be >= 1")

    cfg_dir = Path(__file__).resolve().parent
    msgconv = cfg_dir / "msgconv_config.txt"
    if not msgconv.is_file():
        raise SystemExit("missing %s" % msgconv)

    output_dir = Path(args.output_dir).expanduser().resolve()
    output_dir.mkdir(parents=True, exist_ok=True)
    payload_dir = Path(tempfile.mkdtemp(prefix="nvmsgconv-", dir=output_dir))
    output = output_dir / args.output_name
    crowd_output = output_dir / args.crowd_output_name

    docker_args = ["docker", "run", "--gpus", "all", "--rm",
                   "-e", "NVIDIA_DRIVER_CAPABILITIES=all",
                   "-v", "%s:/cfg:ro" % cfg_dir,
                   "-v", "%s:/out" % output_dir]
    if args.decode_mode == "software":
        # The Ubuntu gst-libav closure is deliberately not image-wide: its
        # FFmpeg ABI can shadow DeepStream's NVIDIA decoder dependencies.
        # Enable the isolated closure only for the software-decode process.
        docker_args += [
            "-e", "GST_PLUGIN_PATH=/opt/ffmpeg/usr/lib/x86_64-linux-gnu/gstreamer-1.0",
            "-e", "LD_LIBRARY_PATH=/opt/ffmpeg/usr/lib/x86_64-linux-gnu:/opt/ffmpeg/lib/x86_64-linux-gnu",
        ]
    source = container_path(args.source, "frmcs-input", docker_args)
    pgie = container_path(args.pgie_config, "frmcs-pgie", docker_args)
    container_payload_dir = "/out/%s" % payload_dir.name

    # Bind the evidence to bytes, not filenames. The default clip, detector,
    # and labels are NVIDIA's versioned DeepStream 7.1 sample assets. An
    # operator-supplied clip/config is supported and receives the same proof.
    asset_proof = {
        "sourceKind": "nvidia-deepstream-7.1-sample"
        if args.source == DEFAULT_SOURCE else "operator-supplied",
        "sourceSha256": artifact_sha256(args.source, source, docker_args,
                                         args.image),
        "pgieConfigSha256": artifact_sha256(args.pgie_config, pgie,
                                             docker_args, args.image),
        "model": DEFAULT_MODEL,
        "modelSha256": artifact_sha256(DEFAULT_MODEL, DEFAULT_MODEL,
                                         docker_args, args.image),
        "labelFile": DEFAULT_LABELS,
        "labelSha256": artifact_sha256(DEFAULT_LABELS, DEFAULT_LABELS,
                                         docker_args, args.image),
        "msgconvConfigSha256": file_sha256(msgconv),
    }

    decode = ["h264parse", "!", "nvv4l2decoder", "!"]
    if args.decode_mode == "software":
        decode = ["h264parse", "!", "avdec_h264", "!", "videoconvert", "!",
                  "video/x-raw,format=RGBA", "!", "nvvideoconvert", "!",
                  "video/x-raw(memory:NVMM),format=RGBA", "!"]
    pipeline = [
        "gst-launch-1.0", "-e",
        "filesrc", "location=%s" % source, "!",
    ] + decode + ["mux.sink_0",
        "nvstreammux", "name=mux", "batch-size=1", "width=1280",
        "height=720", "batched-push-timeout=40000", "!",
        "nvinfer", "config-file-path=%s" % pgie, "!",
        "nvmsgconv", "config=/cfg/msgconv_config.txt", "payload-type=1",
        "msg2p-newapi=true", "frame-interval=%d" % args.frame_interval,
        "debug-payload-dir=%s" % container_payload_dir, "!",
        "fakesink", "sync=false",
    ]
    command = docker_args + [args.image] + pipeline
    print("running DeepStream GPU inference + Gst-nvmsgconv", flush=True)
    proc = subprocess.run(command, text=True, capture_output=True,
                          timeout=args.timeout)
    if proc.stdout:
        print(proc.stdout)
    if proc.returncode != 0:
        if proc.stderr:
            print(proc.stderr, file=sys.stderr)
        return proc.returncode

    payloads = []
    object_count = 0
    crowd_frames = []
    person_count = 0
    for path in sorted(p for p in payload_dir.rglob("*") if p.is_file()):
        text = path.read_text(encoding="utf-8").strip()
        if not text:
            continue
        try:
            payload = json.loads(text)
        except ValueError as exc:
            raise SystemExit("invalid nvmsgconv payload %s: %s" % (path, exc))
        if not isinstance(payload, dict) or "sensorId" not in payload:
            raise SystemExit("unexpected nvmsgconv schema in %s" % path)
        objects = payload.get("objects", [])
        object_count += len(objects)
        people = sum(
            1 for obj in objects
            if any(field.strip().lower() == "person"
                   for field in str(obj).split("|")))
        person_count += people
        crowd_frames.append({"people": people, "flowMps": 1.0,
                             "counterFlowRatio": 0.0, "inflowPps": 0.0})
        payloads.append(payload)

    if not payloads or object_count == 0:
        raise SystemExit("nvmsgconv produced no object-bearing payloads")

    temporary = output.with_suffix(output.suffix + ".tmp")
    with temporary.open("w", encoding="utf-8", newline="\n") as stream:
        for payload in payloads:
            stream.write(json.dumps(payload, separators=(",", ":")) + "\n")
    os.replace(temporary, output)

    if person_count == 0:
        raise SystemExit("nvmsgconv produced no person detections for crowd counting")
    crowd_temporary = crowd_output.with_suffix(crowd_output.suffix + ".tmp")
    with crowd_temporary.open("w", encoding="utf-8", newline="\n") as stream:
        for frame in crowd_frames:
            stream.write(json.dumps(frame, separators=(",", ":")) + "\n")
    os.replace(crowd_temporary, crowd_output)

    provenance = {
        "schema": "frmcs-deepstream-provenance/v1",
        "engine": "nvidia-deepstream:gst-nvinfer+gst-nvmsgconv",
        "containerImage": args.image,
        "containerImageId": capture(
            ["docker", "image", "inspect", "--format", "{{.Id}}", args.image]),
        "gpu": capture(["nvidia-smi", "--query-gpu=name",
                        "--format=csv,noheader"]),
        "driver": capture(["nvidia-smi", "--query-gpu=driver_version",
                           "--format=csv,noheader"]),
        "source": args.source,
        **asset_proof,
        "decodeMode": args.decode_mode,
        "pgieConfig": args.pgie_config,
        "msgconvConfig": str(msgconv),
        "payloadCount": len(payloads),
        "objectCount": object_count,
        "jsonl": str(output),
        "crowdJsonl": str(crowd_output),
        "crowdFrameCount": len(crowd_frames),
        "crowdPersonCount": person_count,
        "rawPayloadDirectory": str(payload_dir),
        "completedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    }
    provenance_path = Path(str(output) + ".provenance.json")
    provenance_path.write_text(json.dumps(provenance, indent=2) + "\n",
                               encoding="utf-8")
    print("jsonl=%s payloads=%d objects=%d" %
          (output, len(payloads), object_count))
    print("crowd_jsonl=%s frames=%d people=%d" %
          (crowd_output, len(crowd_frames), person_count))
    print("provenance=%s" % provenance_path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
