// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcconfig

import (
	"fmt"
	"sync"
	"time"
)

// StoredDocument is one document as the Store holds it: its raw bytes
// alongside the metadata a client needs to tell whether its own copy
// is current (RFC 4825 §8 entity tags).
type StoredDocument struct {
	AUID        string
	ContentType string
	Body        []byte
	// Version is the document's entity tag, a counter that increases
	// by one on every successful PUT. It is rendered on the wire as a
	// quoted decimal ETag (e.g. `"3"`), matching RFC 7232 §2.3.
	Version   int
	UpdatedAt time.Time
}

// ETag renders the document's version as an HTTP entity tag.
func (s *StoredDocument) ETag() string { return fmt.Sprintf("%q", fmt.Sprint(s.Version)) }

// Store is the versioned, in-memory backing store of a CMS: documents
// keyed by their XCAP selector (see selector.go, GroupSelector). It
// has no notion of document type — Server layers the AUID-specific
// parsing and cross-document validation on top (validate.go).
type Store struct {
	mu   sync.RWMutex
	docs map[string]*StoredDocument
}

// NewStore builds an empty store.
func NewStore() *Store {
	return &Store{docs: map[string]*StoredDocument{}}
}

// Get retrieves a document, or a NotFound fault when the selector is
// unknown — never a substituted default.
func (s *Store) Get(selector string) (*StoredDocument, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.docs[selector]
	if !ok {
		return nil, NotFound(fmt.Sprintf("no document at %q", selector))
	}
	cp := *d
	cp.Body = append([]byte(nil), d.Body...)
	return &cp, nil
}

// Exists reports whether a document is currently stored at selector,
// without the copy Get makes — used only to choose between HTTP 200
// and 201 on a PUT response.
func (s *Store) Exists(selector string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.docs[selector]
	return ok
}

// Put creates or replaces a document. ifMatch, when non-empty, must
// equal the stored document's current ETag (RFC 4825 §8; RFC 7232
// §4.2 conditional PUT); a mismatch — including a document that does
// not exist yet when ifMatch names a version — is a PreconditionFailed
// fault, telling the caller its copy is stale rather than silently
// overwriting it. An empty ifMatch always succeeds (unconditional
// PUT), creating the document if it is new.
func (s *Store) Put(selector, auid, contentType string, body []byte, ifMatch string, now time.Time) (*StoredDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, exists := s.docs[selector]
	if ifMatch != "" {
		if !exists {
			return nil, PreconditionFailed(fmt.Sprintf("If-Match %s given but %q does not exist yet", ifMatch, selector))
		}
		if cur.ETag() != ifMatch {
			return nil, PreconditionFailed(fmt.Sprintf("If-Match %s does not match the current version %s of %q — refresh before overwriting", ifMatch, cur.ETag(), selector))
		}
	}
	version := 1
	if exists {
		version = cur.Version + 1
	}
	d := &StoredDocument{AUID: auid, ContentType: contentType, Body: append([]byte(nil), body...), Version: version, UpdatedAt: now}
	s.docs[selector] = d
	cp := *d
	cp.Body = append([]byte(nil), d.Body...)
	return &cp, nil
}

// Delete removes a document. A selector that does not exist is a
// NotFound fault (the house rule against silent defaults applies to
// deletion too: a client asking to delete something that is not there
// is told so, not given a quiet success).
func (s *Store) Delete(selector string, ifMatch string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, exists := s.docs[selector]
	if !exists {
		return NotFound(fmt.Sprintf("no document at %q", selector))
	}
	if ifMatch != "" && cur.ETag() != ifMatch {
		return PreconditionFailed(fmt.Sprintf("If-Match %s does not match the current version %s of %q", ifMatch, cur.ETag(), selector))
	}
	delete(s.docs, selector)
	return nil
}

// GetGroup is a typed convenience over Get + ParseGroupConfigDocument
// for the cross-document validation this package's "regroup naming an
// unknown constituent group" and "profile authorising an unsupported
// service" refusals need (validate.go).
func (s *Store) GetGroup(groupID string) (*GroupConfigDocument, error) {
	sd, err := s.Get(GroupSelector(groupID))
	if err != nil {
		return nil, err
	}
	return ParseGroupConfigDocument(sd.Body)
}
