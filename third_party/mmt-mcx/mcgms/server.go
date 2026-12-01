// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcgms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

// TokenPolicy is the GMS's handling of the <mcptt-access-token> the
// SUBSCRIBE must carry (TS 24.481 6.3.13.2.1 c, 6.3.13.3.3 e/a).
type TokenPolicy string

const (
	// TokenRequired: the mcptt-info body must carry an access token
	// that Config.VerifyToken accepts; its identity is the
	// authenticated identity used for authorization (6.3.13.3.3 a).
	TokenRequired TokenPolicy = "required"
	// TokenNotDeployed: the plane has no identity management server
	// issuing tokens; the mcptt-info body is still required but the
	// token element may be absent and the From identity is used for
	// authorization. Must be stated explicitly.
	TokenNotDeployed TokenPolicy = "not-deployed"
)

// Group is one MCS group the GMS owns (the group document of
// TS 24.481 7.2 as far as key management needs it).
type Group struct {
	ID      string   // MCS group ID (the list-service uri)
	Members []string // MC service IDs authorized to subscribe (6.3.13.3.3 a.2)
	// ProtectMedia is the <protect-media> element of the group document
	// (7.7.11 d; TS 24.481 7.2): a GMK exists only when it is true.
	ProtectMedia bool
	// Text is the human-readable key name (TS 33.180 E.6.5).
	Text string
}

// Config configures the GMS.
type Config struct {
	// URI is the GMS's identity: the HTTP URI of the AUID directory
	// under the XCAP root (TS 24.481 7.4.2 d.2), the IDRi of every
	// GKTP and the identity the KMS keyed Sender for.
	URI string
	// PSI is the public service identity for subscriptions, the
	// Request-URI GMCs use (6.3.13.2.1 b; 6.3.13.3.3 b).
	PSI string
	// XCAPRoot is the xcap-root of the notified documents (RFC 5874
	// §4.2); the entries GMCs subscribe to are relative to it.
	XCAPRoot string
	// Sender builds the GKTPs, keyed as URI (TS 33.180 5.7.2 step 0).
	Sender *mikey.Sender
	// MemberKMS returns the KMS of a member (IDRkmsr; 7.4.2 i NOTE:
	// stored in the group configuration data).
	MemberKMS func(member string) (mikey.KMSParams, error)
	// AccessToken is the token policy; VerifyToken is required when
	// the policy is TokenRequired and must return the identity the
	// token was issued to.
	AccessToken TokenPolicy
	VerifyToken func(token string) (identity string, err error)
	// MaxExpires is the longest subscription lifetime the notifier
	// grants, and the lifetime used when a SUBSCRIBE carries no
	// Expires (RFC 6665 §4.2.1.1 lets the notifier shorten; RFC 5875
	// §4.5 names 3600 s as the package default the subscriber may
	// assume). Required.
	MaxExpires time.Duration
	Now        func() time.Time
	RNG        io.Reader
	Log        func(string, ...any)
}

// groupKey is one GMK of a group with its distribution parameters.
type groupKey struct {
	key        []byte
	id         mikey.KeyID
	rand       []byte
	activation time.Time
	revoked    bool
}

type groupState struct {
	Group
	keys []*groupKey // oldest first
}

// subscription is one GMC's subscription (RFC 6665 §4.4.1 dialog
// usage) to the GKTPs elements of one or more groups.
type subscription struct {
	callID     string
	localTag   string // the GMS's tag (To of the SUBSCRIBE)
	remoteTag  string // the subscriber's From tag
	subscriber string // authenticated identity
	from       string // From URI
	contact    string // host:port the NOTIFYs go to
	sels       map[string]string // group ID → subscribed selector
	expires    time.Time
	cseq       uint32
	terminated bool
	notified   int
	failures   int
	lastResult string // outcome of the latest NOTIFY (diagnostics)
}

// Server is the GMS: it owns groups and their GMKs (TS 33.180 7.3.2,
// 5.7), answers SUBSCRIBE requests for GKTPs elements (TS 24.481
// 6.3.13.3.3) and delivers the GKTP documents in NOTIFY requests
// (RFC 6665 §4.2.2; the 'Notify group configuration request' of
// TS 33.180 5.7.2 step 1).
type Server struct {
	cfg Config
	out mcdata.Transport

	mu     sync.Mutex
	groups map[string]*groupState
	subs   map[string]*subscription // Call-ID → subscription
	stats  map[string]int
}

// NewServer validates cfg and builds the server.
func NewServer(cfg Config, out mcdata.Transport) (*Server, error) {
	switch {
	case cfg.URI == "", cfg.PSI == "", cfg.XCAPRoot == "":
		return nil, errors.New("mcgms: GMS needs its URI (7.4.2 d.2), the subscription PSI (6.3.13.3.3 b) and the XCAP root (RFC 5874 §4.2)")
	case cfg.Sender == nil || cfg.Sender.URI != cfg.URI:
		return nil, errors.New("mcgms: GMS needs a MIKEY sender keyed as its own URI (TS 33.180 5.7.2 step 0)")
	case cfg.MemberKMS == nil:
		return nil, errors.New("mcgms: GMS needs the members' KMS resolver (7.4.2 i)")
	case cfg.MaxExpires <= 0:
		return nil, errors.New("mcgms: GMS needs the subscription lifetime (RFC 6665 §4.2.1.1)")
	case out == nil:
		return nil, errors.New("mcgms: GMS needs a transport")
	}
	switch cfg.AccessToken {
	case TokenRequired:
		if cfg.VerifyToken == nil {
			return nil, errors.New("mcgms: access-token policy 'required' needs a token verifier")
		}
	case TokenNotDeployed:
	default:
		return nil, fmt.Errorf("mcgms: access-token policy must be %q or %q, got %q", TokenRequired, TokenNotDeployed, cfg.AccessToken)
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
	return &Server{cfg: cfg, out: out, groups: map[string]*groupState{}, subs: map[string]*subscription{}, stats: map[string]int{}}, nil
}

// AddGroup registers a group and, when its media is protected,
// creates its first GMK and GMK-ID (TS 33.180 7.3.2 / 5.7).
func (s *Server) AddGroup(g Group) error {
	if g.ID == "" || len(g.Members) == 0 {
		return errors.New("mcgms: a group needs an ID and members")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.groups[g.ID]; dup {
		return fmt.Errorf("mcgms: group %s already registered", g.ID)
	}
	st := &groupState{Group: g}
	if g.ProtectMedia {
		k, err := s.newKey()
		if err != nil {
			return err
		}
		st.keys = append(st.keys, k)
	}
	s.groups[g.ID] = st
	return nil
}

func (s *Server) newKey() (*groupKey, error) {
	key := make([]byte, mikey.MCKeySize)
	if _, err := io.ReadFull(s.cfg.RNG, key); err != nil {
		return nil, fmt.Errorf("mcgms: GMK randomness: %w", err)
	}
	id, err := mikey.NewKeyID(mikey.PurposeGMK, s.cfg.RNG)
	if err != nil {
		return nil, err
	}
	rnd := make([]byte, mikey.RANDMinSize)
	if _, err := io.ReadFull(s.cfg.RNG, rnd); err != nil {
		return nil, fmt.Errorf("mcgms: RAND randomness: %w", err)
	}
	return &groupKey{key: key, id: id, rand: rnd, activation: s.cfg.Now().UTC()}, nil
}

// Rekey creates a new GMK for the group (a key change: the previous
// GMK stays distributed until Retire so a transition period exists,
// TS 33.180 5.7.1) and notifies the subscribers.
func (s *Server) Rekey(ctx context.Context, groupID string) (mikey.KeyID, error) {
	s.mu.Lock()
	st, ok := s.groups[groupID]
	if !ok || !st.ProtectMedia {
		s.mu.Unlock()
		return 0, fmt.Errorf("mcgms: group %s unknown or without protected media", groupID)
	}
	k, err := s.newKey()
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	st.keys = append(st.keys, k)
	s.stats["rekeys"]++
	s.mu.Unlock()
	s.notifyAsync(ctx, groupID)
	return k.id, nil
}

// Retire drops a group's GMKs older than the most recent one once a
// key change transition is over (TS 33.180 5.7.1: clients use the GMK
// with the most recent activation time) and notifies subscribers of
// the reduced document. It returns the number of keys dropped.
func (s *Server) Retire(ctx context.Context, groupID string) (int, error) {
	s.mu.Lock()
	st, ok := s.groups[groupID]
	if !ok {
		s.mu.Unlock()
		return 0, fmt.Errorf("mcgms: group %s unknown", groupID)
	}
	dropped := 0
	if n := len(st.keys); n > 1 {
		for _, k := range st.keys[:n-1] {
			for i := range k.key {
				k.key[i] = 0
			}
			dropped++
		}
		st.keys = st.keys[n-1:]
	}
	s.mu.Unlock()
	if dropped > 0 {
		s.notifyAsync(ctx, groupID)
	}
	return dropped, nil
}

// Revoke marks the group's current GMKs revoked, notifies the
// subscribers with the Status field revoked (TS 33.180 5.7.2) and
// then forgets the keys. A later Rekey issues a fresh GMK.
func (s *Server) Revoke(ctx context.Context, groupID string) error {
	s.mu.Lock()
	st, ok := s.groups[groupID]
	if !ok || len(st.keys) == 0 {
		s.mu.Unlock()
		return fmt.Errorf("mcgms: group %s unknown or has no GMK", groupID)
	}
	for _, k := range st.keys {
		k.revoked = true
	}
	s.stats["revocations"]++
	s.mu.Unlock()
	// The revocation NOTIFYs are built now (each GKTP encrypts its
	// parameters under the GMK being revoked) and delivered in the
	// background; the keys are wiped immediately after building.
	s.notifyAsync(ctx, groupID)
	s.mu.Lock()
	for _, k := range st.keys {
		for i := range k.key {
			k.key[i] = 0
		}
	}
	st.keys = nil
	s.mu.Unlock()
	return nil
}

// HandleMessage consumes a SUBSCRIBE (6.3.13.3.3). It returns ok=false
// for other methods. The first NOTIFY of an accepted subscription is
// sent after the response, as RFC 6665 §4.2.2 requires.
func (s *Server) HandleMessage(ctx context.Context, req mcdata.Request) (mcdata.Response, bool) {
	if req.Method != "SUBSCRIBE" {
		return mcdata.Response{}, false
	}
	resp, sub := s.subscribe(req)
	if sub != nil {
		go s.notify(ctx, sub)
	}
	return resp, true
}

func (s *Server) subscribe(req mcdata.Request) (mcdata.Response, *subscription) {
	s.mu.Lock()
	s.stats["subscribes"]++
	s.mu.Unlock()
	pkg, _ := eventPackage(header(req.Headers, "Event"))
	if pkg != EventPackage {
		return mcdata.Response{Code: 489, Reason: "Bad Event", Warning: "this GMS notifies the " + EventPackage + " event package only (RFC 5875 §4.2)"}, nil
	}
	if req.RequestURI != s.cfg.PSI {
		return mcdata.Response{Code: 404, Reason: "Not Found", Warning: "Request-URI is not this GMS's public service identity for subscriptions (6.3.13.3.3 b)"}, nil
	}
	if !strings.Contains(header(req.Headers, "P-Asserted-Service"), ICSI) && !strings.Contains(header(req.Headers, "P-Preferred-Service"), ICSI) {
		return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: "the MCPTT ICSI is required in P-Asserted-Service / P-Preferred-Service (6.3.13.3.3 f; 6.3.13.2.1 e)"}, nil
	}
	parts, err := decodeBodies(req.ContentType, req.Body)
	if err != nil {
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, nil
	}
	rl, ok := findPart(parts, MIMEResourceLists)
	if !ok {
		return mcdata.Response{Code: 415, Reason: "Unsupported Media Type", Warning: "SUBSCRIBE without an " + MIMEResourceLists + " body (6.3.13.3.3 d)"}, nil
	}
	info, ok := findPart(parts, MIMEMCPTTInfo)
	if !ok {
		return mcdata.Response{Code: 415, Reason: "Unsupported Media Type", Warning: "SUBSCRIBE without an " + MIMEMCPTTInfo + " body (6.3.13.3.3 e)"}, nil
	}
	token, callingUser, err := ParseMCPTTInfo(info)
	if err != nil {
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, nil
	}
	identity := req.From
	switch s.cfg.AccessToken {
	case TokenRequired:
		if token == "" {
			return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: "SUBSCRIBE without <mcptt-access-token> (6.3.13.2.1 c)"}, nil
		}
		id, err := s.cfg.VerifyToken(token)
		if err != nil {
			return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: "access token refused: " + err.Error()}, nil
		}
		identity = id
	case TokenNotDeployed:
		if callingUser != "" {
			identity = callingUser // 6.3.13.3.3 a.1
		}
	}
	entries, err := ParseResourceList(rl)
	if err != nil {
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, nil
	}
	sels := map[string]string{}
	for _, e := range entries {
		g, err := GroupOfSelector(e)
		if err != nil {
			return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}, nil
		}
		sels[g] = e
	}
	s.mu.Lock()
	for g := range sels {
		st, ok := s.groups[g]
		if !ok || !member(st.Members, identity) {
			s.mu.Unlock()
			s.count("refused_403")
			return mcdata.Response{Code: 403, Reason: "Forbidden", Warning: fmt.Sprintf("%s is not authorized for the GKTP document of %s (6.3.13.3.3 a.2)", identity, g)}, nil
		}
	}
	// Lifetime (RFC 6665 §4.2.1.1): the requested Expires, shortened to
	// MaxExpires; absent → MaxExpires. 0 terminates.
	lifetime := s.cfg.MaxExpires
	if req.Expires != "" {
		n, err := strconv.Atoi(req.Expires)
		if err != nil || n < 0 {
			s.mu.Unlock()
			return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: "Expires is not a non-negative integer"}, nil
		}
		if d := time.Duration(n) * time.Second; d < lifetime {
			lifetime = d
		}
	}
	contact := ""
	if len(req.Contact) > 0 {
		hp, err := mcdata.ContactHostPort(mcdata.ExtractURI(req.Contact[0]))
		if err != nil {
			s.mu.Unlock()
			return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: "Contact: " + err.Error()}, nil
		}
		contact = hp
	}
	if contact == "" {
		contact = req.Source
	}
	if contact == "" {
		s.mu.Unlock()
		return mcdata.Response{Code: 400, Reason: "Bad Request", Warning: "SUBSCRIBE without a Contact to notify (RFC 6665 §4.1.2.1)"}, nil
	}
	now := s.cfg.Now()
	sub := s.subs[req.CallID]
	if sub == nil || sub.terminated {
		sub = &subscription{callID: req.CallID, localTag: newTag(s.cfg.RNG), remoteTag: req.FromTag}
		s.subs[req.CallID] = sub
	} else if req.ToTag != sub.localTag || req.FromTag != sub.remoteTag {
		s.mu.Unlock()
		return mcdata.Response{Code: 481, Reason: "Subscription does not exist", Warning: "dialog tags do not match the subscription (RFC 6665 §4.1.2.2)"}, nil
	}
	sub.subscriber, sub.from, sub.contact, sub.sels = identity, req.From, contact, sels
	sub.expires = now.Add(lifetime)
	if lifetime == 0 {
		sub.terminated = true
	}
	s.mu.Unlock()
	s.cfg.Log("GMS: subscription of %s to %d group(s) for %s (call %s)", identity, len(sels), lifetime, req.CallID)
	return mcdata.Response{Code: 200, Reason: "OK", ToTag: sub.localTag,
		Headers: map[string][]string{"Expires": {strconv.Itoa(int(lifetime / time.Second))}, "Contact": {"<" + s.cfg.PSI + ">"}}}, sub
}

func member(members []string, id string) bool {
	for _, m := range members {
		if m == id {
			return true
		}
	}
	return false
}

// Expire terminates subscriptions past their lifetime (RFC 6665
// §4.2.2 / §3.1.4.2: a terminating NOTIFY with reason timeout).
func (s *Server) Expire(ctx context.Context) {
	now := s.cfg.Now()
	var due []*subscription
	s.mu.Lock()
	for _, sub := range s.subs {
		if !sub.terminated && now.After(sub.expires) {
			sub.terminated = true
			due = append(due, sub)
		}
	}
	s.mu.Unlock()
	for _, sub := range due {
		s.notify(ctx, sub)
	}
}

// notifyGroup sends a NOTIFY to every active subscriber of the group.
func (s *Server) notifyGroup(ctx context.Context, groupID string) {
	var targets []*subscription
	s.mu.Lock()
	for _, sub := range s.subs {
		if !sub.terminated {
			if _, ok := sub.sels[groupID]; ok {
				targets = append(targets, sub)
			}
		}
	}
	s.mu.Unlock()
	for _, sub := range targets {
		s.notify(ctx, sub)
	}
}

// notifyAsync builds the NOTIFYs of every active subscriber of the
// group now and delivers them in the background.
func (s *Server) notifyAsync(ctx context.Context, groupID string) {
	var targets []*subscription
	s.mu.Lock()
	for _, sub := range s.subs {
		if !sub.terminated {
			if _, ok := sub.sels[groupID]; ok {
				targets = append(targets, sub)
			}
		}
	}
	s.mu.Unlock()
	for _, sub := range targets {
		og, ok := s.prepare(ctx, sub)
		if ok {
			go s.deliver(sub, og)
		}
	}
}

// notify builds and sends one NOTIFY for the subscription and waits
// for its outcome.
func (s *Server) notify(ctx context.Context, sub *subscription) {
	if og, ok := s.prepare(ctx, sub); ok {
		s.deliver(sub, og)
	}
}

// prepare builds the NOTIFY of a subscription: an xcap-diff body with
// the <GKTPs> element of each subscribed group, its GKTPs encrypted to
// the subscriber (7.7.8), addressed within the subscription dialog with
// Event and Subscription-State (RFC 6665 §4.2.2; RFC 5875 §4.6/§4.7).
// The GKTPs are built here, under the lock, so a key wiped afterwards
// is still the one the payload carries.
func (s *Server) prepare(ctx context.Context, sub *subscription) (mcdata.Outgoing, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sub.callID == "" {
		return mcdata.Outgoing{}, false
	}
	var elements []DiffElement
	var groups []string
	for g := range sub.sels {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	for _, g := range groups {
		st := s.groups[g]
		doc := &Document{GroupID: g}
		if st != nil {
			for _, k := range st.keys {
				wire, err := s.buildGKTP(ctx, sub.subscriber, st, k)
				if err != nil {
					sub.failures++
					s.cfg.Log("GMS: NOTIFY to %s not built: %v", sub.subscriber, err)
					return mcdata.Outgoing{}, false
				}
				doc.GMK = append(doc.GMK, GKTP{ID: hex.EncodeToString(k.id.Bytes()), ActivationTime: k.activation, Payload: wire})
			}
		}
		content, err := doc.MarshalGKTPs()
		if err != nil {
			sub.failures++
			return mcdata.Outgoing{}, false
		}
		elements = append(elements, DiffElement{Sel: sub.sels[g], Content: content, Exists: st != nil})
	}
	body, err := MarshalXCAPDiff(s.cfg.XCAPRoot, elements)
	if err != nil {
		sub.failures++
		return mcdata.Outgoing{}, false
	}
	sub.cseq++
	state := "active;expires=" + strconv.Itoa(int(time.Until(sub.expires)/time.Second))
	if sub.terminated {
		state = "terminated;reason=timeout"
	}
	return mcdata.Outgoing{Method: "NOTIFY", RequestURI: "sip:" + mcdata.UserPart(sub.from) + "@" + sub.contact, From: s.cfg.PSI, To: sub.from, Target: sub.contact,
		Dialog:  &mcdata.Dialog{CallID: sub.callID, LocalTag: sub.localTag, RemoteTag: sub.remoteTag, CSeq: sub.cseq},
		Headers: map[string][]string{"Event": {EventPackage}, "Subscription-State": {state}, "Contact": {"<" + s.cfg.PSI + ">"}, "P-Asserted-Identity": {"<" + s.cfg.PSI + ">"}},
		ContentType: MIMEXCAPDiff, Body: body}, true
}

// deliver sends a prepared NOTIFY and records the outcome. A NOTIFY
// that fails with a timeout removes the subscription (RFC 6665 §4.2.2),
// as does a 481 from the subscriber.
func (s *Server) deliver(sub *subscription, og mcdata.Outgoing) {
	code, warning, err := s.out.Send(og)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil:
		sub.failures++
		sub.terminated = true
		sub.lastResult = "error: " + err.Error()
		s.stats["notify_failed"]++
		s.cfg.Log("GMS: NOTIFY to %s: %v; subscription terminated (RFC 6665 4.2.2)", sub.subscriber, err)
	case code >= 300:
		sub.failures++
		sub.lastResult = fmt.Sprintf("%d %s", code, warning)
		s.stats["notify_refused"]++
		s.cfg.Log("GMS: NOTIFY to %s refused %d %s", sub.subscriber, code, warning)
		if code == 481 {
			sub.terminated = true
		}
	default:
		sub.notified++
		sub.lastResult = strconv.Itoa(code)
		s.stats["notified"]++
	}
}

// buildGKTP builds the group key transport payload of one GMK for one
// member (TS 24.481 7.4.2; TS 33.180 E.2, 5.7.2 step 1).
func (s *Server) buildGKTP(ctx context.Context, member string, st *groupState, k *groupKey) ([]byte, error) {
	kms, err := s.cfg.MemberKMS(member)
	if err != nil {
		return nil, fmt.Errorf("KMS of %s: %w", member, err)
	}
	params := &mikey.KeyParameters{KeyType: mikey.KeyTypeGMK, Revoked: k.revoked, ActivationTime: k.activation, Text: st.Text, GroupIDs: []string{st.ID}}
	wire, _, _, err := s.cfg.Sender.BuildGroup(ctx, member, kms, k.key, k.id, k.rand, params, false)
	return wire, err
}

func (s *Server) count(k string) {
	s.mu.Lock()
	s.stats[k]++
	s.mu.Unlock()
}

// Snapshot is the status view.
func (s *Server) Snapshot() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups := map[string]any{}
	for id, st := range s.groups {
		var keys []map[string]any
		for _, k := range st.keys {
			keys = append(keys, map[string]any{"gmk_id": fmt.Sprintf("%08x", uint32(k.id)), "activation": k.activation.Format(time.RFC3339), "revoked": k.revoked})
		}
		groups[id] = map[string]any{"members": st.Members, "protect_media": st.ProtectMedia, "keys": keys}
	}
	var subs []map[string]any
	for _, sub := range s.subs {
		var gs []string
		for g := range sub.sels {
			gs = append(gs, g)
		}
		sort.Strings(gs)
		subs = append(subs, map[string]any{"subscriber": sub.subscriber, "groups": gs, "expires": sub.expires.Format(time.RFC3339), "terminated": sub.terminated, "notified": sub.notified, "failures": sub.failures, "contact": sub.contact, "last_result": sub.lastResult})
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i]["subscriber"].(string) < subs[j]["subscriber"].(string) })
	out := map[string]any{"uri": s.cfg.URI, "psi": s.cfg.PSI, "xcap_root": s.cfg.XCAPRoot, "access_token": string(s.cfg.AccessToken), "groups": groups, "subscriptions": subs}
	for k, v := range s.stats {
		out[k] = v
	}
	return out
}

func newTag(rng io.Reader) string {
	b := make([]byte, 6)
	_, _ = io.ReadFull(rng, b)
	return hex.EncodeToString(b)
}
