# ATP ETCS reference-processing interface

The on-board ATP service applies decoded Subset-026 RBC packets to a transactional, deterministic reference state. It also accepts Eurobalise and Euroloop user data from a real or emulated reader. This surface is for application integration and conformance evidence; it is not a SIL EVC and does not implement SUBSET-036 air-gap coding, odometry, braking curves, or vital output enforcement.

## Exact-bit balise input

`POST /etcs/balise` with JSON:

```json
{"telegram_b64":"BASE64_USER_DATA","bits":123}
```

The input includes the 50-bit chapter-8 Eurobalise header and packet-255 terminator. The service rejects malformed packet bodies, wrong media, conflicting group headers, duplicate packet identities, missing `N_PIG` positions, and invalid `M_MCOUNT`. A successful response reports whether the whole balise group is complete. Only a complete group is committed to reference state.

## Exact-bit loop input

`POST /etcs/loop` uses the same JSON shape. The input includes the 33-bit Euroloop header and packet-255 terminator. A loop is rejected unless packet 134 previously announced its `NID_LOOP` through a complete balise group.

## Evidence and failure behavior

`GET /status` includes `etcs.profile=SUBSET-026-B4-reference-non-vital`, `sil_certified=false`, accepted radio/balise/loop counters, semantic error count, the latest error, and a snapshot of Movement Authority, linking, gradient, speed, TSR, track-condition, balise, and loop state. Each input is applied to a deep copy and published only after every packet succeeds. The AWS `TC-RESIDUALS` gate executes the codec, service, route, and transactional-rejection tests on every repeatable campaign.
