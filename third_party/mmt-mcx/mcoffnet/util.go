// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package mcoffnet

import "time"

// timeNow is time.Now, indirected only so bearer_udp.go's read-deadline
// polling loop has one call site.
func timeNow() time.Time { return time.Now() }

// defaultRecvPoll bounds how long UDPMulticast.Recv blocks on the socket
// before re-checking ctx when the caller supplied no deadline of its
// own, so a cancelled context is honoured promptly.
const defaultRecvPoll = 200 * time.Millisecond
