// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import "net/url"

// Document selectors address a document by its AUID and its place in
// the XCAP tree (RFC 4825 §5): the "global" tree for documents shared
// by a domain (the service configuration document, and a group
// document addressed by its group ID per TS 24.481 §7.2.10.2), or the
// "users/<XUI>" tree for documents scoped to one MC service user (a
// user profile or a UE configuration document). GroupSelector lives
// in group.go beside the document it addresses; the others are here.

// ServiceConfigSelector is the selector of the service configuration
// document of a domain (TS 24.484 clause 8.4; one document per
// domain, named by the domain itself under the global tree).
func ServiceConfigSelector(domain string) string {
	return AUIDServiceConfig + "/global/" + url.PathEscape(domain)
}

// UserProfileSelector is the selector of one user's user profile
// document (TS 24.484 clause 8.3), addressed under the AUID's users
// tree by the user's XUI.
func UserProfileSelector(xui string) string {
	return AUIDUserProfile + "/users/" + url.PathEscape(xui) + "/user-profile"
}

// UEConfigSelector is the selector of one user's UE configuration
// document (TS 24.484 clause 8.2), addressed under the AUID's users
// tree by the user's XUI.
func UEConfigSelector(xui string) string {
	return AUIDUEConfig + "/users/" + url.PathEscape(xui) + "/ue-config"
}
