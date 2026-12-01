// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcxauth

import "strings"

// Scope is an MCX authorization scope value (TS 33.180 B.4.2.2).
// Scopes are carried as space-delimited strings in the OAuth 2.0
// scope parameter and bind to the access token returned by the IdMS.
type Scope string

// Standard OIDC + MCX scopes per TS 33.180 Annex B.4.2.2.
const (
	// ScopeOpenID is the OpenID Connect standard scope. Mandatory
	// for every MCX authentication request per B.4.2.2.
	ScopeOpenID Scope = "openid"

	// MCX service scopes.
	ScopePTTService   Scope = "3gpp:mc:ptt_service"
	ScopeVideoService Scope = "3gpp:mc:video_service"
	ScopeDataService  Scope = "3gpp:mc:data_service"

	// Key management service scopes.
	ScopePTTKeyMgmt   Scope = "3gpp:mc:ptt_key_management_service"
	ScopeVideoKeyMgmt Scope = "3gpp:mc:video_key_management_service"
	ScopeDataKeyMgmt  Scope = "3gpp:mc:data_key_management_service"

	// Configuration management scopes.
	ScopePTTConfigMgmt   Scope = "3gpp:mc:ptt_config_management_service"
	ScopeVideoConfigMgmt Scope = "3gpp:mc:video_config_management_service"
	ScopeDataConfigMgmt  Scope = "3gpp:mc:data_config_management_service"

	// Group management scopes.
	ScopePTTGroupMgmt   Scope = "3gpp:mc:ptt_group_management_service"
	ScopeVideoGroupMgmt Scope = "3gpp:mc:video_group_management_service"
	ScopeDataGroupMgmt  Scope = "3gpp:mc:data_group_management_service"

	// Location management scope.
	ScopeLocationMgmt Scope = "3gpp:mc:location_management_service"

	// Recording admin / replay — flagged by the spec as "may be
	// added in the future" in B.4.2.2 but listed there; include for
	// completeness of the current published set.
	ScopeRecordingAdmin  Scope = "3gpp:mc:recording_admin_service"
	ScopeRecordingReplay Scope = "3gpp:mc:recording_replay_service"
)

// ScopesOfString parses an OAuth 2.0 scope parameter value (space-
// delimited) into a slice of Scope values.
func ScopesOfString(raw string) []Scope {
	parts := strings.Fields(raw)
	if len(parts) == 0 {
		return nil
	}
	out := make([]Scope, len(parts))
	for i, p := range parts {
		out[i] = Scope(p)
	}
	return out
}

// ScopesToString encodes a slice of scopes as an OAuth 2.0 scope
// parameter value (space-delimited).
func ScopesToString(scopes []Scope) string {
	if len(scopes) == 0 {
		return ""
	}
	parts := make([]string, len(scopes))
	for i, s := range scopes {
		parts[i] = string(s)
	}
	return strings.Join(parts, " ")
}

// Contains reports whether scopes includes target.
func Contains(scopes []Scope, target Scope) bool {
	for _, s := range scopes {
		if s == target {
			return true
		}
	}
	return false
}
