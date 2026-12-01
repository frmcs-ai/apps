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

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

// Runtime is passed to every event hook. It bundles the live TS_APP
// Client, the registered Session, a service-scoped logger, the
// service's session Registry (populated automatically by dispatch),
// and an optional CategoryRouter consulted by the default incoming-
// session handler when no custom hook is supplied.
type Runtime struct {
	Client   *tsapp.Client
	Session  *tsapp.Session
	Log      *log.Logger
	Registry *Registry
	Router   *CategoryRouter
}

// App describes a trackside FRMCS service and its event handlers.
// Construct one and call Main() from func main() — all flag parsing
// and lifecycle management happens inside.
type App struct {
	// Name is the short service name used as the log prefix and in
	// help text, e.g. "pki".
	Name string

	// Description is a one-line human-readable summary printed when
	// required flags are missing, e.g.
	// "Trackside PKI (UIC FRMCS FIS Fig 2; SRS §15)".
	Description string

	// AppCategory is the FFFIS Annex B.2 AppCategory registered with
	// the Trackside Gateway. Must be one of the standardised values
	// ("etcs", "ato", "vas", "tcms") or an "ext."-prefixed extension
	// (FFFIS §10.2.6).
	AppCategory tsapp.AppCategory

	// DefaultStaticID is the fallback for the -static-id flag.
	DefaultStaticID string

	// CouplingMode defaults to CouplingLoose when zero.
	CouplingMode tsapp.CouplingMode

	// OnReady, if set, runs once after Local Binding succeeds and
	// before the event loop begins. Use it for startup work such as
	// opening outgoing sessions or registering business endpoints.
	OnReady func(ctx context.Context, rt *Runtime) error

	// Event hooks — one per TsEventType variant. Any hook left nil is
	// replaced by a sensible default (log; reject for incoming).
	OnIncomingSession        func(ctx context.Context, rt *Runtime, ev *tsapp.IncomingSessionNotifData) (tsapp.IncomingSessionNotificationResponseData, error)
	OnOpenSessionFinalAnswer func(ctx context.Context, rt *Runtime, ev *tsapp.OpenSessionFinalAnswerNotifData)
	OnFsdAvl                 func(ctx context.Context, rt *Runtime, ev *tsapp.FsdAvlNotifData)
	OnSessionClosure         func(ctx context.Context, rt *Runtime, ev *tsapp.SessionClosureNotifData)
	OnUpcomingDeregistration func(ctx context.Context, rt *Runtime, ev *tsapp.UpcomingDeregistrationNotifData)
}

// Main is the one-line entrypoint for a trackside service binary.
// It parses flags, builds the TS_APP client, performs Local Binding,
// runs the event loop, and shuts down cleanly on SIGINT/SIGTERM.
// Failures are logged via log.Fatal.
func (a App) Main() {
	if a.Name == "" {
		log.Fatal("frmcsapp: App.Name is required")
	}
	if a.AppCategory == "" {
		log.Fatal("frmcsapp: App.AppCategory is required")
	}

	var (
		apiRoot    = flag.String("api-root", "", "FRMCS Trackside Gateway base URL, e.g. https://10.0.0.1")
		clientCert = flag.String("client-cert", "", "Path to client certificate PEM (FFFIS §6.6.1)")
		clientKey  = flag.String("client-key", "", "Path to client private key PEM")
		serverCA   = flag.String("server-ca", "", "Path to trusted server CA bundle PEM")
		serverName = flag.String("server-name", "", "Expected SAN on gateway cert (default: api-root host)")
		staticID   = flag.String("static-id", a.DefaultStaticID, "Static application identifier (FFFIS §10.2.7)")
	)
	flag.Parse()

	logger := log.New(os.Stderr, fmt.Sprintf("[%s] ", a.Name), log.LstdFlags|log.Lmicroseconds)

	if *apiRoot == "" || *clientCert == "" || *clientKey == "" || *serverCA == "" {
		logger.Printf("%s — %s", a.Name, a.Description)
		logger.Println("Missing required flags. All of -api-root, -client-cert, -client-key, -server-ca are mandatory.")
		flag.Usage()
		os.Exit(2)
	}

	cert, err := tsapp.LoadClientCert(*clientCert, *clientKey)
	if err != nil {
		logger.Fatalf("load client cert: %v", err)
	}
	cas, err := tsapp.LoadServerCAs(*serverCA)
	if err != nil {
		logger.Fatalf("load server CAs: %v", err)
	}

	client, err := tsapp.NewClient(tsapp.Config{
		APIRoot:    *apiRoot,
		ClientCert: cert,
		ServerCAs:  cas,
		ServerName: *serverName,
	})
	if err != nil {
		logger.Fatalf("tsapp.NewClient: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := a.run(ctx, client, *staticID, logger); err != nil {
		logger.Fatalf("run: %v", err)
	}
	logger.Println("shutdown complete")
}

func (a App) run(ctx context.Context, client *tsapp.Client, staticID string, logger *log.Logger) error {
	coupling := a.CouplingMode
	if coupling == "" {
		coupling = tsapp.CouplingLoose
	}
	sess, err := client.LocalBind(ctx, tsapp.RegisterData{
		AppCategory:  a.AppCategory,
		StaticId:     tsapp.StaticId(staticID),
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

func (a App) dispatch(ctx context.Context, rt *Runtime, evt tsapp.TsEventType) {
	switch evt.Kind() {
	case tsapp.EvtIncomingSession:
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
		if resp.IncomingSessionAppResponse == tsapp.IncomingAccepted {
			rt.Registry.Add(SessionEntry{
				SessionId:             ev.SessionId,
				Direction:             SessionIncoming,
				State:                 SessionActive,
				RemoteId:              ev.RemoteId,
				CommunicationCategory: ev.CommunicationCategory,
			})
		}
	case tsapp.EvtOpenSessionFinalAnswer:
		trackOpenFinalAnswer(rt, evt.OpenSessionFinalAnswer)
		h := a.OnOpenSessionFinalAnswer
		if h == nil {
			h = defaultOnOpenSessionFinalAnswer
		}
		h(ctx, rt, evt.OpenSessionFinalAnswer)
	case tsapp.EvtFsdAvl:
		h := a.OnFsdAvl
		if h == nil {
			h = defaultOnFsdAvl
		}
		h(ctx, rt, evt.FsdAvl)
	case tsapp.EvtSessionClosure:
		rt.Registry.Update(evt.SessionClosure.SessionId, func(e *SessionEntry) {
			e.State = SessionClosed
			e.ClosedAt = timeNow()
		})
		h := a.OnSessionClosure
		if h == nil {
			h = defaultOnSessionClosure
		}
		h(ctx, rt, evt.SessionClosure)
	case tsapp.EvtUpcomingDeregistration:
		h := a.OnUpcomingDeregistration
		if h == nil {
			h = defaultOnUpcomingDeregistration
		}
		h(ctx, rt, evt.UpcomingDeregistration)
	}
}
