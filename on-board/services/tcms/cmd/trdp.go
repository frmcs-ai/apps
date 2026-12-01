// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/mmt-studio/railway-apps-go/libs/railway-common/subset147"
)

// TRDPListener is a UDP multicast reader for IEC 61375-2-3 TRDP
// Process Data telegrams on the train Ethernet Consist Network (ECN).
//
// Default multicast parameters follow the TRDP PD conventions:
//   - Group: 239.255.0.1 (administratively scoped — IEC 61375-2-3 Annex D).
//   - Port: 17224 (TRDP PD).
//
// The listener joins the group on all suitable local interfaces and
// decodes each datagram as a Subset-147 PDTelegram. Invalid frames
// are logged and dropped.
type TRDPListener struct {
	conn      *net.UDPConn
	groupAddr *net.UDPAddr
	onTelegram func(subset147.PDTelegram)

	mu        sync.Mutex
	running   bool
	received  int
	decoded   int
	drops     int
	lastComID uint32
	lastAt    time.Time
	lastErr   string
}

// StartTRDPListener binds the multicast group and begins the recv
// loop. Pass iface = nil to join on the default interface (OS-chosen);
// for consist-network deployments pass a specific interface bound to
// the ETB/ECSP.
func StartTRDPListener(group net.IP, port int, iface *net.Interface, onTelegram func(subset147.PDTelegram)) (*TRDPListener, error) {
	if !group.IsMulticast() {
		return nil, fmt.Errorf("tcms: %s is not a multicast address", group)
	}
	groupAddr := &net.UDPAddr{IP: group, Port: port}
	conn, err := net.ListenMulticastUDP("udp4", iface, groupAddr)
	if err != nil {
		return nil, fmt.Errorf("tcms: join %s: %w", groupAddr, err)
	}
	if err := conn.SetReadBuffer(1 << 20); err != nil {
		// Non-fatal — some platforms cap the buffer. Continue.
		_ = err
	}
	l := &TRDPListener{
		conn:       conn,
		groupAddr:  groupAddr,
		onTelegram: onTelegram,
		running:    true,
	}
	go l.recvLoop()
	return l, nil
}

// Stop closes the socket.
func (l *TRDPListener) Stop() {
	l.mu.Lock()
	if !l.running {
		l.mu.Unlock()
		return
	}
	l.running = false
	l.mu.Unlock()
	_ = l.conn.Close()
}

// Stats returns /status-friendly counters.
func (l *TRDPListener) Stats() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	return map[string]any{
		"group":         l.groupAddr.String(),
		"received":      l.received,
		"decoded":       l.decoded,
		"drops":         l.drops,
		"last_com_id":   l.lastComID,
		"last_received": l.lastAt.Format(time.RFC3339),
		"last_error":    l.lastErr,
	}
}

func (l *TRDPListener) recvLoop() {
	buf := make([]byte, 64<<10)
	for {
		_ = l.conn.SetReadDeadline(time.Now().Add(time.Second))
		n, _, err := l.conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				if !l.isRunning() {
					return
				}
				continue
			}
			if !l.isRunning() {
				return
			}
			l.mu.Lock()
			l.lastErr = err.Error()
			l.mu.Unlock()
			continue
		}
		l.mu.Lock()
		l.received++
		l.mu.Unlock()
		pd, err := subset147.Decode(buf[:n])
		if err != nil {
			l.mu.Lock()
			l.drops++
			l.lastErr = err.Error()
			l.mu.Unlock()
			continue
		}
		l.mu.Lock()
		l.decoded++
		l.lastComID = pd.Header.ComID
		l.lastAt = time.Now()
		l.mu.Unlock()
		if l.onTelegram != nil {
			l.onTelegram(pd)
		}
	}
}

func (l *TRDPListener) isRunning() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.running
}
