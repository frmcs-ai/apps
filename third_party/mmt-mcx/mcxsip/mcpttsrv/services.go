// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// services.go — the optional MCPTT services of 3GPP TS 24.379 that the
// VAS terminates as the dispatcher position, claimed by the profile
// FRMCS-TS24379-R19-OPTIONAL-1 when deployed:
//
//   - private call without floor control (clause 11.1.2 citing 11.1.1):
//     the client's INVITE carries <session-type>private</session-type>
//     and the invited MCPTT ID in a resource list; the participating
//     function authorises the caller from its user profile (11.1.1.3.1.1
//     items 8–11: resource list, <allow-private-call>, commencement
//     mode authorisations, <PrivateCall> list) and the called dispatcher
//     position from its own profile (11.1.1.3.2 items 8–9:
//     participation, <IncomingPrivateCallList>); automatic commencement
//     answers 200 (6.2.3.1.1 / 6.3.3.2.3.2), manual commencement rings
//     (6.2.3.2.1) until the operator answers or declines; the session is
//     released by the server when the maximum private call duration
//     elapses (6.3.8.2 item 2, 6.3.3.1.5).
//   - ambient listening call, locally initiated (11.1.6): the client is
//     the listened-to user, the dispatcher listens; the 200 OK carries
//     the g.3gpp.mcptt.ambient-listening-call-release feature-capability
//     (Annex D.3); remotely initiated ambient listening needs a
//     server-originated INVITE toward the listened-to client, which this
//     plane's topology (clients originate, the server terminates) does not
//     provide — refused with warning 100 naming the reason.
//   - broadcast group call (4.12, 6.2.8.2): a prearranged group call
//     whose mcptt-info carries <broadcast-ind>true</broadcast-ind>; only
//     the originator transmits (TS 24.380 floor control: Floor Indicator
//     B bit, Permission to Request the Floor 0 in Floor Taken, requests
//     from others denied), and the session is released when the
//     originator's transmission completes (6.3.8.1, 4.12).
//
// Deployment is explicit: -" + cfg.Prefix + "-user-profiles names the authorisation
// document; without it the three services are refused 403 with the
// clause 4.4 warning text 100 naming "optional MCPTT services not
// deployed", never silently accepted.
//
// The user profile itself can come from either of two sources
// (mutually exclusive, chosen at deployment):
//
//   - -<prefix>-user-profiles: a local JSON stand-in, read once at
//     startup (profilesDoc below).
//   - -<prefix>-config-service: a real TS 24.484 configuration
//     management service (mmt-mcx/mcconfig) reachable over HTTP,
//     serving org.3gpp.mcptt.user-profile documents. The caller's
//     profile is fetched (and the dispatcher's, at startup) and
//     cached keyed by the document's entity tag (mcconfig's RFC 4825
//     §8 ETag), so an unchanged document costs no re-parse and a
//     changed one (a new ETag) is always picked up on the next call.
//     A configuration service that cannot be reached at startup is a
//     startup refusal naming the address — never a silent fall back
//     to "not deployed" or to the local JSON. mcconfig's
//     UserProfileDocument does not model every ruleset action the
//     local JSON stand-in carries — specifically the called-side
//     <allow-private-call-participation> / <IncomingPrivateCallList>
//     of 11.1.1.3.2 items 8–9, and the commencement-mode /
//     <PrivateCall>-list items of 11.1.1.3.1.1 items 8–11.b.vii (see
//     mcconfig/doc.go's list of what it does and does not model).
//     Until mcconfig grows those fields, a configuration-service
//     deployment does not enforce the called-side participation gate
//     (profileSource.ParticipationModelled reports this so authorise()
//     can skip it explicitly rather than fail it on an always-absent
//     value) — a documented, logged scope limitation visible on
//     /status, not a silent default.
package mcpttsrv

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcconfig"
	"github.com/makemytechnology/mmt-mcx/mcptt"
	sipstack "github.com/mmt/mmt-studio-core/libs/sip"
)

const ts24379OptionalProfile = "FRMCS-TS24379-R19-OPTIONAL-1"

// userProfile is the subset of the MCPTT user profile document
// (TS 24.484 clause 8.3.2.7 <ruleset>, <PrivateCall>,
// <IncomingPrivateCallList>) the optional services decide on. Every
// authorisation is explicit; an absent element is "false" as the
// procedures prescribe.
type userProfile struct {
	AllowPrivateCall              bool     `json:"allow_private_call"`                                // <allow-private-call>
	AllowAutomaticCommencement    bool     `json:"allow_automatic_commencement"`                      // <allow-automatic-commencement>
	AllowManualCommencement       bool     `json:"allow_manual_commencement"`                         // <allow-manual-commencement>
	PrivateCallList               []string `json:"private_call_list"`                                 // <PrivateCall> entries the user may call
	AllowPrivateCallToAnyUser     bool     `json:"allow_private_call_to_any_user"`                    // <allow-private-call-to-any-user>
	AllowPrivateCallParticipation bool     `json:"allow_private_call_participation"`                  // <allow-private-call-participation> (called side)
	IncomingPrivateCallList       []string `json:"incoming_private_call_list"`                        // <IncomingPrivateCallList> (called side)
	AllowLocalAmbient             bool     `json:"allow_request_locally_initiated_ambient_listening"` // <allow-request-locally-initiated-ambient-listening>
	AllowRemoteAmbient            bool     `json:"allow_request_remote_initiated_ambient_listening"`  // <allow-request-remote-initiated-ambient-listening>
}

type profilesDoc struct {
	Users map[string]userProfile `json:"users"`
}

// errProfileUnknown is returned by profileSource.Get for a user the
// source has no profile for (11.1.1.3.1.1 item 4 / 11.1.6.3.1.1 item
// 3: authorise() turns this into the 404 warning 141 refusal). Any
// other error a profileSource.Get returns means the source itself
// could not be consulted (a configuration-service HTTP failure, a
// malformed document) — distinct from "unknown user", so authorise()
// refuses those with a different, explicit reason rather than the
// misleading "user unknown".
var errProfileUnknown = errors.New("mcptt services: no user profile for this user")

// profileSource resolves the user-profile authorisations the optional
// services decide on (userProfile), from either deployment's chosen
// source. See the package doc comment above for the two sources and
// the note on what a configuration-service source cannot express.
type profileSource interface {
	// Get returns the profile of xui, errProfileUnknown when the
	// source has none, or another error when the source itself could
	// not be consulted.
	Get(xui string) (userProfile, error)
	// Count is the number of profiles the source holds (local JSON)
	// or has fetched and cached so far (configuration service, a
	// best-effort number for /status only).
	Count() int
	// Kind names the source for /status: "local-json" or
	// "config-service".
	Kind() string
	// ParticipationModelled reports whether this source can express
	// the called-side <allow-private-call-participation> /
	// <IncomingPrivateCallList> authorisations of TS 24.379
	// §11.1.1.3.2 items 8–9. False only for the configuration-service
	// source, whose mcconfig.UserProfileDocument does not model them
	// (see the package doc comment); authorise() then does not gate
	// the called side on them, rather than refuse every call on an
	// always-false field.
	ParticipationModelled() bool
}

// localJSONProfiles is the profileSource of the -<prefix>-user-profiles
// local JSON stand-in: a fixed map read once at startup.
type localJSONProfiles struct {
	m map[string]userProfile
}

func (l *localJSONProfiles) Get(xui string) (userProfile, error) {
	p, ok := l.m[xui]
	if !ok {
		return userProfile{}, errProfileUnknown
	}
	return p, nil
}
func (l *localJSONProfiles) Count() int                  { return len(l.m) }
func (l *localJSONProfiles) Kind() string                { return "local-json" }
func (l *localJSONProfiles) ParticipationModelled() bool { return true }

// configServiceProfiles is the profileSource backed by a TS 24.484
// configuration service (mmt-mcx/mcconfig): user profile documents
// fetched over HTTP by mcconfig.UserProfileSelector and cached keyed
// by the document's entity tag.
type configServiceProfiles struct {
	base   string
	client *http.Client

	mu    sync.Mutex
	cache map[string]*cachedProfile
	count int
}

type cachedProfile struct {
	etag string
	prof userProfile
}

// newConfigServiceProfiles builds the source and refuses at startup
// (naming the address, per the house rule) when the service cannot be
// reached or the dispatcher position — the one profile every
// deployment of the optional services needs for the called side —
// has no document on it.
func newConfigServiceProfiles(base, dispatcher string, logger *log.Logger) (*configServiceProfiles, error) {
	c := &configServiceProfiles{base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 5 * time.Second}, cache: map[string]*cachedProfile{}}
	probe, err := http.NewRequest(http.MethodGet, c.base+"/", nil)
	if err != nil {
		return nil, fmt.Errorf("mcptt services: configuration service address %q is invalid: %w", base, err)
	}
	resp, err := c.client.Do(probe)
	if err != nil {
		return nil, fmt.Errorf("mcptt services: configuration service unreachable at %s: %w", base, err)
	}
	_ = resp.Body.Close()
	if _, err := c.Get(dispatcher); err != nil {
		return nil, fmt.Errorf("mcptt services: the dispatcher position %s has no user profile document on the configuration service at %s (its called-side authorisations are needed, 11.1.1.3.2): %w", dispatcher, base, err)
	}
	logger.Printf("mcptt optional services deployed via configuration service %s (%s): dispatcher %s provisioned", base, ts24379OptionalProfile, dispatcher)
	return c, nil
}

// Get fetches xui's user profile document (mcconfig.UserProfileSelector),
// reusing the cached, already-parsed profile when the document's
// entity tag has not changed since the last fetch (mcconfig's RFC
// 4825 §8 ETag) so an unchanged document costs no re-parse, and always
// picking up a changed one on the next call.
func (c *configServiceProfiles) Get(xui string) (userProfile, error) {
	url := c.base + "/" + mcconfig.UserProfileSelector(xui)
	resp, err := c.client.Get(url)
	if err != nil {
		return userProfile{}, fmt.Errorf("configuration service unreachable at %s: %w", c.base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return userProfile{}, errProfileUnknown
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return userProfile{}, fmt.Errorf("configuration service GET %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		return userProfile{}, fmt.Errorf("configuration service GET %s: unexpected status %d: %s", url, resp.StatusCode, string(body))
	}
	etag := resp.Header.Get("ETag")
	c.mu.Lock()
	if cached, ok := c.cache[xui]; ok && etag != "" && cached.etag == etag {
		p := cached.prof
		c.mu.Unlock()
		return p, nil
	}
	c.mu.Unlock()
	doc, err := mcconfig.ParseUserProfileDocument(body)
	if err != nil {
		return userProfile{}, fmt.Errorf("configuration service returned an invalid user profile document for %s: %w", xui, err)
	}
	p := userProfile{
		AllowPrivateCall:          doc.AllowPrivateCall,
		AllowPrivateCallToAnyUser: doc.AllowPrivateCallToAnyUser,
		AllowLocalAmbient:         doc.AllowAmbientListeningLocal,
		AllowRemoteAmbient:        doc.AllowAmbientListeningRemote,
		// AllowAutomaticCommencement, AllowManualCommencement,
		// PrivateCallList, AllowPrivateCallParticipation and
		// IncomingPrivateCallList are not modelled by
		// mcconfig.UserProfileDocument (see the package doc comment)
		// and stay at their zero value; ParticipationModelled tells
		// authorise() not to gate the called side on the ones that
		// would otherwise always refuse.
	}
	c.mu.Lock()
	if _, existed := c.cache[xui]; !existed {
		c.count++
	}
	c.cache[xui] = &cachedProfile{etag: etag, prof: p}
	c.mu.Unlock()
	return p, nil
}

func (c *configServiceProfiles) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count
}
func (c *configServiceProfiles) Kind() string                { return "config-service" }
func (c *configServiceProfiles) ParticipationModelled() bool { return false }

// callKind is the optional service a call belongs to.
type callKind string

const (
	kindLegacy    callKind = ""                  // no mcptt-info: the FRMCS voice session of the selected profile
	kindGroup     callKind = "prearranged"       // prearranged group call (selected profile, target from mcptt-request-uri)
	kindPrivate   callKind = "private"           // 11.1.2
	kindAmbient   callKind = "ambient-listening" // 11.1.6, local-init
	kindBroadcast callKind = "broadcast"         // 4.12 / 6.2.8.2
)

// callRequest is what classification extracted from an INVITE.
type callRequest struct {
	Kind         callKind
	Info         *mcptt.Info
	Target       string // group ID (group / broadcast) or the invited MCPTT ID (private / ambient)
	Invited      []string
	AnswerMode   string // Answer-Mode value ("" when absent)
	PrivAnswer   string // Priv-Answer-Mode value ("" when absent)
	SDPType      string // "application/sdp" when an offer is present
	SDP          string // the SDP offer text (from the multipart when needed)
	HasInfo      bool
	HasResources bool
}

// svcRefusal is a refusal the SIP layer turns into a response with a
// Warning header (clause 4.4).
type svcRefusal struct {
	Code    int
	Reason  string
	Warning string
}

func refuse(code int, reason, warning string) *svcRefusal {
	return &svcRefusal{Code: code, Reason: reason, Warning: warning}
}

// svcCall is one optional-service call the server terminates.
type svcCall struct {
	CallID      string    `json:"call_id"`
	Kind        callKind  `json:"kind"`
	Caller      string    `json:"caller"`
	Callee      string    `json:"callee"`
	AnswerMode  string    `json:"answer_mode,omitempty"`
	AmbientType string    `json:"ambient_type,omitempty"`
	State       string    `json:"state"` // ringing | established | released
	StartedAt   time.Time `json:"started_at"`
	ExpiresAt   time.Time `json:"expires_at,omitempty"`
	ReleasedBy  string    `json:"released_by,omitempty"`
	localTag    string
	remoteTag   string
	remoteURI   string
	remote      *net.UDPAddr
	answerSDP   string
	extra       map[string]string
	cseq        int
	// legs are the further participants of a broadcast group call
	// (the originator is the record itself); all are released together
	// when the originator's transmission completes (6.3.8.1 item 2).
	legs []*svcLeg
}

// svcLeg is one participant's dialog of a call the server may release.
type svcLeg struct {
	participant string
	localTag    string
	remoteTag   string
	remoteURI   string
	remote      *net.UDPAddr
	cseq        int
}

// mcpttServices is the runtime state of the optional services.
type mcpttServices struct {
	log        *log.Logger
	profiles   profileSource
	dispatcher string
	expires    int
	maxCall    time.Duration
	mu         sync.Mutex
	calls      map[string]*svcCall
	stats      map[string]int
	// onReleased runs after the server released a call with a BYE, so
	// the server tears the call down (keys, floor, QoS) as on a client BYE.
	onReleased func(callID string)
}

// OnReleased registers the tear-down hook run after a server release.
func (s *mcpttServices) OnReleased(fn func(callID string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onReleased = fn
	s.mu.Unlock()
}

// mcpttSvc is nil when the services are not deployed.
var mcpttSvc *mcpttServices

func newMCPTTServices(logger *log.Logger) (*mcpttServices, error) {
	useJSON := cfg.Services.ProfilesFile != ""
	useConfigSvc := cfg.Services.ConfigServiceAddr != ""
	if !useJSON && !useConfigSvc {
		logger.Printf("mcptt optional services NOT deployed (-" + cfg.Prefix + "-user-profiles and -" + cfg.Prefix + "-config-service both empty): private, ambient-listening and broadcast group calls are refused 403 with warning 100")
		return nil, nil
	}
	if useJSON && useConfigSvc {
		return nil, fmt.Errorf("mcptt services: -%s-user-profiles and -%s-config-service are mutually exclusive — choose one user-profile source", cfg.Prefix, cfg.Prefix)
	}
	if cfg.Services.SessionExpires <= 0 || cfg.Services.MaxPrivateCall <= 0 {
		return nil, errors.New("mcptt services: -" + cfg.Prefix + "-session-expires and -" + cfg.Prefix + "-max-private-call-duration are required with -" + cfg.Prefix + "-user-profiles or -" + cfg.Prefix + "-config-service")
	}
	if cfg.E2E.MCID == "" {
		return nil, errors.New("mcptt services: -" + cfg.Prefix + "-mc-id names the dispatcher position that terminates private and ambient listening calls; it is required with -" + cfg.Prefix + "-user-profiles or -" + cfg.Prefix + "-config-service")
	}

	var profiles profileSource
	if useConfigSvc {
		cp, err := newConfigServiceProfiles(cfg.Services.ConfigServiceAddr, cfg.E2E.MCID, logger)
		if err != nil {
			// House rule: a configuration service that is configured but
			// unreachable is a startup refusal naming the address, never a
			// silent fall back to "not deployed" or to the local JSON.
			return nil, err
		}
		profiles = cp
	} else {
		b, err := os.ReadFile(cfg.Services.ProfilesFile)
		if err != nil {
			return nil, fmt.Errorf("mcptt services: %w", err)
		}
		var doc profilesDoc
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, fmt.Errorf("mcptt services: %s: %w", cfg.Services.ProfilesFile, err)
		}
		if len(doc.Users) == 0 {
			return nil, fmt.Errorf("mcptt services: %s holds no users", cfg.Services.ProfilesFile)
		}
		if _, ok := doc.Users[cfg.E2E.MCID]; !ok {
			return nil, fmt.Errorf("mcptt services: the dispatcher position %s has no user profile in %s (its called-side authorisations are needed, 11.1.1.3.2)", cfg.E2E.MCID, cfg.Services.ProfilesFile)
		}
		lp := &localJSONProfiles{m: doc.Users}
		logger.Printf("mcptt optional services deployed (%s): %d user profiles (local JSON), dispatcher %s, session-expires %ds, max private call %s", ts24379OptionalProfile, lp.Count(), cfg.E2E.MCID, cfg.Services.SessionExpires, cfg.Services.MaxPrivateCall)
		profiles = lp
	}
	s := &mcpttServices{log: logger, profiles: profiles, dispatcher: cfg.E2E.MCID, expires: cfg.Services.SessionExpires, maxCall: cfg.Services.MaxPrivateCall, calls: map[string]*svcCall{}, stats: map[string]int{}}
	return s, nil
}

// classifyMCPTTCall reads the INVITE bodies and headers and names the
// call (Annex F.1 <session-type>, <broadcast-ind>; RFC 4826 resource
// list; RFC 5373 answer modes). It never decides authorisation.
func classifyMCPTTCall(req *sipstack.SipRequest) (*callRequest, *svcRefusal) {
	cr := &callRequest{AnswerMode: strings.TrimSpace(req.GetHeader("Answer-Mode")), PrivAnswer: strings.TrimSpace(req.GetHeader("Priv-Answer-Mode"))}
	parts, err := mcptt.SplitBodies(req.GetHeader("Content-Type"), []byte(req.Body))
	if err != nil {
		return nil, refuse(400, "Bad Request", "INVITE body: "+err.Error())
	}
	if sdp, ok := mcptt.FindPart(parts, mcptt.MIMESDP); ok {
		cr.SDPType, cr.SDP = mcptt.MIMESDP, string(sdp)
	}
	if rl, ok := mcptt.FindPart(parts, mcptt.MIMEResourceLists); ok {
		uris, err := mcptt.ParseResourceList(rl)
		if err != nil {
			return nil, refuse(400, "Bad Request", err.Error())
		}
		cr.Invited, cr.HasResources = uris, true
	}
	raw, ok := mcptt.FindPart(parts, mcptt.MIMEInfo)
	if !ok {
		cr.Kind = kindLegacy
		cr.Target = extractURI(req.GetHeader("To"))
		return cr, nil
	}
	info, err := mcptt.Parse(raw)
	if err != nil {
		return nil, refuse(400, "Bad Request", err.Error())
	}
	cr.Info, cr.HasInfo = info, true
	switch info.SessionType {
	case "", mcptt.SessionPrearranged:
		cr.Target = info.RequestURI
		if cr.Target == "" {
			cr.Target = extractURI(req.GetHeader("To"))
		}
		if info.Broadcast() {
			cr.Kind = kindBroadcast
		} else {
			cr.Kind = kindGroup
		}
	case mcptt.SessionPrivate:
		cr.Kind = kindPrivate
	case mcptt.SessionAmbientListening:
		cr.Kind = kindAmbient
	default:
		return nil, refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn100FunctionNotAllowed, "session-type "+info.SessionType+" is not claimed by "+ts24379Profile+" or "+ts24379OptionalProfile))
	}
	if cr.Kind == kindPrivate || cr.Kind == kindAmbient {
		if len(cr.Invited) == 1 {
			cr.Target = cr.Invited[0]
		}
	}
	return cr, nil
}

// isServiceInvite reports whether an INVITE carries an mcptt-info body
// with a <session-type> (Annex F.1), i.e. names an MCPTT call rather
// than a clause 8 pre-established session.
func isServiceInvite(req *sipstack.SipRequest) bool {
	parts, err := mcptt.SplitBodies(req.GetHeader("Content-Type"), []byte(req.Body))
	if err != nil {
		return false
	}
	raw, ok := mcptt.FindPart(parts, mcptt.MIMEInfo)
	if !ok {
		return false
	}
	info, err := mcptt.Parse(raw)
	return err == nil && info.SessionType != ""
}

// optional reports whether the call needs the optional services.
func (cr *callRequest) optional() bool {
	return cr.Kind == kindPrivate || cr.Kind == kindAmbient || cr.Kind == kindBroadcast
}

// authorise runs the participating / controlling function checks of
// 11.1.1.3.1.1 (private), 11.1.6.3.1.1 (ambient listening) and the
// called side of 11.1.1.3.2 for a call terminated by the dispatcher
// position. caller is the resolved MC service ID of the From.
func (s *mcpttServices) authorise(cr *callRequest, caller string) *svcRefusal {
	if s == nil {
		return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn100FunctionNotAllowed, "optional MCPTT services not deployed on this server (no -"+cfg.Prefix+"-user-profiles or -"+cfg.Prefix+"-config-service)"))
	}
	prof, err := s.profiles.Get(caller)
	if err != nil {
		if err == errProfileUnknown {
			// 11.1.1.3.1.1 item 4 / 11.1.6.3.1.1 item 3: no binding for the calling user.
			return refuse(404, "Not Found", mcptt.WarningText(mcptt.Warn141UserUnknown, ""))
		}
		// The source itself could not be consulted (e.g. the configuration
		// service is down at call time): a refusal, never a silent
		// "unauthorised" or "authorised" guess.
		return refuse(500, "Server Internal Error", mcptt.WarningText(mcptt.Warn100FunctionNotAllowed, "user profile source error: "+err.Error()))
	}
	switch cr.Kind {
	case kindBroadcast:
		// 4.12: any member may initiate a broadcast group call on a group
		// it is part of; membership is the affiliation gate of the caller.
		return nil
	case kindPrivate, kindAmbient:
	default:
		return nil
	}
	// 11.1.1.3.1.1 items 8–9 / 11.1.6.3.1.1 item 6: exactly one invited user.
	if !cr.HasResources || len(cr.Invited) != 1 {
		return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn145CalledPartyUndetermined, ""))
	}
	callee := cr.Invited[0]
	if cr.Kind == kindAmbient {
		switch cr.Info.AmbientListeningType {
		case mcptt.AmbientLocalInit:
			if !prof.AllowLocalAmbient {
				return refuse(403, "Forbidden", mcptt.WarnAmbientNotAuthorised)
			}
		case mcptt.AmbientRemoteInit:
			if !prof.AllowRemoteAmbient {
				return refuse(403, "Forbidden", mcptt.WarnAmbientNotAuthorised)
			}
			return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn100FunctionNotAllowed, "remotely initiated ambient listening needs a server-originated INVITE toward the listened-to client, which this plane does not provide (11.1.6.4.1)"))
		default:
			return refuse(400, "Bad Request", "ambient listening call without a valid <ambient-listening-type> (11.1.6.2.1.1 item 8)")
		}
	}
	// 11.1.1.3.1.1 item 10 (also applies to ambient listening, 11.1.6.3.1.1 item 7).
	if !prof.AllowPrivateCall {
		return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn110NotAuthorisedPrivateCalls, ""))
	}
	if cr.Kind == kindPrivate {
		// item 11 a/b: commencement mode authorisations.
		switch cr.AnswerMode {
		case mcptt.AnswerModeAuto:
			if !prof.AllowAutomaticCommencement {
				return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn125NoAutomaticCommencement, ""))
			}
		case mcptt.AnswerModeManual:
			if !prof.AllowManualCommencement {
				return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn126NoManualCommencement, ""))
			}
		case "":
		default:
			return refuse(400, "Bad Request", "Answer-Mode must be Auto or Manual (RFC 5373)")
		}
		// item 11 e: the <PrivateCall> list unless any user may be called.
		if len(prof.PrivateCallList) > 0 && !member(prof.PrivateCallList, callee) && !prof.AllowPrivateCallToAnyUser {
			return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn144NotAuthorisedThisUser, ""))
		}
	}
	// The invited user must be the dispatcher position this server terminates
	// calls for; no other terminating participating function is reachable
	// on this plane (11.1.1.3.1.1 item 6/7).
	if callee != s.dispatcher {
		return refuse(404, "Not Found", mcptt.WarningText(mcptt.Warn142NoControllingFunction, ""))
	}
	// Called side, 11.1.1.3.2 items 8–9, from the dispatcher's profile.
	called, err := s.profiles.Get(s.dispatcher)
	if err != nil {
		return refuse(500, "Server Internal Error", mcptt.WarningText(mcptt.Warn100FunctionNotAllowed, "dispatcher profile source error: "+err.Error()))
	}
	if s.profiles.ParticipationModelled() {
		if !called.AllowPrivateCallParticipation {
			return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn127NotAuthorisedToBeCalled, ""))
		}
		if len(called.IncomingPrivateCallList) > 0 && !member(called.IncomingPrivateCallList, caller) {
			return refuse(403, "Forbidden", mcptt.WarningText(mcptt.Warn159NotAuthorisedByOriginator, ""))
		}
	}
	return nil
}

func member(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// accept records the call and answers it: 200 OK for automatic
// commencement and ambient listening, 180 Ringing for manual
// commencement until the operator answers (/mcptt/answer) or declines
// (/mcptt/decline). answerSDP is the SDP answer for the 200.
func (s *mcpttServices) accept(rt callResponder, req *sipstack.SipRequest, addr *net.UDPAddr, cr *callRequest, caller, answerSDP string) {
	callID := req.GetHeader("Call-ID")
	c := &svcCall{CallID: callID, Kind: cr.Kind, Caller: caller, Callee: s.dispatcher, AnswerMode: cr.AnswerMode, StartedAt: time.Now().UTC(),
		localTag: safeToken("srv" + callID + strconv.FormatInt(time.Now().UnixNano(), 36)), remoteTag: headerParam(req.GetHeader("From"), "tag"),
		remoteURI: firstContactURI(req), remote: addr, answerSDP: answerSDP}
	if cr.Info != nil {
		c.AmbientType = cr.Info.AmbientListeningType
	}
	if c.remoteURI == "" {
		c.remoteURI = extractURI(req.GetHeader("From"))
	}
	c.extra = map[string]string{
		"Require":             "timer",
		"Session-Expires":     strconv.Itoa(s.expires) + ";refresher=uac",
		"P-Asserted-Identity": "<" + cfg.ServiceURI + ">",
		"Contact":             "<" + cfg.ServiceURI + ";session=" + safeToken(callID) + ">;" + mcptt.FeatureTagMCPTT + ";" + mcptt.FeatureTagICSIRef + ";isfocus",
		"Supported":           "tdialog,norefersub,explicitsub,nosub",
	}
	if cr.Kind == kindAmbient {
		c.extra["Feature-Caps"] = mcptt.FeatureCapAmbientRelease // Annex D.3; 11.1.6.4.2 item 3
	}
	s.mu.Lock()
	s.calls[callID] = c
	s.stats["accepted_"+string(cr.Kind)]++
	s.mu.Unlock()
	if cr.Kind == kindPrivate && cr.AnswerMode == mcptt.AnswerModeManual {
		// 6.2.3.2.1 items 1–4: 180 Ringing with timer + the feature tags.
		c.State = "ringing"
		rt.respondCall(req, addr, 180, "Ringing", "", map[string]string{"Require": "timer", "Contact": c.extra["Contact"], "P-Asserted-Identity": c.extra["P-Asserted-Identity"]}, c.localTag)
		s.log.Printf("mcptt services: %s call %s from %s ringing (manual commencement, awaiting the operator)", cr.Kind, callID, caller)
		return
	}
	s.established(rt, req, addr, c)
}

func (s *mcpttServices) established(rt callResponder, req *sipstack.SipRequest, addr *net.UDPAddr, c *svcCall) {
	c.State = "established"
	c.ExpiresAt = time.Now().UTC().Add(s.maxCall)
	rt.respondCall(req, addr, 200, "OK", c.answerSDP, c.extra, c.localTag)
	s.log.Printf("mcptt services: %s call %s from %s established (releases after %s)", c.Kind, c.CallID, c.Caller, s.maxCall)
}

// pendingRequest keeps the INVITE a ringing call waits on.
var pendingInvites = struct {
	mu sync.Mutex
	m  map[string]pendingInvite
}{m: map[string]pendingInvite{}}

type pendingInvite struct {
	req  *sipstack.SipRequest
	addr *net.UDPAddr
}

// Answer completes a ringing manual-commencement call (the operator
// accepted): 200 OK per 6.2.3.1.1 / 6.3.3.2.3.2.
func (s *mcpttServices) Answer(rt callResponder, callID string) error {
	s.mu.Lock()
	c := s.calls[callID]
	s.mu.Unlock()
	if c == nil || c.State != "ringing" {
		return fmt.Errorf("call %s is not ringing", callID)
	}
	pendingInvites.mu.Lock()
	p, ok := pendingInvites.m[callID]
	delete(pendingInvites.m, callID)
	pendingInvites.mu.Unlock()
	if !ok {
		return fmt.Errorf("call %s has no pending INVITE", callID)
	}
	s.established(rt, p.req, p.addr, c)
	s.mu.Lock()
	s.stats["answered"]++
	s.mu.Unlock()
	return nil
}

// Decline refuses a ringing call (6.2.3.2.1 item 1): 480 with the
// "110 user declined the call invitation" warning.
func (s *mcpttServices) Decline(rt callResponder, callID string) error {
	s.mu.Lock()
	c := s.calls[callID]
	s.mu.Unlock()
	if c == nil || c.State != "ringing" {
		return fmt.Errorf("call %s is not ringing", callID)
	}
	pendingInvites.mu.Lock()
	p, ok := pendingInvites.m[callID]
	delete(pendingInvites.m, callID)
	pendingInvites.mu.Unlock()
	if !ok {
		return fmt.Errorf("call %s has no pending INVITE", callID)
	}
	rt.respondCall(p.req, p.addr, 480, "Temporarily Unavailable", "", map[string]string{"Warning": "399 " + cfg.WarnAgent + " " + strconv.Quote(mcptt.WarnDeclined)}, c.localTag)
	s.release(callID, "operator declined")
	s.mu.Lock()
	s.stats["declined"]++
	s.mu.Unlock()
	return nil
}

// Released records a client-initiated release (BYE received).
func (s *mcpttServices) Released(callID string) {
	if s == nil {
		return
	}
	s.release(callID, "client BYE")
}

func (s *mcpttServices) release(callID, by string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.calls[callID]; c != nil && c.State != "released" {
		c.State, c.ReleasedBy = "released", by
		s.stats["released"]++
	}
}

// ReleaseByServer sends the in-dialog SIP BYE of 6.3.3.1.5 to the
// client of the call and records the release. Used on private call
// timer expiry (6.3.8.2 item 2) and when a broadcast group call's
// transmission completes (6.3.8.1, 4.12).
func (s *mcpttServices) ReleaseByServer(rt callResponder, callID, reason string) {
	s.mu.Lock()
	c := s.calls[callID]
	if c == nil || c.State != "established" {
		s.mu.Unlock()
		return
	}
	// Released under the lock before any BYE leaves: a concurrent
	// release (timer tick, floor completion, operator) sends nothing.
	c.State, c.ReleasedBy = "released", reason
	s.stats["released"]++
	c.cseq++
	legs := []*svcLeg{{participant: c.Caller, localTag: c.localTag, remoteTag: c.remoteTag, remoteURI: c.remoteURI, remote: c.remote, cseq: c.cseq}}
	for _, l := range c.legs {
		l.cseq++
		legs = append(legs, l)
	}
	s.stats["server_bye"] += len(legs)
	s.mu.Unlock()
	for i, l := range legs {
		req := &sipstack.SipRequest{SipMessage: sipstack.SipMessage{Headers: map[string][]string{}}, Method: "BYE", RequestURI: l.remoteURI}
		req.SetHeader("Via", fmt.Sprintf("SIP/2.0/UDP %s:%d;branch=z9hG4bKbye%s%d%d", cfg.LocalIP, cfg.SIPPort, safeToken(callID), i, l.cseq))
		req.SetHeader("Max-Forwards", "70")
		req.SetHeader("From", "<"+cfg.ServiceURI+">;tag="+l.localTag)
		to := "<" + l.participant + ">"
		if l.remoteTag != "" {
			to += ";tag=" + l.remoteTag
		}
		req.SetHeader("To", to)
		req.SetHeader("Call-ID", callID)
		req.SetHeader("CSeq", strconv.Itoa(l.cseq)+" BYE")
		req.SetHeader("P-Asserted-Identity", "<"+cfg.ServiceURI+">")
		req.SetHeader("Content-Length", "0")
		rt.sendRequest(req, l.remote)
	}
	s.log.Printf("mcptt services: %s call %s released by the server: %s (BYE sent on %d leg(s), 6.3.3.1.5)", c.Kind, callID, reason, len(legs))
	s.mu.Lock()
	fn := s.onReleased
	s.mu.Unlock()
	if fn != nil {
		fn(callID)
	}
}

// Tick releases established private / ambient calls past their
// maximum duration (6.3.8.2 item 2).
func (s *mcpttServices) Tick(rt callResponder, now time.Time) {
	if s == nil {
		return
	}
	var due []string
	s.mu.Lock()
	for id, c := range s.calls {
		if c.State == "established" && (c.Kind == kindPrivate || c.Kind == kindAmbient) && now.After(c.ExpiresAt) {
			due = append(due, id)
		}
	}
	s.mu.Unlock()
	for _, id := range due {
		s.ReleaseByServer(rt, id, "maximum private call duration reached (6.3.8.2 item 2)")
	}
}

// Register records a broadcast group call so the server can release it
// when the originator's transmission completes.
func (s *mcpttServices) RegisterGroupCall(req *sipstack.SipRequest, addr *net.UDPAddr, cr *callRequest, caller, localTag string) {
	if s == nil {
		return
	}
	callID := req.GetHeader("Call-ID")
	remoteURI := firstContactURI(req)
	if remoteURI == "" {
		remoteURI = extractURI(req.GetHeader("From"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.calls[callID]; c != nil && c.State == "established" {
		// A further participant joining the broadcast group call (4.12):
		// released together with the originator's transmission (6.3.8.1).
		c.legs = append(c.legs, &svcLeg{participant: caller, localTag: localTag, remoteTag: headerParam(req.GetHeader("From"), "tag"), remoteURI: remoteURI, remote: addr})
		s.stats["broadcast_participants"]++
		return
	}
	c := &svcCall{CallID: callID, Kind: cr.Kind, Caller: caller, Callee: cr.Target, State: "established", StartedAt: time.Now().UTC(),
		localTag: localTag, remoteTag: headerParam(req.GetHeader("From"), "tag"), remoteURI: remoteURI, remote: addr}
	s.calls[callID] = c
	s.stats["accepted_"+string(cr.Kind)]++
}

// Handler serves the operator endpoints: POST /mcptt/answer and
// /mcptt/decline {call_id}.
func (s *mcpttServices) Handler(rt callResponder) http.Handler {
	act := func(fn func(string) error) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				http.Error(w, "POST only", http.StatusMethodNotAllowed)
				return
			}
			var in struct {
				CallID string `json:"call_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.CallID == "" {
				http.Error(w, "call_id required", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if err := fn(in.CallID); err != nil {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		})
	}
	mux := http.NewServeMux()
	mux.Handle("/mcptt/answer", act(func(id string) error { return s.Answer(rt, id) }))
	mux.Handle("/mcptt/decline", act(func(id string) error { return s.Decline(rt, id) }))
	mux.Handle("/mcptt/release", act(func(id string) error {
		s.ReleaseByServer(rt, id, "operator release")
		return nil
	}))
	return mux
}

// Claims is the profile declaration of the optional services: what
// this build implements, with clause references, and whether the
// deployment has them switched on.
func svcClaims() map[string]any {
	deployed := mcpttSvc != nil
	return map[string]any{
		"profileId": ts24379OptionalProfile,
		"deployed":  deployed,
		"services": map[string]any{
			"private-call": map[string]any{
				"claimed": true, "deployed": deployed,
				"clauses":     "TS 24.379 11.1.2 (without floor control, citing 11.1.1): 11.1.1.2.1.1 client INVITE (session-type private, resource list, Answer-Mode, feature tags), 11.1.1.3.1.1 / 11.1.1.3.2 participating authorisation from the user profile (TS 24.484 ruleset), 6.2.3.1.1 automatic and 6.2.3.2.1 manual commencement, 6.3.3.2.3.2 200 OK, 6.3.8.2 maximum duration release (6.3.3.1.5 BYE), 11.1.3 client release",
				"not-claimed": "private call with floor control (11.1.1 media-floor control entity), first-to-answer, call-back, transfer, forwarding, remotely initiated private call",
			},
			"ambient-listening": map[string]any{
				"claimed": true, "deployed": deployed,
				"clauses":     "TS 24.379 11.1.6 locally initiated (the client is listened to by the dispatcher position): 11.1.6.2.1.1 client INVITE (session-type ambient-listening, ambient-listening-type local-init, Priv-Answer-Mode Auto), 11.1.6.3.1.1 authorisation, 11.1.6.4.2 200 OK with the Annex D.3 g.3gpp.mcptt.ambient-listening-call-release feature-capability, 11.1.6.2.1.3 client release by BYE, 11.1.6.4.3 server release",
				"not-claimed": "remotely initiated ambient listening (needs a server-originated INVITE toward the listened-to client, 11.1.6.4.1: not provided by this plane's topology)",
			},
			"broadcast-group-call": map[string]any{
				"claimed": true, "deployed": deployed,
				"clauses":     "TS 24.379 4.12, 6.2.8.2 (<broadcast-ind> true in a prearranged group call), 6.3.8.1 item 2 release when the originator's transmission completes; TS 24.380 Floor Indicator B, Permission to Request the Floor 0 in Floor Taken, floor requests from other participants denied",
				"not-claimed": "user-broadcast / group-broadcast hierarchies (4.12 NOTE 1/2)",
			},
		},
	}
}

// Snapshot is the /status view.
func (s *mcpttServices) Snapshot() map[string]any {
	out := svcClaims()
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	calls := make([]*svcCall, 0, len(s.calls))
	for _, c := range s.calls {
		calls = append(calls, c)
	}
	sort.Slice(calls, func(i, j int) bool { return calls[i].StartedAt.Before(calls[j].StartedAt) })
	out["calls"] = calls
	out["dispatcher"] = s.dispatcher
	out["session_expires"] = s.expires
	out["max_private_call"] = s.maxCall.String()
	out["users"] = s.profiles.Count()
	// House rule: which user-profile source is in use must be visible on
	// /status — never left implicit.
	out["profile_source"] = s.profiles.Kind()
	if cs, ok := s.profiles.(*configServiceProfiles); ok {
		out["config_service"] = map[string]any{"addr": cs.base, "cached_profiles": cs.Count(), "participation_modelled": cs.ParticipationModelled()}
	}
	for k, v := range s.stats {
		out[k] = v
	}
	return out
}

// callResponder is the SIP surface the services need from the server.
type callResponder interface {
	respondCall(req *sipstack.SipRequest, addr *net.UDPAddr, code int, reason, sdp string, extra map[string]string, toTag string)
	sendRequest(req *sipstack.SipRequest, addr *net.UDPAddr)
}

func headerParam(header, name string) string {
	for _, part := range strings.Split(header, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) == 2 && strings.EqualFold(kv[0], name) {
			return strings.Trim(kv[1], `"`)
		}
	}
	return ""
}

func firstContactURI(req *sipstack.SipRequest) string {
	c := req.GetHeader("Contact")
	if c == "" {
		return ""
	}
	return extractURI(c)
}
