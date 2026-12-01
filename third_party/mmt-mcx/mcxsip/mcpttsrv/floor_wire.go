// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcpttsrv

import (
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"log"
	"net"
	"sync"
	"time"

	"github.com/makemytechnology/mmt-mcx/mcpttfloor"
)

type floorBinding struct {
	CallID       string
	Participant  string
	Remote       *net.UDPAddr
	ReceiveSSRC  uint32 // SSRC allocated by VAS; received packets carry it
	TransmitSSRC uint32 // SSRC allocated by client; VAS sends it
	AudioSSRC    uint32
	Queueing     bool
}

type floorRTCPServer struct {
	mu       sync.RWMutex
	conn     *net.UDPConn
	ctl      *FloorController
	logger   *log.Logger
	byRXSSRC map[uint32]*floorBinding
	byAudio  map[uint32]*floorBinding
	byCall   map[string]map[string]*floorBinding
	packets  uint64
	rejected uint64
}

func startFloorRTCPServer(ctx context.Context, logger *log.Logger, host string, port int, ctl *FloorController) (*floorRTCPServer, error) {
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("MCPTT floor RTCP bind %s: %w", addr, err)
	}
	s := &floorRTCPServer{
		conn: conn, ctl: ctl, logger: logger,
		byRXSSRC: make(map[uint32]*floorBinding),
		byAudio:  make(map[uint32]*floorBinding),
		byCall:   make(map[string]map[string]*floorBinding),
	}
	go s.serve(ctx)
	return s, nil
}

func allocatedFloorSSRC(callID, participant string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(callID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(participant))
	v := h.Sum32()
	if v == 0 {
		return 1
	}
	return v
}

func (s *floorRTCPServer) Register(callID, participant string, remoteIP net.IP, remotePort int, clientReceiveSSRC, audioSSRC uint32, queueing bool) uint32 {
	serverReceiveSSRC := allocatedFloorSSRC(callID, participant)
	b := &floorBinding{
		CallID: callID, Participant: participant,
		Remote:      &net.UDPAddr{IP: append(net.IP(nil), remoteIP...), Port: remotePort},
		ReceiveSSRC: serverReceiveSSRC, TransmitSSRC: clientReceiveSSRC,
		AudioSSRC: audioSSRC, Queueing: queueing,
	}
	s.mu.Lock()
	if prior := s.byRXSSRC[serverReceiveSSRC]; prior != nil && prior.CallID != callID {
		// The FNV collision is made deterministic instead of silently
		// multiplexing two communications onto one RTCP SSRC.
		for s.byRXSSRC[serverReceiveSSRC] != nil {
			serverReceiveSSRC++
		}
		b.ReceiveSSRC = serverReceiveSSRC
	}
	s.byRXSSRC[b.ReceiveSSRC] = b
	if audioSSRC != 0 {
		s.byAudio[audioSSRC] = b
	}
	if s.byCall[callID] == nil {
		s.byCall[callID] = make(map[string]*floorBinding)
	}
	s.byCall[callID][participant] = b
	s.mu.Unlock()
	s.ctl.SetSSRC(callID, participant, b.ReceiveSSRC, audioSSRC)
	return b.ReceiveSSRC
}

func (s *floorRTCPServer) RemoveCall(callID string) {
	s.mu.Lock()
	for _, b := range s.byCall[callID] {
		delete(s.byRXSSRC, b.ReceiveSSRC)
		if b.AudioSSRC != 0 {
			delete(s.byAudio, b.AudioSSRC)
		}
	}
	delete(s.byCall, callID)
	s.mu.Unlock()
}

func (s *floorRTCPServer) ObserveRTP(audioSSRC uint32, now time.Time) bool {
	s.mu.RLock()
	b := s.byAudio[audioSSRC]
	hasMediaBindings := len(s.byAudio) != 0
	s.mu.RUnlock()
	if b == nil {
		// Audio-only sessions do not negotiate an MCPTT floor channel and
		// remain valid RTP/AMR-WB calls. Once any audio SSRC is explicitly
		// bound to floor control, unknown SSRCs fail closed.
		return !hasMediaBindings
	}
	return s.ctl.ReceiveMedia(b.CallID, b.Participant, now)
}

func (s *floorRTCPServer) serve(ctx context.Context) {
	go func() {
		<-ctx.Done()
		_ = s.conn.Close()
	}()
	go s.timerLoop(ctx)
	buf := make([]byte, 65535)
	for {
		n, from, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Printf("MCPTT floor RTCP read: %v", err)
			}
			return
		}
		ssrc, ok := mcpttfloor.PeekSSRC(buf[:n])
		if !ok {
			s.markRejected()
			s.logger.Printf("MCPTT floor reject from %s: not an MCPT RTCP APP packet", from)
			continue
		}
		s.mu.RLock()
		b := s.byRXSSRC[ssrc]
		s.mu.RUnlock()
		if b == nil || !b.Remote.IP.Equal(from.IP) {
			s.markRejected()
			s.logger.Printf("MCPTT floor unknown SSRC=%d from=%s", ssrc, from)
			continue
		}
		msg, err := s.parseInbound(buf[:n])
		if err != nil {
			s.markRejected()
			s.logger.Printf("MCPTT floor reject call=%s participant=%s from %s: %v", b.CallID, b.Participant, from, err)
			continue
		}
		s.mu.Lock()
		s.packets++
		s.mu.Unlock()
		s.handle(b, msg)
	}
}

func (s *floorRTCPServer) markRejected() {
	s.mu.Lock()
	s.rejected++
	s.mu.Unlock()
}

func (s *floorRTCPServer) handle(b *floorBinding, msg mcpttfloor.Message) {
	switch msg.Subtype.Base() {
	case mcpttfloor.FloorRequest:
		result := s.ctl.RequestFloorAt(b.CallID, b.Participant, int(msg.Priority()), time.Now())
		switch result.Decision {
		case floorGranted:
			s.sendGranted(b, msg.Priority())
			s.broadcastTaken(b.CallID, b.Participant)
		case floorQueued:
			s.sendQueuePosition(b, result.QueuePosition, msg.Priority())
		case floorPreempting:
			s.sendQueuePosition(b, result.QueuePosition, msg.Priority())
			if old := s.binding(b.CallID, result.Revoke); old != nil {
				s.send(old, mcpttfloor.Message{Subtype: mcpttfloor.FloorRevoke, SSRC: old.TransmitSSRC, Fields: []mcpttfloor.Field{mcpttfloor.RejectCauseField(4, "Media Burst pre-empted")}})
			}
		case floorDenied:
			s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorDeny, SSRC: b.TransmitSSRC, Fields: []mcpttfloor.Field{mcpttfloor.RejectCauseField(result.RejectCause, "")}})
		}
	case mcpttfloor.FloorRelease:
		newHolder := s.ctl.ReleaseFloor(b.CallID, b.Participant)
		if msg.AckRequired {
			s.sendAck(b, mcpttfloor.FloorRelease)
		}
		if newHolder == "" {
			s.broadcastIdle(b.CallID)
		} else if next := s.binding(b.CallID, newHolder); next != nil {
			s.sendGranted(next, uint8(s.priority(b.CallID, newHolder)))
			s.broadcastTaken(b.CallID, newHolder)
		}
	case mcpttfloor.FloorQueuePositionRequest:
		pos := s.ctl.QueuePosition(b.CallID, b.Participant)
		if pos == 0 {
			pos = 254
		}
		s.sendQueuePosition(b, pos, uint8(s.priority(b.CallID, b.Participant)))
	case mcpttfloor.UnicastMediaFlowControl:
		s.ctl.SetMediaEnabled(b.CallID, b.Participant, msg.MediaFlowResume())
		if msg.AckRequired {
			s.sendAck(b, mcpttfloor.UnicastMediaFlowControl)
		}
	case mcpttfloor.FloorAck:
		// Acknowledgements make the delivery observable; retry policy is
		// maintained by T20 in the controller.
	default:
		s.markRejected()
	}
}

func (s *floorRTCPServer) binding(callID, participant string) *floorBinding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byCall[callID][participant]
}

func (s *floorRTCPServer) priority(callID, participant string) int {
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	if c := s.ctl.calls[callID]; c != nil && c.members[participant] != nil {
		return c.members[participant].Priority
	}
	return priorityNormal
}

func (s *floorRTCPServer) sendGranted(b *floorBinding, priority uint8) {
	audioSSRC := b.AudioSSRC
	if audioSSRC == 0 {
		audioSSRC = b.ReceiveSSRC ^ 0xa5a5a5a5
		b.AudioSSRC = audioSSRC
		s.mu.Lock()
		s.byAudio[audioSSRC] = b
		s.mu.Unlock()
		s.ctl.SetSSRC(b.CallID, b.Participant, b.ReceiveSSRC, audioSSRC)
	}
	fields := []mcpttfloor.Field{
		mcpttfloor.DurationField(30), mcpttfloor.GrantedAudioSSRCField(audioSSRC), mcpttfloor.FloorPriorityField(priority),
	}
	if bc, _ := s.ctl.IsBroadcast(b.CallID); bc {
		fields = append(fields, floorIndicatorBroadcast()) // TS 24.380 8.2.3.15 bit B
	}
	s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorGranted, AckRequired: true, SSRC: b.TransmitSSRC, Fields: fields})
}

// floorIndicatorBroadcast is the Floor Indicator field (TS 24.380
// 8.2.3.15) with the B bit (broadcast group call) set: a 16-bit map
// A..P left to right.
func floorIndicatorBroadcast() mcpttfloor.Field {
	return mcpttfloor.Field{ID: mcpttfloor.FieldFloorIndicator, Value: []byte{0x40, 0x00}}
}

func (s *floorRTCPServer) sendQueuePosition(b *floorBinding, pos int, priority uint8) {
	if pos < 0 || pos > 255 {
		pos = 255
	}
	s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorQueuePositionInfo, SSRC: b.TransmitSSRC, Fields: []mcpttfloor.Field{mcpttfloor.QueueInfoField(uint8(pos), priority)}})
}

func (s *floorRTCPServer) sendAck(b *floorBinding, subtype mcpttfloor.Subtype) {
	s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorAck, SSRC: b.TransmitSSRC, Fields: []mcpttfloor.Field{
		mcpttfloor.Uint16Field(mcpttfloor.FieldSource, 2),
		{ID: mcpttfloor.FieldMessageType, Value: []byte{byte(subtype.Base()), 0}},
	}})
}

func (s *floorRTCPServer) broadcastIdle(callID string) {
	seq := s.ctl.nextSequence(callID)
	s.forCall(callID, func(b *floorBinding) {
		s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorIdle, SSRC: b.TransmitSSRC, Fields: []mcpttfloor.Field{mcpttfloor.Uint16Field(mcpttfloor.FieldMessageSequence, seq)}})
	})
}

func (s *floorRTCPServer) broadcastTaken(callID, holder string) {
	seq := s.ctl.nextSequence(callID)
	h := s.binding(callID, holder)
	if h == nil {
		return
	}
	bc, _ := s.ctl.IsBroadcast(callID)
	s.forCall(callID, func(b *floorBinding) {
		if b.Participant == holder {
			return
		}
		permission := uint16(1)
		if bc {
			permission = 0 // TS 24.380 6.3.4.x: broadcast group call — no permission to request the floor
		}
		fields := []mcpttfloor.Field{
			mcpttfloor.StringField(mcpttfloor.FieldGrantedIdentity, holder),
			mcpttfloor.Uint16Field(mcpttfloor.FieldPermission, permission),
			mcpttfloor.Uint16Field(mcpttfloor.FieldMessageSequence, seq),
			mcpttfloor.GrantedAudioSSRCField(h.AudioSSRC),
		}
		if bc {
			fields = append(fields, floorIndicatorBroadcast())
		}
		s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorTaken, SSRC: b.TransmitSSRC, Fields: fields})
	})
}

func (s *floorRTCPServer) forCall(callID string, fn func(*floorBinding)) {
	s.mu.RLock()
	list := make([]*floorBinding, 0, len(s.byCall[callID]))
	for _, b := range s.byCall[callID] {
		list = append(list, b)
	}
	s.mu.RUnlock()
	for _, b := range list {
		fn(b)
	}
}

// parseInbound authenticates and decodes a received floor-control
// packet (TS 33.180 clause 7.6): under the "off" e2e policy it is
// plain RTCP APP; whenever a call is end-to-end keyed its floor
// control must be SRTCP-protected, and this refuses (never silently
// accepts in the clear) a packet for which no SRTCP context is
// available.
func (s *floorRTCPServer) parseInbound(raw []byte) (mcpttfloor.Message, error) {
	if e2eRef == nil {
		return mcpttfloor.Parse(raw)
	}
	ctx, err := e2eRef.rxFloorContext(raw)
	if err != nil {
		return mcpttfloor.Message{}, fmt.Errorf("floor control requires SRTCP and none is available: %w", err)
	}
	return mcpttfloor.ParseSecure(raw, ctx)
}

// marshalOutbound is the send-side counterpart of parseInbound: it
// refuses to fall back to the cleartext wire format when the call is
// end-to-end keyed and no SRTCP context can be found for it.
func (s *floorRTCPServer) marshalOutbound(b *floorBinding, msg mcpttfloor.Message) ([]byte, error) {
	if e2eRef == nil {
		return msg.MarshalBinary()
	}
	ctx, err := e2eRef.txFloorContext(b.CallID)
	if err != nil {
		return nil, fmt.Errorf("floor control requires SRTCP and none is available: %w", err)
	}
	return msg.MarshalSecure(ctx)
}

func (s *floorRTCPServer) send(b *floorBinding, msg mcpttfloor.Message) {
	wire, err := s.marshalOutbound(b, msg)
	if err != nil {
		s.logger.Printf("MCPTT floor encode call=%s participant=%s: %v", b.CallID, b.Participant, err)
		return
	}
	if _, err := s.conn.WriteToUDP(wire, b.Remote); err != nil {
		s.logger.Printf("MCPTT floor send call=%s participant=%s: %v", b.CallID, b.Participant, err)
	}
}

func (s *floorRTCPServer) timerLoop(ctx context.Context) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			for _, ev := range s.ctl.Tick(now) {
				switch ev.Type {
				case "T2":
					if b := s.binding(ev.CallID, ev.Participant); b != nil {
						s.send(b, mcpttfloor.Message{Subtype: mcpttfloor.FloorRevoke, SSRC: b.TransmitSSRC, Fields: []mcpttfloor.Field{mcpttfloor.RejectCauseField(ev.Cause, "Media burst too long")}})
					}
				case "T20":
					if b := s.binding(ev.CallID, ev.Participant); b != nil {
						s.sendGranted(b, uint8(s.priority(ev.CallID, ev.Participant)))
					}
				default:
					if ev.NewHolder == "" {
						s.broadcastIdle(ev.CallID)
					} else if b := s.binding(ev.CallID, ev.NewHolder); b != nil {
						s.sendGranted(b, uint8(s.priority(ev.CallID, ev.NewHolder)))
						s.broadcastTaken(ev.CallID, ev.NewHolder)
					}
				}
			}
		}
	}
}

func (s *floorRTCPServer) Snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{
		"ready": true, "listen": s.conn.LocalAddr().String(),
		"bindings": len(s.byRXSSRC), "packets": s.packets, "rejected": s.rejected,
	}
}

func uint32Field(v []byte) uint32 {
	if len(v) < 4 {
		return 0
	}
	return binary.BigEndian.Uint32(v)
}
