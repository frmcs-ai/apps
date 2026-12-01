// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// rtp_shim.go — the CCTV publisher's RTP packetiser now lives in the
// shared mmt-mcx/rtpvideo (RFC 3550 / RFC 6184 / RFC 7798); this file
// keeps the service's names and its pre-MCVideo blind-RTP defaults.
package main

import (
	"io"
	"net"

	"github.com/makemytechnology/mmt-mcx/rtpvideo"
)

// Codec selects the payload format (rtpvideo.Codec).
type Codec = rtpvideo.Codec

const (
	CodecH264 = rtpvideo.CodecH264 // RFC 6184
	CodecH265 = rtpvideo.CodecH265 // RFC 7798
)

// PayloaderConfig is rtpvideo.Config.
type PayloaderConfig = rtpvideo.Config

// RTPProtector applies SRTP after packetisation.
type RTPProtector = rtpvideo.Protector

// RTPPublisher is rtpvideo.Publisher.
type RTPPublisher = rtpvideo.Publisher

// Blind-RTP defaults of this service, as before the MCVideo path: the
// dynamic payload types 97 (H.264) / 96 (H.265) the trackside sink
// expects, 90 kHz clock, 1200-octet payload MTU, 30 fps timestamp
// cadence. The MCVideo path overrides PT, MTU and SSRC from the
// negotiation.
const (
	PayloadTypeH264 = 97
	PayloadTypeH265 = 96
	ClockRateH264   = 90000
	MaxPayload      = 1200
	frameRate       = 30
)

// DefaultConfig returns the blind-RTP configuration for a codec.
func DefaultConfig(c Codec) PayloaderConfig {
	pt := uint8(PayloadTypeH264)
	if c == CodecH265 {
		pt = PayloadTypeH265
	}
	return PayloaderConfig{Codec: c, PayloadType: pt, ClockRate: ClockRateH264, MTU: MaxPayload, FrameRate: frameRate}
}

// NewRTPPublisherWithCodec binds a UDP socket toward the destination.
func NewRTPPublisherWithCodec(sourceID string, source io.ReadCloser, destIP net.IP, destPort int, cfg PayloaderConfig) (*RTPPublisher, error) {
	return rtpvideo.NewPublisher(sourceID, source, destIP, destPort, cfg)
}

// OpenSource opens the Annex-B file or FIFO.
func OpenSource(path string) (io.ReadCloser, error) { return rtpvideo.OpenSource(path) }

func randomRTPIdentifiers() (uint32, uint16, error) { return rtpvideo.RandomIdentifiers() }
