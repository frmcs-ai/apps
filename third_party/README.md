<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# third_party — pinned shared libraries

This repository builds standalone: every shared library it depends on
is pinned here (git submodule + Go `replace`), never resolved from a
sibling checkout. Both Go workspaces (`track-side/go.work`,
`on-board/go.work`) `use` these directories.

| Directory | Source repo | What it provides | Consumers |
|---|---|---|---|
| `mmt-mcx/` | `github.com/Makemytechnology/mmt-mcx` (submodule) | Shared 3GPP MCX commons — identities, OIDC auth, groups, floor control, MC QoS, TS 33.180 KMS/MIKEY-SAKKE/ECCSI/SRTP, XML-Dsig/Enc, SDP, AMR-WB, SAKKE tools | `vas`, `kms` (both sides), `cctv`, `voice`, `frmcsqos`, on-board `media`/`sipua` |
| `mmt-studio-core/` | `github.com/Makemytechnology/mmt-sip` (snapshot) | SIP stack (RFC 3261) + FSM + OAM logger from the 5G core | `vas`, `voice`, `rec`, on-board `sipua` |

## Import paths

```go
import "github.com/makemytechnology/mmt-mcx/mcqos"      // mmt-mcx
import "github.com/mmt/mmt-studio-core/libs/sip"        // mmt-studio-core
```

Each consuming `go.mod` carries the pair

```
require github.com/makemytechnology/mmt-mcx v0.0.0-00010101000000-000000000000
replace github.com/makemytechnology/mmt-mcx => ../../../third_party/mmt-mcx
```

## Updating a pin

```bash
git -C third_party/mmt-mcx fetch origin
git -C third_party/mmt-mcx checkout v0.1.0          # or a newer tag
git add third_party/mmt-mcx && git commit -m "Bump mmt-mcx -> v0.1.0"
```

Fresh clone: `git submodule update --init --recursive`.

## Changing shared code

Change it in the library repository, tag, then bump the pin here.
Never edit inside `third_party/` — the submodule is a pointer, and an
edit there is invisible to the other consumer (the public-safety plane
pins the same library).

The SAKKE runtime build (`track-side/tools/sakke-runtime/build.sh`)
runs the library's `sakke`/`mikey`/`srtp` tests, race and fuzz gates
and builds `sakke-check`/`sakke-keygen` from `third_party/mmt-mcx`.
