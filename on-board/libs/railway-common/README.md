# on-board/libs/railway-common

Shared helpers for the on-board (TOBA) FRMCS services.

Locally-rooted packages:

| Package    | Spec                                       |
|------------|--------------------------------------------|
| `obapp`    | FFFIS v2.1.0 §9 OB_APP client              |
| `frmcsapp` | Service bootstrap tailored to OB_APP       |

Packages reused from `../../../third_party/mmt-mcx/` (the shared
3GPP MCX commons, `use`-imported by both workspaces since 2026-09-03):

- `mcxid` — 3GPP TS 23.280 §8 MC identifiers.
- `mcxauth` — TS 33.180 Annex B OIDC + JWKS.
- `kmsmsg` — TS 33.180 Annex D KMS XML messages.
- `kmssrv` — TS 33.180 D.2 KMS HTTP adapter (used by trackside; the
  on-board KMS is a client, but the types are shared).
- `xmldsig` / `xmlenc` — W3C XML-Dsig / XML-Enc.
- `eccsi` / `sakke` / `mikey` / `srtp` — RFC 6507 / 6508 / 3830 media
  keying and SRTP.
- `sdp` — RFC 4566 / 3264; `amrwb` — RFC 4867 payload format (the
  on-board copy of `amrwb` was removed with the split).
- `mcqos` — mission-critical QoS invocation (used by CCTV for MCVideo).

Packages reused from `../../../track-side/libs/railway-common/` via
`go.work use` — railway-only, bit-identical on both sides of FRMCS:

- `subset037` — ERA Subset-037-3 packet-switched FIS (used by ATP,
  ATO for the application-plane bearer).
- `subset098` — ERA Subset-098 RBC-RBC Safe Communication (peer side
  for the on-board EVC).
- `subset147` — ERA Subset-147 / IEC 61375-2-5 consist network
  addressing (used by TCMS).
- `subset026` / `kmc137` — ETCS language and SUBSET-137 online keys.

The one trackside-only package not reused is `tsapp` (FFFIS §10) —
its on-board counterpart is `obapp` (FFFIS §9), implemented here.
