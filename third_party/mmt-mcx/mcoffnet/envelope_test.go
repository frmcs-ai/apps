// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"testing"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		env  Envelope
	}{
		{"announcement", Envelope{
			Type: MsgGroupCallAnnouncement, GroupID: "sip:tg-north@mc.example", CallID: "call-1",
			Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example", Seq: 7,
		}},
		{"announcement-emergency", Envelope{
			Type: MsgGroupCallAnnouncement, GroupID: "sip:tg-north@mc.example", CallID: "call-1",
			Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example", Seq: 8,
			Emergency: true,
		}},
		{"announcement-imminent-peril", Envelope{
			Type: MsgGroupCallAnnouncement, GroupID: "sip:tg-north@mc.example", CallID: "call-1",
			Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example", Seq: 9,
			ImminentPeril: true,
		}},
		{"call-end", Envelope{
			Type: MsgGroupCallEnd, GroupID: "sip:tg-north@mc.example", CallID: "call-1",
			Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example",
		}},
		{"floor-request", Envelope{
			Type: MsgFloorControl, GroupID: "sip:tg-north@mc.example", CallID: "call-1",
			Origin: "sip:b@mc.example", ControllerID: "sip:a@mc.example",
			Floor: &mcpttfloor.Message{Subtype: mcpttfloor.FloorRequest, SSRC: 42, Fields: []mcpttfloor.Field{
				mcpttfloor.StringField(mcpttfloor.FieldUserID, "sip:b@mc.example"),
				mcpttfloor.FloorPriorityField(255),
			}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.env.MarshalBinary()
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			got, err := UnmarshalEnvelope(raw)
			if err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.Type != tc.env.Type || got.GroupID != tc.env.GroupID || got.CallID != tc.env.CallID ||
				got.Origin != tc.env.Origin || got.ControllerID != tc.env.ControllerID || got.Seq != tc.env.Seq ||
				got.Emergency != tc.env.Emergency || got.ImminentPeril != tc.env.ImminentPeril {
				t.Fatalf("round trip mismatch: got %+v, want %+v", got, tc.env)
			}
			if tc.env.Floor != nil {
				if got.Floor == nil {
					t.Fatal("floor message lost in round trip")
				}
				if got.Floor.Subtype != tc.env.Floor.Subtype || got.Floor.SSRC != tc.env.Floor.SSRC {
					t.Fatalf("floor message mismatch: got %+v, want %+v", got.Floor, tc.env.Floor)
				}
				raw, ok := got.Floor.First(mcpttfloor.FieldUserID)
				if !ok || string(raw) != "sip:b@mc.example" {
					t.Fatalf("floor FieldUserID = %q, %v", raw, ok)
				}
			}
		})
	}
}

func TestEnvelopeValidateRejectsMissingIdentity(t *testing.T) {
	cases := []struct {
		name string
		env  Envelope
	}{
		{"empty group", Envelope{Type: MsgGroupCallEnd, CallID: "c", Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example"}},
		{"empty call id", Envelope{Type: MsgGroupCallEnd, GroupID: "sip:g@mc.example", Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example"}},
		{"empty origin", Envelope{Type: MsgGroupCallEnd, GroupID: "sip:g@mc.example", CallID: "c", ControllerID: "sip:a@mc.example"}},
		{"empty controller", Envelope{Type: MsgGroupCallEnd, GroupID: "sip:g@mc.example", CallID: "c", Origin: "sip:a@mc.example"}},
		{"unknown type", Envelope{Type: 99, GroupID: "sip:g@mc.example", CallID: "c", Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example"}},
		{"floor-control without floor message", Envelope{Type: MsgFloorControl, GroupID: "sip:g@mc.example", CallID: "c", Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example"}},
		{"announcement with floor message", Envelope{Type: MsgGroupCallAnnouncement, GroupID: "sip:g@mc.example", CallID: "c", Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example", Floor: &mcpttfloor.Message{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.env.MarshalBinary(); err == nil {
				t.Fatal("expected a validation error, got none")
			}
		})
	}
}

func TestUnmarshalEnvelopeRejectsShortAndWrongVersion(t *testing.T) {
	if _, err := UnmarshalEnvelope(nil); err != ErrShortFrame {
		t.Fatalf("nil frame: %v", err)
	}
	if _, err := UnmarshalEnvelope([]byte{1, 2, 3}); err != ErrShortFrame {
		t.Fatalf("short frame: %v", err)
	}
	env := Envelope{Type: MsgGroupCallEnd, GroupID: "sip:g@mc.example", CallID: "c", Origin: "sip:a@mc.example", ControllerID: "sip:a@mc.example"}
	raw, err := env.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	raw[0] = envelopeVersion + 1
	if _, err := UnmarshalEnvelope(raw); err == nil {
		t.Fatal("expected an unsupported-version error")
	}
}
