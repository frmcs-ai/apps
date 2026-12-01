// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcgms

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcdata"
	"github.com/makemytechnology/mmt-mcx/mikey"
)

// ClientConfig configures a group management client (GMC).
type ClientConfig struct {
	// UserID is the MC service ID of this client (IDRr of its GKTPs;
	// the identity authorized for the groups).
	UserID string
	// ContactURI is the SIP URI the GMS notifies (Contact of the
	// SUBSCRIBE, RFC 6665 §4.1.2.1).
	ContactURI string
	// PSI is the GMS's public service identity for subscriptions
	// (Request-URI, TS 24.481 6.3.13.2.1 b).
	PSI string
	// XCAPRoot is the XCAP root URI configured in the GMC (6.3.13.2.1
	// a.1.A / a.2.A); the notified xcap-root must equal it.
	XCAPRoot string
	// GMSURI is the Server URI of the GMS for the subscribed groups:
	// the IDRi every GKTP must carry (TS 33.180 5.7.2 step 2: the GMS
	// identity is verified against the Server URI of the group).
	GMSURI string
	// AccessToken is the <mcptt-access-token> value (6.3.13.2.1 c);
	// empty only on a plane whose GMS is configured "not-deployed".
	AccessToken string
	// Receiver verifies and decapsulates the GKTPs (keyed as UserID).
	Receiver *mikey.Receiver
	// Expires is the requested subscription lifetime (RFC 6665
	// §4.1.2.1). Required.
	Expires time.Duration
	Now     func() time.Time
	RNG     io.Reader
	Log     func(string, ...any)
}

// GroupKey is a GMK the client holds for a group.
type GroupKey struct {
	Key        []byte
	ID         mikey.KeyID
	RAND       []byte
	Activation time.Time
	Expiry     time.Time
	Text       string
	Received   time.Time
}

// Client is the GMC: it subscribes to the <GKTPs> element of each
// group's GKTP document (TS 24.481 6.3.13.2.1), consumes the NOTIFY
// requests (RFC 6665 §4.1.3; the 'Notify group configuration
// request' of TS 33.180 5.7.2), verifies every GKTP as 5.7.2 step 2
// prescribes and keeps the GMKs, exposing the media key derivations
// of TS 33.180 7.4.2 for transmission and reception.
type Client struct {
	cfg ClientConfig
	out mcdata.Transport

	mu        sync.Mutex
	groups    []string
	callID    string
	localTag  string
	remoteTag string
	cseq      uint32
	expires   time.Time
	active    bool
	keys      map[string][]*GroupKey // group → keys (most recent activation last)
	stats     map[string]int
	lastError string
}

// NewClient validates cfg and builds the client.
func NewClient(cfg ClientConfig, out mcdata.Transport) (*Client, error) {
	switch {
	case cfg.UserID == "", cfg.ContactURI == "", cfg.PSI == "", cfg.XCAPRoot == "", cfg.GMSURI == "":
		return nil, errors.New("mcgms: GMC needs its user ID, contact URI, the GMS PSI, the XCAP root and the GMS server URI")
	case cfg.Receiver == nil || cfg.Receiver.URI != cfg.UserID:
		return nil, errors.New("mcgms: GMC needs a MIKEY receiver keyed as its own MC service ID (TS 33.180 5.7.2 step 0)")
	case cfg.Expires <= 0:
		return nil, errors.New("mcgms: GMC needs the subscription lifetime it requests (RFC 6665 §4.1.2.1)")
	case out == nil:
		return nil, errors.New("mcgms: GMC needs a transport")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.RNG == nil {
		cfg.RNG = rand.Reader
	}
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	return &Client{cfg: cfg, out: out, keys: map[string][]*GroupKey{}, stats: map[string]int{}}, nil
}

// Subscribe sends the (initial or refreshing) SUBSCRIBE for the GKTPs
// elements of the groups (6.3.13.2.1): Event xcap-diff, Accept
// xcap-diff, the resource-lists body of GKTPs selectors, the
// mcptt-info body with the access token, the ICSI in
// P-Preferred-Service and the g.3gpp.icsi-ref feature tag in Contact.
func (c *Client) Subscribe(groups []string) error {
	if len(groups) == 0 {
		return errors.New("mcgms: subscribe needs at least one group")
	}
	var sels []string
	for _, g := range groups {
		if g == "" {
			return errors.New("mcgms: empty group ID")
		}
		sels = append(sels, GKTPsSelector(g))
	}
	rl, err := MarshalResourceList(sels)
	if err != nil {
		return err
	}
	info, err := MarshalMCPTTInfo(c.cfg.AccessToken, "")
	if err != nil {
		return err
	}
	ct, body, err := encodeBodies([]Part{{ContentType: MIMEResourceLists, Data: rl}, {ContentType: MIMEMCPTTInfo, Data: info}}, "mcgms-"+newTag(c.cfg.RNG))
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.callID == "" {
		c.callID = newTag(c.cfg.RNG) + "@" + mcdata.HostPart(c.cfg.ContactURI)
		c.localTag = newTag(c.cfg.RNG)
	}
	c.cseq++
	c.groups = append([]string(nil), groups...)
	dialog := &mcdata.Dialog{CallID: c.callID, LocalTag: c.localTag, RemoteTag: c.remoteTag, CSeq: c.cseq}
	c.mu.Unlock()
	og := mcdata.Outgoing{Method: "SUBSCRIBE", RequestURI: c.cfg.PSI, From: c.cfg.UserID, To: c.cfg.PSI, Dialog: dialog,
		Headers: map[string][]string{
			"Event":               {EventPackage},
			"Accept":              {MIMEXCAPDiff},
			"Expires":             {strconv.Itoa(int(c.cfg.Expires / time.Second))},
			"Contact":             {"<" + c.cfg.ContactURI + ">;+g.3gpp.icsi-ref=\"" + ICSI + "\""},
			"P-Preferred-Service": {ICSI},
		}, ContentType: ct, Body: body}
	code, warning, err := c.out.Send(og)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats["subscribes"]++
	switch {
	case err != nil:
		c.lastError = err.Error()
		c.stats["subscribe_failed"]++
		return fmt.Errorf("mcgms: SUBSCRIBE: %w", err)
	case code >= 300:
		c.lastError = fmt.Sprintf("SUBSCRIBE refused %d %s", code, warning)
		c.stats["subscribe_refused"]++
		c.active = false
		return fmt.Errorf("mcgms: SUBSCRIBE refused %d %s", code, warning)
	}
	c.active = true
	c.expires = c.cfg.Now().Add(c.cfg.Expires)
	c.lastError = ""
	c.cfg.Log("GMC %s: subscribed to %d group(s) at %s", c.cfg.UserID, len(groups), c.cfg.PSI)
	return nil
}

// RefreshInterval is when to re-SUBSCRIBE: before the lifetime ends
// (RFC 6665 §4.1.2.2), at half of it.
func (c *Client) RefreshInterval() time.Duration { return c.cfg.Expires / 2 }

// HandleMessage consumes a NOTIFY of the subscription (RFC 6665
// §4.1.3; TS 33.180 5.7.2 step 2). It returns ok=false for other
// methods. Every GKTP must verify as signed by the GMS (IDRi = the
// configured server URI), decapsulate to this user, decrypt its
// parameters and name the subscribed group; any failure is reported
// to the GMS in the response and the key is not stored.
func (c *Client) HandleMessage(ctx context.Context, req mcdata.Request) (mcdata.Response, bool) {
	if req.Method != "NOTIFY" {
		return mcdata.Response{}, false
	}
	c.mu.Lock()
	c.stats["notifies"]++
	if req.CallID != c.callID || req.ToTag != c.localTag {
		c.mu.Unlock()
		c.count("notify_481")
		return mcdata.Response{Code: 481, Reason: "Subscription does not exist", Warning: "NOTIFY does not match this client's subscription dialog (RFC 6665 §4.1.3)"}, true
	}
	if c.remoteTag == "" {
		c.remoteTag = req.FromTag // dialog established by the first NOTIFY (RFC 6665 §4.1.2.1)
	}
	c.mu.Unlock()
	pkg, _ := eventPackage(header(req.Headers, "Event"))
	if pkg != EventPackage {
		return mcdata.Response{Code: 489, Reason: "Bad Event"}, true
	}
	state, stateParams := eventPackage(header(req.Headers, "Subscription-State"))
	if req.PAssertedIdentity != "" && req.PAssertedIdentity != c.cfg.PSI {
		c.count("notify_wrong_notifier")
		return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: "NOTIFY asserted by " + req.PAssertedIdentity + ", the subscription is with " + c.cfg.PSI}, true
	}
	if state == "terminated" {
		c.mu.Lock()
		c.active = false
		c.mu.Unlock()
		c.cfg.Log("GMC %s: subscription terminated (%s)", c.cfg.UserID, stateParams["reason"])
	}
	if len(req.Body) == 0 {
		return mcdata.Response{Code: 200, Reason: "OK"}, true
	}
	if !strings.EqualFold(strings.SplitN(req.ContentType, ";", 2)[0], MIMEXCAPDiff) {
		return mcdata.Response{Code: 415, Reason: "Unsupported Media Type", Warning: "NOTIFY body is not " + MIMEXCAPDiff + " (RFC 5875 §4.6)"}, true
	}
	root, elements, err := ParseXCAPDiff(req.Body)
	if err != nil {
		c.count("notify_bad_body")
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, true
	}
	if root != c.cfg.XCAPRoot {
		c.count("notify_bad_body")
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: fmt.Sprintf("xcap-root %q is not the configured XCAP root %q", root, c.cfg.XCAPRoot)}, true
	}
	var problems []string
	for _, e := range elements {
		group, err := GroupOfSelector(e.Sel)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if !c.subscribed(group) {
			problems = append(problems, "unsolicited element for group "+group)
			continue
		}
		if !e.Exists {
			c.mu.Lock()
			delete(c.keys, group)
			c.mu.Unlock()
			continue
		}
		gktps, err := ParseGKTPs(e.Content)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		present := map[mikey.KeyID]bool{}
		failed := false
		for _, k := range gktps {
			id, err := c.accept(ctx, group, k)
			if err != nil {
				problems = append(problems, fmt.Sprintf("GKTP %s of %s: %v", k.ID, group, err))
				failed = true
				continue
			}
			present[id] = true
		}
		if !failed {
			// The notified <GKTPs> element is the group's whole security
			// context (RFC 5875 §4.7: component content): a GMK the GMS
			// no longer distributes (retired after a key change,
			// TS 33.180 5.7.1) is deleted.
			c.prune(group, present)
		}
	}
	if len(problems) > 0 {
		c.mu.Lock()
		c.lastError = strings.Join(problems, "; ")
		c.stats["gktp_refused"] += len(problems)
		c.mu.Unlock()
		c.cfg.Log("GMC %s: NOTIFY refused: %s", c.cfg.UserID, c.lastError)
		return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: strings.Join(problems, "; ")}, true
	}
	c.count("notify_accepted")
	return mcdata.Response{Code: 200, Reason: "OK"}, true
}

func (c *Client) subscribed(group string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, g := range c.groups {
		if g == group {
			return true
		}
	}
	return false
}

// prune deletes the group's GMKs whose GMK-ID is not in present.
func (c *Client) prune(group string, present map[mikey.KeyID]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var kept []*GroupKey
	for _, gk := range c.keys[group] {
		if present[gk.ID] {
			kept = append(kept, gk)
			continue
		}
		for i := range gk.Key {
			gk.Key[i] = 0
		}
		c.stats["gmk_retired"]++
		c.cfg.Log("GMC %s: GMK %08x of %s no longer distributed, deleted", c.cfg.UserID, uint32(gk.ID), group)
	}
	c.keys[group] = kept
}

// accept verifies one GKTP (TS 33.180 5.7.2 step 2) and stores or
// deletes the GMK it carries. It returns the GMK-ID of a key that is
// (still) held; a revoked key yields the zero ID.
func (c *Client) accept(ctx context.Context, group string, k GKTP) (mikey.KeyID, error) {
	rcv, err := c.cfg.Receiver.Receive(ctx, k.Payload, mikey.PurposeGMK)
	if err != nil {
		return 0, err
	}
	if rcv.Initiator != c.cfg.GMSURI {
		return 0, fmt.Errorf("signed by %q, the group's server URI is %q (5.7.2 step 2)", rcv.Initiator, c.cfg.GMSURI)
	}
	if rcv.Params == nil {
		return 0, errors.New("no associated parameters; the group identity cannot be verified (5.7.2 step 2)")
	}
	if !member(rcv.Params.GroupIDs, group) {
		return 0, fmt.Errorf("parameters name groups %v, not the subscribed %s (5.7.2 step 2)", rcv.Params.GroupIDs, group)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := c.keys[group]
	if rcv.Params.Revoked {
		var kept []*GroupKey
		for _, gk := range keys {
			if gk.ID == rcv.KeyID {
				for i := range gk.Key {
					gk.Key[i] = 0
				}
				c.stats["gmk_revoked"]++
				c.cfg.Log("GMC %s: GMK %08x of %s revoked", c.cfg.UserID, uint32(rcv.KeyID), group)
				continue
			}
			kept = append(kept, gk)
		}
		c.keys[group] = kept
		return 0, nil
	}
	for _, gk := range keys {
		if gk.ID == rcv.KeyID {
			return gk.ID, nil // already held; a duplicate GMK-ID for an existing GMK is not a new key (5.7.2 step 2)
		}
	}
	activation := rcv.Params.ActivationTime
	if activation.IsZero() {
		activation = rcv.Timestamp // E.6.4: 0 = the I_MESSAGE timestamp
	}
	gk := &GroupKey{Key: rcv.Key, ID: rcv.KeyID, RAND: rcv.RAND, Activation: activation, Expiry: rcv.Params.ExpiryTime, Text: rcv.Params.Text, Received: c.cfg.Now()}
	keys = append(keys, gk)
	sort.SliceStable(keys, func(i, j int) bool { return keys[i].Activation.Before(keys[j].Activation) })
	c.keys[group] = keys
	c.stats["gmk_stored"]++
	c.cfg.Log("GMC %s: GMK %08x for %s (%s) activation %s", c.cfg.UserID, uint32(rcv.KeyID), group, rcv.Params.Text, activation.Format(time.RFC3339))
	return gk.ID, nil
}

// Current returns the GMK to use for the group when encrypting: the
// active key with the most recent activation time (TS 33.180 5.7.1)
// that is neither in the future nor expired.
func (c *Client) Current(group string) (*GroupKey, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.cfg.Now()
	keys := c.keys[group]
	for i := len(keys) - 1; i >= 0; i-- {
		k := keys[i]
		if k.Activation.After(now) || (!k.Expiry.IsZero() && now.After(k.Expiry)) {
			continue
		}
		return k, true
	}
	return nil, false
}

// ByID returns the group's GMK with the given GMK-ID (the receiver
// side selects the GMK from the MKI's first four octets, 7.5.2).
func (c *Client) ByID(group string, id mikey.KeyID) (*GroupKey, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range c.keys[group] {
		if k.ID == id {
			return k, true
		}
	}
	return nil, false
}

// Transmit derives this user's SRTP master material for sending group
// media (TS 33.180 7.4.2: CS-ID 4 MCPTT / 5 MCVideo, GUK-ID of this
// user, MKI = GMK-ID || GUK-ID).
func (c *Client) Transmit(group string, csID byte) (mikey.SRTPContext, *GroupKey, error) {
	k, ok := c.Current(group)
	if !ok {
		return mikey.SRTPContext{}, nil, fmt.Errorf("mcgms: no active GMK for %s", group)
	}
	ctx, err := mikey.DeriveGroup(k.Key, k.ID.Bytes(), k.RAND, csID, c.cfg.UserID)
	return ctx, k, err
}

// Receive derives the SRTP master material for a received group
// stream from its MKI (TS 33.180 7.5.2 step 1: GMK-ID selects the
// GMK, GUK-ID is the transmitter's).
func (c *Client) Receive(group string, csID byte, mki []byte) (mikey.SRTPContext, error) {
	if len(mki) != mikey.GroupMKILen {
		return mikey.SRTPContext{}, fmt.Errorf("mcgms: MKI is %d octets, group media carries GMK-ID || GUK-ID (%d)", len(mki), mikey.GroupMKILen)
	}
	id, err := mikey.KeyIDFromBytes(mki[:mikey.KeyIDSize])
	if err != nil {
		return mikey.SRTPContext{}, err
	}
	k, ok := c.ByID(group, id)
	if !ok {
		return mikey.SRTPContext{}, fmt.Errorf("mcgms: no GMK %08x held for %s", uint32(id), group)
	}
	return mikey.DeriveGroupReceiver(k.Key, k.RAND, csID, mki)
}

// Groups returns the subscribed groups.
func (c *Client) Groups() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.groups...)
}

// Active reports whether the subscription is established.
func (c *Client) Active() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}

func (c *Client) count(k string) {
	c.mu.Lock()
	c.stats[k]++
	c.mu.Unlock()
}

// Snapshot is the status view (no key material).
func (c *Client) Snapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := map[string]any{}
	for g, ks := range c.keys {
		var list []map[string]any
		for _, k := range ks {
			list = append(list, map[string]any{"gmk_id": fmt.Sprintf("%08x", uint32(k.ID)), "activation": k.Activation.Format(time.RFC3339), "text": k.Text})
		}
		keys[g] = list
	}
	out := map[string]any{"user": c.cfg.UserID, "psi": c.cfg.PSI, "gms_uri": c.cfg.GMSURI, "groups": append([]string(nil), c.groups...), "active": c.active, "keys": keys, "last_error": c.lastError}
	if c.active {
		out["expires"] = c.expires.Format(time.RFC3339)
	}
	for k, v := range c.stats {
		out[k] = v
	}
	return out
}
