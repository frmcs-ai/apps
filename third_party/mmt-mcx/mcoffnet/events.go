// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"time"

	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// EventKind names what a Client observed.
type EventKind string

const (
	// EventCallDiscovered fires the first time this client learns of an
	// ongoing off-network group call — either because it originated one
	// (StartCall) or because it heard the controller's announcement
	// (Join, including a late joiner catching a periodic
	// re-announcement).
	EventCallDiscovered EventKind = "call-discovered"
	// EventCallEnded fires when the controller releases the call.
	EventCallEnded EventKind = "call-ended"
	// EventControllerChanged fires when the call-control role moves:
	// Who is the new controller.
	EventControllerChanged EventKind = "controller-changed"
	// EventFloorGranted fires when Who is granted the floor.
	EventFloorGranted EventKind = "floor-granted"
	// EventFloorDenied fires when Who's floor request is queued/denied.
	EventFloorDenied EventKind = "floor-denied"
	// EventFloorRevoked fires when Who's floor is taken away (priority
	// pre-emption or the maximum-hold timer).
	EventFloorRevoked EventKind = "floor-revoked"
	// EventFloorIdle fires when the floor returns to idle with no
	// queued requester to grant it to.
	EventFloorIdle EventKind = "floor-idle"
)

// Event is one observation a Client makes, delivered on Client.Events().
// The channel is best-effort: a consumer that falls behind misses
// events rather than stalling protocol processing (see Client.emit).
type Event struct {
	Kind     EventKind
	CallID   string
	Who      mcxid.MCServiceID
	Priority Priority
	Cause    string
	At       time.Time
}
