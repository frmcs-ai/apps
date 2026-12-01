# mmt-sip — shared FRMCS runtime libs (from mmt-studio-core)

Reusable Go modules used by the FRMCS applications, kept at their original
module paths so imports are unchanged:

| Module | Path |
|---|---|
| SIP (RFC 3261) | `github.com/mmt/mmt-studio-core/libs/sip` |
| FSM (state machines) | `github.com/mmt/mmt-studio-core/libs/fsm` |
| OAM logger | `github.com/mmt/mmt-studio-core/oam` |

Snapshot of the shared libs from `mmt-studio-core-go` (external, non-FRMCS).
Consumed as a `third_party/` submodule with `replace` directives — single
source of truth for FRMCS apps. SIP is the substantial piece; FSM/OAM are
small helpers (candidates to fold into `mmt-common` later).
