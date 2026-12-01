// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// cctv — On-board CCTV publisher.
//
// Specs: UIC FRMCS FRS §11.9 Video streaming — on-demand, sometimes
// on-alarm, streaming of on-board cameras (cab-forward, saloon
// interior, platform) to trackside operators. FIS §4.6 video flows;
// TOBA FRS §11.9 scopes the on-board side.
//
// Publishing pipeline:
//
//	POST /publish → OpenSession(video-ondemand)
//	              → openSessionFinalAnswerNotif Success
//	              → RTPPublisher reads H.264 Annex-B from the
//	                configured source (file or FIFO) and streams
//	                single-NAL-per-packet RTP (PT=97, 90 kHz clock,
//	                RFC 3550 / RFC 6184) to the destApplicationIPAddress
//	                on -cctv-rtp-dest-port.
//
// The source can be H.264 or H.265 Annex-B and oversized NALs are
// fragmented. Optional SRTP is configured with a mounted key file; capture
// automation is provided separately for ffmpeg/GStreamer camera devices.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/srtp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/frmcsapp"
	"github.com/mmt-studio/railway-apps-go/on-board/libs/railway-common/obapp"
)

var (
	localAppIP = flag.String("cctv-local-ip", "127.0.0.1", "Local application IPv4 address")
	statusAddr = flag.String("status-addr", "", "HTTP status/healthz/publish address. Empty = disabled.")

	cctvCategory = flag.String("cctv-category", "video-ondemand",
		"CommunicationCategory for CCTV sessions (FRS §11.9)")

	defaultReceiver = flag.String("cctv-default-receiver", "",
		"Default trackside video-receiver functional-alias URI")

	// Media plane: source file/FIFO + destination RTP port.
	rtpSource = flag.String("cctv-source", "",
		"Path to H.264/H.265 Annex-B source (file or FIFO). Empty = no RTP publish; sessions open but no media.")
	rtpDestPort = flag.Int("cctv-rtp-dest-port", 5004, "Remote UDP port for RTP packets (IANA avt range)")
	rtpCodec    = flag.String("cctv-codec", "h264", "Annex-B codec: h264 or h265")
	rtpMTU      = flag.Int("cctv-rtp-mtu", 1200, "Maximum RTP payload bytes before FU fragmentation")
	srtpKeyFile = flag.String("cctv-srtp-key-file", "", "Mounted JSON SRTP provisioning file for the blind (non-MCVideo) RTP path: an AES-CM master key + salt only; empty sends clear RTP. GMK/PCK material is no longer accepted from a file — group keys come from the GMS (-cctv-gms-server), TS 33.180 clause 5.7.")

	srtpMaterial *srtpRuntimeMaterial
)

const (
	profileAESCM  = "AES_CM_128_HMAC_SHA1_80"
	profileAESGCM = "AEAD_AES_128_GCM"
)

type srtpRuntimeMaterial struct {
	profile      string
	masterKey    []byte
	masterSalt   []byte
	mki          []byte
	once         sync.Once
	protector    RTPProtector
	protectorErr error
}

func (m *srtpRuntimeMaterial) newProtector() (RTPProtector, error) {
	m.once.Do(func() {
		switch m.profile {
		case profileAESCM:
			m.protector, m.protectorErr = srtp.NewSession(m.masterKey, m.masterSalt)
		case profileAESGCM:
			m.protector, m.protectorErr = srtp.NewGCM(m.masterKey, m.masterSalt, m.mki)
		default:
			m.protectorErr = fmt.Errorf("unsupported SRTP profile %q", m.profile)
		}
	})
	return m.protector, m.protectorErr
}

type stream struct {
	SessionID obapp.SessionId `json:"sessionId"`
	Camera    string          `json:"camera"`
	Receiver  obapp.RemoteId  `json:"receiver"`
	Kind      string          `json:"kind,omitempty"` // "live" | "archive" (MCVideo session type, mcvideo_call.go)
	StartedAt time.Time       `json:"startedAt"`
	rtp       *RTPPublisher   // set once openSessionFinalAnswer Success fires
	qosID     string          // AF MCVideo QoS app-session id (mcvideo.go); "" = none
}

type cctvState struct {
	mu      sync.RWMutex
	streams map[string]stream          // camera name → stream
	pending map[obapp.SessionId]string // sid → camera name
}

func newCCTVState() *cctvState {
	return &cctvState{
		streams: make(map[string]stream),
		pending: make(map[obapp.SessionId]string),
	}
}

func (s *cctvState) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]map[string]any, 0, len(s.streams))
	for _, st := range s.streams {
		entry := map[string]any{
			"sessionId": st.SessionID,
			"camera":    st.Camera,
			"receiver":  st.Receiver,
			"startedAt": st.StartedAt,
		}
		if st.rtp != nil {
			entry["rtp"] = st.rtp.Stats()
		}
		out = append(out, entry)
	}
	return map[string]any{"cctv": map[string]any{"count": len(out), "streams": out, "gmc": gmcSnapshot()}}
}

func main() {
	state := newCCTVState()
	frmcsapp.App{
		Name:            "cctv",
		Description:     "On-board CCTV publisher (UIC FRMCS FRS §11.9; TOBA FRS §11.9; RTP RFC 3550 / RFC 6184)",
		AppCategory:     "ext.cctv",
		DefaultStaticID: "cctv-onboard-01",
		OnReady: func(ctx context.Context, rt *frmcsapp.Runtime) error {
			if *srtpKeyFile != "" {
				var err error
				srtpMaterial, err = loadSRTPKeyFile(ctx, *srtpKeyFile)
				if err != nil {
					return fmt.Errorf("cctv SRTP key: %w", err)
				}
				rt.Log.Printf("CCTV SRTP %s enabled from mounted key material", srtpMaterial.profile)
			}
			// Group keying (TS 33.180 clause 7.3): the CCTV group's GMK
			// from the GMS keys the MCVideo push.
			if err := startGMC(ctx, rt.Log); err != nil {
				return err
			}
			initMCVideo()
			if qos != nil {
				rt.Log.Printf("MC video QoS enabled toward AF %s (dnn=%s)", *afURL, *afDNN)
			}
			if err := initMCVideoCall(ctx, rt); err != nil {
				return err
			}
			extra := func() map[string]any {
				out := state.Stats()
				if mcv != nil {
					out["mcvideo"] = mcv.snapshot()
				} else {
					out["mcvideo"] = "not deployed"
				}
				return out
			}
			return frmcsapp.StatusServer{
				Addr:    *statusAddr,
				Service: "cctv",
				Extra:   extra,
				Routes: map[string]http.Handler{
					"/publish": publishHandler(rt, state, obapp.V4From(obapp.Ipv4Address(*localAppIP))),
					"/stop":    stopHandler(rt, state),
				},
			}.Start(ctx, rt)
		},
		OnOpenSessionFinalAnswer: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.OpenSessionFinalAnswerNotifData) {
			switch {
			case ev.Success != nil:
				state.onSessionReady(rt, ev.Success)
			case ev.Failed != nil:
				state.forgetPending(ev.Failed.SessionId)
			case ev.Declined != nil:
				state.forgetPending(ev.Declined.SessionId)
			}
		},
		OnSessionClosure: func(ctx context.Context, rt *frmcsapp.Runtime, ev *obapp.SessionClosureNotifData) {
			closed := ""
			state.mu.Lock()
			for k, st := range state.streams {
				if st.SessionID == ev.SessionId {
					if st.rtp != nil {
						st.rtp.Stop()
					}
					releaseMCVideoQoS(rt.Log.Printf, st.qosID)
					delete(state.streams, k)
					closed = k
					break
				}
			}
			state.mu.Unlock()
			if closed != "" && mcv != nil {
				mcv.stop(rt, closed)
			}
		},
	}.Main()
}

func (s *cctvState) forgetPending(sid obapp.SessionId) {
	s.mu.Lock()
	delete(s.pending, sid)
	s.mu.Unlock()
}

func (s *cctvState) onSessionReady(rt *frmcsapp.Runtime, ready *obapp.OpenSessionFinalAnswerNotifSuccessData) {
	s.mu.Lock()
	cam, ok := s.pending[ready.SessionId]
	if ok {
		delete(s.pending, ready.SessionId)
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	if *rtpSource == "" {
		rt.Log.Printf("cctv: sid=%s U-plane up but -cctv-source empty — no RTP published", ready.SessionId)
		return
	}
	dest := extractIP(ready.DestApplicationIPAddress)
	if dest == nil {
		rt.Log.Printf("cctv: no destApplicationIPAddress for sid=%s", ready.SessionId)
		return
	}
	if mcv != nil {
		// MCVideo path: the INVITE toward the track-side CCTV carries the
		// offer; RTP starts only when transmission is granted.
		s.mu.Lock()
		st, ok := s.streams[cam]
		s.mu.Unlock()
		if !ok {
			return
		}
		if err := mcv.start(rt, st, dest); err != nil {
			rt.Log.Printf("cctv mcvideo: camera=%s: %v", cam, err)
		}
		return
	}
	src, err := OpenSource(*rtpSource)
	if err != nil {
		rt.Log.Printf("cctv: open source %q: %v", *rtpSource, err)
		return
	}
	codec := CodecH264
	if strings.EqualFold(*rtpCodec, "h265") || strings.EqualFold(*rtpCodec, "hevc") {
		codec = CodecH265
	} else if !strings.EqualFold(*rtpCodec, "h264") && !strings.EqualFold(*rtpCodec, "avc") {
		rt.Log.Printf("cctv: unsupported codec %q", *rtpCodec)
		_ = src.Close()
		return
	}
	cfg := DefaultConfig(codec)
	cfg.MTU = *rtpMTU
	if srtpMaterial != nil {
		cfg.Protector, err = srtpMaterial.newProtector()
		if err != nil {
			rt.Log.Printf("cctv: SRTP session: %v", err)
			_ = src.Close()
			return
		}
	}
	pub, err := NewRTPPublisherWithCodec(cam, src, dest, *rtpDestPort, cfg)
	if err != nil {
		rt.Log.Printf("cctv: rtp publisher: %v", err)
		_ = src.Close()
		return
	}
	pub.Start()
	// Invoke MC video QoS (5QI 67) for this UE's stream (mcvideo.go).
	qosID := invokeMCVideoQoS(rt.Log.Printf, *localAppIP)
	s.mu.Lock()
	if st, ok := s.streams[cam]; ok {
		st.rtp = pub
		st.qosID = qosID
		s.streams[cam] = st
	}
	s.mu.Unlock()
	rt.Log.Printf("cctv: rtp streaming camera=%s sid=%s dest=%s:%d source=%s", cam, ready.SessionId, dest, *rtpDestPort, *rtpSource)
}

type srtpProvisioningFile struct {
	Profile                   string             `json:"profile"`
	MasterKeyHex              string             `json:"masterKeyHex,omitempty"`
	MasterSaltHex             string             `json:"masterSaltHex,omitempty"`
	AuthenticatedProvisioning bool               `json:"authenticatedProvisioning,omitempty"`
	TrafficKeyType            string             `json:"trafficKeyType,omitempty"`
	TrafficKeyHex             string             `json:"trafficKeyHex,omitempty"`
	KeyIDHex                  string             `json:"keyIdHex,omitempty"`
	RANDHex                   string             `json:"randHex,omitempty"`
	CSID                      int                `json:"csId,omitempty"`
	SenderMCXID               string             `json:"senderMCXId,omitempty"`
	SAKKE                     *sakkeProvisioning `json:"sakke,omitempty"`
}

type sakkeProvisioning struct {
	PublicKeyHex       string `json:"publicKeyHex"`
	RSKHex             string `json:"rskHex"`
	IdentityHex        string `json:"identityHex"`
	EncapsulatedSSVHex string `json:"encapsulatedSSVHex"`
	AuthHex            string `json:"authHex"`
}

func loadSRTPKeyFile(ctx context.Context, path string) (*srtpRuntimeMaterial, error) {
	if err := requireRestrictedKeyFile(path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer wipeBytes(b)
	var material srtpProvisioningFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&material); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("decode JSON: trailing content")
	}
	if strings.TrimSpace(material.MasterKeyHex) != "" || strings.TrimSpace(material.MasterSaltHex) != "" {
		return loadLegacySRTPMaterial(material)
	}
	// The file-based GMK/PCK path (an already-issued traffic key plus an
	// "authenticatedProvisioning" assertion) is retired: group keys are
	// distributed by the GMS in MIKEY-SAKKE I_MESSAGEs (TS 33.180 5.7,
	// TS 24.481 6.3.13) and received by this publisher's group
	// management client (-cctv-gms-server).
	return nil, fmt.Errorf("%s carries no masterKeyHex/masterSaltHex; GMK/PCK provisioning by file is retired, configure -cctv-gms-server for GMK keying (TS 33.180 5.7)", path)
}

func loadLegacySRTPMaterial(material srtpProvisioningFile) (*srtpRuntimeMaterial, error) {
	if material.AuthenticatedProvisioning || material.TrafficKeyType != "" || material.TrafficKeyHex != "" || material.KeyIDHex != "" || material.RANDHex != "" || material.CSID != 0 || material.SenderMCXID != "" || material.SAKKE != nil {
		return nil, fmt.Errorf("legacy master key fields cannot be mixed with GMK/PCK provisioning fields")
	}
	profile := strings.TrimSpace(material.Profile)
	if profile == "" {
		profile = profileAESCM
	}
	if profile != profileAESCM {
		return nil, fmt.Errorf("direct masterKeyHex mode only supports %s", profileAESCM)
	}
	key, err := hex.DecodeString(material.MasterKeyHex)
	if err != nil {
		return nil, fmt.Errorf("masterKeyHex: %w", err)
	}
	salt, err := hex.DecodeString(material.MasterSaltHex)
	if err != nil {
		return nil, fmt.Errorf("masterSaltHex: %w", err)
	}
	if _, err := srtp.NewSession(key, salt); err != nil {
		return nil, err
	}
	return &srtpRuntimeMaterial{profile: profile, masterKey: key, masterSalt: salt}, nil
}

func decodeOptionalHex(name, value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	b, err := hex.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return b, nil
}

func decodeRequiredHex(name, value string) ([]byte, error) {
	b, err := decodeOptionalHex(name, value)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("%s is required", name)
	}
	return b, nil
}

func requireRestrictedKeyFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s permissions %04o expose key material; require 0600 or stricter", path, info.Mode().Perm())
	}
	return nil
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func publishHandler(rt *frmcsapp.Runtime, s *cctvState, localIP obapp.IpAddress) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Camera   string `json:"camera"`
			Receiver string `json:"receiver,omitempty"`
			Kind     string `json:"kind,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Camera == "" {
			http.Error(w, "camera required", http.StatusBadRequest)
			return
		}
		if mcv != nil {
			if _, err := sessionTypeForKind(body.Kind); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		receiver := body.Receiver
		if receiver == "" {
			receiver = *defaultReceiver
		}
		if receiver == "" {
			http.Error(w, "receiver required", http.StatusBadRequest)
			return
		}
		out, err := rt.Client.OpenSession(r.Context(), rt.Session.DynamicId, obapp.OBSessionOpenData{
			LocalAppIPAddress:     localIP,
			CommunicationCategory: obapp.CommunicationCategory(*cctvCategory),
			Recipient:             obapp.Recipient{RemoteId: obapp.RemoteId(receiver)},
		})
		if err != nil {
			http.Error(w, fmt.Sprintf("open: %v", err), http.StatusBadGateway)
			return
		}
		rt.TrackOutgoing(out.SessionId, obapp.RemoteId(receiver), obapp.CommunicationCategory(*cctvCategory))
		st := stream{
			SessionID: out.SessionId,
			Camera:    body.Camera,
			Receiver:  obapp.RemoteId(receiver),
			Kind:      body.Kind,
			StartedAt: time.Now().UTC(),
		}
		s.mu.Lock()
		s.streams[body.Camera] = st
		s.pending[out.SessionId] = body.Camera
		s.mu.Unlock()
		rt.Log.Printf("cctv: publish camera=%s sid=%s to=%s (awaiting U-plane)", body.Camera, out.SessionId, receiver)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st)
	})
}

func stopHandler(rt *frmcsapp.Runtime, s *cctvState) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Camera string `json:"camera"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Camera == "" {
			http.Error(w, "camera required", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		st, ok := s.streams[body.Camera]
		if ok {
			delete(s.streams, body.Camera)
		}
		s.mu.Unlock()
		if !ok {
			http.Error(w, "no such camera stream", http.StatusNotFound)
			return
		}
		if st.rtp != nil {
			st.rtp.Stop()
		}
		if mcv != nil {
			mcv.stop(rt, body.Camera)
		}
		if _, err := rt.Client.CloseSession(r.Context(), rt.Session.DynamicId, st.SessionID); err != nil {
			rt.Log.Printf("cctv: close %s: %v", st.SessionID, err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func extractIP(ip obapp.IpAddress) net.IP {
	if ip.V4 != nil {
		return net.ParseIP(string(*ip.V4))
	}
	if ip.V6 != nil {
		return net.ParseIP(string(*ip.V6))
	}
	return nil
}
