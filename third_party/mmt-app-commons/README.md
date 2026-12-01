<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# mmt-app-commons — shared application-plane commons

Module `github.com/makemytechnology/mmt-app-commons`. The application
commons of the MMT Studio product family: what an application plane
needs *above* the MCX protocol commons (`mmt-mcx`) and *below* the
product catalogue — alerting formats, incident models and bridges,
rule evaluation, and the operator copilot runtime. Built railway-first
(the UIC FRMCS plane, `mmt-studio-railway-apps-go`) and consumed
unchanged by the public-safety plane
(`mmt-studio-public-safety-apps`), each pinning this module as
`third_party/mmt-app-commons`.

## Rules

- **Spec-mirroring.** A package that implements a normative text cites
  the clause at the point of implementation (OASIS CAP 1.2 for `cap`).
  Behaviour the text leaves open is a parameter; behaviour it fixes is
  fixed.
- **Catalogue-neutral.** No package knows a product's applications by
  name: sinks, services and targets are supplied by the consuming
  product.
- **No substituted defaults.** A missing LLM endpoint, an unknown sink,
  an alert without an area: an explicit "not deployed" / error, never a
  silent fallback.
- **Every actuation is gated.** Nothing the copilot or a bridge derives
  reaches a conformant service without a rule the operator configured
  (bridges) or an approval carrying an operator identity (copilot).

## Packages

| Package | Implements | Normative / design source |
|---|---|---|
| `cap` | OASIS Common Alerting Protocol v1.2 codec: `alert` / `info` / `resource` / `area` (§3.2.1–3.2.4), value sets, WGS 84 polygon / circle geometry (§3.3.1), producer and consumer validation (§4.2–4.4) | CAP-v1.2-os (2010-07-01), `CAP-v1.2.xsd` |
| `rules` | Rule sets: MQTT-style topic patterns, declarative conditions (`all_of` / `any_of` / `not`), `text/template` bodies — the `frmcs-bridge` grammar lifted out of the railway plane | `frmcs-bridge/rules.example.json` |
| `incident` | Normalised incident model, adapter contract, store and the rule-driven bridge that turns incidents into calls on the plane's services | railway GAP-INT-004, PS D6 |
| `incidentbridge` | The incident bridge service both planes run: intake paths → plane adapters → normalised incidents → the rule set → conformant services through `fanout`; the operator surface (/incidents, /proposals) and the copilot runtime behind the named-operator apply gate. `Flags(persona)` fills a `Config`; `Options` carry the plane's adapters, intake paths and extra intakes / status | — |
| `statusserver` | The /status and /healthz HTTP surface every service of both planes exposes: service name, plane, uptime, the claims and counters the service supplies through `Extra`, plus its own routes; one implementation instead of one per workspace | — |
| `copilot` | OpenAI-compatible chat client (local Ollama default, NIM by base-URL swap, cloud by key), corpus, structured proposals and the named-operator apply gate | BSS/OSS obs-ai copilot pattern; railway GAP-OPS-002 |
