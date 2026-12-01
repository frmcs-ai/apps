// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

// Runtime is passed to every event hook. It bundles the live OB_APP
// Client, the registered Session, a service-scoped logger, the
// service's session Registry (populated automatically by dispatch),
// and an optional CategoryRouter consulted by the default incoming-
// session handler when no custom hook is supplied.
type Runtime struct {
	Client   *obapp.Client
	Session  *obapp.Session
	Log      *log.Logger
	Registry *Registry
	Router   *CategoryRouter
}

// App describes an on-board FRMCS service and its event handlers.
// Construct one and call Main() from func main() — all flag parsing
// and lifecycle management happens inside.
type App struct {
	// Name is the short service name used as the log prefix, e.g. "rec".
	Name string

	// Description is a one-line human-readable summary printed when
	// required flags are missing.
	Description string

	// AppCategory is the FFFIS Annex A AppCategory registered with
	// the On-Board FRMCS. Must be one of the standardised values
	// ("etcs", "ato", "vas", "tcms") or an "ext."-prefixed extension
	// (FFFIS §9.4.6).
	AppCategory obapp.AppCategory

	// DefaultStaticID is the fallback for the -static-id flag.
	DefaultStaticID string

	// CouplingMode defaults to CouplingLoose when zero.
	CouplingMode obapp.CouplingMode

	// OnReady, if set, runs once after Local Binding succeeds and
	// before the event loop begins. Use it for startup work such as
	// opening outgoing sessions, registering business endpoints, or
	// subscribing to location reporting.
	OnReady func(ctx context.Context, rt *Runtime) error

	// Event hooks — one per ObEventType variant. Any hook left nil is
	// replaced by a sensible default (log; reject for incoming).
	OnIncomingSession        func(ctx context.Context, rt *Runtime, ev *obapp.IncomingSessionNotifData) (obapp.IncomingSessionNotificationResponseData, error)
	OnOpenSessionFinalAnswer func(ctx context.Context, rt *Runtime, ev *obapp.OpenSessionFinalAnswerNotifData)
	OnFtdAvl                 func(ctx context.Context, rt *Runtime, ev *obapp.FtdAvlNotifData)
	OnFsdAvl                 func(ctx context.Context, rt *Runtime, ev *obapp.FsdAvlNotifData)
	OnSessionClosure         func(ctx context.Context, rt *Runtime, ev *obapp.SessionClosureNotifData)
	OnUpcomingDeregistration func(ctx context.Context, rt *Runtime, ev *obapp.UpcomingDeregistrationNotifData)
	OnLocReport              func(ctx context.Context, rt *Runtime, ev *obapp.LocReportNotifData)
}

// Main is the one-line entrypoint for an on-board service binary.
// It parses flags, builds the OB_APP client, performs Local Binding,
// runs the event loop, and shuts down cleanly on SIGINT/SIGTERM.
func (a App) Main() {
	if a.Name == "" {
		log.Fatal("frmcsapp: App.Name is required")
	}
	if a.AppCategory == "" {
		log.Fatal("frmcsapp: App.AppCategory is required")
	}

	var (
		apiRoot    = flag.String("api-root", "", "On-Board FRMCS base URL, e.g. https://10.0.0.1")
		clientCert = flag.String("client-cert", "", "Path to client certificate PEM (FFFIS §6.3.1)")
		clientKey  = flag.String("client-key", "", "Path to client private key PEM")
		serverCA   = flag.String("server-ca", "", "Path to trusted server CA bundle PEM")
		serverName = flag.String("server-name", "", "Expected SAN on On-Board FRMCS cert (default: api-root host)")
		staticID   = flag.String("static-id", a.DefaultStaticID, "Static application identifier (FFFIS §9.4.7)")
	)
	flag.Parse()

	logger := log.New(os.Stderr, fmt.Sprintf("[%s] ", a.Name), log.LstdFlags|log.Lmicroseconds)

	if *apiRoot == "" || *clientCert == "" || *clientKey == "" || *serverCA == "" {
		logger.Printf("%s — %s", a.Name, a.Description)
		logger.Println("Missing required flags. All of -api-root, -client-cert, -client-key, -server-ca are mandatory.")
		flag.Usage()
		os.Exit(2)
	}

	cert, err := obapp.LoadClientCert(*clientCert, *clientKey)
	if err != nil {
		logger.Fatalf("load client cert: %v", err)
	}
	cas, err := obapp.LoadServerCAs(*serverCA)
	if err != nil {
		logger.Fatalf("load server CAs: %v", err)
	}

	client, err := obapp.NewClient(obapp.Config{
		APIRoot:    *apiRoot,
		ClientCert: cert,
		ServerCAs:  cas,
		ServerName: *serverName,
	})
	if err != nil {
		logger.Fatalf("obapp.NewClient: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := a.run(ctx, client, *staticID, logger); err != nil {
		logger.Fatalf("run: %v", err)
	}
	logger.Println("shutdown complete")
}

func (a App) run(ctx context.Context, client *obapp.Client, staticID string, logger *log.Logger) error {
	coupling := a.CouplingMode
	if coupling == "" {
		coupling = obapp.CouplingLoose
	}
	sess, err := client.LocalBind(ctx, obapp.RegisterData{
		AppCategory:  a.AppCategory,
		StaticId:     obapp.StaticId(staticID),
		CouplingMode: coupling,
	})
	if err != nil {
		return fmt.Errorf("local bind: %w", err)
	}
	logger.Printf("registered: appCategory=%s dynamicId=%s", a.AppCategory, sess.DynamicId)

	rt := &Runtime{Client: client, Session: sess, Log: logger, Registry: NewRegistry()}

	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := sess.Close(closeCtx); err != nil {
			logger.Printf("close: %v", err)
		}
	}()

	if a.OnReady != nil {
		if err := a.OnReady(ctx, rt); err != nil {
			return fmt.Errorf("on ready: %w", err)
		}
	}
	if rt.Router != nil {
		logger.Printf("accepting categories: %v", rt.Router.Categories())
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case evt, ok := <-sess.Events.Events():
			if !ok {
				return sess.Events.Err()
			}
			a.dispatch(ctx, rt, evt)
		}
	}
}

func (a App) dispatch(ctx context.Context, rt *Runtime, evt obapp.ObEventType) {
	switch evt.Kind() {
	case obapp.EvtIncomingSession:
		ev := evt.IncomingSession
		h := a.OnIncomingSession
		if h == nil {
			h = routerIncomingHandler
		}
		resp, err := h(ctx, rt, ev)
		if err != nil {
			rt.Log.Printf("incoming session handler: %v", err)
			return
		}
		if err := rt.Client.RespondIncomingSession(ctx, rt.Session.DynamicId, ev.SessionId, resp); err != nil {
			rt.Log.Printf("respond incoming session: %v", err)
			return
		}
		if resp.IncomingSessionAppResponse == obapp.IncomingAccepted {
			rt.Registry.Add(SessionEntry{
				SessionId:             ev.SessionId,
				Direction:             SessionIncoming,
				State:                 SessionActive,
				RemoteId:              ev.RemoteId,
				CommunicationCategory: ev.CommunicationCategory,
			})
		}
	case obapp.EvtOpenSessionFinalAnswer:
		trackOpenFinalAnswer(rt, evt.OpenSessionFinalAnswer)
		h := a.OnOpenSessionFinalAnswer
		if h == nil {
			h = defaultOnOpenSessionFinalAnswer
		}
		h(ctx, rt, evt.OpenSessionFinalAnswer)
	case obapp.EvtFtdAvl:
		h := a.OnFtdAvl
		if h == nil {
			h = defaultOnFtdAvl
		}
		h(ctx, rt, evt.FtdAvl)
	case obapp.EvtFsdAvl:
		h := a.OnFsdAvl
		if h == nil {
			h = defaultOnFsdAvl
		}
		h(ctx, rt, evt.FsdAvl)
	case obapp.EvtSessionClosure:
		rt.Registry.Update(evt.SessionClosure.SessionId, func(e *SessionEntry) {
			e.State = SessionClosed
			e.ClosedAt = timeNow()
		})
		h := a.OnSessionClosure
		if h == nil {
			h = defaultOnSessionClosure
		}
		h(ctx, rt, evt.SessionClosure)
	case obapp.EvtUpcomingDeregistration:
		h := a.OnUpcomingDeregistration
		if h == nil {
			h = defaultOnUpcomingDeregistration
		}
		h(ctx, rt, evt.UpcomingDeregistration)
	case obapp.EvtLocReport:
		h := a.OnLocReport
		if h == nil {
			h = defaultOnLocReport
		}
		h(ctx, rt, evt.LocReport)
	}
}
