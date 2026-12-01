// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// trackside-warning — Trackside Maintenance Warning System FRMCS
// application. UIC FRMCS FIS Fig 2; FRS §11.7 "Trackside Maintenance
// Warning System communication"; FRS §10.7 trackside maintenance
// voice (not handled here; that lives in vas).
//
// Accepts incoming warning sessions from on-board safety devices.
// Trackside operators push warnings outbound via POST
// -status-addr/warn; each warning opens an outgoing FRMCS session per
// target train and carries the warning text to the cab as an MCData
// standalone SDS (3GPP TS 24.282 §9.2.2.2.1) through the track-side
// MCData server; the cab's advisory receiver (the driver HMI endpoint)
// terminates it. A critical warning asks for a DELIVERY disposition
// (§15.2.3) so receipt is evidenced (§12.2.1).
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
	acceptCats  = flag.String("tsw-accept-category", "trackside-warning-data", "Comma-separated CommunicationCategory values accepted")
	outCategory = flag.String("tsw-warn-category", "trackside-warning-data", "CommunicationCategory used on outgoing warning sessions")
	localAppIP  = flag.String("tsw-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses and the MCData client")
	statusAddr  = flag.String("status-addr", "", "HTTP status/healthz/warn address. Empty = disabled.")

	// MCData SDS transport (TS 24.282). Empty -tsw-sds-server means this
	// deployment carries no MCData SDS: warnings open FRMCS sessions only
	// and every result says so explicitly.
	sdsServer   = flag.String("tsw-sds-server", "", "host:port of the track-side MCData server SIP listener (TS 24.282). Empty = MCData SDS not deployed.")
	sdsPSI      = flag.String("tsw-sds-psi", "", "Participating MCData function PSI, the MESSAGE Request-URI (TS 24.282 §6.2.4.1)")
	sdsMCDataID = flag.String("tsw-sds-mcdata-id", "", "This application's MCData ID (SIP URI)")
	sdsClientID = flag.String("tsw-sds-client-id", "", "MCData client ID (<mcdata-client-id>, TS 24.282 §9.2.2.2.1 item 2b)")
	sdsPort     = flag.Int("tsw-sds-sip-port", 0, "Local UDP port of the MCData client (registered Contact port)")
	sdsExpires  = flag.Int("tsw-sds-register-expires", 0, "Registration lifetime in seconds (RFC 3261 §10.2.1.1)")
	sdsMaxBytes = flag.Int("tsw-sds-max-data-size-sds-bytes", 0, "<max-data-size-sds-bytes> of the MCData service configuration (TS 24.484; TS 24.282 §11.1 item 3)")
	sdsTargets  = flag.String("tsw-sds-targets", "", "TS_APP RemoteId to on-board MCData ID map (the cab's advisory receiver), comma-separated remoteId=sip:uri")
)

type warning struct {
	Severity string           `json:"severity"` // "critical" | "info"
	Location string           `json:"location"` // free-form geo / kilometre marker
	Text     string           `json:"text"`
	Targets  []tsapp.RemoteId `json:"targets"`
}

func main() {
	frmcsapp.App{
		Name:            "trackside-warning",
		Description:     "Trackside Maintenance Warning System (UIC FRMCS FRS §11.7) over MCData SDS (TS 24.282)",
		AppCategory:     "ext.trackside-warning",
		DefaultStaticID: "trackside-warning-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			localIP := tsapp.V4From(tsapp.Ipv4Address(*localAppIP))
			rt.Router = frmcsapp.NewCategoryRouter(localIP, frmcsapp.SplitCategories(*acceptCats)...)

			var em *mcxsip.Emitter
			if *sdsServer != "" {
				var err error
				em, err = mcxsip.StartEmitter(ctx, mcxsip.ClientOptions{LocalIP: *localAppIP, LocalPort: *sdsPort, Server: *sdsServer,
					MCDataID: *sdsMCDataID, ClientID: *sdsClientID, PSI: *sdsPSI, RegisterExpires: *sdsExpires, MaxSDSBytes: *sdsMaxBytes, Log: rt.Log.Printf},
					*sdsTargets, "-tsw-sds-targets")
				if err != nil {
					return err
				}
				rt.Log.Printf("MCData SDS client %s -> %s (%d targets mapped)", *sdsMCDataID, *sdsServer, em.Targets())
			} else {
				rt.Log.Printf("MCData SDS not deployed (-tsw-sds-server empty): warnings open FRMCS sessions only, no text is carried")
			}

			warn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					http.Error(w, "POST required", http.StatusMethodNotAllowed)
					return
				}
				var req warning
				body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
				if err := json.Unmarshal(body, &req); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if req.Text == "" || len(req.Targets) == 0 {
					http.Error(w, "text and at least one target required", http.StatusBadRequest)
					return
				}
				rt.Log.Printf("WARN (%s) loc=%s: %s -> %d targets", req.Severity, req.Location, req.Text, len(req.Targets))
				results := dispatchWarning(r.Context(), rt, localIP, tsapp.CommunicationCategory(*outCategory), req, em)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(results)
			})

			extra := func() map[string]any {
				if em == nil {
					return map[string]any{"mcdata": "not deployed"}
				}
				return em.Snapshot()
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "trackside-warning",
				Extra:   extra,
				Routes:  map[string]http.Handler{"/warn": warn},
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

// warningText is the SDS TEXT payload: the location prefix keeps the
// kilometre marker with the warning on the driver's display.
func warningText(w warning) string {
	if w.Location == "" {
		return w.Text
	}
	return w.Location + ": " + w.Text
}

func dispatchWarning(ctx context.Context, rt *frmcsapp.Runtime, localIP tsapp.IpAddress, cat tsapp.CommunicationCategory, w warning, em *mcxsip.Emitter) []result {
	out := make([]result, 0, len(w.Targets))
	for _, t := range w.Targets {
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
			if w.Severity == "critical" {
				disposition = "delivery" // FRS §11.7 safety warning: receipt is evidenced
			}
			r.EmitResult = em.Emit(string(t), warningText(w), disposition)
		}
		out = append(out, r)
	}
	return out
}
