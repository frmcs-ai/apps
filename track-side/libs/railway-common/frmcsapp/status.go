// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package frmcsapp

import (
	"context"
	"net/http"
	"strings"

	"github.com/makemytechnology/mmt-app-commons/statusserver"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/tsapp"
)

// SplitCategories parses a comma-separated list of communication
// categories (e.g. "mcx-pki, mcx-kms") into a slice. Empty values
// are dropped; whitespace around entries is trimmed.
func SplitCategories(s string) []tsapp.CommunicationCategory {
	parts := strings.Split(s, ",")
	out := make([]tsapp.CommunicationCategory, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, tsapp.CommunicationCategory(p))
		}
	}
	return out
}

// StatusExtra lets a service contribute extra fields to /status. The
// returned map is merged into the JSON response at the top level.
// Safe for concurrent invocation — called once per HTTP request.
type StatusExtra = statusserver.Extra

// StatusServer configures the operator HTTP server: the shared
// mmt-app-commons/statusserver with this plane's gateway session
// counts and dynamicId added to /status.
type StatusServer struct {
	// Addr is the bind address (e.g. ":8080"). Empty = disabled.
	Addr string
	// Service is the service name echoed in the /status body.
	Service string
	// Extra, if non-nil, provides additional top-level status fields.
	Extra StatusExtra
	// Routes lets a service register extra HTTP handlers alongside
	// the default /status and /healthz (e.g. operator-side POST
	// endpoints). Keys are path prefixes as accepted by
	// http.ServeMux.Handle.
	Routes map[string]http.Handler
}

// Start spawns the status server in a goroutine. Shutdown is driven
// by ctx.Done. When Addr is empty, logs and returns nil.
func (s StatusServer) Start(ctx context.Context, rt *Runtime) error {
	return statusserver.Server{
		Addr:    s.Addr,
		Service: s.Service,
		Routes:  s.Routes,
		Log:     rt.Log,
		Extra: func() map[string]any {
			total, pending, active, closed, failed := rt.Registry.Count()
			out := map[string]any{
				"dynamicId": rt.Session.DynamicId,
				"counts": map[string]int{
					"total": total, "pending": pending, "active": active, "closed": closed, "failed": failed,
				},
				"sessions": rt.Registry.Snapshot(),
			}
			if s.Extra != nil {
				for k, v := range s.Extra() {
					out[k] = v
				}
			}
			return out
		},
	}.Start(ctx)
}
