// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"strings"
	"testing"
)

// TestDecoder_SplitAcrossFeedCalls proves the streaming decoder holds
// back an incomplete UTF-8 sequence and completes it from the next
// Feed call — the "characters split across packets" requirement — for
// a 3-octet character (€, U+20AC) split after its first octet and
// again split after its second octet.
func TestDecoder_SplitAcrossFeedCalls(t *testing.T) {
	euro := "€" // E2 82 AC
	cases := []struct {
		name   string
		chunks [][]byte
	}{
		{"split after 1 octet", [][]byte{{'A', 0xE2}, {0x82, 0xAC, 'B'}}},
		{"split after 2 octets", [][]byte{{'A', 0xE2, 0x82}, {0xAC, 'B'}}},
		{"one octet per call", [][]byte{{'A'}, {0xE2}, {0x82}, {0xAC}, {'B'}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var d Decoder
			var got []rune
			for _, chunk := range c.chunks {
				runes, err := d.Feed(chunk)
				if err != nil {
					t.Fatalf("Feed(%x): %v", chunk, err)
				}
				got = append(got, runes...)
			}
			if string(got) != "A"+euro+"B" {
				t.Fatalf("got %q, want %q", string(got), "A"+euro+"B")
			}
			if n := d.Discard(); n != 0 {
				t.Fatalf("decoder still holds %d pending bytes after a complete stream", n)
			}
		})
	}
}

// TestDecoder_InvalidByteIsAnError proves a genuinely invalid encoding
// — not merely an incomplete one — is refused rather than silently
// replaced or skipped.
func TestDecoder_InvalidByteIsAnError(t *testing.T) {
	var d Decoder
	_, err := d.Feed([]byte{'A', 0xFF, 'B'})
	if err == nil || !strings.Contains(err.Error(), "invalid UTF-8") {
		t.Fatalf("err = %v, want an invalid UTF-8 error", err)
	}
}

// TestDecoder_IncompleteAtEndOfStreamStaysPending proves an
// incomplete final sequence is held, not misreported as invalid.
func TestDecoder_IncompleteAtEndOfStreamStaysPending(t *testing.T) {
	var d Decoder
	runes, err := d.Feed([]byte{'A', 0xE2, 0x82}) // first 2 of 3 octets of €
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	if string(runes) != "A" {
		t.Fatalf("got %q, want %q", string(runes), "A")
	}
	if n := d.Discard(); n != 2 {
		t.Fatalf("Discard() = %d, want 2 pending octets", n)
	}
}

// TestBuffer_Backspace pins T.140 clause 7 backspace semantics: it
// deletes the previously assembled character, including one delivered
// in an earlier Apply call, and is a no-op on an empty buffer.
func TestBuffer_Backspace(t *testing.T) {
	var b Buffer
	b.Apply([]rune("ABC"))
	b.Apply([]rune{Backspace, Backspace})
	b.Apply([]rune("D"))
	if got := b.String(); got != "AD" {
		t.Fatalf("got %q, want %q", got, "AD")
	}
	var empty Buffer
	empty.Apply([]rune{Backspace, Backspace, Backspace})
	if got := empty.String(); got != "" {
		t.Fatalf("backspace on empty buffer: got %q, want empty", got)
	}
}

// TestBuffer_LineSeparatorConventionsPassThrough proves the three
// T.140 clause 7 new-line forms (LF, CR LF, and the Unicode LINE
// SEPARATOR U+2028) are kept verbatim rather than collapsed or
// dropped — this package renders text, it does not lay it out.
func TestBuffer_LineSeparatorConventionsPassThrough(t *testing.T) {
	var b Buffer
	b.Apply([]rune("one"))
	b.Apply([]rune{LineFeed})
	b.Apply([]rune("two"))
	b.Apply([]rune{CarriageReturn, LineFeed})
	b.Apply([]rune("three"))
	b.Apply([]rune{LineSeparator})
	b.Apply([]rune("four"))
	want := "one\ntwo\r\nthree four"
	if got := b.String(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestBuffer_ByteOrderMarkDroppedOnlyAtStart proves a leading BOM is
// discarded (clause 8 / RFC 3629) while the same code point elsewhere
// in the stream — Unicode ZERO WIDTH NO-BREAK SPACE — is ordinary text.
func TestBuffer_ByteOrderMarkDroppedOnlyAtStart(t *testing.T) {
	var b Buffer
	b.Apply([]rune{ByteOrderMark})
	b.Apply([]rune("Hi"))
	b.Apply([]rune{ByteOrderMark})
	if got, want := b.String(), "Hi"+string(ByteOrderMark); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestBuffer_MissingTextMarker pins the ITU-T T.140 Addendum 1 /
// RFC 4103 §5.3 loss marker as U+FFFD.
func TestBuffer_MissingTextMarker(t *testing.T) {
	var b Buffer
	b.Apply([]rune("AB"))
	b.InsertMissingTextMarker()
	b.Apply([]rune("CD"))
	if got, want := b.String(), "AB"+string(MissingTextMarker)+"CD"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if MissingTextMarker != 0xFFFD {
		t.Fatalf("MissingTextMarker = %#x, want U+FFFD", MissingTextMarker)
	}
}
