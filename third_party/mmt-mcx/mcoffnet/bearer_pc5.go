// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"errors"
	"fmt"
)

// ErrRadioBearerNotImplemented is returned by every PC5 constructor in
// this build. Following mciwf.NewNotDeployed's rule for a radio-side
// adapter without a working gateway (libs/mmt-mcx/mciwf/adapters.go):
// an adapter must refuse outright, never simulate the link it cannot
// carry.
var ErrRadioBearerNotImplemented = errors.New("mcoffnet: PC5 / ProSe sidelink radio bearer is not implemented in this build")

// PC5Config names the sidelink parameters a real adapter would need —
// TS 23.303 §4.2 (ProSe direct communication over PC5), TS 24.334
// (ProSe discovery and communication protocol) and the TS 36.331 /
// TS 38.331 sidelink RRC configuration a UE needs to transmit and
// receive on PC5. Kept here only so a future adapter has a typed place
// to receive them; NewPC5 never reads them because it never starts.
type PC5Config struct {
	// SidelinkPool names the sidelink resource pool / carrier the radio
	// would transmit and receive on (e.g. an LTE-V2X or NR sidelink
	// band/pool identifier per the operator's or PPDR administration's
	// configuration).
	SidelinkPool string
	// GroupL2ID is the ProSe Layer-2 group ID the group call would use
	// on PC5 (TS 23.303 §4.5.2).
	GroupL2ID uint32
	// SourceL2ID is this UE's own Layer-2 ID on PC5.
	SourceL2ID uint32
}

// NewPC5 refuses to start. This build has no PC5/ProSe sidelink radio
// stack: no sidelink RRC, no resource-pool scheduling, no ProSe
// discovery. Returning a Bearer that silently fell back to some other
// transport here would be exactly the "degrades quietly" failure this
// estate's house rules forbid — so this constructor fails closed,
// naming the missing radio bearer, the same way
// mciwf.NewAdapter(SystemTETRA, "") returns NewNotDeployed instead of a
// working TETRA gateway it does not have.
//
// Development and the tests in this package run against
// NewUDPMulticast instead. A real deployment needs a Bearer
// implementation that actually speaks PC5 wired in here.
func NewPC5(cfg PC5Config) (Bearer, error) {
	return nil, fmt.Errorf(
		"%w: sidelink radio (PC5, TS 23.303 §4 direct communication; TS 24.334 discovery/communication protocol; TS 36.331/TS 38.331 sidelink RRC) is not integrated in this build; run against mcoffnet.NewUDPMulticast for development and testing, or provide a Bearer implementation backed by a real PC5 stack",
		ErrRadioBearerNotImplemented,
	)
}
