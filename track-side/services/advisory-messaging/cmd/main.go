// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// advisory-messaging — Advisory Messaging trackside FRMCS application.
// UIC FRMCS FIS Fig 2; FRS §11.15 "Critical Advisory Messaging
// services (safety-related data communication)"; FRS §11.25 "Train
// driver advisory — train performance data communication".
//
// Operators push critical advisories and driver advisory content to
// trains via POST -status-addr/advisory. Each advisory opens the FRMCS
// session toward the target (TS_APP OpenSession, CommunicationCategory
// encoding critical vs performance) and carries the text as an MCData
// standalone SDS (3GPP TS 24.282 §9.2.2.2.1) through the track-side
// MCData server to the on-board advisory client, the FRMCS v2
// messaging transport. A critical advisory asks for a DELIVERY
// disposition (§15.2.3) so the delivered notification (§12.2.1)
// evidences receipt by the cab.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/frmcsapp"
	"github.com/makemytechnology/mmt-mcx/mcxsip"
	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

var (
	acceptCats = flag.String("adv-accept-category",
		"advisory-critical,advisory-driver",
		"Comma-separated CommunicationCategory values accepted")
	criticalCat = flag.String("adv-critical-category", "advisory-critical", "CommunicationCategory for critical (safety-related) advisories (FRS §11.15)")
	driverCat   = flag.String("adv-driver-category", "advisory-driver", "CommunicationCategory for driver-performance advisories (FRS §11.25)")
	localAppIP  = flag.String("adv-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses and the MCData client")
	statusAddr  = flag.String("status-addr", "", "HTTP status/healthz/advisory address. Empty = disabled.")

	// MCData SDS transport (TS 24.282). Empty -adv-sds-server means this
	// deployment carries no MCData SDS: advisories open FRMCS sessions
	// only and every result says so explicitly.
	sdsServer   = flag.String("adv-sds-server", "", "host:port of the track-side MCData server SIP listener (TS 24.282). Empty = MCData SDS not deployed.")
	sdsPSI      = flag.String("adv-sds-psi", "", "Participating MCData function PSI, the MESSAGE Request-URI (TS 24.282 §6.2.4.1)")
	sdsMCDataID = flag.String("adv-sds-mcdata-id", "", "This application's MCData ID (SIP URI)")
	sdsClientID = flag.String("adv-sds-client-id", "", "MCData client ID (<mcdata-client-id>, TS 24.282 §9.2.2.2.1 item 2b)")
	sdsPort     = flag.Int("adv-sds-sip-port", 0, "Local UDP port of the MCData client (registered Contact port)")
	sdsExpires  = flag.Int("adv-sds-register-expires", 0, "Registration lifetime in seconds (RFC 3261 §10.2.1.1)")
	sdsMaxBytes = flag.Int("adv-sds-max-data-size-sds-bytes", 0, "<max-data-size-sds-bytes> of the MCData service configuration (TS 24.484; TS 24.282 §11.1 item 3)")
	sdsTargets  = flag.String("adv-sds-targets", "", "TS_APP RemoteId to on-board MCData ID map, comma-separated remoteId=sip:uri; a target without a mapping cannot receive SDS")
)

type advisory struct {
	Kind    string           `json:"kind"` // "critical" | "driver"
	Text    string           `json:"text"`
	Targets []tsapp.RemoteId `json:"targets"`
}

func main() {
	frmcsapp.App{
		Name:            "advisory-messaging",
		Description:     "Trackside Advisory Messaging (UIC FRMCS FRS §11.15, §11.25) over MCData SDS (TS 24.282)",
		AppCategory:     "ext.advisory-messaging",
		DefaultStaticID: "advisory-messaging-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			localIP := tsapp.V4From(tsapp.Ipv4Address(*localAppIP))
			rt.Router = frmcsapp.NewCategoryRouter(localIP, frmcsapp.SplitCategories(*acceptCats)...)

			var em *mcxsip.Emitter
			if *sdsServer != "" {
				var err error
				em, err = mcxsip.StartEmitter(ctx, mcxsip.ClientOptions{LocalIP: *localAppIP, LocalPort: *sdsPort, Server: *sdsServer,
					MCDataID: *sdsMCDataID, ClientID: *sdsClientID, PSI: *sdsPSI, RegisterExpires: *sdsExpires, MaxSDSBytes: *sdsMaxBytes, Log: rt.Log.Printf},
					*sdsTargets, "-adv-sds-targets")
				if err != nil {
					return err
				}
				rt.Log.Printf("MCData SDS client %s -> %s (%d targets mapped)", *sdsMCDataID, *sdsServer, em.Targets())
			} else {
				rt.Log.Printf("MCData SDS not deployed (-adv-sds-server empty): advisories open FRMCS sessions only, no text is carried")
			}

			// CAP 1.2 alert ingest (GAP-INT-003), deployed only with a corridor
			// file and an accepted-sender list (cap.go).
			capIn, err := newCAPIngest(rt, localIP, em)
			if err != nil {
				return err
			}
			capH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if capIn == nil {
					http.Error(w, "CAP ingest not deployed (-adv-cap-corridor / -adv-cap-senders empty)", http.StatusServiceUnavailable)
					return
				}
				capIn.Handle(w, r)
			})
			capAlertsH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if capIn == nil {
					http.Error(w, "CAP ingest not deployed", http.StatusServiceUnavailable)
					return
				}
				capIn.Alerts(w, r)
			})

			advisoryH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					http.Error(w, "POST required", http.StatusMethodNotAllowed)
					return
				}
				var req advisory
				body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
				if err := json.Unmarshal(body, &req); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				var cat tsapp.CommunicationCategory
				switch req.Kind {
				case "critical":
					cat = tsapp.CommunicationCategory(*criticalCat)
				case "driver":
					cat = tsapp.CommunicationCategory(*driverCat)
				default:
					http.Error(w, `kind must be "critical" or "driver"`, http.StatusBadRequest)
					return
				}
				if req.Text == "" || len(req.Targets) == 0 {
					http.Error(w, "text and at least one target required", http.StatusBadRequest)
					return
				}
				rt.Log.Printf("ADVISORY [%s] -> %d targets: %s", req.Kind, len(req.Targets), req.Text)
				results := dispatch(r.Context(), rt, localIP, cat, req, em)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(results)
			})

			extra := func() map[string]any {
				out := map[string]any{"mcdata": "not deployed", "cap": capIn.Snapshot()}
				if em != nil {
					for k, v := range em.Snapshot() {
						out[k] = v
					}
				}
				return out
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "advisory-messaging",
				Extra:   extra,
				Routes:  map[string]http.Handler{"/advisory": advisoryH, "/cap": capH, "/cap/alerts": capAlertsH},
			}.Start(ctx, rt)
		},
	}.Main()
}

type result struct {
	Target    tsapp.RemoteId  `json:"target"`
	SessionId tsapp.SessionId `json:"sessionId,omitempty"`
	Error     string          `json:"error,omitempty"`
	mcxsip.EmitResult
}

func dispatch(ctx context.Context, rt *frmcsapp.Runtime, localIP tsapp.IpAddress, cat tsapp.CommunicationCategory, a advisory, em *mcxsip.Emitter) []result {
	out := make([]result, 0, len(a.Targets))
	for _, t := range a.Targets {
		r := result{Target: t, EmitResult: mcxsip.NotDeployed()}
		opened, err := rt.Client.OpenSession(ctx, rt.Session.DynamicId, tsapp.TSSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: cat,
			Recipient:             tsapp.Recipient{RemoteId: t},
		})
		if err != nil {
			r.Error = err.Error()
		} else {
			r.SessionId = opened.SessionId
			rt.TrackOutgoing(opened.SessionId, t, cat)
		}
		if em != nil {
			disposition := ""
			if a.Kind == "critical" {
				disposition = "delivery" // FRS §11.15 safety-related: receipt is evidenced
			}
			r.EmitResult = em.Emit(string(t), a.Text, disposition)
		}
		out = append(out, r)
	}
	return out
}
