<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# ai-side — AI acceleration sidecars for the FRMCS application plane

Implements the acceleration plan in the frmcs superproject's
`docs/FRMCS-APPS-ACCELERATION.md`. Three sidecar services, one shared
runtime, three test tiers.

## Design rules (enforced by structure, gated by tests)

1. **Vital tier untouched.** ATP, KMS, PKI are never AI-augmented.
   Nothing here imports or touches a vital path.
2. **Operator-plane only.** Sidecars hold NO TS_APP/OB_APP session
   surface — this workspace deliberately does not import
   `tsapp`/`frmcsapp`. They emit exclusively through the conformant
   services' operator endpoints (`trackside-warning:/warn`,
   `advisory-messaging:/advisory`). The AI can only say things the
   spec-conformant services are already certified to transmit.
3. **Conformance survives acceleration.** The conformance suites
   re-run unchanged; the tester's `aiapps` suite adds wire-level
   evidence (matrix rows APP-AI-01..04).

## Services

| Service | Engine | Consumes | Emits via |
|---|---|---|---|
| [cctv-analytics](services/cctv-analytics) | DeepStream ([wiring](services/cctv-analytics/deepstream/README.md)) | CCTV detections (level-crossing trespass, platform edge) | FRS §11.7 `/warn` + §11.15 `/advisory` |
| [crowd-analytics](services/crowd-analytics) | DeepStream crowd counting + **network-as-sensor** (E2 KPM device counts) | platform vision, per-cell device counts/RACH, station acoustics, operational context | proposals only — dispatched via §11.15 `/advisory` + PIS `/announce` **after human approval** |
| [voice-ai](services/voice-ai) | Riva / NIM ASR ([adapter](services/voice-ai/riva/nim_asr_adapter.py)) | REC/voice call audio — **observation-only tap** | transcript records; keyword → §11.15 `/advisory` |
| [wayside-ml](services/wayside-ml) | RAPIDS cuML ([point-machine](services/wayside-ml/rapids/point_machine.py), [generic engine](services/wayside-ml/rapids/sensor_anomaly.py)) | oneM2M wayside estate (point machines, hot-box bearings) + TCMS depot diagnostics (door cycles) | §11.15 `/advisory` to depot |

Every bridge exposes the same seam: `POST /event` (engine-neutral
JSON), `GET /status`, `GET /healthz`. Engines POST there in
production; the tester injects there in tier 1 — one code path.

## The three test tiers (apps tester, suite `aiapps`)

| Tier | What it proves | Where it runs | Cases |
|---|---|---|---|
| 1 — conformance | events ride REAL conformant services' FRMCS sessions (mTLS gateway bench, wire evidence); suppression opens nothing | every build, CPU-only | TC-AI-301..308 (incl. hot-box, TCMS doors, on-board saloon CCTV) |
| 2 — engine-in-loop | real inference (DeepStream / NIM ASR / cuML) through the same seam to the same sessions | GPU/NIM box, `run.py --tag gpu` | TC-AI-311..313 |
| 3 — model quality | precision/recall, WER, AUC gates; gates proven able to FAIL | every build (bundled reference outputs); GPU regenerates | TC-AI-321..324 |

```bash
make build                       # sidecar binaries -> dist/
cd ../../mmt-studio-frmcs-apps-tester
python run.py --suite aiapps     # tiers 1+3 (tier 2 SKIPs off-GPU)
python run.py --tag gpu          # tier 2 on the GPU box
```

## Model-quality gates ([eval/](eval))

`cctv_eval.py` (detection PR ≥ 0.9/0.75) · `asr_eval.py` (WER ≤ 0.25)
· `anomaly_eval.py` (AUC ≥ 0.9) — pure-Python scoring, engine outputs
as input. A retrained model ships only after its gate passes; the
gates themselves are regression-tested (they must be able to fail).

## Operations console ([console/](console))

The visual surface of the AI plane — stdlib, zero-pip, one command:

```bash
python3 console/console.py --spawn    # bridges + console -> http://127.0.0.1:8399
```

Live cards for the three sidecars (detection decisions with warn/
suppress badges, call transcripts with safety-keyword highlighting,
anomaly scores charted against the advisory threshold) plus one-click
demo replays that drive the committed reference captures and datasets
through the REAL /event seams — the same ones the engines and the
conformance tester use. Runs entirely on CPU. Like everything here,
the console is an operator-plane observer: it reads bridge state and
injects replay events; it never touches an FRMCS session.

## Deploy

[deploy/k8s-gpu.yaml](deploy/k8s-gpu.yaml): bridges are CPU pods;
engines are GPU-scheduled containers/CronJobs beside them. Kill every
AI pod → the conformant estate is untouched (rule 2, operationally).
