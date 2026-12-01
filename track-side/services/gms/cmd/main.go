// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// gms — group management server for the FRMCS track-side plane: the
// key management side of group management (3GPP TS 23.280 §10.1.2.7
// 'Notify group configuration'; TS 24.481 clause 6.3.13 subscription
// and notification, clause 7.7 GKTP documents) distributing the group
// master keys of TS 33.180 clause 5.7 / 7.3 to the members of each
// railway group (REC areas, voice groups, the CCTV group) as
// MIKEY-SAKKE I_MESSAGEs signed as the GMS's server URI. The shared
// mmt-mcx/mcgms implements the procedures; this binary mounts them.
//
// Mounted as a trackside FRMCS application (TS_APP local binding,
// category "mcx-gms") like the KMS and the MCData server so the FRMCS
// gateway sees it. Groups and members come from a JSON file; there is
// no default group, no default lifetime and no default token policy.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcgms"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats    = flag.String("gms-accept-category", "mcx-gms", "Comma-separated CommunicationCategory values accepted on the TS_APP side")
	statusAddr    = flag.String("status-addr", "", "HTTP status/healthz address, e.g. :8080. Empty = disabled.")
	localAppIP    = flag.String("gms-local-ip", "", "Local IPv4 address placed in Via headers and returned on TS_APP accept (required)")
	sipListenHost = flag.String("gms-sip-host", "0.0.0.0", "SIP listen host")
	sipListenPort = flag.Int("gms-sip-port", 0, "SIP listen port (UDP, required)")
	gmsURI        = flag.String("gms-uri", "", "GMS server URI: the HTTP URI of the group AUID directory under the XCAP root, the identity the KMS keys and every GKTP is signed as (TS 24.481 §7.4.2 d.2; required)")
	gmsPSI        = flag.String("gms-psi", "", "Public service identity for subscriptions, the SUBSCRIBE Request-URI (TS 24.481 §6.3.13.2.1 b; required)")
	xcapRoot      = flag.String("gms-xcap-root", "", "XCAP root URI the subscribed entries are relative to (RFC 5874 §4.2; required)")
	groupsFile    = flag.String("gms-groups", "", "JSON file of groups: {\"groups\":[{\"id\":\"sip:...\",\"members\":[...],\"protect_media\":true,\"text\":\"...\"}]} (required)")
	tokenPolicy   = flag.String("gms-access-token", "", "Access-token policy for SUBSCRIBE: required | not-deployed (TS 24.481 §6.3.13.2.1 c; required, no default)")
	maxExpires    = flag.Duration("gms-max-expires", 0, "Longest subscription lifetime granted, also used when a SUBSCRIBE carries no Expires (RFC 6665 §4.2.1.1; required)")
	kmsBase       = flag.String("gms-kms-base", "", "KMS HTTPS root including the TS 33.180 D.2.1 tree (required)")
	kmsURI        = flag.String("gms-kms-uri", "", "KMS URI (KmsUri of the KMS certificate; required)")
	kmsTrKFile    = flag.String("gms-kms-transport-key-file", "", "File holding the 32-octet Transport Key shared with the KMS (TS 33.180 D.3.4.1; required)")
	kmsCAFile     = flag.String("gms-kms-server-ca", "", "PEM CA bundle that signs the KMS HTTPS certificate (empty = system roots)")
	kmsTimeout    = flag.Duration("gms-kms-timeout", 10*time.Second, "HTTP timeout for KMS provisioning")
	clockSkew     = flag.Duration("gms-clock-skew", 5*time.Minute, "Allowed |now − I_MESSAGE timestamp| (RFC 3830 §5.4 local policy)")
)

type groupsDoc struct {
	Groups []struct {
		ID           string   `json:"id"`
		Members      []string `json:"members"`
		ProtectMedia *bool    `json:"protect_media"`
		Text         string   `json:"text"`
	} `json:"groups"`
}

func loadGroups(path string) ([]mcgms.Group, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc groupsDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(doc.Groups) == 0 {
		return nil, fmt.Errorf("%s: no groups", path)
	}
	var out []mcgms.Group
	for i, g := range doc.Groups {
		if g.ID == "" || len(g.Members) == 0 || g.ProtectMedia == nil {
			return nil, fmt.Errorf("%s: group %d needs id, members and protect_media (TS 24.481 §7.7.11 d)", path, i)
		}
		out = append(out, mcgms.Group{ID: g.ID, Members: g.Members, ProtectMedia: *g.ProtectMedia, Text: g.Text})
	}
	return out, nil
}

func main() {
	frmcsapp.App{
		Name:            "gms",
		Description:     "Track-side group management server: GMK distribution (3GPP TS 24.481 §6.3.13/§7.7, TS 33.180 §5.7)",
		AppCategory:     "ext.gms",
		DefaultStaticID: "gms-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			if *localAppIP == "" || *sipListenPort <= 0 {
				return errors.New("gms: -gms-local-ip and -gms-sip-port are required")
			}
			if *groupsFile == "" {
				return errors.New("gms: -gms-groups is required")
			}
			rt.Router = frmcsapp.NewCategoryRouter(tsapp.V4From(tsapp.Ipv4Address(*localAppIP)), frmcsapp.SplitCategories(*acceptCats)...)
			groups, err := loadGroups(*groupsFile)
			if err != nil {
				return fmt.Errorf("gms groups: %w", err)
			}
			srv, err := mcxsip.StartGMS(ctx, mcxsip.GMSOptions{
				ListenHost: *sipListenHost, Port: *sipListenPort, LocalIP: *localAppIP,
				Config: mcgms.Config{URI: *gmsURI, PSI: *gmsPSI, XCAPRoot: *xcapRoot, AccessToken: mcgms.TokenPolicy(*tokenPolicy), MaxExpires: *maxExpires},
				KMS:    mcxsip.KMSOptions{Base: *kmsBase, URI: *kmsURI, TransportKeyFile: *kmsTrKFile, ServerCAFile: *kmsCAFile, Timeout: *kmsTimeout, ClockSkew: *clockSkew},
				Groups: groups, Log: rt.Log.Printf})
			if err != nil {
				return err
			}
			routes := map[string]http.Handler{
				"/gms/rekey":  groupAction(func(g string) (any, error) { id, err := srv.Rekey(ctx, g); return map[string]any{"gmk_id": fmt.Sprintf("%08x", uint32(id))}, err }),
				"/gms/retire": groupAction(func(g string) (any, error) { n, err := srv.Retire(ctx, g); return map[string]any{"retired": n}, err }),
				"/gms/revoke": groupAction(func(g string) (any, error) { return map[string]any{"revoked": true}, srv.Revoke(ctx, g) }),
			}
			return frmcsapp.StatusServer{Addr: *statusAddr, Service: "gms", Extra: func() map[string]any { return map[string]any{"gms": srv.Snapshot()} }, Routes: routes}.Start(ctx, rt)
		},
	}.Main()
}

// groupAction is POST {"group": "..."} → the action's result.
func groupAction(fn func(group string) (any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			Group string `json:"group"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Group == "" {
			http.Error(w, "group required", http.StatusBadRequest)
			return
		}
		out, err := fn(in.Group)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	})
}
