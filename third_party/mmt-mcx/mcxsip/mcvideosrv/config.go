// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcvideosrv

import (
	"flag"
	"time"
)

// Config is everything the mount reads. Flags fills it under the plane's
// prefix; the plane sets Optional.
type Config struct {
	Prefix string
	// Optional: SIP port 0 means "MCVideo server off" (railway track-side
	// CCTV, which also accepts FRMCS sessions without it); false = refused.
	Optional bool

	LocalIP        string
	SIPHost        string
	SIPPort        int
	PSI            string
	VideoPort      int
	AudioPort      int
	ControlPort    int
	GrantDuration  int
	MaxPriority    int
	AckRequired    bool
	SessionExpires int

	GMC struct {
		Server, PSI, URI, XCAPRoot string
		Port                       int
		Group                      string
		Expires                    time.Duration
		Token                      string
		ClockSkew                  time.Duration
	}
	KMS struct {
		MCID, Base, URI, TrKFile, CAFile string
		Timeout                          time.Duration
	}
}

var cfg *Config

// Flags registers the mount's flags on the default FlagSet: prefix names
// the plane ("cctv" / "mcvideo"), infix the MCVideo-specific ones the
// railway CCTV kept under "-cctv-mcvideo-…" ("mcvideo-" there, "" on the
// public-safety plane). The names are the ones both planes have always
// used.
func Flags(prefix, infix string, localIPDefault string) *Config {
	c := &Config{Prefix: prefix}
	p := func(s string) string { return prefix + "-" + s }
	m := func(s string) string { return prefix + "-" + infix + s }
	flag.StringVar(&c.LocalIP, p("local-ip"), localIPDefault, "Local IPv4 address for SDP, RTP/RTCP sockets and Warning headers")
	flag.StringVar(&c.SIPHost, p("sip-host"), "0.0.0.0", "SIP listen host of the MCVideo server")
	flag.IntVar(&c.SIPPort, p("sip-port"), 0, "SIP listen port (UDP) of the MCVideo server")
	flag.StringVar(&c.PSI, m("psi"), "", "Public service identity of this MCVideo server (the INVITE Request-URI clients use)")
	flag.IntVar(&c.VideoPort, m("video-port"), 0, "RTP port on which pushed video is received (m=video of the answer)")
	flag.IntVar(&c.AudioPort, m("audio-port"), 0, "RTP port answered for the audio component (TS 24.281 §6.2.2 item 3)")
	flag.IntVar(&c.ControlPort, m("control-port"), 0, "RTCP port of the media plane control channel (TS 24.581 §4.3)")
	flag.IntVar(&c.GrantDuration, m("grant-duration"), 0, "Duration field of Transmission Granted in seconds (TS 24.581 §9.2.3.3); 0 = unlimited")
	flag.IntVar(&c.MaxPriority, m("max-priority"), 0, "Maximum transmission priority granted (mc_priority of the answer, TS 24.581 §14.3.3)")
	flag.BoolVar(&c.AckRequired, m("ack-required"), false, "Set the acknowledgment bit on server transmission control messages (TS 24.581 §9.2.2.1)")
	flag.IntVar(&c.SessionExpires, p("session-expires"), 0, "Session-Expires of the 200 OK in seconds, refresher=uas (RFC 4028; TS 24.281 §6.2.3.1.1 item 5; required)")

	flag.StringVar(&c.GMC.Server, p("gms-server"), "", "host:port of the group management server's SIP listener. Empty = group keying not deployed: pushed video is accepted as clear RTP and the status says so.")
	flag.StringVar(&c.GMC.PSI, p("gms-psi"), "", "GMS public service identity for subscriptions (TS 24.481 §6.3.13.2.1 b)")
	flag.StringVar(&c.GMC.URI, p("gms-uri"), "", "GMS server URI every GKTP must be signed as (TS 33.180 §5.7.2 step 2)")
	flag.StringVar(&c.GMC.XCAPRoot, p("gms-xcap-root"), "", "XCAP root URI configured in this client (TS 24.481 §6.3.13.2.1 a)")
	flag.IntVar(&c.GMC.Port, p("gmc-port"), 0, "UDP port of this server's group management SIP endpoint (its Contact for NOTIFYs)")
	flag.StringVar(&c.GMC.Group, p("gms-group"), "", "MC group ID of the video group whose GMK protects the pushed video")
	flag.DurationVar(&c.GMC.Expires, p("gms-expires"), 0, "Subscription lifetime requested from the GMS (RFC 6665 §4.1.2.1)")
	flag.StringVar(&c.GMC.Token, p("gms-access-token"), "", "<mcptt-access-token> for the SUBSCRIBE (TS 24.481 §6.3.13.2.1 c); empty only against a GMS configured not-deployed")
	flag.DurationVar(&c.GMC.ClockSkew, p("gms-clock-skew"), 0, "Allowed |now − GKTP I_MESSAGE timestamp| and replay window (RFC 3830 §5.4)")
	flag.StringVar(&c.KMS.MCID, p("mc-id"), "", "This server's MCVideo ID as a member of the video group — the identity the KMS keys it as")
	flag.StringVar(&c.KMS.Base, p("kms-base"), "", "KMS HTTPS root including the TS 33.180 D.2.1 tree")
	flag.StringVar(&c.KMS.URI, p("kms-uri"), "", "KMS URI (KmsUri of the KMS certificate)")
	flag.StringVar(&c.KMS.TrKFile, p("kms-transport-key-file"), "", "File holding the 32-octet Transport Key shared with the KMS (TS 33.180 D.3.4.1)")
	flag.StringVar(&c.KMS.CAFile, p("kms-server-ca"), "", "PEM CA bundle that signs the KMS HTTPS certificate (empty = system roots)")
	flag.DurationVar(&c.KMS.Timeout, p("kms-timeout"), 10*time.Second, "HTTP timeout for KMS provisioning")
	cfg = c
	return c
}
