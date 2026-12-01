// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"errors"
	"flag"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcqos"
)

// SubApp is the plane's name for the class of an MCPTT session (railway:
// REC / voice / shunting / safety device per UIC FIS Figure 2;
// public safety: emergency / imminent peril / man-down / voice). The
// library never interprets the value: Policy does.
type SubApp string

// Policy is what the plane decides about a sub-app. Every function is
// required; Start refuses a Config without them.
type Policy struct {
	// Classify maps the SIP Resource-Priority header value to a sub-app.
	Classify func(resourcePriority string) SubApp
	// Priority is the TS 24.380 floor priority a sub-app is admitted with.
	Priority func(SubApp) int
	// MandatoryAccept names the sub-apps whose queued floor request
	// pre-empts the holder at INVITE time (railway: REC, safety device).
	MandatoryAccept func(SubApp) bool
	// AffiliationBypass names the sub-apps admitted to a group call
	// without the TS 24.379 §9 affiliation gate (the emergency classes).
	AffiliationBypass func(SubApp) bool
}

// Config is everything the mount reads. Flags fills it from the command
// line under the plane's prefix; the plane sets Policy and the QoS hooks.
type Config struct {
	// Prefix is the flag prefix ("vas", "mcptt") named in operator-facing
	// messages; WarnAgent is the warn-agent of Warning headers.
	Prefix, WarnAgent string

	LocalIP         string
	SIPHost         string
	SIPPort         int
	RTPPort         int
	FloorPort       int
	AMRWBJSONL      string
	AMRWBForward    string
	ServiceURI      string
	ResourceSharing bool

	Services struct {
		ProfilesFile      string
		SessionExpires    int
		MaxPrivateCall    time.Duration
		ConfigServiceAddr string
	}
	E2E struct {
		Policy, MCID, KMSBase, KMSURI, TrKFile, KMSCAFile string
		KMSTimeout, ClockSkew                             time.Duration
	}
	GMC struct {
		Server, PSI, URI, XCAPRoot string
		Port                       int
		Groups                     string
		Expires                    time.Duration
		Token                      string
	}
	IWF struct {
		PSI, Addr, Groups string
	}
	Location struct {
		Port                            int
		Clients, AreasFile              string
		MinInterval, Periodic, Distance int
		CellChange                      bool
		Retry                           time.Duration
	}
	Groups struct {
		FuncAliases, Affiliations string
	}
	QoS struct {
		AFURL, DNN string
		SST        int
		SD         string
		SupiMap    string
		VoiceBw    string
		NotifyURI  string
		// AppID is the afAppId of the app session (e.g. "frmcs-vas").
		AppID string
		// ForSubApp fills the MC service type and ReservPriority of the
		// sub-app from the plane's application catalogue (mcqos.ForBinding).
		ForSubApp func(SubApp, mcqos.Request) (mcqos.Request, error)
		// ResPrio is the sub-app's ReservPriority, for records.
		ResPrio func(SubApp) string
	}
	Policy Policy
}

// Floor priorities the planes' policies hand out (TS 24.380 clause
// 8.2.3.2: zero is normal; the pre-emptive values are local policy).
const (
	PriorityNormal    = priorityNormal
	PriorityImminent  = priorityImminent
	PriorityEmergency = priorityEmergency
)

// Defaults are the per-plane defaults of the flags that have one.
type Defaults struct {
	LocalIP    string // default "127.0.0.1"
	ServiceURI string // the participating function's PSI
	WarnAgent  string // default: the prefix
}

// Flags registers the mount's flags under prefix ("vas" → -vas-sip-port
// …) on the default FlagSet and returns the Config they fill after
// flag.Parse. The names are the ones both planes have always used.
func Flags(prefix string, d Defaults) *Config {
	c := &Config{Prefix: prefix, WarnAgent: d.WarnAgent}
	if c.WarnAgent == "" {
		c.WarnAgent = prefix
	}
	if d.LocalIP == "" {
		d.LocalIP = "127.0.0.1"
	}
	p := func(s string) string { return prefix + "-" + s }
	flag.StringVar(&c.LocalIP, p("local-ip"), d.LocalIP, "Local IPv4 address advertised in SDP answers, Via headers and notify URIs")
	flag.StringVar(&c.SIPHost, p("sip-host"), "0.0.0.0", "SIP listen host")
	flag.IntVar(&c.SIPPort, p("sip-port"), 0, "SIP listen port (UDP). 0 = SIP listener disabled.")
	flag.IntVar(&c.RTPPort, p("rtp-port"), 40000, "Local RTP port advertised in the SDP answer (RFC 3264)")
	flag.IntVar(&c.FloorPort, p("floor-port"), 40001, "Local RTCP APP port for TS 24.380 MCPTT floor control. 0 = disabled.")
	flag.StringVar(&c.AMRWBJSONL, p("amrwb-jsonl"), "", "Optional append-only JSONL output for received RFC 4867 AMR-WB frames")
	flag.StringVar(&c.AMRWBForward, p("amrwb-forward-addr"), "", "Optional host:port that receives each validated AMR-WB RTP packet for physical speaker playback")
	flag.StringVar(&c.ServiceURI, p("mcptt-service-uri"), d.ServiceURI, "Public service identity for TS 24.379 pre-established and management procedures")
	flag.BoolVar(&c.ResourceSharing, p("mcptt-resource-sharing"), true, "Advertise TS 24.379 clause 8 pre-established-session resource sharing")

	flag.StringVar(&c.Services.ProfilesFile, p("user-profiles"), "", "JSON file of MCPTT user profile authorisations (the TS 24.484 ruleset subset the optional services read): {\"users\":{\"sip:...\":{...}}}. Empty = optional MCPTT services NOT deployed: private, ambient-listening and broadcast group call requests are refused 403 (warning 100).")
	flag.IntVar(&c.Services.SessionExpires, p("session-expires"), 0, "Session-Expires (seconds) of the 200 OK of private and ambient listening calls, refresher=uac (TS 24.379 6.3.3.2.3.2 item 2; RFC 4028); required with the user profiles")
	flag.DurationVar(&c.Services.MaxPrivateCall, p("max-private-call-duration"), 0, "Maximum duration of a private / ambient listening call before the server releases it with a BYE (TS 24.379 6.3.8.2 item 2, 6.3.3.1.5); required with the user profiles")
	flag.StringVar(&c.Services.ConfigServiceAddr, p("config-service"), "", "Base URL of a TS 24.484 configuration management service (mmt-mcx/mcconfig) serving this deployment's org.3gpp.mcptt.user-profile documents, e.g. http://127.0.0.1:9091. The optional MCPTT services then fetch and cache the caller's user profile from it instead of reading -"+p("user-profiles")+" (mutually exclusive with it); a service that cannot be reached at startup is a startup refusal naming the address, never a silent fall back.")

	flag.StringVar(&c.E2E.Policy, p("e2e-security"), "required", "End-to-end media security for private calls (TS 33.180 §7.2.2, TS 24.379 §6.2.1): required = INVITE offers must carry a MIKEY-SAKKE I_MESSAGE and media is SRTP; off = clear RTP (must be stated explicitly)")
	flag.StringVar(&c.E2E.MCID, p("mc-id"), "", "This server's MC service ID — the identity it is keyed as (IDRr of received I_MESSAGEs); required when e2e security is required")
	flag.StringVar(&c.E2E.KMSBase, p("kms-base"), "", "KMS HTTPS root including the TS 33.180 D.2.1 tree, e.g. https://127.0.0.1:8443/keymanagement/identity/v1")
	flag.StringVar(&c.E2E.KMSURI, p("kms-uri"), "", "KMS URI (KmsUri of the KMS certificate; P2 of the UID, IDRkmsr)")
	flag.StringVar(&c.E2E.TrKFile, p("kms-transport-key-file"), "", "File holding the 32-octet Transport Key (TrK) shared with the KMS (TS 33.180 D.3.4.1)")
	flag.StringVar(&c.E2E.KMSCAFile, p("kms-server-ca"), "", "PEM CA bundle that signs the KMS HTTPS certificate (empty = system roots)")
	flag.DurationVar(&c.E2E.KMSTimeout, p("kms-timeout"), 10*time.Second, "HTTP timeout for KMS provisioning")
	flag.DurationVar(&c.E2E.ClockSkew, p("e2e-clock-skew"), 5*time.Minute, "Allowed |now − I_MESSAGE timestamp|; the replay cache spans the same window (RFC 3830 §5.4 local policy)")

	flag.StringVar(&c.GMC.Server, p("gms-server"), "", "host:port of the group management server's SIP listener. Empty = group keying not deployed: group calls cannot be keyed and are refused when end-to-end security is required.")
	flag.StringVar(&c.GMC.PSI, p("gms-psi"), "", "GMS public service identity for subscriptions (SUBSCRIBE Request-URI, TS 24.481 §6.3.13.2.1 b)")
	flag.StringVar(&c.GMC.URI, p("gms-uri"), "", "GMS server URI every GKTP must be signed as (TS 33.180 §5.7.2 step 2; TS 24.481 §7.4.2 d.2)")
	flag.StringVar(&c.GMC.XCAPRoot, p("gms-xcap-root"), "", "XCAP root URI configured in this client (TS 24.481 §6.3.13.2.1 a)")
	flag.IntVar(&c.GMC.Port, p("gmc-port"), 0, "UDP port of this server's group management SIP endpoint (its Contact for NOTIFYs)")
	flag.StringVar(&c.GMC.Groups, p("gms-groups"), "", "Comma-separated MC group IDs this server terminates as a member and subscribes GMKs for")
	flag.DurationVar(&c.GMC.Expires, p("gms-expires"), 0, "Subscription lifetime requested from the GMS (RFC 6665 §4.1.2.1)")
	flag.StringVar(&c.GMC.Token, p("gms-access-token"), "", "<mcptt-access-token> for the SUBSCRIBE (TS 24.481 §6.3.13.2.1 c); empty only against a GMS configured not-deployed")

	flag.StringVar(&c.IWF.PSI, p("iwf-psi"), "", "Public service identity of the interworking function (TS 23.283 7.3.1); empty = LMR interworking NOT deployed")
	flag.StringVar(&c.IWF.Addr, p("iwf-addr"), "", "host:port of the IWF's SIP endpoint (IWF-1); required with the IWF PSI")
	flag.StringVar(&c.IWF.Groups, p("iwf-groups"), "", "Comma-separated MC group IDs that are interworking groups with IWF-homed members (TS 23.283 10.2.3); required with the IWF PSI")

	flag.IntVar(&c.Location.Port, p("location-port"), 0, "UDP port of the location management SIP MESSAGE endpoint. 0 = location management off.")
	flag.StringVar(&c.Location.Clients, p("location-clients"), "", "Provisioned MCPTT clients to configure: comma-separated mcpttId=sip:user@ip:port (their location endpoint contact; stands in for the registrar binding of TS 24.379 §7.3)")
	flag.StringVar(&c.Location.AreasFile, p("location-areas"), "", "JSON file of named areas with responsible controllers; required when location management is on")
	flag.IntVar(&c.Location.MinInterval, p("location-min-interval"), 0, "minimumIntervalLength pushed to clients, seconds (TS 24.379 Annex F.3.3 item 1f; required)")
	flag.IntVar(&c.Location.Periodic, p("location-periodic"), 0, "PeriodicReport trigger pushed to clients, seconds; 0 = no periodic trigger")
	flag.IntVar(&c.Location.Distance, p("location-distance"), 0, "TravelledDistance trigger pushed to clients, metres; 0 = no distance trigger")
	flag.BoolVar(&c.Location.CellChange, p("location-cell-change"), false, "Push an AnyCellChange trigger to clients")
	flag.DurationVar(&c.Location.Retry, p("location-configure-retry"), 0, "Retry period for configuring a provisioned client that is not yet reachable (required)")

	flag.StringVar(&c.Groups.FuncAliases, p("func-aliases"), "", "Seed functional-alias bindings (TS 24.379 §9A): comma-separated alias=serviceId, e.g. 'sip:driver.4711@rail=sip:cab.101@rail'")
	flag.StringVar(&c.Groups.Affiliations, p("affiliations"), "", "Seed group affiliations (TS 24.379 §9): comma-separated serviceId=group[;group], e.g. 'sip:cab.101@rail=sip:group.fire@rail;sip:group.ops@rail'")

	flag.StringVar(&c.QoS.AFURL, p("af-url"), "", "Base URL of the 5G core AF northbound (e.g. http://af:8080). Empty = MC QoS invocation disabled.")
	flag.StringVar(&c.QoS.DNN, p("af-dnn"), "frmcs", "DNN the MCPTT PDU sessions are established on (TS 29.513 §6.2 session binding)")
	flag.IntVar(&c.QoS.SST, p("af-sst"), 1, "S-NSSAI SST for session binding")
	flag.StringVar(&c.QoS.SD, p("af-sd"), "", "S-NSSAI SD for session binding (hex, empty = none)")
	flag.StringVar(&c.QoS.SupiMap, p("af-supi-map"), "", "Comma-separated sipuri=supi pairs binding SIP From URIs to SUPIs, e.g. 'sip:driver4711@mcptt.rail=imsi-001010000000001'. Calls without a mapping get no dedicated QoS.")
	flag.StringVar(&c.QoS.VoiceBw, p("af-voice-bw"), "1 Mbps", "MCPTT voice media bandwidth requested per call (marBwUl/Dl)")
	flag.StringVar(&c.QoS.NotifyURI, p("af-notify-uri"), "", "notifUri advertised in the app session (AF-level termination notify). Default derives from the local IP.")
	return c
}

func (c *Config) validate() error {
	if c.Policy.Classify == nil || c.Policy.Priority == nil || c.Policy.MandatoryAccept == nil || c.Policy.AffiliationBypass == nil {
		return errors.New("mcpttsrv: the plane's sub-app Policy (Classify, Priority, MandatoryAccept, AffiliationBypass) is required")
	}
	if c.QoS.AFURL != "" && (c.QoS.ForSubApp == nil || c.QoS.ResPrio == nil || c.QoS.AppID == "") {
		return errors.New("mcpttsrv: MC QoS invocation needs the plane's catalogue hooks (QoS.ForSubApp, QoS.ResPrio) and QoS.AppID")
	}
	if c.Prefix == "" {
		return errors.New("mcpttsrv: Config.Prefix is required")
	}
	return nil
}
