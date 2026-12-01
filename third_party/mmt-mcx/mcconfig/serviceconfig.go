// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"encoding/xml"
	"fmt"
)

// AUIDServiceConfig is the Application Unique ID of the MC service
// configuration document (TS 24.484 clause 8.4.2.2).
const AUIDServiceConfig = "org.3gpp.mcptt.service-config"

// MIMEServiceConfig is its MIME type (TS 24.484 clause 8.4.2.5).
const MIMEServiceConfig = "application/vnd.3gpp.mcptt-service-config+xml"

// NSServiceConfig is its default document namespace (clause 8.4.2.4).
const NSServiceConfig = "urn:3gpp:ns:mcpttServiceConfig:1.0"

// ResourcePriority is a namespace/priority-level pair of IETF RFC 8101
// (the Resource-Priority header field namespace registry), used for
// the three resource-priority bindings TS 24.484 clause 8.4.2.1 items
// 9–11 requires a service configuration document to carry.
type ResourcePriority struct {
	Namespace string // <resource-priority-namespace>
	Priority  string // <resource-priority-priority>
}

func (r ResourcePriority) validate(what string) error {
	if r.Namespace == "" || r.Priority == "" {
		return fmt.Errorf("mcconfig: %s resource-priority needs both a namespace and a priority level (TS 24.484 §8.4.2.1, IETF RFC 8101)", what)
	}
	return nil
}

// FunctionalAlias is one entry of the functional-alias catalogue
// (TS 24.484 clause 8.4.2.1 item 13.a): the alias, how many
// simultaneous activations it may have, whether a later activation
// may take over an existing one, and the users it is available to.
type FunctionalAlias struct {
	Alias                      string
	MaxSimultaneousActivations uint32
	AllowTakeover              bool
	Users                      []string // <mcptt-user-list>
}

// ServiceConfigDocument is the MC service configuration document
// (TS 24.484 clause 8.4): the domain-wide settings every UE and every
// user profile of the domain is provisioned against. Only the
// elements this estate has an operational use for are modelled — see
// doc.go.
type ServiceConfigDocument struct {
	// Domain is the "domain" attribute (clause 8.4.2.1 item 1).
	Domain string
	// MinLengthAlias is <common>/<min-length-alias> (item 2).
	MinLengthAlias uint16
	// Emergency, ImminentPeril and Normal are the three
	// resource-priority bindings clause 8.4.2.1 items 9–11 require
	// ("shall include one").
	Emergency     ResourcePriority
	ImminentPeril ResourcePriority
	Normal        ResourcePriority
	// FunctionalAliases is the <anyExt>/<functional-alias-list>
	// (item 13.a).
	FunctionalAliases []FunctionalAlias
}

// Validate applies the structural rules TS 24.484 clause 8.4.2.1
// states as "shall", plus one operational rule (a functional alias
// that can never be activated is a provisioning mistake, not a valid
// document): every refusal here is a *Fault, named for what to fix.
func (d *ServiceConfigDocument) Validate() error {
	if d.Domain == "" {
		return ConstraintFailure("service configuration document needs a domain (TS 24.484 §8.4.2.1 item 1)")
	}
	if err := d.Emergency.validate("emergency-resource-priority"); err != nil {
		return ConstraintFailure(err.Error())
	}
	if err := d.ImminentPeril.validate("imminent-peril-resource-priority"); err != nil {
		return ConstraintFailure(err.Error())
	}
	if err := d.Normal.validate("normal-resource-priority"); err != nil {
		return ConstraintFailure(err.Error())
	}
	seen := map[string]bool{}
	for _, fa := range d.FunctionalAliases {
		if fa.Alias == "" {
			return ConstraintFailure("a functional-alias entry needs the <functional-alias> value (TS 24.484 §8.4.2.1 item 13.a.i)")
		}
		if seen[fa.Alias] {
			return ConstraintFailure(fmt.Sprintf("functional alias %q is listed more than once", fa.Alias))
		}
		seen[fa.Alias] = true
		if fa.MaxSimultaneousActivations == 0 {
			return ConstraintFailure(fmt.Sprintf("functional alias %q allows zero simultaneous activations, so it could never be granted (TS 24.484 §8.4.2.1 item 13.a.ii)", fa.Alias))
		}
	}
	return nil
}

// ── wire structs ─────────────────────────────────────────────────────

type xmlServiceConfig struct {
	XMLName xml.Name              `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 service-configuration-info"`
	Params  xmlServiceConfigParam `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 service-configuration-params"`
}

type xmlServiceConfigParam struct {
	Domain        string                 `xml:"domain,attr"`
	Common        xmlServiceConfigCommon `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 common"`
	Emergency     xmlResourcePriority    `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 emergency-resource-priority"`
	ImminentPeril xmlResourcePriority    `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 imminent-peril-resource-priority"`
	Normal        xmlResourcePriority    `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 normal-resource-priority"`
	AnyExt        *xmlServiceConfigExt   `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 anyExt,omitempty"`
}

// xmlServiceConfigExt is the <anyExt> element of clause 8.4.2.1 item
// 13, holding the functional-alias catalogue this package models.
type xmlServiceConfigExt struct {
	FunctionalAliases *xmlFunctionalAliasList `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 functional-alias-list,omitempty"`
}

type xmlServiceConfigCommon struct {
	MinLengthAlias uint16 `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 min-length-alias"`
}

type xmlResourcePriority struct {
	Namespace string `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 resource-priority-namespace"`
	Priority  string `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 resource-priority-priority"`
}

type xmlFunctionalAliasList struct {
	Entries []xmlFunctionalAlias `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 functional-alias-entry"`
}

type xmlFunctionalAlias struct {
	Alias         string       `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 functional-alias"`
	MaxSimulActiv uint32       `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 max-simultaneous-activations"`
	AllowTakeover bool         `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 allow-takeover"`
	UserList      *xmlUserList `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 mcptt-user-list,omitempty"`
}

type xmlUserList struct {
	Entry []string `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 entry"`
}

func marshalFunctionalAlias(fa FunctionalAlias) xmlFunctionalAlias {
	x := xmlFunctionalAlias{Alias: fa.Alias, MaxSimulActiv: fa.MaxSimultaneousActivations, AllowTakeover: fa.AllowTakeover}
	if len(fa.Users) > 0 {
		x.UserList = &xmlUserList{Entry: fa.Users}
	}
	return x
}

func parseFunctionalAlias(x xmlFunctionalAlias) FunctionalAlias {
	fa := FunctionalAlias{Alias: x.Alias, MaxSimultaneousActivations: x.MaxSimulActiv, AllowTakeover: x.AllowTakeover}
	if x.UserList != nil {
		fa.Users = x.UserList.Entry
	}
	return fa
}

// Marshal validates and renders the whole document.
func (d *ServiceConfigDocument) Marshal() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	doc := xmlServiceConfig{Params: xmlServiceConfigParam{
		Domain:        d.Domain,
		Common:        xmlServiceConfigCommon{MinLengthAlias: d.MinLengthAlias},
		Emergency:     xmlResourcePriority(d.Emergency),
		ImminentPeril: xmlResourcePriority(d.ImminentPeril),
		Normal:        xmlResourcePriority(d.Normal),
	}}
	if len(d.FunctionalAliases) > 0 {
		fal := &xmlFunctionalAliasList{}
		for _, fa := range d.FunctionalAliases {
			fal.Entries = append(fal.Entries, marshalFunctionalAlias(fa))
		}
		doc.Params.AnyExt = &xmlServiceConfigExt{FunctionalAliases: fal}
	}
	out, err := xml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), out...), nil
}

// ParseServiceConfigDocument decodes and validates a service
// configuration document.
func ParseServiceConfigDocument(b []byte) (*ServiceConfigDocument, error) {
	var x xmlServiceConfig
	if err := xml.Unmarshal(b, &x); err != nil {
		return nil, BadRequest("service configuration document: " + err.Error())
	}
	if x.XMLName.Space != NSServiceConfig {
		return nil, BadRequest(fmt.Sprintf("service configuration document in namespace %q, want %s (TS 24.484 §8.4.2.4)", x.XMLName.Space, NSServiceConfig))
	}
	d := &ServiceConfigDocument{
		Domain:         x.Params.Domain,
		MinLengthAlias: x.Params.Common.MinLengthAlias,
		Emergency:      ResourcePriority(x.Params.Emergency),
		ImminentPeril:  ResourcePriority(x.Params.ImminentPeril),
		Normal:         ResourcePriority(x.Params.Normal),
	}
	if x.Params.AnyExt != nil && x.Params.AnyExt.FunctionalAliases != nil {
		for _, e := range x.Params.AnyExt.FunctionalAliases.Entries {
			d.FunctionalAliases = append(d.FunctionalAliases, parseFunctionalAlias(e))
		}
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

// serviceConfigParts are the named subsets a GET may retrieve instead
// of the whole document (see doc.go "Retrieve a named subset"). Each
// value is the literal inner XML of that element as marshalled inside
// the whole document.
var serviceConfigParts = map[string]func(*ServiceConfigDocument) ([]byte, error){
	"resource-priority": func(d *ServiceConfigDocument) ([]byte, error) {
		type triple struct {
			Emergency     xmlResourcePriority `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 emergency-resource-priority"`
			ImminentPeril xmlResourcePriority `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 imminent-peril-resource-priority"`
			Normal        xmlResourcePriority `xml:"urn:3gpp:ns:mcpttServiceConfig:1.0 normal-resource-priority"`
		}
		return xml.Marshal(triple{xmlResourcePriority(d.Emergency), xmlResourcePriority(d.ImminentPeril), xmlResourcePriority(d.Normal)})
	},
	"functional-aliases": func(d *ServiceConfigDocument) ([]byte, error) {
		fal := &xmlFunctionalAliasList{}
		for _, fa := range d.FunctionalAliases {
			fal.Entries = append(fal.Entries, marshalFunctionalAlias(fa))
		}
		return xml.Marshal(fal)
	},
}

// Part renders the named subset (see serviceConfigParts) of the
// document, or a NotFound fault when name is not one of them.
func (d *ServiceConfigDocument) Part(name string) ([]byte, error) {
	fn, ok := serviceConfigParts[name]
	if !ok {
		return nil, NotFound(fmt.Sprintf("service configuration document has no named subset %q", name))
	}
	return fn(d)
}
