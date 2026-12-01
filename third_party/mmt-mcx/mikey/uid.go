// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

// UIDSize is the size of a MIKEY-SAKKE UID: the full 256-bit SHA-256
// output is the identifier (TS 33.180 F.2.1.1).
const UIDSize = sha256.Size

// uidFixedString is P0 of TS 33.180 F.2.1.1, a fixed 15-character
// string.
const uidFixedString = "MIKEY-SAKKE-UID"

// ntpEpochOffset is the number of seconds between 0h 1 January 1900
// (the NTP epoch used by TS 33.180 F.2.1.1 for TIME and P4) and the
// Unix epoch.
const ntpEpochOffset = 2208988800

// NTPSeconds converts t to whole seconds since 0h on 1 January 1900,
// the TIME term of TS 33.180 F.2.1.1 and the integer part of a MIKEY
// NTP-UTC timestamp (RFC 3830 §6.6, TS type 0).
func NTPSeconds(t time.Time) uint64 {
	return uint64(t.Unix() + ntpEpochOffset)
}

// NTPTimestamp renders t as the 64-bit NTP-UTC value carried in the
// MIKEY T payload (RFC 3830 §6.6, TS type 0): seconds since 1900 in
// the high 32 bits, binary fraction in the low 32 bits.
func NTPTimestamp(t time.Time) uint64 {
	secs := NTPSeconds(t)
	frac := uint64(t.Nanosecond()) << 32 / 1_000_000_000
	return secs<<32 | frac
}

// NTPTimestampTime is the inverse of NTPTimestamp (fraction rounded
// down to nanoseconds).
func NTPTimestampTime(ts uint64) time.Time {
	secs := int64(ts>>32) - ntpEpochOffset
	nanos := int64((ts & 0xffffffff) * 1_000_000_000 >> 32)
	return time.Unix(secs, nanos).UTC()
}

// KeyPeriodNo is P5 of TS 33.180 F.2.1.1: the current key period
// number since 0h on 1 January 1900,
//
//	P5 = Floor((TIME − P4) / P3)
//
// where TIME is in NTP seconds, P3 the key period length and P4 the
// key period offset (UserKeyPeriod and UserKeyOffset of the KMS
// certificate, TS 33.180 Table D.3.2.2-1). P4 shall be less than P3;
// a TIME before the first period is an error, never period zero.
func KeyPeriodNo(keyPeriod, keyOffset uint32, ntpSeconds uint64) (uint64, error) {
	if keyPeriod == 0 {
		return 0, errors.New("mikey: key period length (P3) must be positive")
	}
	if keyOffset >= keyPeriod {
		return 0, fmt.Errorf("mikey: key period offset %d must be less than the key period length %d (TS 33.180 F.2.1.1)", keyOffset, keyPeriod)
	}
	if ntpSeconds < uint64(keyOffset) {
		return 0, fmt.Errorf("mikey: TIME %d precedes the first key period (offset %d)", ntpSeconds, keyOffset)
	}
	return (ntpSeconds - uint64(keyOffset)) / uint64(keyPeriod), nil
}

// UID generates the 256-bit MIKEY-SAKKE UID of TS 33.180 F.2.1.1 for
// an MC service identifier (MCPTT ID, MCVideo ID or MCData ID) under
// the KMS identified by kmsIdentifier, at NTP time ntpSeconds.
//
// The hash input S is the TS 33.220 clause B.2 encoding
//
//	S = FC || P0 || L0 || P1 || L1 || P2 || L2 || P3 || L3 || P4 || L4 || P5 || L5
//
// with FC = 0x00 (a dummy value, F.2.1.1 NOTE 1), the strings as their
// octets, the integers P3/P4/P5 as minimal big-endian octet strings
// and each Li a two-octet length — exactly as the worked example in
// F.2.1.2 pins them (L3 = 3 for 2592000, L4 = 1 for 0, L5 = 2 for
// 1388). The full SHA-256 output is the identifier ('ID' in RFC 6507,
// 'a'/'b' in RFC 6508); UIDBase64 gives the transport form.
func UID(identifier, kmsIdentifier string, keyPeriod, keyOffset uint32, ntpSeconds uint64) ([UIDSize]byte, error) {
	var out [UIDSize]byte
	if identifier == "" {
		return out, errors.New("mikey: UID identifier (P1) is empty")
	}
	if kmsIdentifier == "" {
		return out, errors.New("mikey: UID KMS identifier (P2) is empty")
	}
	periodNo, err := KeyPeriodNo(keyPeriod, keyOffset, ntpSeconds)
	if err != nil {
		return out, err
	}
	s := make([]byte, 0, 1+len(uidFixedString)+len(identifier)+len(kmsIdentifier)+32)
	s = append(s, 0x00) // FC
	s = appendParam(s, []byte(uidFixedString))
	s = appendParam(s, []byte(identifier))
	s = appendParam(s, []byte(kmsIdentifier))
	s = appendParam(s, encodeUint(uint64(keyPeriod)))
	s = appendParam(s, encodeUint(uint64(keyOffset)))
	s = appendParam(s, encodeUint(periodNo))
	return sha256.Sum256(s), nil
}

// UIDBase64 is the base64 form of a UID, the encoding TS 33.180
// F.2.1.1 prescribes for carrying it (e.g. KmsKeySet UserID).
func UIDBase64(uid [UIDSize]byte) string {
	return base64.StdEncoding.EncodeToString(uid[:])
}

// appendParam appends Pi followed by its two-octet length Li
// (TS 33.220 B.2 as applied in TS 33.180 F.2.1.2).
func appendParam(s, p []byte) []byte {
	s = append(s, p...)
	return append(s, byte(len(p)>>8), byte(len(p)))
}

// encodeUint is the integer encoding of TS 33.220 B.2 as pinned by the
// TS 33.180 F.2.1.2 example: the minimal big-endian octet string, with
// zero encoded as a single 0x00 octet.
func encodeUint(v uint64) []byte {
	if v == 0 {
		return []byte{0x00}
	}
	var buf [8]byte
	i := 8
	for v > 0 {
		i--
		buf[i] = byte(v)
		v >>= 8
	}
	return buf[i:]
}
