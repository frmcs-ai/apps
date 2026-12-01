// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset147

import (
	"fmt"
	"strings"
)

// URIForm is the full IEC 61375-2-5 network URI:
//
//	deviceName.functionName@vehicleID.consistID.trainID
//
// This is the canonical identity for a consist-network endpoint,
// carried in Subset-147 addressing as well as the TS_APP/OB_APP
// local IP binding layer above it.
type URIForm struct {
	Device   string
	Function string
	Vehicle  string
	Consist  string
	Train    string
}

// String returns the IEC 61375-2-5 dotted URI form, omitting empty
// segments where permitted.
func (u URIForm) String() string {
	left := u.Device
	if u.Function != "" {
		if left == "" {
			left = u.Function
		} else {
			left += "." + u.Function
		}
	}
	var right []string
	if u.Vehicle != "" {
		right = append(right, u.Vehicle)
	}
	if u.Consist != "" {
		right = append(right, u.Consist)
	}
	if u.Train != "" {
		right = append(right, u.Train)
	}
	if len(right) == 0 {
		return left
	}
	return left + "@" + strings.Join(right, ".")
}

// ParseURI parses a `device.function@vehicle.consist.train` URI.
func ParseURI(s string) (URIForm, error) {
	if s == "" {
		return URIForm{}, fmt.Errorf("subset147: empty URI")
	}
	at := strings.IndexByte(s, '@')
	if at < 0 {
		return URIForm{}, fmt.Errorf("subset147: URI %q missing '@'", s)
	}
	left, right := s[:at], s[at+1:]
	u := URIForm{}
	if dot := strings.IndexByte(left, '.'); dot >= 0 {
		u.Device = left[:dot]
		u.Function = left[dot+1:]
	} else {
		u.Device = left
	}
	parts := strings.Split(right, ".")
	if len(parts) > 0 {
		u.Vehicle = parts[0]
	}
	if len(parts) > 1 {
		u.Consist = parts[1]
	}
	if len(parts) > 2 {
		u.Train = parts[2]
	}
	if len(parts) > 3 {
		return URIForm{}, fmt.Errorf("subset147: URI %q has more than 3 address segments", s)
	}
	return u, nil
}

// ConsistID, VehicleID, FunctionName are convenience named strings.
type (
	ConsistID    string
	VehicleID    string
	FunctionName string
)
