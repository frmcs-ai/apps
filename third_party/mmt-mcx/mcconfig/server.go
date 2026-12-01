// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// partMarker separates a document selector from a named-subset part
// name in a request path: "<selector>/~~/<part>". The token mirrors
// the "~~" XCAP uses to disambiguate a node selector that does not
// begin with the document's root element name (RFC 4825 §6.3) — this
// package's usage is the deliberately restricted one doc.go describes
// (a fixed, per-document-type list of parts, not the general grammar).
const partMarker = "/~~/"

// DocumentKind wires one document type into a Server: how to validate
// a PUT body (structurally, and against the store when the document
// type needs cross-document checks — a group's constituent list, a
// profile's group memberships) and how to render one of its named
// subsets.
type DocumentKind struct {
	AUID        string
	ContentType string
	// Validate parses and validates a candidate document body. store
	// is supplied so a kind whose validation needs other documents
	// (GroupConfigKind, UserProfileKind) can look them up; kinds that
	// don't need it ignore the argument.
	Validate func(store *Store, body []byte) error
	// Part renders the named subset of a stored document body, or a
	// NotFound fault when name is not one of the kind's fixed set.
	Part func(body []byte, name string) ([]byte, error)
}

// ServiceConfigKind is the DocumentKind of the MC service
// configuration document (TS 24.484 clause 8.4).
func ServiceConfigKind() DocumentKind {
	return DocumentKind{
		AUID:        AUIDServiceConfig,
		ContentType: MIMEServiceConfig,
		Validate: func(_ *Store, body []byte) error {
			_, err := ParseServiceConfigDocument(body)
			return err
		},
		Part: func(body []byte, name string) ([]byte, error) {
			d, err := ParseServiceConfigDocument(body)
			if err != nil {
				return nil, err
			}
			return d.Part(name)
		},
	}
}

// UserProfileKind is the DocumentKind of the MCPTT user profile
// document (TS 24.484 clause 8.3), validated against the group
// configuration store (ValidateUserProfileGroups).
func UserProfileKind() DocumentKind {
	return DocumentKind{
		AUID:        AUIDUserProfile,
		ContentType: MIMEUserProfile,
		Validate: func(store *Store, body []byte) error {
			d, err := ParseUserProfileDocument(body)
			if err != nil {
				return err
			}
			return ValidateUserProfileGroups(store, d)
		},
		Part: func(body []byte, name string) ([]byte, error) {
			d, err := ParseUserProfileDocument(body)
			if err != nil {
				return nil, err
			}
			return d.Part(name)
		},
	}
}

// UEConfigKind is the DocumentKind of the MCPTT UE configuration
// document (TS 24.484 clause 8.2).
func UEConfigKind() DocumentKind {
	return DocumentKind{
		AUID:        AUIDUEConfig,
		ContentType: MIMEUEConfig,
		Validate: func(_ *Store, body []byte) error {
			_, err := ParseUEConfigDocument(body)
			return err
		},
		Part: func(body []byte, name string) ([]byte, error) {
			d, err := ParseUEConfigDocument(body)
			if err != nil {
				return nil, err
			}
			return d.Part(name)
		},
	}
}

// GroupConfigKind is the DocumentKind of the MCS group document
// (TS 24.481 clause 7.2), validated against the group configuration
// store itself (ValidateGroupConfig: a regroup's constituent groups
// must already be registered).
func GroupConfigKind() DocumentKind {
	return DocumentKind{
		AUID:        AUIDGroup,
		ContentType: MIMEGroup,
		Validate: func(store *Store, body []byte) error {
			d, err := ParseGroupConfigDocument(body)
			if err != nil {
				return err
			}
			return ValidateGroupConfig(store, d)
		},
		Part: func(body []byte, name string) ([]byte, error) {
			d, err := ParseGroupConfigDocument(body)
			if err != nil {
				return nil, err
			}
			return d.Part(name)
		},
	}
}

// AllKinds returns the DocumentKind of every document type this
// package defines, for the common case of a Server that serves all
// of them.
func AllKinds() []DocumentKind {
	return []DocumentKind{ServiceConfigKind(), UserProfileKind(), UEConfigKind(), GroupConfigKind()}
}

// Server is the configuration management server (CMS) of TS 24.484
// clause 5.2: an http.Handler serving document retrieval (whole
// document and named subset), replace and delete over the documents a
// Store holds, plus the HTTP change-notification seam described in
// doc.go. It is not itself an http.Server — wrap it in one (with TLS,
// per TS 24.484 clause 6.2.4) the way kmssrv.New's handler is wrapped.
type Server struct {
	store *Store
	kinds map[string]DocumentKind

	mu    sync.Mutex
	hooks map[string][]string // selector -> registered callback URLs

	client *http.Client
	now    func() time.Time
	log    func(string, ...any)
	wg     sync.WaitGroup // outstanding notification deliveries; drainNotifications waits on it in tests
}

// Option configures a Server.
type Option func(*Server)

// WithNow overrides the clock (tests).
func WithNow(f func() time.Time) Option { return func(s *Server) { s.now = f } }

// WithLogger installs a diagnostics sink.
func WithLogger(f func(string, ...any)) Option { return func(s *Server) { s.log = f } }

// WithHTTPClient overrides the client used to deliver change
// notifications (tests, or a client with custom TLS policy).
func WithHTTPClient(c *http.Client) Option { return func(s *Server) { s.client = c } }

// NewServer builds a Server over store, serving the given document
// kinds (AllKinds() for the common case of serving everything this
// package defines).
func NewServer(store *Store, kinds []DocumentKind, opts ...Option) *Server {
	s := &Server{
		store:  store,
		kinds:  map[string]DocumentKind{},
		hooks:  map[string][]string{},
		client: http.DefaultClient,
		now:    time.Now,
		log:    func(string, ...any) {},
	}
	for _, k := range kinds {
		s.kinds[k.AUID] = k
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Subscribe registers callbackURL to receive an HTTP POST (see
// doc.go's "Change notification") whenever the document at selector
// is replaced or deleted.
func (s *Server) Subscribe(selector, callbackURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.hooks[selector] {
		if u == callbackURL {
			return
		}
	}
	s.hooks[selector] = append(s.hooks[selector], callbackURL)
}

// Unsubscribe removes a previously registered callback.
func (s *Server) Unsubscribe(selector, callbackURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cbs := s.hooks[selector]
	for i, u := range cbs {
		if u == callbackURL {
			s.hooks[selector] = append(cbs[:i], cbs[i+1:]...)
			return
		}
	}
}

func (s *Server) callbacksFor(selector string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.hooks[selector]...)
}

// notifyChanged delivers the new document body to every callback
// registered for selector.
func (s *Server) notifyChanged(selector string, sd *StoredDocument) {
	for _, cb := range s.callbacksFor(selector) {
		s.wg.Add(1)
		go func(cb string) {
			defer s.wg.Done()
			req, err := http.NewRequest(http.MethodPost, cb, bytes.NewReader(sd.Body))
			if err != nil {
				s.log("mcconfig: notify %s of %s: %v", cb, selector, err)
				return
			}
			req.Header.Set("Content-Type", sd.ContentType)
			req.Header.Set("ETag", sd.ETag())
			req.Header.Set("X-MC-Config-Selector", selector)
			resp, err := s.client.Do(req)
			if err != nil {
				s.log("mcconfig: notify %s of %s: %v", cb, selector, err)
				return
			}
			_ = resp.Body.Close()
		}(cb)
	}
}

// notifyDeleted tells every callback registered for selector that the
// document is gone.
func (s *Server) notifyDeleted(selector string) {
	for _, cb := range s.callbacksFor(selector) {
		s.wg.Add(1)
		go func(cb string) {
			defer s.wg.Done()
			req, err := http.NewRequest(http.MethodPost, cb, nil)
			if err != nil {
				s.log("mcconfig: notify %s of %s deletion: %v", cb, selector, err)
				return
			}
			req.Header.Set("X-MC-Config-Selector", selector)
			req.Header.Set("X-MC-Config-Deleted", "true")
			resp, err := s.client.Do(req)
			if err != nil {
				s.log("mcconfig: notify %s of %s deletion: %v", cb, selector, err)
				return
			}
			_ = resp.Body.Close()
		}(cb)
	}
}

// drainNotifications blocks until every notification delivery started
// so far has completed. Test-only (unexported).
func (s *Server) drainNotifications() { s.wg.Wait() }

// ServeHTTP dispatches GET (whole document or named subset), PUT and
// DELETE against the path's document selector.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	selector, part, hasPart := splitPart(path)
	if selector == "" {
		writeFault(w, BadRequest("no document selector in the request path"))
		return
	}
	auid := strings.SplitN(selector, "/", 2)[0]
	kind, ok := s.kinds[auid]
	if !ok {
		writeFault(w, BadRequest(fmt.Sprintf("unknown application usage id %q", auid)))
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleGet(w, selector, part, hasPart, kind)
	case http.MethodPut:
		s.handlePut(w, r, selector, auid, kind)
	case http.MethodDelete:
		s.handleDelete(w, r, selector)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		http.Error(w, "mcconfig: method not allowed", http.StatusMethodNotAllowed)
	}
}

func splitPart(path string) (selector, part string, hasPart bool) {
	if i := strings.Index(path, partMarker); i >= 0 {
		return path[:i], path[i+len(partMarker):], true
	}
	return path, "", false
}

func (s *Server) handleGet(w http.ResponseWriter, selector, part string, hasPart bool, kind DocumentKind) {
	sd, err := s.store.Get(selector)
	if err != nil {
		writeFault(w, asFault(err))
		return
	}
	if hasPart {
		if part == "" {
			writeFault(w, BadRequest("empty named-subset part after "+partMarker))
			return
		}
		body, err := kind.Part(sd.Body, part)
		if err != nil {
			writeFault(w, asFault(err))
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("ETag", sd.ETag())
		_, _ = w.Write(append([]byte(xml.Header), body...))
		return
	}
	w.Header().Set("Content-Type", sd.ContentType)
	w.Header().Set("ETag", sd.ETag())
	_, _ = w.Write(sd.Body)
}

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request, selector, auid string, kind DocumentKind) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeFault(w, BadRequest("read request body: "+err.Error()))
		return
	}
	if len(body) == 0 {
		writeFault(w, BadRequest("PUT with an empty body"))
		return
	}
	if err := kind.Validate(s.store, body); err != nil {
		writeFault(w, asFault(err))
		return
	}
	existed := s.store.Exists(selector)
	sd, err := s.store.Put(selector, auid, kind.ContentType, body, r.Header.Get("If-Match"), s.now())
	if err != nil {
		writeFault(w, asFault(err))
		return
	}
	w.Header().Set("ETag", sd.ETag())
	if existed {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
	s.notifyChanged(selector, sd)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, selector string) {
	if err := s.store.Delete(selector, r.Header.Get("If-Match")); err != nil {
		writeFault(w, asFault(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
	s.notifyDeleted(selector)
}
