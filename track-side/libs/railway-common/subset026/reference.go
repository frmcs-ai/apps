// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import (
	"fmt"
	"sort"
)

// ReferenceEngine executes deterministic packet semantics for integration,
// interoperability and regression testing. It is deliberately named
// "Reference": braking curves, odometry, fail-safe hardware and a SIL safety
// case belong to a certified EVC/RBC implementation.
type ReferenceEngine struct {
	OperatedVersion   uint8
	LastBalise        *BaliseReference
	MovementAuthority *MovementAuthority
	Links             []Link
	Gradients         []GradientSegment
	StaticSpeeds      []SpeedSegment
	TemporarySpeeds   map[uint8]TemporarySpeedRestriction
	TrackConditions   []TrackCondition
	AnnouncedLoops    map[uint16]LoopAnnouncement
	LastLoop          *LoopHeader
}

type BaliseReference struct {
	NIDCountry, NIDBG uint16
	Linked            bool
}
type Link struct {
	DistanceM                       float64
	NIDCountry, NIDBG               uint16
	Orientation, Reaction, Accuracy uint8
}
type MASection struct {
	LengthM      float64
	TimerSeconds uint16
	TimerStopM   float64
}
type MovementAuthority struct {
	Level                 uint8
	Scale                 uint8
	EndSpeedKPH           float64
	EndTimeoutSeconds     uint16
	Sections              []MASection
	EndSectionM           float64
	EndTimerSeconds       uint16
	EndTimerStartM        float64
	DangerPointM          *float64
	DangerPointReleaseKPH float64
	OverlapStartM         *float64
	OverlapM              float64
	OverlapTimeoutSeconds uint16
	OverlapReleaseKPH     float64
}
type GradientSegment struct {
	DistanceM float64
	Permille  int
}
type SpeedSegment struct {
	DistanceM     float64
	SpeedKPH      float64
	NoRestriction bool
	FrontApplies  bool
}
type TemporarySpeedRestriction struct {
	ID                        uint8
	StartM, LengthM, SpeedKPH float64
	FrontApplies              bool
}
type TrackCondition struct {
	StartM, LengthM float64
	Kind            uint8
}
type LoopAnnouncement struct {
	NIDLoop               uint16
	StartM, LengthM       float64
	Direction, SpreadCode uint8
}

func NewReferenceEngine() *ReferenceEngine {
	return &ReferenceEngine{TemporarySpeeds: map[uint8]TemporarySpeedRestriction{}, AnnouncedLoops: map[uint16]LoopAnnouncement{}}
}

func (e *ReferenceEngine) ApplyBaliseGroup(group BaliseGroup) error {
	if e == nil {
		return fmt.Errorf("subset026: nil reference engine")
	}
	e.LastBalise = &BaliseReference{NIDCountry: group.NIDCountry, NIDBG: group.NIDBG}
	if len(group.Telegrams) != 0 {
		e.LastBalise.Linked = group.Telegrams[0].Header.QLink
	}
	for _, packet := range group.Packets {
		if err := e.ApplyPacket(packet, MediaBalise); err != nil {
			return err
		}
	}
	return nil
}

func (e *ReferenceEngine) ApplyLoopMessage(message LoopMessage) error {
	if err := message.validate(); err != nil {
		return err
	}
	e.LastLoop = &message.Header
	if _, ok := e.AnnouncedLoops[message.Header.NIDLoop]; !ok {
		return fmt.Errorf("subset026: Euroloop %d was not announced by packet 134", message.Header.NIDLoop)
	}
	for _, packet := range message.Packets {
		if err := e.ApplyPacket(packet, MediaLoop); err != nil {
			return err
		}
	}
	return nil
}

func (e *ReferenceEngine) ApplyPacket(packet Packet, medium PacketMedia) error {
	if e == nil {
		return fmt.Errorf("subset026: nil reference engine")
	}
	schema, err := PacketSchemaFor(packet.Direction, packet.ID)
	if err != nil {
		return err
	}
	if !schema.Media.Allows(medium) {
		return fmt.Errorf("subset026: packet %d is not permitted on %s", packet.ID, medium)
	}
	body, err := packet.DecodeBody()
	if err != nil {
		return err
	}
	switch packet.ID {
	case 2:
		if packet.Direction == TrackToTrain {
			e.OperatedVersion = uint8(body.Fields["M_VERSION"])
		}
	case 5:
		return e.applyLinks(body)
	case 12:
		return e.applyMA(1, body)
	case 15:
		return e.applyMA(2, body)
	case 21:
		return e.applyGradients(body)
	case 27:
		return e.applyStaticSpeeds(body)
	case 65:
		return e.applyTSR(body)
	case 66:
		delete(e.TemporarySpeeds, uint8(body.Fields["NID_TSR"]))
	case 68:
		return e.applyTrackConditions(body)
	case 134:
		start, err := scaled(body, "D_LOOP")
		if err != nil {
			return err
		}
		length, err := scaled(body, "L_LOOP")
		if err != nil {
			return err
		}
		id := uint16(body.Fields["NID_LOOP"])
		e.AnnouncedLoops[id] = LoopAnnouncement{NIDLoop: id, StartM: start, LengthM: length, Direction: uint8(body.Fields["Q_LOOPDIR"]), SpreadCode: uint8(body.Fields["Q_SSCODE"])}
	}
	return nil
}

func (e *ReferenceEngine) applyLinks(body PacketBody) error {
	country := uint16(body.Fields["NID_C"])
	if body.Fields["Q_NEWCOUNTRY"] == 0 && e.LastBalise != nil {
		country = e.LastBalise.NIDCountry
	}
	first, err := linkFromBody(body, country, body.Fields["Q_SCALE"])
	if err != nil {
		return err
	}
	links := []Link{first}
	for _, item := range body.Repeats["links"] {
		c := country
		if item.Fields["Q_NEWCOUNTRY"] == 1 {
			c = uint16(item.Fields["NID_C"])
		}
		link, err := linkFromBody(item, c, body.Fields["Q_SCALE"])
		if err != nil {
			return err
		}
		links = append(links, link)
		country = c
	}
	e.Links = links
	return nil
}
func linkFromBody(body PacketBody, country uint16, scale uint64) (Link, error) {
	distance, err := DistanceMetres(scale, body.Fields["D_LINK"])
	if err != nil {
		return Link{}, err
	}
	return Link{DistanceM: distance, NIDCountry: country, NIDBG: uint16(body.Fields["NID_BG"]), Orientation: uint8(body.Fields["Q_LINKORIENTATION"]), Reaction: uint8(body.Fields["Q_LINKREACTION"]), Accuracy: uint8(body.Fields["Q_LOCACC"])}, nil
}

func (e *ReferenceEngine) applyMA(level uint8, body PacketBody) error {
	scale := body.Fields["Q_SCALE"]
	ma := &MovementAuthority{Level: level, Scale: uint8(scale), EndTimeoutSeconds: uint16(body.Fields["T_EMA"])}
	speed, noLimit, err := SpeedKPH(body.Fields["V_EMA"])
	if err != nil || noLimit {
		if err == nil {
			err = fmt.Errorf("subset026: V_EMA cannot be no-restriction")
		}
		return err
	}
	ma.EndSpeedKPH = speed
	for _, item := range body.Repeats["sections"] {
		length, err := DistanceMetres(scale, item.Fields["L_SECTION"])
		if err != nil {
			return err
		}
		section := MASection{LengthM: length}
		if item.Fields["Q_SECTIONTIMER"] == 1 {
			section.TimerSeconds = uint16(item.Fields["T_SECTIONTIMER"])
			section.TimerStopM, err = DistanceMetres(scale, item.Fields["D_SECTIONTIMERSTOPLOC"])
			if err != nil {
				return err
			}
			if section.TimerStopM > section.LengthM {
				return fmt.Errorf("subset026: section timer stop exceeds section length")
			}
		}
		ma.Sections = append(ma.Sections, section)
	}
	ma.EndSectionM, err = DistanceMetres(scale, body.Fields["L_ENDSECTION"])
	if err != nil {
		return err
	}
	if body.Fields["Q_SECTIONTIMER"] == 1 {
		stop, err := DistanceMetres(scale, body.Fields["D_SECTIONTIMERSTOPLOC"])
		if err != nil {
			return err
		}
		if stop > ma.EndSectionM {
			return fmt.Errorf("subset026: end-section timer stop exceeds section length")
		}
	}
	if body.Fields["Q_ENDTIMER"] == 1 {
		ma.EndTimerSeconds = uint16(body.Fields["T_ENDTIMER"])
		ma.EndTimerStartM, err = DistanceMetres(scale, body.Fields["D_ENDTIMERSTARTLOC"])
		if err != nil {
			return err
		}
	}
	if body.Fields["Q_DANGERPOINT"] == 1 {
		value, err := DistanceMetres(scale, body.Fields["D_DP"])
		if err != nil {
			return err
		}
		ma.DangerPointM = &value
		ma.DangerPointReleaseKPH, _, err = SpeedKPH(body.Fields["V_RELEASEDP"])
		if err != nil {
			return err
		}
	}
	if body.Fields["Q_OVERLAP"] == 1 {
		value, err := DistanceMetres(scale, body.Fields["D_STARTOL"])
		if err != nil {
			return err
		}
		ma.OverlapStartM = &value
		ma.OverlapTimeoutSeconds = uint16(body.Fields["T_OL"])
		ma.OverlapM, err = DistanceMetres(scale, body.Fields["D_OL"])
		if err != nil {
			return err
		}
		ma.OverlapReleaseKPH, _, err = SpeedKPH(body.Fields["V_RELEASEOL"])
		if err != nil {
			return err
		}
	}
	e.MovementAuthority = ma
	return nil
}

func (e *ReferenceEngine) applyGradients(body PacketBody) error {
	values := append([]PacketBody{body}, body.Repeats["gradients"]...)
	out := make([]GradientSegment, 0, len(values))
	previous := -1.0
	for _, item := range values {
		distance, err := scaledWith(body, item, "D_GRADIENT")
		if err != nil {
			return err
		}
		if distance < previous {
			return fmt.Errorf("subset026: gradient profile distances are not ordered")
		}
		gradient := int(item.Fields["G_A"])
		if item.Fields["Q_GDIR"] == 0 {
			gradient = -gradient
		}
		out = append(out, GradientSegment{DistanceM: distance, Permille: gradient})
		previous = distance
	}
	e.Gradients = out
	return nil
}

func (e *ReferenceEngine) applyStaticSpeeds(body PacketBody) error {
	values := append([]PacketBody{body}, body.Repeats["profiles"]...)
	out := make([]SpeedSegment, 0, len(values))
	previous := -1.0
	for _, item := range values {
		distance, err := scaledWith(body, item, "D_STATIC")
		if err != nil {
			return err
		}
		if distance < previous {
			return fmt.Errorf("subset026: static speed profile distances are not ordered")
		}
		speed, noLimit, err := SpeedKPH(item.Fields["V_STATIC"])
		if err != nil {
			return err
		}
		out = append(out, SpeedSegment{DistanceM: distance, SpeedKPH: speed, NoRestriction: noLimit, FrontApplies: item.Fields["Q_FRONT"] == 1})
		previous = distance
	}
	e.StaticSpeeds = out
	return nil
}

func (e *ReferenceEngine) applyTSR(body PacketBody) error {
	start, err := scaled(body, "D_TSR")
	if err != nil {
		return err
	}
	length, err := scaled(body, "L_TSR")
	if err != nil {
		return err
	}
	speed, noLimit, err := SpeedKPH(body.Fields["V_TSR"])
	if err != nil {
		return err
	}
	if noLimit {
		return fmt.Errorf("subset026: TSR cannot use no-restriction speed")
	}
	if e.TemporarySpeeds == nil {
		e.TemporarySpeeds = map[uint8]TemporarySpeedRestriction{}
	}
	id := uint8(body.Fields["NID_TSR"])
	e.TemporarySpeeds[id] = TemporarySpeedRestriction{ID: id, StartM: start, LengthM: length, SpeedKPH: speed, FrontApplies: body.Fields["Q_FRONT"] == 1}
	return nil
}

func (e *ReferenceEngine) applyTrackConditions(body PacketBody) error {
	if body.Fields["Q_TRACKINIT"] == 1 {
		e.TrackConditions = nil
		return nil
	}
	values := append([]PacketBody{body}, body.Repeats["conditions"]...)
	out := make([]TrackCondition, 0, len(values))
	for _, item := range values {
		start, err := scaledWith(body, item, "D_TRACKCOND")
		if err != nil {
			return err
		}
		length, err := scaledWith(body, item, "L_TRACKCOND")
		if err != nil {
			return err
		}
		out = append(out, TrackCondition{StartM: start, LengthM: length, Kind: uint8(item.Fields["M_TRACKCOND"])})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartM < out[j].StartM })
	e.TrackConditions = out
	return nil
}

// Clone returns a deep copy suitable for transactional application. A caller
// may apply a complete radio message, balise group, or loop message to the copy
// and publish it only after every packet succeeds.
func (e *ReferenceEngine) Clone() *ReferenceEngine {
	if e == nil {
		return NewReferenceEngine()
	}
	out := *e
	if e.LastBalise != nil {
		value := *e.LastBalise
		out.LastBalise = &value
	}
	if e.MovementAuthority != nil {
		value := *e.MovementAuthority
		value.Sections = append([]MASection(nil), e.MovementAuthority.Sections...)
		if e.MovementAuthority.DangerPointM != nil {
			point := *e.MovementAuthority.DangerPointM
			value.DangerPointM = &point
		}
		if e.MovementAuthority.OverlapStartM != nil {
			point := *e.MovementAuthority.OverlapStartM
			value.OverlapStartM = &point
		}
		out.MovementAuthority = &value
	}
	if e.LastLoop != nil {
		value := *e.LastLoop
		out.LastLoop = &value
	}
	out.Links = append([]Link(nil), e.Links...)
	out.Gradients = append([]GradientSegment(nil), e.Gradients...)
	out.StaticSpeeds = append([]SpeedSegment(nil), e.StaticSpeeds...)
	out.TrackConditions = append([]TrackCondition(nil), e.TrackConditions...)
	out.TemporarySpeeds = make(map[uint8]TemporarySpeedRestriction, len(e.TemporarySpeeds))
	for key, value := range e.TemporarySpeeds {
		out.TemporarySpeeds[key] = value
	}
	out.AnnouncedLoops = make(map[uint16]LoopAnnouncement, len(e.AnnouncedLoops))
	for key, value := range e.AnnouncedLoops {
		out.AnnouncedLoops[key] = value
	}
	return &out
}

func scaled(body PacketBody, key string) (float64, error) {
	return DistanceMetres(body.Fields["Q_SCALE"], body.Fields[key])
}
func scaledWith(root, item PacketBody, key string) (float64, error) {
	return DistanceMetres(root.Fields["Q_SCALE"], item.Fields[key])
}
