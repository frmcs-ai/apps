// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mikey

import (
	"encoding/hex"
	"testing"
	"time"
)

// TestUID_KnownAnswer_F212 pins the worked example of TS 33.180
// F.2.1.2: sip:user@example.org under kms.example.org, 4-week key
// period (2592000 s), offset 0, at 2014-01-26T10:07:14Z (NTP
// 3599719634, period 1388).
func TestUID_KnownAnswer_F212(t *testing.T) {
	at := time.Date(2014, 1, 26, 10, 7, 14, 0, time.UTC)
	if got := NTPSeconds(at); got != 3599719634 {
		t.Fatalf("NTPSeconds = %d, want 3599719634", got)
	}
	period, err := KeyPeriodNo(2592000, 0, 3599719634)
	if err != nil || period != 1388 {
		t.Fatalf("KeyPeriodNo = %d, %v; want 1388", period, err)
	}
	uid, err := UID("sip:user@example.org", "kms.example.org", 2592000, 0, 3599719634)
	if err != nil {
		t.Fatal(err)
	}
	if got := UIDBase64(uid); got != "OoH7FMOx0P5DycV3EE1VptgXiL/S8JdDxFV3RqWgNTs=" {
		t.Fatalf("UID = %s, want the F.2.1.2 value", got)
	}
}

// TestUID_HashInput pins the exact S string of F.2.1.2 (the hex the
// clause prints), so the encoding — value then two-octet length,
// minimal big-endian integers, zero as one octet — is fixed
// independently of the hash.
func TestUID_HashInput(t *testing.T) {
	want, _ := hex.DecodeString("004d494b45592d53414b4b452d554944000f7369703a75736572406578616d706c652e6f726700146b6d732e6578616d706c652e6f7267000f278d000003000001056c0002")
	s := []byte{0x00}
	s = appendParam(s, []byte(uidFixedString))
	s = appendParam(s, []byte("sip:user@example.org"))
	s = appendParam(s, []byte("kms.example.org"))
	s = appendParam(s, encodeUint(2592000))
	s = appendParam(s, encodeUint(0))
	s = appendParam(s, encodeUint(1388))
	if hex.EncodeToString(s) != hex.EncodeToString(want) {
		t.Fatalf("S =\n%x\nwant\n%x", s, want)
	}
}

func TestKeyPeriodNo_Rejections(t *testing.T) {
	if _, err := KeyPeriodNo(0, 0, 1); err == nil {
		t.Fatal("zero period must be rejected")
	}
	if _, err := KeyPeriodNo(100, 100, 1000); err == nil {
		t.Fatal("offset >= period must be rejected")
	}
	if _, err := KeyPeriodNo(100, 50, 10); err == nil {
		t.Fatal("TIME before the first period must be rejected")
	}
	if _, err := UID("", "kms", 100, 0, 1000); err == nil {
		t.Fatal("empty identifier must be rejected")
	}
	if _, err := UID("sip:a@b", "", 100, 0, 1000); err == nil {
		t.Fatal("empty KMS identifier must be rejected")
	}
}

func TestNTPTimestamp_RoundTrip(t *testing.T) {
	at := time.Date(2026, 9, 3, 12, 0, 0, 500_000_000, time.UTC)
	ts := NTPTimestamp(at)
	if ts>>32 != NTPSeconds(at) {
		t.Fatalf("seconds part mismatch")
	}
	back := NTPTimestampTime(ts)
	if back.Unix() != at.Unix() || back.Nanosecond() < 499_000_000 || back.Nanosecond() > 500_000_000 {
		t.Fatalf("round trip = %v, want ≈ %v", back, at)
	}
}
