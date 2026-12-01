# crowd-analytics — station crowd safety, proposals only

The sidecar behind [CROWD-APPLICATIONS.md](../../../CROWD-APPLICATIONS.md).

```
platform vision ─┐
network (E2 KPM) ─┼─► POST /event ─► crowd.Engine ─► pending Proposals
acoustics ────────┤                    (no forwarder — cannot dispatch)
context ──────────┘                              │
                                    POST /proposals/approve  {id, who}
                                                 │  ← the human gate
                        advisory-messaging:/advisory · pis:/announce
```

## Endpoints

| Route | Purpose |
|---|---|
| `POST /event` | one fused observation for one zone → graded `Assessment` |
| `GET /proposals` | what is waiting for a human decision |
| `POST /proposals/approve` | `{id, who}` — approves **and** dispatches through the conformant services |
| `POST /proposals/reject` | `{id, who}` — closes without action |
| `GET /status` | counts, per-zone levels, pending proposals, forwarder stats |

`who` is mandatory: an approval without an operator identity is refused.

## Run

```bash
go build -o ../../dist/crowd-analytics ./cmd
../../dist/crowd-analytics \
  -status-addr 127.0.0.1:8410 \
  -zones stations.sample.json \
  -advisory-url http://127.0.0.1:8403/advisory \
  -pis-url      http://127.0.0.1:8404/announce
```

Omit a URL and that path is observe-only (`Forwarder` disabled) — the
engine still grades and proposes, nothing is sent.

## The event contract

```json
{"zone":"NDLS-FOB-1","atMs":1786000000000,
 "vision":{"people":180,"flowMps":0.2,"counterFlowRatio":0.25,"inflowPps":8},
 "network":{"devices":260,"rachRate":40},
 "acoustic":{"deviation":0.4},
 "context":{"trainsDelayed":2,"platformChange":true}}
```

Every block is optional — that is the point. With vision only it grades on
density and flow; with network only (camera blinded) it grades on a
*calibrated* estimate and says so; with neither it reports `degraded`,
never "clear".

## Tests

```bash
go test ./crowd/ -v
```

Twelve cases covering the ladder, the crush precursors, calibration
guards, network substitution, baseline poisoning resistance, degraded
honesty and the human gate (including that nothing can self-approve, an
expired proposal cannot be approved, and approval requires an identity).
