// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcsigsec

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/makemytechnology/mmt-mcx/mikey"
)

// Distributor builds and sends CSK/SPK I_MESSAGEs on behalf of one MC
// entity (TS 33.180 clause 9): an MC client distributing its CSK to
// its MC server, or an MC server distributing an SPK to a peer
// server. It is a thin, purpose-checked wrapper over mikey.Sender —
// the wire format is exactly the I_MESSAGE the codec already builds
// for a PCK, with a different purpose tag.
type Distributor struct {
	Sender *mikey.Sender
	// Lifetime governs how long the issued key remains valid, counted
	// from its own I_MESSAGE timestamp (see the package doc). It must
	// be positive: this package never issues a key with no expiry.
	Lifetime time.Duration
}

func (d *Distributor) validate() error {
	if d.Sender == nil {
		return errors.New("mcsigsec: distributor has no mikey.Sender")
	}
	if d.Lifetime <= 0 {
		return errors.New("mcsigsec: key lifetime must be positive: refusing to issue a key with no expiry")
	}
	return nil
}

// DistributeCSK builds and returns the wire I_MESSAGE by which an MC
// client provisions a fresh CSK to serverURI (TS 33.180 clause 9),
// authenticated to serverKMS's UID. The caller sends the returned wire
// bytes to the server over whatever channel this deployment carries
// MC signalling key management on (this package does not assume one).
func (d *Distributor) DistributeCSK(ctx context.Context, serverURI string, serverKMS mikey.KMSParams) ([]byte, Key, error) {
	return d.distribute(ctx, serverURI, serverKMS, mikey.PurposeCSK)
}

// DistributeSPK builds and returns the wire I_MESSAGE by which an MC
// server provisions a fresh SPK to a peer server (TS 33.180 clause 9).
func (d *Distributor) DistributeSPK(ctx context.Context, peerServerURI string, peerKMS mikey.KMSParams) ([]byte, Key, error) {
	return d.distribute(ctx, peerServerURI, peerKMS, mikey.PurposeSPK)
}

func (d *Distributor) distribute(ctx context.Context, peerURI string, peerKMS mikey.KMSParams, purpose mikey.Purpose) ([]byte, Key, error) {
	if err := d.validate(); err != nil {
		return nil, Key{}, err
	}
	wire, _, km, err := d.Sender.Build(ctx, peerURI, peerKMS, purpose, false)
	if err != nil {
		return nil, Key{}, fmt.Errorf("mcsigsec: building the %s I_MESSAGE: %w", purpose, err)
	}
	k := Key{
		Purpose: purpose, ID: km.KeyID, Value: km.Key, Peer: peerURI,
		CreatedAt: km.Timestamp, ExpiresAt: km.Timestamp.Add(d.Lifetime),
	}
	return wire, k, nil
}

// Receive authenticates wire as a CSK or SPK I_MESSAGE, refuses it
// when authentication fails, the purpose is not the one expected, or
// the key is announced revoked at source (Annex E.6 Status, if the
// sender attached Key Parameters), and otherwise installs it as the
// current key for its initiator — replacing whatever key from that
// peer was current, without discarding it (Store.ByID can still find
// it for a short overlap; see the package doc). lifetime must be
// positive.
//
// "The refusal when a peer offers a key you cannot verify": that
// refusal is mikey.Receiver.Receive's ECCSI/SAKKE authentication
// itself (a forged or foreign-KMS I_MESSAGE never reaches Sender's
// key material), reported here with the CSK/SPK context added.
func (s *Store) Receive(ctx context.Context, receiver *mikey.Receiver, wire []byte, purpose mikey.Purpose, lifetime time.Duration) (Key, error) {
	if err := validPurpose(purpose); err != nil {
		return Key{}, err
	}
	if receiver == nil {
		return Key{}, errors.New("mcsigsec: no mikey.Receiver to authenticate the I_MESSAGE")
	}
	if lifetime <= 0 {
		return Key{}, errors.New("mcsigsec: key lifetime must be positive: refusing to install a key with no expiry")
	}
	rcv, err := receiver.Receive(ctx, wire, purpose)
	if err != nil {
		return Key{}, fmt.Errorf("mcsigsec: %s I_MESSAGE from a peer that cannot be verified: %w", purpose, err)
	}
	if rcv.Params != nil && rcv.Params.Revoked {
		return Key{}, fmt.Errorf("mcsigsec: %s %08x is announced revoked at source (TS 33.180 5.2.4)", purpose, uint32(rcv.KeyID))
	}
	k := Key{
		Purpose: purpose, ID: rcv.KeyID, Value: rcv.Key, Peer: rcv.Initiator,
		CreatedAt: rcv.Timestamp, ExpiresAt: rcv.Timestamp.Add(lifetime),
	}
	s.install(k)
	return k, nil
}
