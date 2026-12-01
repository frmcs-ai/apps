// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdp

import (
	"fmt"
	"strconv"
	"strings"
)

// Marshal emits an RFC 4566-compliant SDP document, CRLF-terminated as
// the spec mandates (§6). Field order follows §5: v o s i u e p c b t
// r z k a m; within each media block the same order applies (i c b k a).
func Marshal(s *Session) []byte {
	var b strings.Builder
	w := func(line string) { b.WriteString(line); b.WriteString("\r\n") }

	w("v=" + strconv.Itoa(s.Version))
	w(fmt.Sprintf("o=%s %s %s %s %s %s",
		dash(s.Origin.Username), s.Origin.SessionID, s.Origin.SessionVer,
		dash(s.Origin.NetType), dash(s.Origin.AddrType), dash(s.Origin.UnicastAddr)))
	w("s=" + ifEmpty(s.Name, "-"))
	if s.Info != "" {
		w("i=" + s.Info)
	}
	if s.URI != "" {
		w("u=" + s.URI)
	}
	for _, e := range s.Email {
		w("e=" + e)
	}
	for _, p := range s.Phone {
		w("p=" + p)
	}
	if s.Connection != nil {
		w(fmt.Sprintf("c=%s %s %s", s.Connection.NetType, s.Connection.AddrType, s.Connection.Address))
	}
	for _, bw := range s.Bandwidth {
		w(fmt.Sprintf("b=%s:%d", bw.Type, bw.Value))
	}
	if len(s.Timings) == 0 {
		w("t=0 0")
	} else {
		for _, t := range s.Timings {
			w(fmt.Sprintf("t=%d %d", t.Start, t.Stop))
		}
	}
	for _, r := range s.Repeats {
		w("r=" + r)
	}
	if s.TimeZones != "" {
		w("z=" + s.TimeZones)
	}
	if s.Key != "" {
		w("k=" + s.Key)
	}
	for _, a := range s.Attributes {
		w(formatAttr(a))
	}
	for _, m := range s.Media {
		writeMedia(&b, m)
	}
	return []byte(b.String())
}

func writeMedia(b *strings.Builder, m MediaDesc) {
	w := func(line string) { b.WriteString(line); b.WriteString("\r\n") }
	portField := strconv.Itoa(m.Port)
	if m.PortCount > 0 {
		portField = fmt.Sprintf("%d/%d", m.Port, m.PortCount)
	}
	w(fmt.Sprintf("m=%s %s %s %s", m.Type, portField, m.Proto, strings.Join(m.Formats, " ")))
	if m.Title != "" {
		w("i=" + m.Title)
	}
	if m.Connection != nil {
		w(fmt.Sprintf("c=%s %s %s", m.Connection.NetType, m.Connection.AddrType, m.Connection.Address))
	}
	for _, bw := range m.Bandwidth {
		w(fmt.Sprintf("b=%s:%d", bw.Type, bw.Value))
	}
	if m.Key != "" {
		w("k=" + m.Key)
	}
	for _, a := range m.Attributes {
		w(formatAttr(a))
	}
}

func formatAttr(a Attribute) string {
	if a.Value == "" {
		return "a=" + a.Key
	}
	return "a=" + a.Key + ":" + a.Value
}

func ifEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func dash(s string) string { return ifEmpty(s, "-") }
