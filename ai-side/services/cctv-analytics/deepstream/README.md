# DeepStream engine wiring — cctv-analytics

The bridge never links DeepStream: the engine runs as its own
container and detections cross the `/event` seam via
[adapter.py](adapter.py). That keeps the Go sidecar CGO-free and lets
the same bridge run against replay files (tier 1/3) or live inference
(tier 2).

## Reproducible tier-2 wiring (GPU box)

The full AWS lifecycle is automated by the superproject's
`deploy/aws/gpu-apps-run.sh`; use the manual stages below only when
developing this adapter on an already-running GPU box.

1. Build the pinned derivative. It isolates Ubuntu's gst-libav/FFmpeg ABI
   under `/opt/ffmpeg`, which lets fractional GRID profiles use CPU H.264
   decode without replacing DeepStream's NVIDIA libraries:

   ```bash
   docker build -f Dockerfile.tier2 \
     -t frmcs/deepstream:7.1-tier2-libs .
   ```

2. Generate a fresh engine-in-the-loop artifact:

   ```bash
   python3 run_tier2.py --output-dir /var/run/frmcs-deepstream \
     --image frmcs/deepstream:7.1-tier2-libs
   ```

   This uses the container's bundled TrafficCamNet ONNX model and
   `sample_720p.h264`, so no private asset download is required. The
   GPU path is `nvv4l2decoder -> nvstreammux -> nvinfer -> nvmsgconv`.
   `nvmsgconv` writes its real minimal-schema payloads to a unique raw
   payload directory; the runner validates and assembles them as
   `/var/run/frmcs-deepstream/detections.jsonl`. It also writes
   `detections.jsonl.provenance.json` with the image ID, GPU, driver,
   model/source, and object counts.

   Full GPUs use the default hardware decoder. Fractional profiles such as
   `NVIDIA L4-3Q` do not expose NVDEC; pass `--decode-mode software` there.
   That changes only H.264 decode: `nvvideoconvert`, TensorRT `nvinfer`,
   and `nvmsgconv` remain in the NVIDIA pipeline, and the provenance records
   the selected decode mode.

3. Feed the bridge:

   ```bash
   python3 adapter.py \
     --source /var/run/frmcs-deepstream/detections.jsonl --follow \
                      --bridge http://127.0.0.1:8301
   ```

The tier-2 testcase (`TC-AI-311`) drives exactly this chain:

```bash
export FRMCS_AI_DS_JSONL=/var/run/frmcs-deepstream/detections.jsonl
export FRMCS_AI_DS_PROVENANCE=$FRMCS_AI_DS_JSONL.provenance.json
export FRMCS_AI_DS_ZONES=$PWD/zones.sample.json
python3 run.py --id TC-AI-311
```

For a site clip and detector, pass an elementary H.264 file to
`--source` and its Gst-nvinfer configuration to `--pgie-config`. The
production [ds-lc-demo.txt](ds-lc-demo.txt) remains the RTSP/PeopleNet
deployment template; its model paths and camera URL must be supplied by
the site. It uses the supported `debug-payload-dir`
output plus [payload_collector.py](payload_collector.py), because the
DeepStream 7.1 container does not contain a file protocol adapter for
`nvmsgbroker`.

## Replay wiring (any box)

```bash
python3 adapter.py --source samples/lc-cam-01.replay.jsonl \
                   --bridge http://127.0.0.1:8301
```

[samples/lc-cam-01.replay.jsonl](samples/lc-cam-01.replay.jsonl) was
produced by a reference PeopleNet 2.6 run and doubles as the tier-3
evaluation input (labels in `../../eval/golden/cctv-labels.jsonl`).
