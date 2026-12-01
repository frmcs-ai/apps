// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// Config configures one off-network Client. Every field the protocol
// needs is required and validated — an unset timer or identity is a
// construction error, never a silently substituted default (the house
// rule this whole module follows).
type Config struct {
	// Self is this peer's own MC service ID (TS 23.280 §8.1.2).
	Self mcxid.MCServiceID
	// Group is the MC group this client originates or joins off-network
	// group calls on (TS 23.280 §8.1.3).
	Group mcxid.MCServiceGroupID
	// Bearer carries frames to and from the other peers on the direct
	// link. NewUDPMulticast for the bench, a real PC5 adapter for a
	// deployment (NewPC5 refuses — see bearer_pc5.go).
	Bearer Bearer
	// AnnounceInterval is how often the call-controlling peer repeats
	// the group-call announcement (the mechanism a late joiner uses to
	// discover an ongoing call — see doc.go on why the exact TS 24.379
	// clause 15 value is not reproduced here).
	AnnounceInterval time.Duration
	// ControllerTimeout is how long a participant waits without hearing
	// from the current controller before treating the call-control role
	// as vacant and, if it is the lowest-ID surviving participant,
	// taking it over. Must exceed AnnounceInterval — a shorter timeout
	// than the announce cadence would mistake ordinary jitter for a lost
	// controller.
	ControllerTimeout time.Duration
	// FloorMaxHold is the maximum duration the arbitrator lets one
	// talker hold the floor before reclaiming it (the off-network
	// equivalent of the on-network maximum-floor-duration timer).
	FloorMaxHold time.Duration

	// Now is a clock seam for tests (default time.Now); IDGen is a
	// call-ID generator seam for tests (default a random 128-bit hex
	// string). Both follow this module's own precedent
	// (mciwf.NewState's "if now == nil { now = time.Now }") rather than
	// being policy defaults the house rule forbids.
	Now   func() time.Time
	IDGen func() string
}

// Validate checks the configuration and fills the two clock/ID seams
// when unset. Called once by NewClient.
func (c *Config) Validate() error {
	var errs []string
	if err := c.Self.Validate(); err != nil {
		errs = append(errs, fmt.Sprintf("self: %v", err))
	}
	if err := c.Group.Validate(); err != nil {
		errs = append(errs, fmt.Sprintf("group: %v", err))
	}
	if c.Bearer == nil {
		errs = append(errs, "bearer is required")
	}
	if c.AnnounceInterval <= 0 {
		errs = append(errs, "announce interval must be positive")
	}
	if c.ControllerTimeout <= c.AnnounceInterval {
		errs = append(errs, "controller timeout must exceed the announce interval")
	}
	if c.FloorMaxHold <= 0 {
		errs = append(errs, "floor max hold duration must be positive")
	}
	if len(errs) > 0 {
		msg := errs[0]
		for _, e := range errs[1:] {
			msg += "; " + e
		}
		return errors.New("mcoffnet: config: " + msg)
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.IDGen == nil {
		c.IDGen = randomCallID
	}
	return nil
}

func randomCallID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is a fatal platform problem this package
		// cannot recover from by substituting a weaker generator — that
		// would be exactly the silent degradation the house rule
		// forbids, so it panics rather than returning a predictable ID.
		panic("mcoffnet: crypto/rand: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}
