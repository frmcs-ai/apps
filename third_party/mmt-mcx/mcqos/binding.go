// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcqos

import "fmt"

// Binding is the mission-critical binding of one application-catalogue
// entry: the MC service the application rides (its mc*Id marking, TS
// 29.514 §4.2.2.19/§4.2.2.20) and the ReservPriority derived from the
// application's ARP priority level (TS 23.501 §5.7.2.2 → TS 29.514
// §5.6.3.4, see ResPrioFromARP).
//
// Bindings are produced by a product's application catalogue — the
// FRMCS Application Catalogue in the railway plane, the public-safety
// catalogue in its sibling — so an application's QoS is defined once,
// in that catalogue, and this package never knows any application by
// name.
type Binding struct {
	// AppID is the catalogue identifier, carried for diagnostics only.
	AppID string
	// Service is the MC service the application rides. Unspecified is
	// rejected: a catalogue entry without an MC binding has no MC QoS
	// to invoke and rides its default flow.
	Service Service
	// ResPrio is the TS 29.514 §5.6.3.4 ReservPriority the catalogue
	// derives from the application's ARP.
	ResPrio string
}

// ForBinding fills the catalogue-defined QoS fields on a request from
// a Binding: the mission-critical service type and the ReservPriority.
// The caller sets the runtime fields on base (Supi, Dnn, McID, Flows,
// bandwidths).
//
// A ResPrio already set on base is kept — an explicit per-call
// override — otherwise the binding's is used. Whichever applies must
// be a valid ReservPriority; a binding with neither is an error, since
// the catalogue is the place that defines an application's priority.
func ForBinding(b Binding, base Request) (Request, error) {
	if _, _, err := b.Service.profile(); err != nil {
		return base, fmt.Errorf("mcqos: binding %q: %w", b.AppID, err)
	}
	if base.ResPrio == "" {
		base.ResPrio = b.ResPrio
	}
	if _, err := ParseResPrio(base.ResPrio); err != nil {
		return base, fmt.Errorf("mcqos: binding %q: %w", b.AppID, err)
	}
	base.Service = b.Service
	return base, nil
}
