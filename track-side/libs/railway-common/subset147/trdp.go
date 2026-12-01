// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset147

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

// crcTable is the CRC-32C (Castagnoli) polynomial table used for the
// PD telegram trailing checksum.
//
// Why CRC-32C, not FNV-1a: FNV-1a is a non-error-detecting hash —
// fine for hash tables, weak for integrity. CRC-32C (poly 0x1EDC6F41)
// has the proper Hamming-distance guarantees expected of a
// transmission integrity code at this scale and is used in SCTP,
// iSCSI, and the IEC 61375-2-3 Safe Data Layer profile cited by
// Subset-147.
//
// Same caveat as Subset-098: this is a strong, portable default; a
// SIL-rated deployment substitutes the polynomial published in the
// site safety case here, with no other code changes.
var crcTable = crc32.MakeTable(crc32.Castagnoli)

// checksum returns the CRC-32C of data.
func checksum(data []byte) uint32 { return crc32.Checksum(data, crcTable) }

// TRDPVersion is the Train Real-time Data Protocol version supported
// by this scaffold (IEC 61375-2-3). Value 1 matches the baseline
// deployed across current ERTMS / FRMCS networks.
const TRDPVersion uint8 = 1

// TelegramType identifies whether a TRDP packet carries cyclic
// Process Data (PD) or transactional Message Data (MD). Only PD is
// implemented here.
type TelegramType uint8

const (
	TelegramPD TelegramType = 0x50 // Process Data
	TelegramMD TelegramType = 0x4D // Message Data (not implemented)
)

// PDHeader is the Process Data telegram header per IEC 61375-2-3.
// Simplified to the fields a TCMS trackside service needs to route
// and verify a PD telegram; full TRDP carries more fields that are
// not required in the scaffold.
//
//	+---------+------+------+-----------+-----------+-------+
//	| Version | Type |Resv2 | ComID     | SeqNo     | Length|
//	|   1     |  1   |  2   |   4       |   4       |   2   |
//	+---------+------+------+-----------+-----------+-------+
//
// ComID (Communication Identifier) is the PD dataset identifier
// assigned at engineering time. Length is the payload size, in bytes.
type PDHeader struct {
	Version uint8
	Type    TelegramType
	ComID   uint32
	SeqNo   uint32
}

// PDHeaderSize is the fixed on-wire size of PDHeader plus the length
// field that follows it.
const PDHeaderSize = 1 + 1 + 2 + 4 + 4 + 2

// PDTelegram is a full Process Data telegram with a trailing 32-bit
// CRC-32C (Castagnoli) checksum. See crcTable above for the
// rationale and SIL-rated upgrade path.
type PDTelegram struct {
	Header  PDHeader
	Payload []byte
}

// ChecksumSize is the trailing checksum width.
const ChecksumSize = 4

// Encode serialises a PDTelegram onto the wire.
func (p PDTelegram) Encode() []byte {
	if p.Header.Version == 0 {
		p.Header.Version = TRDPVersion
	}
	if p.Header.Type == 0 {
		p.Header.Type = TelegramPD
	}
	size := PDHeaderSize + len(p.Payload) + ChecksumSize
	out := make([]byte, size)
	out[0] = p.Header.Version
	out[1] = byte(p.Header.Type)
	// reserved bytes 2-3 left zero
	binary.BigEndian.PutUint32(out[4:8], p.Header.ComID)
	binary.BigEndian.PutUint32(out[8:12], p.Header.SeqNo)
	binary.BigEndian.PutUint16(out[12:14], uint16(len(p.Payload)))
	copy(out[PDHeaderSize:PDHeaderSize+len(p.Payload)], p.Payload)
	sum := checksum(out[:PDHeaderSize+len(p.Payload)])
	binary.BigEndian.PutUint32(out[size-ChecksumSize:], sum)
	return out
}

// Decode parses a PDTelegram.
func Decode(raw []byte) (PDTelegram, error) {
	if len(raw) < PDHeaderSize+ChecksumSize {
		return PDTelegram{}, fmt.Errorf("subset147: frame too short (%d < %d)", len(raw), PDHeaderSize+ChecksumSize)
	}
	length := int(binary.BigEndian.Uint16(raw[12:14]))
	payloadEnd := PDHeaderSize + length
	if payloadEnd+ChecksumSize > len(raw) {
		return PDTelegram{}, fmt.Errorf("subset147: truncated (need %d, have %d)", payloadEnd+ChecksumSize, len(raw))
	}
	got := binary.BigEndian.Uint32(raw[payloadEnd : payloadEnd+ChecksumSize])
	want := checksum(raw[:payloadEnd])
	if got != want {
		return PDTelegram{}, fmt.Errorf("subset147: checksum mismatch got=0x%08X want=0x%08X", got, want)
	}
	pt := PDTelegram{
		Header: PDHeader{
			Version: raw[0],
			Type:    TelegramType(raw[1]),
			ComID:   binary.BigEndian.Uint32(raw[4:8]),
			SeqNo:   binary.BigEndian.Uint32(raw[8:12]),
		},
		Payload: append([]byte(nil), raw[PDHeaderSize:payloadEnd]...),
	}
	return pt, nil
}

