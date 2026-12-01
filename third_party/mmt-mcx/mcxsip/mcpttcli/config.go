// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package mcpttcli is the MC client mount both planes' radios run — the
// railway on-board voice application (cab radio) and the public-safety
// field PTT (responder / vehicle radio): end-to-end media security on
// the initiator side (TS 33.180 §7.2.2), the group management client
// (TS 24.481 §6.3.13.2.1) and GMK-keyed group media (TS 33.180 §7.3),
// the physical media session (microphone → AMR-WB → RTP / SRTP →
// speaker), the optional-service INVITE composition of TS 24.379
// (private call, ambient listening, broadcast group call) and the
// location management client (TS 24.379 clause 13.3). The plane owns
// the SIP UAC, its bearer (OB_APP session or a configured server), the
// /call surface, the location feed and the process bootstrap. One mount
// per process.
package mcpttcli

import (
	"flag"
	"time"
)

// Config is everything the mount reads. Flags fills it from the command
// line under the plane's prefix ("voice" → -voice-mc-id, "ptt" →
// -ptt-mc-id); the audio flags carry no prefix on either plane.
type Config struct {
	Prefix string

	LocalIP          string
	SIPLocalURI      string
	SIPLocalPort     int
	RTPPort          int
	ParticipatingPSI string

	E2E struct {
		Policy, MCID, KMSBase, KMSURI, TrKFile, KMSCAFile string
		KMSTimeout                                        time.Duration
	}
	GMC struct {
		Server, PSI, URI, XCAPRoot string
		Port                       int
		Groups                     string
		Expires                    time.Duration
		Token                      string
		ClockSkew                  time.Duration
	}
	Audio struct {
		Capture, Playback                     string
		ALSACaptureDevice, ALSAPlaybackDevice string
		WAVDir                                string
		Mode                                  int
		ToneHz                                float64
	}
	Location struct {
		Port   int
		Server string
	}
}

// Defaults are the per-plane defaults of the flags that have one.
type Defaults struct {
	LocalIP     string // default "127.0.0.1"
	SIPLocalURI string // this UE's SIP URI ("" = required on the command line)
	RTPPort     int    // local RTP port offered in the SDP (0 = required / delayed offer, the plane decides)
	SIPURIHelp  string
	RTPPortHelp string
}

var cfg *Config

// Flags registers the mount's flags on the default FlagSet and returns
// the Config they fill after flag.Parse. The names are the ones both
// planes have always used.
func Flags(prefix string, d Defaults) *Config {
	c := &Config{Prefix: prefix}
	if d.LocalIP == "" {
		d.LocalIP = "127.0.0.1"
	}
	if d.SIPURIHelp == "" {
		d.SIPURIHelp = "This UE's local SIP URI (its MC service ID)"
	}
	if d.RTPPortHelp == "" {
		d.RTPPortHelp = "Local RTP port offered in the INVITE SDP (0 = bodyless delayed-offer)"
	}
	p := func(s string) string { return prefix + "-" + s }
	flag.StringVar(&c.LocalIP, p("local-ip"), d.LocalIP, "Local IPv4 address used for SIP and media")
	flag.StringVar(&c.SIPLocalURI, p("sip-uri"), d.SIPLocalURI, d.SIPURIHelp)
	flag.IntVar(&c.SIPLocalPort, p("sip-port"), 0, "Local UDP port for the SIP UAC (0 = ephemeral)")
	flag.IntVar(&c.RTPPort, p("rtp-port"), d.RTPPort, d.RTPPortHelp)
	flag.StringVar(&c.ParticipatingPSI, p("participating-psi"), "", "Public service identity of the participating MCPTT function for private / ambient listening calls (the INVITE Request-URI, TS 24.379 11.1.1.2.1.1 item 1); required for kind private / ambient-listening")

	flag.StringVar(&c.E2E.Policy, p("e2e-security"), "required", "End-to-end media security for private calls (TS 33.180 §7.2.2, TS 24.379 §6.2.1): required = every call carries a MIKEY-SAKKE I_MESSAGE and media is SRTP; off = no key management (must be stated explicitly)")
	flag.StringVar(&c.E2E.MCID, p("mc-id"), "", "This client's MC service ID (MCPTT ID) — the identity it is keyed as and signs with (IDRi); required when e2e security is required")
	flag.StringVar(&c.E2E.KMSBase, p("kms-base"), "", "KMS HTTPS root including the TS 33.180 D.2.1 tree, e.g. https://127.0.0.1:8443/keymanagement/identity/v1")
	flag.StringVar(&c.E2E.KMSURI, p("kms-uri"), "", "KMS URI (KmsUri of the KMS certificate; P2 of the UID, IDRkmsi)")
	flag.StringVar(&c.E2E.TrKFile, p("kms-transport-key-file"), "", "File holding the 32-octet Transport Key (TrK) shared with the KMS (TS 33.180 D.3.4.1)")
	flag.StringVar(&c.E2E.KMSCAFile, p("kms-server-ca"), "", "PEM CA bundle that signs the KMS HTTPS certificate (empty = system roots)")
	flag.DurationVar(&c.E2E.KMSTimeout, p("kms-timeout"), 10*time.Second, "HTTP timeout for KMS provisioning")

	flag.StringVar(&c.GMC.Server, p("gms-server"), "", "host:port of the group management server's SIP listener. Empty = group keying not deployed.")
	flag.StringVar(&c.GMC.PSI, p("gms-psi"), "", "GMS public service identity for subscriptions (TS 24.481 §6.3.13.2.1 b)")
	flag.StringVar(&c.GMC.URI, p("gms-uri"), "", "GMS server URI every GKTP must be signed as (TS 33.180 §5.7.2 step 2)")
	flag.StringVar(&c.GMC.XCAPRoot, p("gms-xcap-root"), "", "XCAP root URI configured in this client (TS 24.481 §6.3.13.2.1 a)")
	flag.IntVar(&c.GMC.Port, p("gmc-port"), 0, "UDP port of this client's group management SIP endpoint (its Contact for NOTIFYs)")
	flag.StringVar(&c.GMC.Groups, p("gms-groups"), "", "Comma-separated MC group IDs this client is a member of and subscribes GMKs for")
	flag.DurationVar(&c.GMC.Expires, p("gms-expires"), 0, "Subscription lifetime requested from the GMS (RFC 6665 §4.1.2.1)")
	flag.StringVar(&c.GMC.Token, p("gms-access-token"), "", "<mcptt-access-token> for the SUBSCRIBE (TS 24.481 §6.3.13.2.1 c); empty only against a GMS configured not-deployed")
	flag.DurationVar(&c.GMC.ClockSkew, p("gms-clock-skew"), 0, "Allowed |now − GKTP I_MESSAGE timestamp| and replay window (RFC 3830 §5.4; required with the GMS server)")

	flag.StringVar(&c.Audio.Capture, "audio-capture", "off", "Uplink audio source: alsa | tone | pattern | off. 'alsa' is the physical microphone; 'tone' drives the real codec from a generated 1 kHz tone (bench mode, never acoustic evidence); 'pattern' sends fixed AMR-WB mode-8 frames with no codec at all (bench mode for the RTP/SRTP path only, never acoustic evidence); 'off' sends no media.")
	flag.StringVar(&c.Audio.Playback, "audio-playback", "off", "Downlink audio sink: alsa | wav | off. 'alsa' is the physical speaker; 'wav' writes witnessed artifacts to -audio-wav-dir.")
	flag.StringVar(&c.Audio.ALSACaptureDevice, "alsa-capture-device", "", "arecord -D device (empty = default)")
	flag.StringVar(&c.Audio.ALSAPlaybackDevice, "alsa-playback-device", "", "aplay -D device (empty = default)")
	flag.StringVar(&c.Audio.WAVDir, "audio-wav-dir", "/tmp", "Directory for -audio-playback=wav artifacts")
	flag.IntVar(&c.Audio.Mode, "audio-amrwb-mode", 8, "AMR-WB mode 0..8 (8 = 23.85 kbit/s, the FRMCS default)")
	flag.Float64Var(&c.Audio.ToneHz, "audio-tone-hz", 1000, "Frequency for -audio-capture=tone")

	flag.IntVar(&c.Location.Port, p("location-port"), 0, "UDP port of the location management SIP MESSAGE endpoint (the contact the server is provisioned with). 0 = location management off.")
	flag.StringVar(&c.Location.Server, p("location-server"), "", "host:port of the MCPTT server's location management endpoint the reports go to (required when location management is on)")
	cfg = c
	return c
}
