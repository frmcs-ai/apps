// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import "fmt"

// RFC 2198 §3 header-block field widths: 7 bits of block payload
// type, 14 bits of timestamp offset, 10 bits of block length — so
// 1023 octets is the largest a non-primary block may be, and 16383
// RTP timestamp ticks is the oldest a redundant generation may be.
const (
	redMaxPayloadType     = 0x7F
	redMaxTimestampOffset = 0x3FFF
	redMaxBlockLength     = 0x3FF
)

// Block is one generation of an RFC 2198 redundant RTP payload: either
// the current (primary) data or an older, redundant copy of a
// previously sent primary carried alongside it. TimestampOffset is the
// number of RTP timestamp ticks this block's original transmission
// predates the packet's own RTP timestamp by (RFC 2198 §3: "offset of
// timestamp of this block relative to timestamp given in RTP header");
// it is meaningless, and left 0, for the primary block, whose own
// timestamp is the packet's RTP timestamp.
type Block struct {
	PayloadType     uint8
	TimestampOffset uint32
	Data            []byte
}

func (b Block) validateAsRedundant(index int) error {
	if b.PayloadType > redMaxPayloadType {
		return fmt.Errorf("rtt: RED block %d payload type %d exceeds the RFC 2198 §3 7-bit field", index, b.PayloadType)
	}
	if b.TimestampOffset > redMaxTimestampOffset {
		return fmt.Errorf("rtt: RED block %d timestamp offset %d exceeds the RFC 2198 §3 14-bit field (%d ticks max); send more often or carry fewer generations",
			index, b.TimestampOffset, redMaxTimestampOffset)
	}
	if len(b.Data) > redMaxBlockLength {
		return fmt.Errorf("rtt: RED block %d of %d octets exceeds the RFC 2198 §3 10-bit block-length field (%d max)", index, len(b.Data), redMaxBlockLength)
	}
	return nil
}

// EncodeRED builds an RFC 2198 §3 redundant payload: a 4-octet header
// (F=1, 7-bit block PT, 14-bit timestamp offset, 10-bit block length)
// for every block but the last, then a 1-octet header (F=0, 7-bit
// block PT only — "the header for the primary (final) block comprises
// only a zero F bit, and the block payload type information") for the
// last block, followed by every block's data in the same order as its
// header. blocks must already be ordered oldest redundant generation
// first with the primary last: only the caller knows which block is
// primary, so EncodeRED never reorders them.
func EncodeRED(blocks []Block) ([]byte, error) {
	if len(blocks) == 0 {
		return nil, fmt.Errorf("rtt: RED payload needs at least the primary block (RFC 2198 §3)")
	}
	redundant := blocks[:len(blocks)-1]
	primary := blocks[len(blocks)-1]
	for i, b := range redundant {
		if err := b.validateAsRedundant(i); err != nil {
			return nil, err
		}
	}
	if primary.PayloadType > redMaxPayloadType {
		return nil, fmt.Errorf("rtt: RED primary block payload type %d exceeds the RFC 2198 §3 7-bit field", primary.PayloadType)
	}
	out := make([]byte, 0, 4*len(redundant)+1+len(primary.Data))
	for _, b := range redundant {
		v := uint32(b.TimestampOffset&redMaxTimestampOffset)<<10 | uint32(len(b.Data)&redMaxBlockLength)
		out = append(out, 0x80|b.PayloadType, byte(v>>16), byte(v>>8), byte(v))
	}
	out = append(out, primary.PayloadType&redMaxPayloadType) // F=0: last header, no offset/length
	for _, b := range redundant {
		out = append(out, b.Data...)
	}
	out = append(out, primary.Data...)
	return out, nil
}

// DecodeRED parses an RFC 2198 §3 redundant payload into its blocks,
// oldest redundant generation first and the primary — whose header
// carries no timestamp offset or length, so TimestampOffset is left 0
// and its Data runs to the end of the payload — last.
func DecodeRED(payload []byte) ([]Block, error) {
	type hdr struct {
		last   bool
		pt     uint8
		offset uint32
		length int
	}
	var headers []hdr
	off := 0
	for {
		if off >= len(payload) {
			return nil, fmt.Errorf("rtt: RED payload truncated in the header block sequence (RFC 2198 §3)")
		}
		f := payload[off]&0x80 != 0
		pt := payload[off] & redMaxPayloadType
		if !f {
			headers = append(headers, hdr{last: true, pt: pt})
			off++
			break
		}
		if off+4 > len(payload) {
			return nil, fmt.Errorf("rtt: RED payload truncated in a 4-octet redundant header (RFC 2198 §3)")
		}
		v := uint32(payload[off+1])<<16 | uint32(payload[off+2])<<8 | uint32(payload[off+3])
		headers = append(headers, hdr{pt: pt, offset: v >> 10, length: int(v & redMaxBlockLength)})
		off += 4
	}
	blocks := make([]Block, len(headers))
	for i, h := range headers {
		n := h.length
		if h.last {
			n = len(payload) - off // the primary runs to the end of the packet (RFC 2198 §3)
		}
		if n < 0 || off+n > len(payload) {
			return nil, fmt.Errorf("rtt: RED block %d claims %d octets past the end of the payload (RFC 2198 §3)", i, n)
		}
		blocks[i] = Block{PayloadType: h.pt, TimestampOffset: h.offset, Data: append([]byte(nil), payload[off:off+n]...)}
		off += n
	}
	return blocks, nil
}
