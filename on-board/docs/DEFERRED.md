# Deferred tracks — on-board side

This file records only verified implementation boundaries. Trackside release
gates in `../../track-side/docs/DEFERRED.md` apply where the same protocol is
shared; resolved items are not inherited as deferrals.

The canonical cross-application classification is
[`../../docs/GAP-AUDIT.md`](../../docs/GAP-AUDIT.md).

## Active gaps as of 2026-08-27

- Authenticate complete MIKEY I_MESSAGE exchanges and apply the resulting key
  material to voice SRTP; voice currently uses clear RTP/UDP.
- Replace the ATP/ATO deprecated UDP compatibility envelope with the existing
  Subset-037 ALE/CFM library over the production bearer and integrate AU1/AU2.
- Capture physical microphone/speaker, rail-camera, and vendor-gateway HIL
  evidence; the adapters and emulators do not make those external observations.
- Integrate a selected vital EVC/RBC and physical odometry, braking, and
  Subset-036 air-gap equipment; the local ETCS engine is explicitly non-vital.
- Close the five latest live evidence skips (`TC-AI-311..314` and
  `TC-VAS-205`) and run a measured near-10,000-device performance campaign.

## Resolved in the on-board workspace

- **VAS SIP UAC** (REC / VOICE / SHUNTING / SAFETY-DEVICE) — each
  sub-app now owns a `sipua.UAC` (see
  `libs/railway-common/sipua/`) and fires a SIP INVITE with the
  correct Resource-Priority header (TS 24.379 §6.2.8) on
  openSessionFinalAnswerNotif Success.
- **ATP/ATO U-plane socket I/O** — both services bind a UDP socket
  on `localAppIPAddress` when the OB_APP session reaches Success and
  run a Subset-037-3 recv loop feeding `bearer.OnRxPDU`. A
  `POST /send` endpoint exposes outbound framing for test harnesses.
- **TCMS TRDP multicast listener** — `services/tcms` joins the TRDP
  multicast group (default `239.255.0.1:17224`, IEC 61375-2-3
  Annex D) and decodes inbound Subset-147 PD telegrams. The
  `-trdp-enable=false` flag disables the listener for dev/test.
- **CCTV RTP media pipeline** — `services/cctv` now packetises
  H.264 Annex-B NAL units as RFC 3550 / RFC 6184 single-NAL RTP
  packets (PT=97, 90 kHz clock) and sends them to the
  destApplicationIPAddress on `-cctv-rtp-dest-port`. Source is a
  file or FIFO supplied via `-cctv-source`.
- **KMS / PKI auto-open tunnel sessions** — both services accept
  `-kms-peer` / `-pki-peer` functional-alias URIs; OnReady opens an
  OB_APP session, and on Success the HTTPS endpoint is derived from
  the destApplicationIPAddress. Optional `-kms-auto-provision` /
  `-pki-auto-fetch-ca` / `-pki-auto-enroll-cn` run the provisioning
  flow as soon as the tunnel is up.

## Detailed implementation status

### SDP negotiation on VAS INVITEs - RESOLVED

`track-side/libs/railway-common/sdp/` implements RFC 4566 parse / marshal
and RFC 3264 offer/answer. REC, voice, shunting, and safety-device now send
an AMR-WB SDP offer by default; their per-service `*-rtp-port=0` switch
retains the pre-established/delayed-offer mode. `sipua` parses the 2xx SDP
answer and publishes the negotiated remote IP, port, and codec in status.

### SRTP media

**Resolved for CCTV:** the stdlib-only RFC 3711 AES-CM/HMAC-SHA1-80
transform is wired into the H.264/H.265 publisher, including ROC handling
and fail-closed key validation. `-cctv-srtp-key-file` accepts mounted key
material without exposing it in process arguments.

**Resolved on the receiving VAS:** the trackside VAS now binds its advertised
RTP port and parses RFC 4867 octet-aligned AMR-WB into live JSONL evidence.

**Physical audio — RESOLVED (bench + HIL procedure):**
`railway-common/media` implements the real path — AMR-WB encode/decode
through ffmpeg (libvo_amrwbenc / native), microphone capture via
arecord and speaker playback via aplay, all as subprocess boundaries so
the codec and transducers are genuine, not modelled. The voice service
(`-audio-capture=alsa|tone`, `-audio-playback=alsa|wav`) pumps
microphone → AMR-WB → RTP to the negotiated VAS and RTP → AMR-WB →
speaker, with `/status` media counters and Goertzel tone measurement.
A box without ffmpeg/alsa-utils fails loudly at session start rather
than degrading to synthetic bytes. The codec round trip is a unit test;
the on-wire loopback is a two-process bench run; the witnessed acoustic
procedure (speak into the mic, audition the traversed WAV, reverse for
the speaker) is documented in `on-board/docs/PHYSICAL-AUDIO.md` as the
certification artifact. `-audio-capture=tone` is labelled in `/status`
so bench runs can never be presented as acoustic evidence. Native
MIKEY-SAKKE SSV derivation and GMK/PCK-to-SRTP wiring were already
implemented; SRTP-wrapping the media pump is the remaining follow-on.

### Subset-026 packet, Eurobalise, and Euroloop processing - RESOLVED

`track-side/libs/railway-common/subset026` implements all 43 Baseline 4 radio-message envelopes and all 67 chapter-7 packet bodies (57 track-to-train and 10 train-to-track), including conditional fields and nested iteration sets. The on-board ATP bearer decodes and direction-checks RBC messages carried in Subset-037-3 DATA/HP_DATA PDUs.

The shared codec also implements the chapter-8 Eurobalise and Euroloop user-data headers, packet-255 termination, balise-group ordering/consistency checks, packet-134 loop announcement, and a deterministic non-vital reference state processor for Movement Authorities, linking, gradients, static and temporary speed profiles, and track conditions. The ATP bearer transactionally applies every decoded RBC packet; `/etcs/balise` and `/etcs/loop` ingest exact bit-length user data, while `/status` exposes counters and reference state. It is application/interoperability code; physical SUBSET-036 air-gap hardware, odometry/braking equipment, vendor fail-safe architecture, and SIL approval remain controlled external boundaries.

### FU-A fragmentation on CCTV — RESOLVED

`packetizeH264` in `services/cctv/cmd/rtp.go` now implements
RFC 6184 §5.8 Fragmentation Unit A. NAL units larger than the
configured MTU are split across multiple RTP packets with the
correct S/E flags and reassembled bit-perfect by the receiver.

### H.265 / HEVC CCTV — RESOLVED

`packetizeH265` implements RFC 7798 §4.4.1 single-NAL + §4.4.3
fragmentation with the proper 2-byte PayloadHdr (NAL header with
Type field overwritten as 49) and FU header. Codec is selectable
via `NewRTPPublisherWithCodec(... PayloaderConfig{Codec: CodecH265})`.

### Subset-037-3 CFM and ETCS safety scope

The previous “Full Subset-037 safety layer” item was incorrectly worded.
Subset-037-3 explicitly excludes safety responsibility and contains no
Subset-098-style TTS layer. ATO uses the CFM transport without such a layer.
For ETCS, AU1/AU2 and safe data are supplied by the separate Subset-037-2
Safety Functional Module, with Subset-146 security.

The shared library now provides the standards-backed Class-D ALEPKT codec and
CFM primitive state machine. The current on-board ATP/ATO `UPlane` UDP
envelope is a deprecated bench compatibility path, not Subset-037-3
conformance evidence. Its production replacement is ALE/CFM over TCP/TLS
(ETCS port 7913, ATO port 7914); ETCS additionally requires provider-supplied
Subset-037-2 AU1/AU2 data and the controlled safety case.
### Real H.264/H.265 capture source - RESOLVED (integration)

`scripts/cctv-capture.sh` feeds the service FIFO from V4L2 using ffmpeg,
selects NVENC when present, and supports a deterministic `testsrc` source.
The physical camera and its vendor driver remain deployment equipment, not
repository software.
