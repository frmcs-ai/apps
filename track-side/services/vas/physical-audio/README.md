# VAS physical AMR-WB playback

Run amrwb-speaker.sh on the host that owns the controlled loudspeaker. Configure
the VAS with both of these flags:

    -vas-amrwb-jsonl /secure-evidence/CAMPAIGN/vas-amrwb.jsonl
    -vas-amrwb-forward-addr 127.0.0.1:40100

The VAS forwards a packet only after its RTP v2 and RFC 4867 octet-aligned
AMR-WB payload have parsed successfully. The speaker script receives that
validated stream on port 40100, applies an RTP jitter buffer, depacketises and
decodes AMR-WB, sends 16 kHz mono PCM to the exact ALSA output device, and
records the same decoded samples as WAV.

This is a controlled acceptance function. It is deliberately opt-in and never
selects a default speaker silently. Set VAS_AUDIO_OUTPUT_DEVICE,
VAS_AUDIO_OUTPUT_SERIAL, VAS_AUDIO_CAMPAIGN_ID, and
VAS_AUDIO_WITNESS_PHRASE. The complete two-host procedure and evidence
finalizer are under the apps tester at certification/physical-amrwb/README.md.
