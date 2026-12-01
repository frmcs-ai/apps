// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package frmcsqos binds FRMCS Application Catalogue entries to MC QoS
// invocation: the shared mmt-mcx/appcat binding (MC service type +
// ReservPriority from the entry's ARP, TS 29.514 §5.6.3.4; an ARP
// outside the spec range is a catalogue error and is reported, not
// clamped) with the railway package name the services import.
package frmcsqos

import (
	"github.com/makemytechnology/mmt-mcx/appcat"
	"github.com/makemytechnology/mmt-mcx/mcqos"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcscat"
)

// Binding is the catalogue-neutral MC QoS binding of an entry.
func Binding(app frmcscat.App) (mcqos.Binding, error) { return appcat.Binding(app) }

// ForApp fills the MC service type and ReservPriority of the entry into
// an AF request.
func ForApp(app frmcscat.App, base mcqos.Request) (mcqos.Request, error) {
	return appcat.ForApp(app, base)
}
