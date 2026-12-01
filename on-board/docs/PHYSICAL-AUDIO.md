<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# Physical AMR-WB — microphone, codec, speaker, and witnessed audio

This closes the deferred item that read: *"the selected cab-radio codec
and microphone/speaker implementation must be supplied and physically
validated … physical codec and microphone/speaker HIL evidence remains
external. Current implementation proves RTP framing and VAS reception,
not physical acoustics."*

## What is now real, and what is still bench-only

| stage | before | now |
|---|---|---|
| SDP AMR-WB negotiation | ✓ | ✓ |
| RFC 4867 octet-aligned framing | ✓ | ✓ |
| VAS reception into evidence | ✓ | ✓ |
| **AMR-WB speech encode/decode** | absent | **real (ffmpeg libvo_amrwbenc / native amrwb)** |
| **microphone capture** | absent | **real (arecord / ALSA)** |
| **speaker playback** | absent | **real (aplay / ALSA)** |
| **witnessed artifact + measurement** | absent | **WAV file + Goertzel tone power** |

The codec and the transducers are subprocess boundaries to
`railway-common/media`: everything on our side is bytes, everything on
the far side is a validated codec and a real ADC/DAC clocked by
hardware. That boundary is what makes the evidence acoustic.

The one remaining synthetic-capable input is **source selection**:
`-audio-capture=tone` runs the genuine codec + RTP + VAS chain from a
generated 1 kHz tone, for a bench box with no microphone. It is labelled
`capture:"tone"` in `/status` for exactly one reason — so it can never
be presented as acoustic evidence. Acoustic certification requires
`-audio-capture=alsa`.

## The three levels of proof

### 1. Codec round trip (CI / any box with ffmpeg)

`go test ./libs/railway-common/media/` — `TestEncodeDecodeRoundTripThroughFFmpeg`
encodes a tone to AMR-WB, decodes it back, and asserts (a) the tone
survives at ≥0.3 normalised Goertzel power and (b) the output is *not*
bit-identical to the input, which would mean the "codec" was a
passthrough. Skips cleanly where ffmpeg or the encoder is absent.

### 2. On-wire loopback (two processes, no hardware)

Bench proof that the whole chain carries audio, transducers aside:

```bash
# receiver: RTP -> AMR-WB -> WAV artifact
voice -status-addr :8081 -voice-rtp-port 40002 \
      -audio-playback=wav -audio-wav-dir /tmp &

# sender: tone -> AMR-WB -> RTP to the receiver
#   (point the SDP answer / -voice-rtp-port at 40002; on a single host
#    use the loopback demo in demo/audio-loopback.sh)
voice ... -audio-capture=tone -audio-tone-hz 1000
```

Then `curl :8081/status | jq .media` shows `rx_frames` climbing and
`rx_bad:0`, and `/tmp/voice-rx-*.wav` is a playable file whose 1 kHz
Goertzel power is high — measured, not asserted by eye.

### 3. Witnessed acoustic (HIL — the certification artifact)

On the cab-radio hardware (Pi/Jetson image, real mic + speaker):

1. `voice -audio-capture=alsa -audio-playback=alsa` on the on-board unit.
2. Place a call; the media session comes up against the negotiated VAS.
3. **Speak** a known phrase into the cab microphone, or play a
   reference tone at the mic. The witness records what they said and
   when.
4. On the receiving side, `-audio-playback=wav` captures the traversed
   audio; the witness **auditions the WAV** and confirms intelligible
   speech, and the Goertzel power of the reference tone is recorded as
   the objective half.
5. Reverse the direction: audio played to the on-board **speaker** is
   witnessed audible in the cab.

The artifact bundle is: the two WAV files, the `/status` media
counters (`capture:"alsa"`, non-zero tx/rx frames, `rx_bad:0`), the
Goertzel figures, and the witness statement. `capture:"alsa"` in the
record is what distinguishes this from level 2 — a tone-mode run cannot
produce it.

## Deployment requirements

- **ffmpeg** with `libvo_amrwbenc` (Debian / Raspberry Pi OS stock
  package carries it; `Engine.Probe()` fails loudly otherwise).
- **alsa-utils** (`arecord`, `aplay`) and a configured capture/playback
  device (`-alsa-capture-device` / `-alsa-playback-device`, default
  device otherwise).
- The Pi and Jetson images already carry both; see `pi-image/` and
  `jetson-image/` in the cab-radio repo.

A box missing any of these fails at session start with a named error,
never a silent degrade to synthetic bytes — the failure mode this whole
change exists to remove.
