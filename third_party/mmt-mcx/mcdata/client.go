// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcdata

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client is the MCData client of TS 24.282 for standalone SDS:
// registration with the server's registrar (RFC 3261 §10.2),
// originating SDS (§9.2.2.2.1), terminating SDS (§9.2.2.2.2, §9.2.1.2)
// and disposition notifications (§12.2.1).
type Client struct {
	cfg ClientConfig
	out Transport
	now func() time.Time

	mu         sync.Mutex
	registered bool
	lastReg    string
	sent       []*SentMessage
	inbox      []*InboxMessage
	stats      map[string]int
}

// ClientConfig carries the configured identities and limits.
type ClientConfig struct {
	MCDataID string // this client's MCData ID (SIP URI)
	ClientID string // <mcdata-client-id> (§9.2.2.2.1 item 2b)
	// PSI is the participating function's public service identity: the
	// MESSAGE Request-URI (§6.2.4.1) and the registrar domain source.
	PSI string
	// ContactURI is the registered contact, e.g. sip:unit@10.0.0.5:5062.
	ContactURI string
	// RegisterExpires is the lifetime sent in Expires (RFC 3261 §10.2.1.1).
	RegisterExpires int
	// MaxSDSBytes is <max-data-size-sds-bytes> (TS 24.484; §11.1 item 3).
	MaxSDSBytes int
	Now         func() time.Time
	Log         func(format string, args ...any)
}

// SendRequest describes one SDS to originate.
type SendRequest struct {
	To             string // MCData ID, or group identity when Group is true
	Text           string // TEXT payload (UTF-8, §15.2.13)
	Group          bool   // group-sds instead of one-to-one-sds
	Disposition    string // "", "delivery", "read", "delivery-and-read" (§15.2.3)
	Priority       *uint  // <user-requested-priority> (Annex D.1.2)
	ConversationID string // continue a conversation; empty = new (§15.2.9)
	InReplyTo      string // Message ID being replied to (§15.2.11)
}

// SentMessage is the record of an originated SDS.
type SentMessage struct {
	To             string `json:"to"`
	Group          bool   `json:"group"`
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	Disposition    string `json:"disposition"`
	Code           int    `json:"code"`
	Warning        string `json:"warning,omitempty"`
	Notification   string `json:"notification,omitempty"` // last SDS NOTIFICATION type received for it
	At             string `json:"at"`
}

// InboxMessage is a terminated SDS.
type InboxMessage struct {
	From           string   `json:"from"`
	Group          string   `json:"group,omitempty"`
	ConversationID string   `json:"conversation_id"`
	MessageID      string   `json:"message_id"`
	InReplyTo      string   `json:"in_reply_to,omitempty"`
	Text           string   `json:"text,omitempty"`
	ContentTypes   []string `json:"content_types"`
	Disposition    string   `json:"disposition_requested,omitempty"`
	UsedPriority   *uint    `json:"used_priority,omitempty"`
	DeliveredSent  bool     `json:"delivered_notification_sent"`
	ReadSent       bool     `json:"read_notification_sent"`
	At             string   `json:"at"`
}

// NewClient validates the configuration and builds a client.
func NewClient(cfg ClientConfig, out Transport) (*Client, error) {
	if cfg.MCDataID == "" || cfg.ClientID == "" || cfg.PSI == "" || cfg.ContactURI == "" {
		return nil, errors.New("mcdata: client MCData ID, client ID, PSI and contact URI are required")
	}
	if cfg.RegisterExpires <= 0 {
		return nil, errors.New("mcdata: registration lifetime is required (RFC 3261 §10.2.1.1)")
	}
	if cfg.MaxSDSBytes <= 0 {
		return nil, errors.New("mcdata: max-data-size-sds-bytes is required (TS 24.484; TS 24.282 §11.1 item 3)")
	}
	if _, err := ContactHostPort(cfg.ContactURI); err != nil {
		return nil, fmt.Errorf("mcdata: contact URI: %w", err)
	}
	if out == nil {
		return nil, errors.New("mcdata: client transport is required")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	return &Client{cfg: cfg, out: out, now: cfg.Now, stats: map[string]int{}}, nil
}

func (c *Client) count(k string) {
	c.mu.Lock()
	c.stats[k]++
	c.mu.Unlock()
}

// ── registration (RFC 3261 §10.2) ───────────────────────────────────────

// Register sends one REGISTER: Request-URI = the registrar's domain
// (§10.2 item 1), To/From = the address-of-record, Contact = this
// client, Expires = the configured lifetime.
func (c *Client) Register() error {
	og := Outgoing{Method: "REGISTER", RequestURI: "sip:" + HostPart(c.cfg.PSI), From: c.cfg.MCDataID, To: c.cfg.MCDataID,
		Headers: map[string][]string{"Contact": {"<" + c.cfg.ContactURI + ">"}, "Expires": {strconv.Itoa(c.cfg.RegisterExpires)}}}
	code, _, err := c.out.Send(og)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.registered = false
		c.lastReg = err.Error()
		return err
	}
	c.registered = code == 200
	c.lastReg = strconv.Itoa(code)
	if !c.registered {
		return fmt.Errorf("REGISTER refused: %d", code)
	}
	c.cfg.Log("registered %s as %s", c.cfg.MCDataID, c.cfg.ContactURI)
	return nil
}

// Registered reports the last REGISTER outcome.
func (c *Client) Registered() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.registered
}

// RefreshInterval is when to re-register: half the lifetime (RFC 3261
// §10.2.4 asks for refresh before expiry).
func (c *Client) RefreshInterval() time.Duration {
	return time.Duration(c.cfg.RegisterExpires) * time.Second / 2
}

// ── originating SDS (§9.2.2.2.1) ────────────────────────────────────────

// ParseDisposition maps the request words onto Table 15.2.3-1.
func ParseDisposition(s string) (*DispositionRequest, error) {
	var d DispositionRequest
	switch s {
	case "":
		return nil, nil
	case "delivery":
		d = DispositionDelivery
	case "read":
		d = DispositionRead
	case "delivery-and-read":
		d = DispositionDeliveryAndRead
	default:
		return nil, fmt.Errorf("disposition %q is not delivery, read or delivery-and-read (TS 24.282 Table 15.2.3-1)", s)
	}
	return &d, nil
}

// ParseID parses the canonical UUID text form back into an ID.
func ParseID(s string) (ID, error) {
	var id ID
	h := strings.ReplaceAll(s, "-", "")
	if len(h) != 32 {
		return id, fmt.Errorf("%q is not a UUID", s)
	}
	for i := 0; i < 16; i++ {
		v, err := strconv.ParseUint(h[2*i:2*i+2], 16, 8)
		if err != nil {
			return id, fmt.Errorf("%q is not a UUID", s)
		}
		id[i] = byte(v)
	}
	return id, nil
}

// Send originates one SDS and blocks for the participating function's
// final response. A refusal (3xx–6xx) is returned as an error along
// with the record.
func (c *Client) Send(in SendRequest) (*SentMessage, error) {
	if in.To == "" || in.Text == "" {
		return nil, errors.New("to and text are required")
	}
	disp, err := ParseDisposition(in.Disposition)
	if err != nil {
		return nil, err
	}
	payload := Payload{ContentType: ContentText, Data: []byte(in.Text)}
	if 1+len(payload.Data) > c.cfg.MaxSDSBytes { // §11.1 item 3 (client side)
		return nil, fmt.Errorf("payload of %d octets exceeds max-data-size-sds-bytes %d (TS 24.282 §11.1 item 3)", 1+len(payload.Data), c.cfg.MaxSDSBytes)
	}
	conv, err := NewID(nil)
	if err != nil {
		return nil, err
	}
	if in.ConversationID != "" {
		if conv, err = ParseID(in.ConversationID); err != nil {
			return nil, err
		}
	}
	mid, err := NewID(nil)
	if err != nil {
		return nil, err
	}
	sigMsg := &SDSSignalling{DateTime: c.now(), ConversationID: conv, MessageID: mid, DispositionRequest: disp}
	if in.InReplyTo != "" {
		r, err := ParseID(in.InReplyTo)
		if err != nil {
			return nil, err
		}
		sigMsg.InReplyTo = &r
	}
	sig, err := sigMsg.Encode()
	if err != nil {
		return nil, err
	}
	pl, err := (&DataPayload{Payloads: []Payload{payload}}).Encode()
	if err != nil {
		return nil, err
	}
	params := &Params{ClientID: &Content{String: c.cfg.ClientID}} // item 2b
	if in.Priority != nil {
		params.AnyExt = &AnyExt{UserRequestedPriority: in.Priority}
	}
	bodies := Bodies{Signalling: sig, Payload: pl}
	if in.Group {
		params.RequestType = RequestGroupSDS
		params.RequestURI = URIContent(in.To) // group identity, §9.2.2.2.1 item 3
	} else {
		params.RequestType = RequestOneToOneSDS // item 2a
		if bodies.ResourceList, err = MarshalResourceList(in.To); err != nil {
			return nil, err
		}
	}
	if bodies.Info, err = (&Info{Params: params}).Marshal(); err != nil {
		return nil, err
	}
	og, err := c.messageRequest(bodies)
	if err != nil {
		return nil, err
	}
	rec := &SentMessage{To: in.To, Group: in.Group, ConversationID: conv.String(), MessageID: mid.String(), Disposition: in.Disposition, At: c.now().UTC().Format(time.RFC3339Nano)}
	code, warning, err := c.out.Send(og)
	if err != nil {
		rec.Code = 408 // no final response within Timer F (RFC 3261 §17.1.2.2)
		rec.Warning = err.Error()
	} else {
		rec.Code = code
		rec.Warning = warning
	}
	c.mu.Lock()
	c.sent = append(c.sent, rec)
	c.stats[fmt.Sprintf("sent_%d", rec.Code)]++
	c.mu.Unlock()
	c.cfg.Log("SDS to %s: %d %s", in.To, rec.Code, rec.Warning)
	if rec.Code >= 300 {
		return rec, fmt.Errorf("SDS refused: %d %s", rec.Code, rec.Warning)
	}
	return rec, nil
}

// messageRequest builds the SIP MESSAGE of §6.2.4.1: Request-URI = the
// participating function's PSI, the SDS Accept-Contact pair and
// P-Preferred-Service, the multipart bodies.
func (c *Client) messageRequest(b Bodies) (Outgoing, error) {
	ct, body, err := b.Encode("")
	if err != nil {
		return Outgoing{}, err
	}
	return Outgoing{Method: "MESSAGE", RequestURI: c.cfg.PSI, From: c.cfg.MCDataID, To: c.cfg.PSI, Headers: ClientHeaders(), ContentType: ct, Body: body}, nil
}

// ── terminating (§9.2.2.2.2, §12.2.1.2) ─────────────────────────────────

// Handle answers an incoming request.
func (c *Client) Handle(req Request) Response {
	switch req.Method {
	case "MESSAGE":
		return c.handleMessage(req)
	case "OPTIONS":
		return Response{Code: 200, Reason: "OK"}
	default:
		return Response{Code: 405, Reason: "Method Not Allowed"}
	}
}

func (c *Client) handleMessage(req Request) Response {
	if len(req.Body) == 0 {
		return Response{Code: 403, Reason: "Forbidden", Warning: WarnBodiesMissing}
	}
	bodies, err := Decode(req.ContentType, req.Body)
	if err != nil {
		return Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}
	}
	if err := bodies.ValidateNotification(); err != nil {
		return Response{Code: 403, Reason: "Forbidden", Warning: WarnBodiesMissing}
	}
	info, err := ParseInfo(bodies.Info)
	if err != nil {
		return Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}
	}
	t, err := PeekType(bodies.Signalling)
	if err != nil {
		return Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}
	}
	switch t {
	case TypeSDSSignallingPayload:
		return c.receiveSDS(info, bodies)
	case TypeSDSNotification:
		return c.receiveNotification(bodies)
	}
	return Response{Code: 403, Reason: "Forbidden", Warning: fmt.Sprintf("MCData message type %#02x not handled by this client", t)}
}

func (c *Client) receiveSDS(info *Info, bodies *Bodies) Response {
	if err := bodies.Validate(); err != nil {
		return Response{Code: 403, Reason: "Forbidden", Warning: WarnBodiesMissing}
	}
	if len(bodies.Mikey) > 0 {
		// §9.2.2.2.2 item 3: an I_MESSAGE must be authenticated before
		// the message is accepted; this client carries no KMS keying, so
		// it refuses rather than deliver unverified protected content.
		return Response{Code: 606, Reason: "Not Acceptable", Warning: WarnMikeyAuth}
	}
	sig, err := DecodeSDSSignalling(bodies.Signalling)
	if err != nil {
		return Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}
	}
	dp, err := DecodeDataPayload(bodies.Payload)
	if err != nil {
		return Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}
	}
	if info.Params.CallingUserID == nil || info.Params.CallingUserID.URI == "" {
		return Response{Code: 400, Reason: "Bad Request", Warning: "mcdata-calling-user-id missing (TS 24.282 §9.2.2.3.1)"}
	}
	m := &InboxMessage{From: info.Params.CallingUserID.URI, ConversationID: sig.ConversationID.String(), MessageID: sig.MessageID.String(), At: c.now().UTC().Format(time.RFC3339Nano)}
	if info.Params.CallingGroupID != nil {
		m.Group = info.Params.CallingGroupID.URI
	}
	if sig.InReplyTo != nil {
		m.InReplyTo = sig.InReplyTo.String()
	}
	if sig.DispositionRequest != nil {
		m.Disposition = sig.DispositionRequest.String()
	}
	if info.Params.AnyExt != nil {
		m.UsedPriority = info.Params.AnyExt.UsedPriority
	}
	for _, p := range dp.Payloads {
		m.ContentTypes = append(m.ContentTypes, p.ContentType.String())
		if p.ContentType == ContentText {
			m.Text += string(p.Data)
		}
	}
	c.mu.Lock()
	c.inbox = append(c.inbox, m)
	c.stats["received"]++
	c.mu.Unlock()
	c.cfg.Log("SDS from %s: %q", m.From, m.Text)
	// §12.2.1.1: a DELIVERY or DELIVERY AND READ request gets a DELIVERED
	// notification once the message is delivered to the user.
	if sig.DispositionRequest != nil && (*sig.DispositionRequest == DispositionDelivery || *sig.DispositionRequest == DispositionDeliveryAndRead) {
		go func() {
			if err := c.notify(m, NotifyDelivered); err != nil {
				c.cfg.Log("delivered notification for %s: %v", m.MessageID, err)
				return
			}
			c.mu.Lock()
			m.DeliveredSent = true
			c.mu.Unlock()
		}()
	}
	return Response{Code: 200, Reason: "OK"} // §9.2.2.2.2 items 4–5
}

// MarkRead sends a READ notification for a received message whose
// sender asked for one (§12.2.1.1).
func (c *Client) MarkRead(messageID string) error {
	c.mu.Lock()
	var m *InboxMessage
	for _, x := range c.inbox {
		if x.MessageID == messageID {
			m = x
		}
	}
	c.mu.Unlock()
	if m == nil {
		return fmt.Errorf("message %q not in inbox", messageID)
	}
	if m.Disposition != DispositionRead.String() && m.Disposition != DispositionDeliveryAndRead.String() {
		return fmt.Errorf("sender did not request a read report for %s (disposition %q)", messageID, m.Disposition)
	}
	if err := c.notify(m, NotifyRead); err != nil {
		return err
	}
	c.mu.Lock()
	m.ReadSent = true
	c.mu.Unlock()
	return nil
}

// notify builds and sends the SDS NOTIFICATION MESSAGE of §12.2.1.1:
// resource list naming the originating user (item 3), the group in
// mcdata-calling-group-id (item 5), the SDS NOTIFICATION in the
// signalling body (item 6).
func (c *Client) notify(m *InboxMessage, t DispositionNotification) error {
	conv, err := ParseID(m.ConversationID)
	if err != nil {
		return err
	}
	mid, err := ParseID(m.MessageID)
	if err != nil {
		return err
	}
	sig, err := (&SDSNotification{Type: t, DateTime: c.now(), ConversationID: conv, MessageID: mid}).Encode()
	if err != nil {
		return err
	}
	params := &Params{ClientID: &Content{String: c.cfg.ClientID}}
	if m.Group != "" {
		params.CallingGroupID = URIContent(m.Group)
	}
	b := Bodies{Signalling: sig}
	if b.Info, err = (&Info{Params: params}).Marshal(); err != nil {
		return err
	}
	if b.ResourceList, err = MarshalResourceList(m.From); err != nil {
		return err
	}
	og, err := c.messageRequest(b)
	if err != nil {
		return err
	}
	code, warning, err := c.out.Send(og)
	if err != nil {
		return err
	}
	c.count(fmt.Sprintf("notification_%s_%d", strings.ToLower(strings.ReplaceAll(t.String(), " ", "_")), code))
	if code >= 300 {
		return fmt.Errorf("notification refused: %d %s", code, warning)
	}
	return nil
}

func (c *Client) receiveNotification(bodies *Bodies) Response {
	n, err := DecodeSDSNotification(bodies.Signalling) // §12.2.1.2 item 1
	if err != nil {
		return Response{Code: 400, Reason: "Bad Request", Warning: err.Error()}
	}
	c.mu.Lock()
	for _, s := range c.sent {
		if s.MessageID == n.MessageID.String() {
			s.Notification = n.Type.String()
		}
	}
	c.stats["notifications_received"]++
	c.mu.Unlock()
	c.cfg.Log("SDS NOTIFICATION %s for %s", n.Type, n.MessageID)
	return Response{Code: 200, Reason: "OK"}
}

// ── views ───────────────────────────────────────────────────────────────

// Inbox returns copies of the terminated messages.
func (c *Client) Inbox() []InboxMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]InboxMessage, len(c.inbox))
	for i, m := range c.inbox {
		out[i] = *m
	}
	return out
}

// Sent returns copies of the originated messages.
func (c *Client) Sent() []SentMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]SentMessage, len(c.sent))
	for i, m := range c.sent {
		out[i] = *m
	}
	return out
}

// Snapshot is the operator view of the client.
func (c *Client) Snapshot() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := map[string]int{}
	for k, v := range c.stats {
		stats[k] = v
	}
	return map[string]any{"mcdata_id": c.cfg.MCDataID, "client_id": c.cfg.ClientID, "participating_psi": c.cfg.PSI, "contact": c.cfg.ContactURI,
		"registered": c.registered, "last_register": c.lastReg, "stats": stats, "inbox": len(c.inbox), "sent": len(c.sent)}
}
