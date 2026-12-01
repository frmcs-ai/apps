// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package frmcscat is the FRMCS Application Catalogue of the railway
// plane: the UIC / national / operator applications (catalog.json) on
// the shared mmt-mcx/appcat loader — one entry per application with
// its class, 5QI / ARP, MC service binding and handling service. It is
// the single source of truth the services and the BSS product
// catalogue read; the loader, validation and the MC QoS binding
// (strict ReservPriority, never clamped) are appcat's.
package frmcscat

import (
	_ "embed"

	"github.com/makemytechnology/mmt-mcx/appcat"
)

//go:embed catalog.json
var seed []byte

// The catalogue types are appcat's.
type (
	App     = appcat.App
	QoS     = appcat.QoS
	Class   = appcat.Class
	MC      = appcat.MC
	Catalog = appcat.Catalog
)

const (
	Voice     = appcat.Voice
	Data      = appcat.Data
	Video     = appcat.Video
	Telemetry = appcat.Telemetry
	Safety    = appcat.Safety
	MCPTT     = appcat.MCPTT
	MCVideo   = appcat.MCVideo
	MCData    = appcat.MCData
	NonMC     = appcat.NonMC
)

// Load parses and validates a catalogue document.
func Load(b []byte) (*Catalog, error) { return appcat.Load(b) }

// Default is the embedded railway catalogue.
func Default() *Catalog { return appcat.MustLoad("frmcscat", seed) }
