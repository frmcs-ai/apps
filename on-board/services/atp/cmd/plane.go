// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset037"
)

// UPlane is the Subset-037-3 application-plane I/O socket for a
// single ATP session. Lifecycle:
//
//	openSessionFinalAnswerNotif Success → UPlane.Start(localIP)
//	  → binds UDP on localAppIPAddress:-atp-uplane-port
//	  → recv loop decodes subset037 PDUs + calls bearer.OnRx
//	  → app layer drives Send() when it has MAs / reports to emit
//	sessionClosureNotif → UPlane.Stop()
//
// The chosen UDP port is deliberately static for the scaffold — a
// real deployment either negotiates it via SDP (deferred) or uses
// the FRMCS pre-established profile table from SRS §19.
type UPlane struct {
	sessionID string
	conn      *net.UDPConn
	peerAddr  *net.UDPAddr

	mu      sync.Mutex
	running bool
	stopCh  chan struct{}
	txSeq   uint32
	rxCount int
	txCount int
	lastRx  time.Time
}

// StartUPlane binds a UDP socket on localIP:localPort and dials the
// destination (the RBC's destApplicationIPAddress from the OB_APP
// session), then spawns the recv loop.
func StartUPlane(sessionID string, localIP net.IP, localPort int, destIP net.IP, destPort int, onPDU func(sessionID string, pdu subset037.PDU)) (*UPlane, error) {
	laddr := &net.UDPAddr{IP: localIP, Port: localPort}
	conn, err := net.ListenUDP("udp", laddr)
	if err != nil {
		return nil, fmt.Errorf("bind %v: %w", laddr, err)
	}
	p := &UPlane{
		sessionID: sessionID,
		conn:      conn,
		peerAddr:  &net.UDPAddr{IP: destIP, Port: destPort},
		stopCh:    make(chan struct{}),
		running:   true,
	}
	go p.recvLoop(onPDU)
	return p, nil
}

// Send frames payload as a Subset-037-3 DATA PDU and writes it on
// the socket. The sequence number is auto-incremented per direction
// (§4 header semantics).
func (p *UPlane) Send(payload []byte, highPriority bool) error {
	p.mu.Lock()
	p.txSeq++
	seq := p.txSeq
	p.mu.Unlock()

	typ := subset037.PDUData
	if highPriority {
		typ = subset037.PDUHPData
	}
	pdu := subset037.PDU{
		Header:  subset037.Header{Type: typ, SeqNo: seq},
		Payload: payload,
	}
	if _, err := p.conn.WriteToUDP(pdu.Encode(), p.peerAddr); err != nil {
		return err
	}
	p.mu.Lock()
	p.txCount++
	p.mu.Unlock()
	return nil
}

// Stop closes the socket and tears down the recv loop.
func (p *UPlane) Stop() {
	p.mu.Lock()
	if !p.running {
		p.mu.Unlock()
		return
	}
	p.running = false
	close(p.stopCh)
	p.mu.Unlock()
	_ = p.conn.Close()
}

// Stats exposes counters for /status.
func (p *UPlane) Stats() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]any{
		"session_id": p.sessionID,
		"peer":       p.peerAddr.String(),
		"tx_frames":  p.txCount,
		"rx_frames":  p.rxCount,
		"tx_seq":     p.txSeq,
		"last_rx":    p.lastRx.Format(time.RFC3339),
	}
}

func (p *UPlane) recvLoop(onPDU func(string, subset037.PDU)) {
	buf := make([]byte, 64<<10)
	for {
		_ = p.conn.SetReadDeadline(time.Now().Add(time.Second))
		n, _, err := p.conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				if !p.isRunning() {
					return
				}
				continue
			}
			if !p.isRunning() {
				return
			}
			continue
		}
		pdu, _, err := subset037.Decode(buf[:n])
		if err != nil {
			continue
		}
		p.mu.Lock()
		p.rxCount++
		p.lastRx = time.Now()
		p.mu.Unlock()
		if onPDU != nil {
			onPDU(p.sessionID, pdu)
		}
	}
}

func (p *UPlane) isRunning() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running
}

// PlaneRegistry holds the active UPlane per session.
type PlaneRegistry struct {
	mu     sync.RWMutex
	planes map[string]*UPlane
}

func newPlaneRegistry() *PlaneRegistry { return &PlaneRegistry{planes: make(map[string]*UPlane)} }

func (r *PlaneRegistry) Add(sid string, p *UPlane) {
	r.mu.Lock()
	r.planes[sid] = p
	r.mu.Unlock()
}

// Get returns the live UPlane for a sessionID, or nil if not tracked.
func (r *PlaneRegistry) Get(sid string) *UPlane {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.planes[sid]
}

func (r *PlaneRegistry) Remove(sid string) {
	r.mu.Lock()
	p, ok := r.planes[sid]
	if ok {
		delete(r.planes, sid)
	}
	r.mu.Unlock()
	if ok {
		p.Stop()
	}
}

func (r *PlaneRegistry) Snapshot() []map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]map[string]any, 0, len(r.planes))
	for _, p := range r.planes {
		out = append(out, p.Stats())
	}
	return out
}
