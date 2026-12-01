// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"encoding/xml"
	"fmt"
)

// AUIDUEConfig is the Application Unique ID of the MCPTT UE
// configuration document (TS 24.484 clause 8.2.2.2).
const AUIDUEConfig = "org.3gpp.mcptt.ue-config"

// MIMEUEConfig is its MIME type (clause 8.2.2.5).
const MIMEUEConfig = "application/vnd.3gpp.mcptt-ue-config+xml"

// NSUEConfig is its default document namespace (clause 8.2.2.4).
const NSUEConfig = "urn:3gpp:ns:mcpttUEConfig:1.0"

// GroupPriority is one entry of the UE's prioritised group list
// (TS 24.484 clause 8.2.2.1 <Prioritized-MCPTT-Group>): the group and
// its priority hierarchy among the groups configured on this UE.
type GroupPriority struct {
	GroupID string
	// Priority is <group-priority-hierarchy>: an integer in [0,7]
	// (clause 8.2.2.6 — "less than 8 and greater than or equal to
	// 0"). Higher is not defined by this clause as higher or lower
	// priority; it is a hierarchy level the deployment assigns
	// meaning to.
	Priority uint8
}

// RelayedGroup is one group the UE may relay for (TS 24.484 clause
// 8.2.2.1 <Relayed-MCPTT-Group>), naming the ProSe relay service code
// it advertises for that group.
type RelayedGroup struct {
	GroupID          string
	RelayServiceCode string
}

// UEConfigDocument is the MCPTT UE configuration document (TS 24.484
// clause 8.2): the per-UE limits and prioritised group list. Only the
// operationally relevant elements are modelled; the UE-identification
// sub-document (<mcptt-UE-id>, IMEI ranges) is out of scope — see
// doc.go.
type UEConfigDocument struct {
	// Domain is the "domain" attribute (clause 8.2.2.1 item 1).
	Domain string
	// Name is the user-displayable <name> element (item 3).
	Name string
	// MaxSimulPrivateCallsN10 is <private-call>/<Max-Simul-Call-N10>:
	// an integer in [1,4] (clause 8.2.2.6).
	MaxSimulPrivateCallsN10 uint8
	// MaxSimulGroupCallsN4 is <MCPTT-Group-Call>/<Max-Simul-Call-N4>:
	// at least 1 (clause 8.2.2.6).
	MaxSimulGroupCallsN4 uint32
	// MaxSimulTransmissionsN5 is <MCPTT-Group-Call>/<Max-Simul-Trans-N5>:
	// at least 1 (clause 8.2.2.6).
	MaxSimulTransmissionsN5 uint32
	// GroupPriorities is <Prioritized-MCPTT-Group>/<MCPTT-Group-Priority>*.
	GroupPriorities []GroupPriority
	// IPv6Preferred and RelayService are <on-network>/<IPv6Preferred>
	// and <on-network>/<Relay-Service> (item 5, both "shall contain").
	IPv6Preferred bool
	RelayService  bool
	// RelayedGroups is <on-network>/<Relayed-MCPTT-Group>*, meaningful
	// only when RelayService is true (clause 8.2.2.1 NOTE).
	RelayedGroups []RelayedGroup
}

// Validate applies the structural and range rules of TS 24.484 clause
// 8.2.2.6.
func (d *UEConfigDocument) Validate() error {
	if d.Domain == "" {
		return ConstraintFailure("UE configuration document needs a domain (TS 24.484 §8.2.2.1 item 1)")
	}
	if d.MaxSimulPrivateCallsN10 < 1 || d.MaxSimulPrivateCallsN10 > 4 {
		return ConstraintFailure(fmt.Sprintf("Max-Simul-Call-N10 must be in [1,4], got %d (TS 24.484 §8.2.2.6)", d.MaxSimulPrivateCallsN10))
	}
	if d.MaxSimulGroupCallsN4 < 1 {
		return ConstraintFailure("Max-Simul-Call-N4 must be at least 1 (TS 24.484 §8.2.2.6)")
	}
	if d.MaxSimulTransmissionsN5 < 1 {
		return ConstraintFailure("Max-Simul-Trans-N5 must be at least 1 (TS 24.484 §8.2.2.6)")
	}
	seen := map[string]bool{}
	for _, gp := range d.GroupPriorities {
		if gp.GroupID == "" {
			return ConstraintFailure("a prioritised-group entry needs the <MCPTT-Group-ID> (TS 24.484 §8.2.2.1)")
		}
		if seen[gp.GroupID] {
			return ConstraintFailure(fmt.Sprintf("group %q appears more than once in the prioritised-group list", gp.GroupID))
		}
		seen[gp.GroupID] = true
		if gp.Priority > 7 {
			return ConstraintFailure(fmt.Sprintf("group-priority-hierarchy of %q must be in [0,7], got %d (TS 24.484 §8.2.2.6)", gp.GroupID, gp.Priority))
		}
	}
	for _, rg := range d.RelayedGroups {
		if rg.GroupID == "" || rg.RelayServiceCode == "" {
			return ConstraintFailure("a Relayed-MCPTT-Group entry needs both the group ID and the Relay-Service-Code (TS 24.484 §8.2.2.1)")
		}
	}
	return nil
}

// ── wire structs ─────────────────────────────────────────────────────

type xmlUEConfig struct {
	XMLName   xml.Name           `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 mcptt-UE-configuration"`
	Domain    string             `xml:"domain,attr"`
	Name      string             `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 name,omitempty"`
	Common    xmlUEConfigCommon  `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 common"`
	OnNetwork xmlUEConfigNetwork `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 on-network"`
}

type xmlUEConfigCommon struct {
	PrivateCall xmlUEConfigPrivateCall `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 private-call"`
	GroupCall   xmlUEConfigGroupCall   `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 MCPTT-Group-Call"`
}

type xmlUEConfigPrivateCall struct {
	MaxSimulCallN10 uint8 `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Max-Simul-Call-N10"`
}

type xmlUEConfigGroupCall struct {
	MaxSimulCallN4  uint32                     `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Max-Simul-Call-N4"`
	MaxSimulTransN5 uint32                     `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Max-Simul-Trans-N5"`
	Prioritized     xmlUEConfigGroupPriorities `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Prioritized-MCPTT-Group"`
}

type xmlUEConfigGroupPriorities struct {
	Entries []xmlUEConfigGroupPriority `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 MCPTT-Group-Priority"`
}

type xmlUEConfigGroupPriority struct {
	GroupID  string `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 MCPTT-Group-ID"`
	Priority uint8  `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 group-priority-hierarchy"`
}

type xmlUEConfigNetwork struct {
	IPv6Preferred bool                    `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 IPv6Preferred"`
	RelayService  bool                    `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Relay-Service"`
	Relayed       []xmlUEConfigRelayGroup `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Relayed-MCPTT-Group,omitempty"`
}

type xmlUEConfigRelayGroup struct {
	GroupID          string `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 MCPTT-Group-ID"`
	RelayServiceCode string `xml:"urn:3gpp:ns:mcpttUEConfig:1.0 Relay-Service-Code"`
}

// Marshal validates and renders the whole document.
func (d *UEConfigDocument) Marshal() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	x := xmlUEConfig{
		Domain: d.Domain,
		Name:   d.Name,
		Common: xmlUEConfigCommon{
			PrivateCall: xmlUEConfigPrivateCall{MaxSimulCallN10: d.MaxSimulPrivateCallsN10},
			GroupCall: xmlUEConfigGroupCall{
				MaxSimulCallN4:  d.MaxSimulGroupCallsN4,
				MaxSimulTransN5: d.MaxSimulTransmissionsN5,
			},
		},
		OnNetwork: xmlUEConfigNetwork{IPv6Preferred: d.IPv6Preferred, RelayService: d.RelayService},
	}
	for _, gp := range d.GroupPriorities {
		x.Common.GroupCall.Prioritized.Entries = append(x.Common.GroupCall.Prioritized.Entries, xmlUEConfigGroupPriority{GroupID: gp.GroupID, Priority: gp.Priority})
	}
	for _, rg := range d.RelayedGroups {
		x.OnNetwork.Relayed = append(x.OnNetwork.Relayed, xmlUEConfigRelayGroup{GroupID: rg.GroupID, RelayServiceCode: rg.RelayServiceCode})
	}
	out, err := xml.Marshal(x)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseUEConfigDocument decodes and validates a UE configuration
// document.
func ParseUEConfigDocument(b []byte) (*UEConfigDocument, error) {
	var x xmlUEConfig
	if err := xml.Unmarshal(b, &x); err != nil {
		return nil, BadRequest("UE configuration document: " + err.Error())
	}
	if x.XMLName.Space != NSUEConfig {
		return nil, BadRequest(fmt.Sprintf("UE configuration document in namespace %q, want %s (TS 24.484 §8.2.2.4)", x.XMLName.Space, NSUEConfig))
	}
	d := &UEConfigDocument{
		Domain:                  x.Domain,
		Name:                    x.Name,
		MaxSimulPrivateCallsN10: x.Common.PrivateCall.MaxSimulCallN10,
		MaxSimulGroupCallsN4:    x.Common.GroupCall.MaxSimulCallN4,
		MaxSimulTransmissionsN5: x.Common.GroupCall.MaxSimulTransN5,
		IPv6Preferred:           x.OnNetwork.IPv6Preferred,
		RelayService:            x.OnNetwork.RelayService,
	}
	for _, gp := range x.Common.GroupCall.Prioritized.Entries {
		d.GroupPriorities = append(d.GroupPriorities, GroupPriority{GroupID: gp.GroupID, Priority: gp.Priority})
	}
	for _, rg := range x.OnNetwork.Relayed {
		d.RelayedGroups = append(d.RelayedGroups, RelayedGroup{GroupID: rg.GroupID, RelayServiceCode: rg.RelayServiceCode})
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

var ueConfigParts = map[string]func(*UEConfigDocument) ([]byte, error){
	"common": func(d *UEConfigDocument) ([]byte, error) {
		x := xmlUEConfigCommon{
			PrivateCall: xmlUEConfigPrivateCall{MaxSimulCallN10: d.MaxSimulPrivateCallsN10},
			GroupCall:   xmlUEConfigGroupCall{MaxSimulCallN4: d.MaxSimulGroupCallsN4, MaxSimulTransN5: d.MaxSimulTransmissionsN5},
		}
		for _, gp := range d.GroupPriorities {
			x.GroupCall.Prioritized.Entries = append(x.GroupCall.Prioritized.Entries, xmlUEConfigGroupPriority{GroupID: gp.GroupID, Priority: gp.Priority})
		}
		return xml.Marshal(x)
	},
	"on-network": func(d *UEConfigDocument) ([]byte, error) {
		x := xmlUEConfigNetwork{IPv6Preferred: d.IPv6Preferred, RelayService: d.RelayService}
		for _, rg := range d.RelayedGroups {
			x.Relayed = append(x.Relayed, xmlUEConfigRelayGroup{GroupID: rg.GroupID, RelayServiceCode: rg.RelayServiceCode})
		}
		return xml.Marshal(x)
	},
}

// Part renders the named subset of the document, or a NotFound fault
// when name is not one of the fixed set this package serves.
func (d *UEConfigDocument) Part(name string) ([]byte, error) {
	fn, ok := ueConfigParts[name]
	if !ok {
		return nil, NotFound(fmt.Sprintf("UE configuration document has no named subset %q", name))
	}
	return fn(d)
}
