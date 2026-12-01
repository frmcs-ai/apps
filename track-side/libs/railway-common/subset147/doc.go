// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package subset147 implements the train consist-network identifier
// and framing primitives defined by ERA Subset-147 v1.0.0 "Consist
// Network Communication Layers" and referenced by UIC FRMCS FFFIS
// §7.2.2 as the OB_APP physical-layer dependency.
//
// Context — on an ETCS/FRMCS-equipped train the on-board Ethernet
// consist network is organised hierarchically:
//
//	ECN  (Ethernet Consist Network)    — per-car vehicle bus
//	ETB  (Ethernet Train Backbone)     — inter-consist trunk
//	ECSP (Consist Switch / Gateway)    — the bridge between them
//
// This package provides:
//
//   - Addressing: `ConsistID`, `VehicleID`, `FunctionName` (IEC 61375
//     URI form: `deviceName.functionName@vehicleID.consistID.trainID`).
//   - A minimal TRDP-style Process Data (PD) telegram framing used
//     by the TCMS application to exchange cyclic data with on-board
//     subsystems — header + payload + checksum.
//
// Deferred: the full TRDP Message Data (MD) request/response
// machinery, and IEC 61375-2-3 TCN-specific service discovery.
package subset147
