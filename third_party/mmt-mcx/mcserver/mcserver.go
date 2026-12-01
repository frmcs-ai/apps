// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package mcserver is the minimal MC common-services surface (TS
// 23.280 §5): a Group Management Server (GMS, §5 group affiliation +
// functional-alias management) and Configuration Management Server
// (CMS, MC service/group configuration) exposed over HTTP and backed
// by the shared mcgroup.Registry, plus IdMS access-token gating (TS
// 33.180 §5.1) via the mcxauth verifier. It is the server the VAS and
// other MC clients consult for the group state they enforce at call
// time.
//
// This is the management/state surface; the full CSC-{1..25} SIP/HTTP
// reference points (TS 23.280 §7) layer on top of the same registry.
package mcserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/makemytechnology/mmt-mcx/mcgroup"
	"github.com/makemytechnology/mmt-mcx/mcxid"
)

// TokenAuth authenticates an MC management request from its bearer
// access token (TS 33.180 §5.1.3). Returns nil when authorized. A nil
// TokenAuth disables gating (dev / trusted-network deployments).
type TokenAuth interface {
	Authorize(ctx context.Context, bearer string) error
}

// Server is the GMS + CMS HTTP surface over one registry.
type Server struct {
	reg  *mcgroup.Registry
	auth TokenAuth
}

// New builds a server over reg. auth may be nil to disable token
// gating.
func New(reg *mcgroup.Registry, auth TokenAuth) *Server {
	return &Server{reg: reg, auth: auth}
}

// Handler returns the mux for the MC management API:
//
//	POST   /gms/affiliations        {mcServiceId, group}  affiliate (§9)
//	POST   /gms/deaffiliations      {mcServiceId, group}  de-affiliate
//	GET    /gms/affiliations?svc=   list a user's groups
//	POST   /cms/aliases             {alias, mcServiceId}  bind alias (§9A)
//	POST   /cms/unaliases           {alias}               unbind alias
//	GET    /cms/resolve?uri=        resolve alias → service id
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/gms/affiliations", s.gate(s.affiliations))
	mux.HandleFunc("/gms/deaffiliations", s.gate(s.deaffiliate))
	mux.HandleFunc("/cms/aliases", s.gate(s.bindAlias))
	mux.HandleFunc("/cms/unaliases", s.gate(s.unbindAlias))
	mux.HandleFunc("/cms/resolve", s.gate(s.resolve))
	return mux
}

// gate applies token auth (when configured) before the handler.
func (s *Server) gate(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth != nil {
			bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if err := s.auth.Authorize(r.Context(), bearer); err != nil {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
		}
		h(w, r)
	}
}

type affReq struct {
	MCServiceID string `json:"mcServiceId"`
	Group       string `json:"group"`
}

func (s *Server) affiliations(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		svc := mcxid.MCServiceID(r.URL.Query().Get("svc"))
		writeJSON(w, http.StatusOK, map[string]any{"groups": s.reg.Groups(svc)})
		return
	}
	var req affReq
	if !decode(w, r, &req) {
		return
	}
	s.reg.Affiliate(mcxid.MCServiceID(req.MCServiceID), mcxid.MCServiceGroupID(req.Group))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deaffiliate(w http.ResponseWriter, r *http.Request) {
	var req affReq
	if !decode(w, r, &req) {
		return
	}
	s.reg.Deaffiliate(mcxid.MCServiceID(req.MCServiceID), mcxid.MCServiceGroupID(req.Group))
	w.WriteHeader(http.StatusNoContent)
}

type aliasReq struct {
	Alias       string `json:"alias"`
	MCServiceID string `json:"mcServiceId"`
}

func (s *Server) bindAlias(w http.ResponseWriter, r *http.Request) {
	var req aliasReq
	if !decode(w, r, &req) {
		return
	}
	s.reg.BindAlias(mcxid.FunctionalAlias(req.Alias), mcxid.MCServiceID(req.MCServiceID))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unbindAlias(w http.ResponseWriter, r *http.Request) {
	var req aliasReq
	if !decode(w, r, &req) {
		return
	}
	s.reg.UnbindAlias(mcxid.FunctionalAlias(req.Alias))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	svc, resolved := s.reg.Resolve(r.URL.Query().Get("uri"))
	writeJSON(w, http.StatusOK, map[string]any{"mcServiceId": string(svc), "resolved": resolved})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"POST only"}`, http.StatusMethodNotAllowed)
		return false
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
