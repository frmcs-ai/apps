# frmcs-bridge — oneM2M → FRMCS rule-driven bridge

A north-bound orchestrator that turns sensor events on the IoT plane
(oneM2M, served by the sibling [`mmt-m2m`](../../../../mmt-m2m/) CSE)
into FRMCS application calls (Advisory Messaging, Trackside Warning,
TCMS, PIS, …).

Sits trackside, talks HTTP only. No TS_APP session of its own; it
drives the existing trackside services via their published
`POST /<endpoint>` interfaces.

```
[mmt-m2m IN-CSE] ──notification──► [frmcs-bridge] ──HTTP POST──► [advisory-messaging /advisory]
                                          │
                                          ├──► [trackside-warning /warn]
                                          ├──► [tcms /telegram]
                                          └──► [pis /announce]
```

Bridge architecture is one-way (oneM2M → FRMCS). FRMCS data does not
flow back into oneM2M through this service — a deliberate safety
boundary so the IoT plane can never influence safety-critical bearers.

## Transport

All upstream and downstream calls are plain HTTP/HTTPS over IP. Whether
the egress leaves the box through a normal WAN port or through a 5G
infrastructure uplink (mobile + gNB + core, future deployment) is a
host-routing concern, not an application concern. The bridge binds
no special interfaces and assumes the OS routing table picks the right
egress.

## Configuration

| Flag | Purpose |
|------|---------|
| `-cse-url`               | oneM2M CSE base URL (e.g. `http://localhost:8000`) |
| `-cse-base`              | CSE Base resource (default `id-in`, matches mmt-m2m `CSE_ID`) |
| `-cse-origin`            | X-M2M-Origin header (AE-ID once registered; defaults to `-ae-rn`) |
| `-cse-token`             | Bearer token for the CSE (mmt-m2m JWT or API key) |
| `-cse-ca`                | PEM bundle for verifying the CSE TLS cert (omit for HTTP dev) |
| `-ae-rn`                 | AE resource name (default `frmcs-bridge`) |
| `-ae-api`                | AE app-ID (default `N.mmt.frmcs-bridge`) |
| `-rules-file`            | Path to a JSON rule set (see `rules.example.json`) |
| `-notify-listen`         | Bind address for inbound notifications (e.g. `:9090`) |
| `-notify-public-url`     | URL the CSE should POST to (e.g. `http://bridge.local:9090/notify`) |
| `-services-map`          | Comma list `name=url`, e.g. `advisory-messaging=http://localhost:8082,trackside-warning=http://localhost:8084` |
| `-rediscover-interval`   | How often to re-scan containers for new matches (default `60s`) |
| `-status-addr`           | Bind addr for `/healthz` + `/status` (e.g. `:8090`) |

`FRMCS_ONEM2M_CSE_TOKEN` supplies the token when `-cse-token` is omitted.
The automated Railway estate uses the environment form so ephemeral API
keys are not exposed in process command lines.

## Rule file

JSON (no YAML dep). Three parts per rule: a `source` selecting which
sensor stream to watch, optional conditions filtering events, and an
`action` describing the FRMCS call to make.

See `rules.example.json` for the full grammar and worked examples.
Highlights:

- Container patterns use MQTT-style segments: `+name` captures one
  segment under `name`, `#tail` captures the rest. Both are accessible
  in templates as `.match.<name>`.
- Conditions are declarative (`all_of` / `any_of` / `not` over leaf
  comparisons `{path, op, value}`). Operators: `eq`, `ne`, `lt`, `le`,
  `gt`, `ge`, `in`, `regex`.
- Body strings are Go `text/template` (`{{.con.celsius}}`,
  `{{.match.site}}`, `{{.labels.section}}`).
- `service` resolves through `-services-map`; the bridge POSTs the
  rendered JSON body to `{base-url}{endpoint}`.

## Running against mmt-m2m

```bash
# 1. Start mmt-m2m CSE (in the mmt-m2m repo)
python run.py

# 2. Create an admin & get a token
python scripts/create_admin.py    # follow the prompt
# copy the printed token

# 3. Start the bridge
./dist/frmcs-bridge \
  -cse-url        http://localhost:8000 \
  -cse-base       id-in \
  -cse-token      <token-from-step-2> \
  -ae-rn          frmcs-bridge \
  -rules-file     rules.example.json \
  -notify-listen  :9090 \
  -notify-public-url http://localhost:9090/notify \
  -services-map   "advisory-messaging=http://localhost:8082,trackside-warning=http://localhost:8084,tcms=http://localhost:8086,pis=http://localhost:8083" \
  -status-addr    :8090
```

Then write a ContentInstance into a matching container and watch the
bridge dispatch:

```bash
curl -X POST http://localhost:8000/id-in/wayside/hotbox/site-42/temp \
  -H "X-M2M-Origin: admin" -H "X-M2M-RI: req-1" \
  -H "Content-Type: application/json; ty=4" \
  -d '{"con": {"celsius": 118}}'
```

## Dependency status (mmt-m2m gaps tracked in APPLICATIONS.md §8.4)

- HTTP outbound notify to a subscription's `nu` URL — verify wired in
  `mmt-m2m/onem2m/resource_tree.py:_notify`. The bridge assumes
  standard HTTP push. If only the WebSocket variant is wired, a small
  patch is required on the CSE side.
- `<remoteCSE>` (Mcc) — not yet implemented; only relevant when ASN-CSEs
  on TOBA need to federate upward. The bridge itself does not require
  it.

## Tests

```
go test ./...
```

Covers the container-pattern matcher, condition evaluator, body
template renderer, and the oneM2M client against an `httptest` CSE
stub.
