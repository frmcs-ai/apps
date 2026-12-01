// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// pis — Passenger Information System trackside FRMCS application.
// UIC FRMCS FIS Fig 2; FRS §11.33 "Passenger Information System
// data communication"; FRS §10.23–§10.25 Public Address.
//
// Accepts incoming PIS data sessions from on-board PIS. Operators
// inject PA text via POST -status-addr/announce which opens an outgoing
// announcement session per target train and carries the announcement
// text to the on-board PIS display as an MCData standalone SDS
// (3GPP TS 24.282 §9.2.2.2.1) through the track-side MCData server.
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
	acceptCats  = flag.String("pis-accept-category", "pis-data,pis-pa", "Comma-separated CommunicationCategory values accepted")
	outCategory = flag.String("pis-announce-category", "pis-pa", "CommunicationCategory used on outgoing announcement sessions")
	localAppIP  = flag.String("pis-local-ip", "127.0.0.1", "Local application IPv4 address for Accept responses and the MCData client")
	statusAddr  = flag.String("status-addr", "", "HTTP status/healthz/announce address. Empty = disabled.")

	// MCData SDS transport (TS 24.282). Empty -pis-sds-server means this
	// deployment carries no MCData SDS: announcements open FRMCS sessions
	// only and every result says so explicitly.
	sdsServer   = flag.String("pis-sds-server", "", "host:port of the track-side MCData server SIP listener (TS 24.282). Empty = MCData SDS not deployed.")
	sdsPSI      = flag.String("pis-sds-psi", "", "Participating MCData function PSI, the MESSAGE Request-URI (TS 24.282 §6.2.4.1)")
	sdsMCDataID = flag.String("pis-sds-mcdata-id", "", "This application's MCData ID (SIP URI)")
	sdsClientID = flag.String("pis-sds-client-id", "", "MCData client ID (<mcdata-client-id>, TS 24.282 §9.2.2.2.1 item 2b)")
	sdsPort     = flag.Int("pis-sds-sip-port", 0, "Local UDP port of the MCData client (registered Contact port)")
	sdsExpires  = flag.Int("pis-sds-register-expires", 0, "Registration lifetime in seconds (RFC 3261 §10.2.1.1)")
	sdsMaxBytes = flag.Int("pis-sds-max-data-size-sds-bytes", 0, "<max-data-size-sds-bytes> of the MCData service configuration (TS 24.484; TS 24.282 §11.1 item 3)")
	sdsTargets  = flag.String("pis-sds-targets", "", "TS_APP RemoteId to on-board PIS MCData ID map, comma-separated remoteId=sip:uri")
)

type announcement struct {
	Text    string           `json:"text"`
	Targets []tsapp.RemoteId `json:"targets"`
}

func main() {
	frmcsapp.App{
		Name:            "pis",
		Description:     "Trackside Passenger Information System (UIC FRMCS FRS §11.33, §10.23–§10.25) over MCData SDS (TS 24.282)",
		AppCategory:     "ext.pis",
		DefaultStaticID: "pis-trackside-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			localIP := tsapp.V4From(tsapp.Ipv4Address(*localAppIP))
			rt.Router = frmcsapp.NewCategoryRouter(localIP, frmcsapp.SplitCategories(*acceptCats)...)

			var em *mcxsip.Emitter
			if *sdsServer != "" {
				var err error
				em, err = mcxsip.StartEmitter(ctx, mcxsip.ClientOptions{LocalIP: *localAppIP, LocalPort: *sdsPort, Server: *sdsServer,
					MCDataID: *sdsMCDataID, ClientID: *sdsClientID, PSI: *sdsPSI, RegisterExpires: *sdsExpires, MaxSDSBytes: *sdsMaxBytes, Log: rt.Log.Printf},
					*sdsTargets, "-pis-sds-targets")
				if err != nil {
					return err
				}
				rt.Log.Printf("MCData SDS client %s -> %s (%d targets mapped)", *sdsMCDataID, *sdsServer, em.Targets())
			} else {
				rt.Log.Printf("MCData SDS not deployed (-pis-sds-server empty): announcements open FRMCS sessions only, no text is carried")
			}

			announceHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					http.Error(w, "POST required", http.StatusMethodNotAllowed)
					return
				}
				var a announcement
				body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
				if err := json.Unmarshal(body, &a); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if a.Text == "" || len(a.Targets) == 0 {
					http.Error(w, "text and at least one target required", http.StatusBadRequest)
					return
				}
				results := fanOut(r.Context(), rt, localIP, tsapp.CommunicationCategory(*outCategory), a, em)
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
				Service: "pis",
				Extra:   extra,
				Routes:  map[string]http.Handler{"/announce": announceHandler},
			}.Start(ctx, rt)
		},
	}.Main()
}

type dispatchResult struct {
	Target    tsapp.RemoteId  `json:"target"`
	SessionId tsapp.SessionId `json:"sessionId,omitempty"`
	Error     string          `json:"error,omitempty"`
	mcxsip.EmitResult
}

// fanOut opens an outgoing session to each target, tracks it via
// TrackOutgoing so the openSession final-answer notification updates
// its state, and sends the announcement text as SDS.
func fanOut(ctx context.Context, rt *frmcsapp.Runtime, localIP tsapp.IpAddress, cat tsapp.CommunicationCategory, a announcement, em *mcxsip.Emitter) []dispatchResult {
	out := make([]dispatchResult, 0, len(a.Targets))
	for _, t := range a.Targets {
		res := dispatchResult{Target: t, EmitResult: mcxsip.NotDeployed()}
		opened, err := rt.Client.OpenSession(ctx, rt.Session.DynamicId, tsapp.TSSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: cat,
			Recipient:             tsapp.Recipient{RemoteId: t},
		})
		if err != nil {
			res.Error = err.Error()
			rt.Log.Printf("announce: target=%s failed: %v", t, err)
		} else {
			res.SessionId = opened.SessionId
			rt.TrackOutgoing(opened.SessionId, t, cat)
			rt.Log.Printf("announce: target=%s sid=%s text=%q", t, opened.SessionId, a.Text)
		}
		if em != nil {
			res.EmitResult = em.Emit(string(t), a.Text, "")
		}
		out = append(out, res)
	}
	return out
}
