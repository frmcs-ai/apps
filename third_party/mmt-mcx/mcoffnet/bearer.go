// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import "context"

// Bearer is the pluggable off-network (direct-mode) transport that
// carries mcoffnet frames between peers reachable over a direct link
// with no MC system in the path — the assumption behind TS 24.379
// clause 15 (off-network procedures) and TS 24.380 clause 10 (off-network
// floor control): peers exchange frames directly, never through a
// server. This package is agnostic to what actually carries the frames
// below this interface.
//
// Implementations:
//   - NewUDPMulticast: a working bench transport over UDP multicast, so
//     the whole package is testable and demonstrable without a radio.
//   - NewPC5: the production radio-bearer adapter. It refuses to start —
//     see its doc comment — because this build has no sidelink stack.
//
// A Bearer broadcasts: every frame Send puts on the link is expected to
// reach every other peer on it (that is what "direct-mode group call"
// means — there is no addressed delivery without a server to address
// through). Point-to-point addressing above this interface, where the
// protocol needs it, is carried inside the frame (Envelope.ControllerID,
// mcpttfloor's FieldUserID), not in the transport.
type Bearer interface {
	// Send broadcasts one already-encoded frame to every peer reachable
	// over the direct link.
	Send(ctx context.Context, frame []byte) error
	// Recv blocks for the next frame received over the direct link, or
	// returns ctx.Err() once ctx is done. A broadcast medium may well
	// hand a Bearer back its own transmission (IP multicast loopback
	// does, by default); this interface does not require Recv to filter
	// that out. Self-frames are instead dropped once, cheaply, at the
	// protocol layer (Client, by Envelope.Origin) so every Bearer
	// implementation is exempt from getting self-filtering right.
	Recv(ctx context.Context) ([]byte, error)
	// Close releases the bearer's resources. A Bearer that is not
	// deployed (bearer_pc5.go) never reaches Close because it never
	// starts.
	Close() error
	// Status reports whether the bearer is actually carrying frames,
	// following the mciwf.LMRSide convention: deployed adapters report
	// deployed:true and their transport details; a not-deployed adapter
	// would report deployed:false, but this package's only such adapter
	// (PC5) never returns far enough to be asked.
	Status() map[string]any
}
