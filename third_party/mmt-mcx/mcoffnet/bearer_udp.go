// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"golang.org/x/net/ipv4"
)

// UDPMulticast is a bench Bearer over IPv4 UDP multicast: every peer on
// the bench joins the same multicast group and port and both sends and
// receives on one socket, standing in for the broadcast nature of a real
// direct-mode radio link (TS 23.303 ProSe direct communication is
// itself a broadcast medium at the PC5 layer). It is not a claim that
// production off-network MCPTT runs over IP multicast — it is the
// development and test double named in PS-FEATURE-GAPS-2026-09-07.md
// §1.1 so this package is exercisable without a sidelink radio.
// Self-transmissions may come back on the multicast socket (multicast
// loopback is on by default on most stacks); UDPMulticast does not
// filter them — see Bearer.Recv's doc comment for why that is the
// protocol layer's job, not the transport's.
type UDPMulticast struct {
	conn  *net.UDPConn
	group *net.UDPAddr
	self  net.Addr // this socket's own local address, reported in Status only

	mu     sync.Mutex
	closed bool
}

// NewUDPMulticast joins group:port (e.g. "239.192.10.1", 5555 — an
// administratively-scoped IPv4 multicast address per RFC 2365) on iface.
// A nil iface lets the OS choose, which is adequate on the bench but not
// a real deployment's multi-interface host — callers on a host with
// several interfaces should name the one facing the direct-mode network.
func NewUDPMulticast(group string, port int, iface *net.Interface) (*UDPMulticast, error) {
	ip := net.ParseIP(group)
	if ip == nil || ip.To4() == nil {
		return nil, fmt.Errorf("mcoffnet: %q is not an IPv4 multicast address", group)
	}
	if !ip.IsMulticast() {
		return nil, fmt.Errorf("mcoffnet: %q is not a multicast address", group)
	}
	if port <= 0 || port > 0xffff {
		return nil, fmt.Errorf("mcoffnet: invalid port %d", port)
	}
	gaddr := &net.UDPAddr{IP: ip, Port: port}
	conn, err := net.ListenMulticastUDP("udp4", iface, gaddr)
	if err != nil {
		return nil, fmt.Errorf("mcoffnet: join multicast group %s:%d: %w", group, port, err)
	}
	_ = conn.SetReadBuffer(1 << 20)
	// Multicast loopback is not reliably on by default on every stack this
	// bench transport has been run on: without it, peers on the same host
	// (exactly the bench's own test/demo scenario) do not hear each
	// other's transmissions. That would make the transport look broken
	// rather than degrade quietly, so it is set explicitly and a failure
	// to set it is refused rather than shipped as an unexplained silent
	// packet loss.
	if err := ipv4.NewPacketConn(conn).SetMulticastLoopback(true); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("mcoffnet: enable multicast loopback on %s:%d: %w", group, port, err)
	}
	return &UDPMulticast{conn: conn, group: gaddr, self: conn.LocalAddr()}, nil
}

// Send broadcasts frame to the multicast group.
func (u *UDPMulticast) Send(ctx context.Context, frame []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	u.mu.Lock()
	closed := u.closed
	u.mu.Unlock()
	if closed {
		return errors.New("mcoffnet: udp multicast bearer is closed")
	}
	_, err := u.conn.WriteToUDP(frame, u.group)
	return err
}

// Recv blocks for the next frame on the group, or ctx.Err() when ctx is
// done. Deadlines are driven off ctx via SetReadDeadline so a caller can
// cancel a blocked Recv.
func (u *UDPMulticast) Recv(ctx context.Context) ([]byte, error) {
	buf := make([]byte, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = u.conn.SetReadDeadline(dl)
		} else {
			_ = u.conn.SetReadDeadline(timeNow().Add(defaultRecvPoll))
		}
		n, _, err := u.conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				if _, hasDL := ctx.Deadline(); hasDL {
					return nil, ctx.Err()
				}
				continue // poll timeout with no caller deadline: re-check ctx and keep waiting
			}
			u.mu.Lock()
			closed := u.closed
			u.mu.Unlock()
			if closed {
				return nil, errors.New("mcoffnet: udp multicast bearer is closed")
			}
			return nil, err
		}
		out := make([]byte, n)
		copy(out, buf[:n])
		return out, nil
	}
}

// Close leaves the multicast group and releases the socket.
func (u *UDPMulticast) Close() error {
	u.mu.Lock()
	u.closed = true
	u.mu.Unlock()
	return u.conn.Close()
}

// Status reports the bench transport as deployed.
func (u *UDPMulticast) Status() map[string]any {
	return map[string]any{
		"deployed":  true,
		"transport": "udp-multicast",
		"group":     u.group.String(),
		"local":     u.self.String(),
	}
}
