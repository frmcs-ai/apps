// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcsigsec

import (
	"fmt"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mikey"
)

// Key is one distributed CSK or SPK together with the lifetime
// metadata this package tracks locally (see the package doc: the
// codec carries no Annex E.6 Key Parameters for these purposes).
type Key struct {
	Purpose mikey.Purpose // mikey.PurposeCSK or mikey.PurposeSPK
	ID      mikey.KeyID
	Value   []byte // 16 octets (mikey.MCKeySize)
	// Peer is the other party's MC service ID (CSK: the client that
	// generated it; SPK: the server that generated it).
	Peer string
	// CreatedAt is the I_MESSAGE's own authenticated timestamp (RFC
	// 3830 §6.6 T payload), already clock-skew-checked by
	// mikey.Receiver.Receive on the receiving side.
	CreatedAt time.Time
	ExpiresAt time.Time
	Revoked   bool
}

// Expired reports whether k must no longer be used at now: revoked,
// or past its ExpiresAt (a zero ExpiresAt is never treated as
// "never expires" here — Distributor and Store.Receive both refuse to
// create a Key without a positive lifetime, so a zero value means the
// key was never validly issued).
func (k Key) Expired(now time.Time) bool {
	return k.Revoked || k.ExpiresAt.IsZero() || !now.Before(k.ExpiresAt)
}

func validPurpose(p mikey.Purpose) error {
	if p != mikey.PurposeCSK && p != mikey.PurposeSPK {
		return fmt.Errorf("mcsigsec: %s is not a signalling-key purpose (CSK or SPK, TS 33.180 Annex G Table G-1)", p)
	}
	return nil
}

// Store holds the CSK/SPK an MC entity currently trusts, indexed by
// K-ID so a key that has just been superseded can still verify or
// decrypt a document already in flight, while Current always resolves
// to the newest, unexpired key for a given purpose and peer.
type Store struct {
	mu      sync.Mutex
	byID    map[mikey.KeyID]*Key
	current map[currentKeyKey]mikey.KeyID
}

type currentKeyKey struct {
	purpose mikey.Purpose
	peer    string
}

// NewStore returns an empty key store.
func NewStore() *Store {
	return &Store{byID: map[mikey.KeyID]*Key{}, current: map[currentKeyKey]mikey.KeyID{}}
}

// install records k as the current key for its (Purpose, Peer),
// replacing whichever key was current — the old key remains in byID
// (and so remains valid for ByID lookups against documents already in
// flight) until it independently expires.
func (s *Store) install(k Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := k
	s.byID[k.ID] = &cp
	s.current[currentKeyKey{k.Purpose, k.Peer}] = k.ID
}

// Current returns the newest unexpired key for (purpose, peer). It
// refuses — rather than silently falling back to an older or expired
// key — when none qualifies.
func (s *Store) Current(purpose mikey.Purpose, peer string, now time.Time) (Key, error) {
	if err := validPurpose(purpose); err != nil {
		return Key{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.current[currentKeyKey{purpose, peer}]
	if !ok {
		return Key{}, fmt.Errorf("mcsigsec: no %s has ever been received from %s", purpose, peer)
	}
	k := s.byID[id]
	if k == nil || k.Expired(now) {
		return Key{}, fmt.Errorf("mcsigsec: the %s from %s has expired or been revoked; no unexpired key is available", purpose, peer)
	}
	return *k, nil
}

// ByID returns a specific key by its K-ID — even one no longer
// current for its peer, so a document protected under a key that has
// since been replaced can still be verified during the overlap — but
// never one that is expired or revoked, and never one this store
// never received.
func (s *Store) ByID(id mikey.KeyID, now time.Time) (Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.byID[id]
	if !ok {
		return Key{}, fmt.Errorf("mcsigsec: key %08x is unknown: refusing to trust a peer offering a key this entity never received and authenticated", uint32(id))
	}
	if k.Expired(now) {
		return Key{}, fmt.Errorf("mcsigsec: key %08x (%s) has expired or been revoked", uint32(id), k.Purpose)
	}
	return *k, nil
}

// Revoke marks id unusable immediately, for both Current and ByID.
// This is a local decision (5.7.2-style revocation applied here since
// CSK/SPK carry no Annex E.6 status field in this codec, see the
// package doc); it does not notify the peer that issued the key.
func (s *Store) Revoke(id mikey.KeyID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := s.byID[id]; k != nil {
		k.Revoked = true
	}
}
