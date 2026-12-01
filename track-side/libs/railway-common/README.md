# railway-common

Shared trackside FRMCS helpers used by the services in this workspace
— the **railway-only** layer. Everything 3GPP-MCX-generic moved to the
`third_party/mmt-mcx` submodule on 2026-09-03 (history preserved), so
the railway plane and its public-safety sibling consume one MCX
implementation.

## Packages (railway-only, kept here)

| Path | Purpose | Spec |
|------|---------|------|
| `tsapp/` | Client for the TS_APP reference point (trackside app ↔ FRMCS Trackside Gateway) | UIC FRMCS FFFIS v2.1.0 §10 + Annex B |
| `frmcsapp/` | Common functions: role management, location, arbitration, IFSDT; service bootstrap | UIC FRMCS FIS §3 |
| `frmcscat/` | The FRMCS Application Catalogue — single source of every application's class, QoS (5QI/ARP), MC binding, owner | UIC FRMCS FRS/FIS (Figure 2) · TS 23.501 §5.7 |
| `frmcsqos/` | Catalogue → `mcqos.Binding` adapter: an application's MC service and ReservPriority derived once from its catalogue entry | TS 23.501 §5.7.2.2 · TS 29.514 §5.6.3.4 |
| `kmc137/` | Online ETCS key management | UNISIG SUBSET-137 v4 §5.3–§5.6 |
| `subset026/` | ETCS language: Baseline-4 Euroradio message envelopes and packet bodies | UNISIG SUBSET-026 |
| `subset037/` | Euroradio FIS: ALEPKT/CFM framing and lifecycle | UNISIG SUBSET-037-3 |
| `subset098/` | RBC–RBC safe communication (SAI) | UNISIG SUBSET-098 |
| `subset147/` | Consist network process data | UNISIG SUBSET-147 / IEC 61375-2-3 |

## Packages that moved to `third_party/mmt-mcx`

`mcxid` · `mcxauth` · `mcserver` · `mcgroup` · `mcpttfloor` · `mcqos` ·
`kmsmsg` · `kmssrv` · `keycustody` · `mikey` · `sakke` · `eccsi` · `srtp` ·
`xmldsig` · `xmlenc` · `sdp` · `amrwb` · `cmd/sakke-check` ·
`cmd/sakke-keygen`. Import them as
`github.com/makemytechnology/mmt-mcx/<pkg>`; see
`../../../third_party/README.md` for the pin/update recipe.

`mcqos.ForApp(frmcscat.App, …)` became `frmcsqos.ForApp` here (the
generic library no longer knows the FRMCS catalogue).

## ASN.1 policy

Types exposed by each package mirror the **normative ASN.1** definitions
in the relevant FFFIS annex exactly. The original `.asn1` source text is
kept alongside the Go implementation (e.g. `tsapp/spec/tsapp.asn1`) for
provenance and so a future codegen pipeline can regenerate the Go types.

For now types are hand-written with `json:"..."` tags matching the field
names used in the FFFIS informative OpenAPI annex (Annex C).

The PER/UPER ASN.1 compiler in
`../../../mmt-studio-core-go/codecs/asn1-go/` is the reference for
discipline and style. FRMCS TS_APP uses JSON on the wire rather than
PER, so that compiler's generated `MarshalAPER`/`UnmarshalAPER` output
is not directly used here — but if a JSON backend is added to it, the
`.asn1` sources in this workspace can feed it.
