// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rtt

import (
	"fmt"
	"unicode/utf8"
)

// T.140 control code points a receiver reassembling the character
// stream has to act on, rather than merely pass through (ITU-T T.140
// clause 7 control functions; clause 8 codes the whole repertoire,
// including these, in UTF-8; Addendum 1 defines the missing-text
// marker).
const (
	// Bell is the T.140 "alert" control (clause 7).
	Bell rune = 0x0007
	// Backspace deletes the immediately preceding character of the
	// assembled text (clause 7): Buffer.applyRune implements the
	// deletion rather than storing the control code itself.
	Backspace rune = 0x0008
	// LineFeed is the plain new-line control T.140 clause 7 defines:
	// LF alone, without a preceding CR.
	LineFeed rune = 0x000A
	// CarriageReturn precedes LineFeed in the CR-LF new-line form some
	// senders still emit; T.140 has no meaning for a bare CR.
	CarriageReturn rune = 0x000D
	// LineSeparator (U+2028) is the Unicode line/paragraph separator
	// T.140 clause 7 also accepts as a new-line control alongside LF
	// and CR LF. This package renders text, it does not lay it out, so
	// all three forms are kept verbatim in the assembled stream for
	// the consuming UI to interpret; Buffer does not fold one into the
	// other.
	LineSeparator rune = 0x2028
	// ByteOrderMark, when it is the very first character of a stream,
	// marks its UTF-8 encoding (clause 8, RFC 3629) and carries no
	// glyph; Buffer discards it rather than rendering it. Anywhere
	// else in the stream the same code point is the Unicode ZERO WIDTH
	// NO-BREAK SPACE and is ordinary text.
	ByteOrderMark rune = 0xFEFF
	// MissingTextMarker (U+FFFD, Unicode REPLACEMENT CHARACTER) is the
	// missing-text mark ITU-T T.140 Addendum 1 defines. RFC 4103 §5.3
	// requires inserting one for every T140block a receiver could not
	// recover from redundancy, so a loss is visible in the transcript
	// rather than silently absent from it — the whole reason this
	// package treats loss as something to report, not hide.
	MissingTextMarker rune = 0xFFFD
)

// Decoder reassembles a T.140 character stream from a sequence of
// byte blocks whose UTF-8 encoding may split a multi-byte character
// across the boundary between two blocks. An RTP payload octet
// boundary is not a character boundary: T.140 clause 8 codes the
// character repertoire in UTF-8 (RFC 3629), and RFC 4103 packets carry
// whatever octets a sender's transmission interval happened to flush,
// with nothing in either spec guaranteeing that boundary falls on a
// rune boundary once relayed through a byte-oriented gateway. A
// Decoder holds back an incomplete trailing sequence until the bytes
// that complete it arrive in the next Feed call.
type Decoder struct {
	pending []byte
}

// Feed decodes as many complete runes as buf, concatenated with any
// bytes held back from a previous call, contains; it holds back an
// incomplete trailing sequence for the next call. An invalid encoding
// — as opposed to a merely incomplete one — is a hard error naming the
// offending byte: T.140 defines no private repair rule for malformed
// UTF-8, and inventing one here would hide a wire-format bug behind
// silently-substituted text.
func (d *Decoder) Feed(buf []byte) ([]rune, error) {
	if len(buf) > 0 {
		d.pending = append(d.pending, buf...)
	}
	var out []rune
	for len(d.pending) > 0 {
		if !utf8.FullRune(d.pending) {
			break // the rest of this rune is in the next block
		}
		r, size := utf8.DecodeRune(d.pending)
		if r == utf8.RuneError && size == 1 {
			bad := d.pending[0]
			d.pending = d.pending[1:]
			return out, fmt.Errorf("rtt: invalid UTF-8 byte %#02x in a T.140 block (ITU-T T.140 clause 8, RFC 3629)", bad)
		}
		out = append(out, r)
		d.pending = d.pending[size:]
	}
	return out, nil
}

// Discard drops any incomplete trailing sequence currently held back
// and reports how many bytes were dropped. The continuation bytes that
// would have completed it were carried in a T140block the redundancy
// could not recover, so the partial character can never be completed;
// Receiver calls this immediately before recording that block as an
// unrecoverable loss, so a later, unrelated block's bytes are never
// spliced onto a dangling partial sequence.
func (d *Decoder) Discard() int {
	n := len(d.pending)
	d.pending = nil
	return n
}

// Buffer is the receiver's assembled, rendered character stream: the
// T.140 blocks after clause 7 control-code semantics have been
// applied. It is reader-facing text, not the wire bytes — Backspace
// removes a character instead of being stored as one, and a leading
// byte-order mark is dropped instead of being rendered.
type Buffer struct {
	runes []rune
}

// Apply appends the decoded runes of one T.140 block to the buffer,
// applying Backspace and dropping a leading ByteOrderMark.
func (b *Buffer) Apply(runes []rune) {
	for _, r := range runes {
		b.applyRune(r)
	}
}

func (b *Buffer) applyRune(r rune) {
	switch {
	case r == Backspace:
		if len(b.runes) > 0 {
			b.runes = b.runes[:len(b.runes)-1]
		}
	case r == ByteOrderMark && len(b.runes) == 0:
		// Only meaningful, and only ever sent, at the very start of the
		// stream (clause 8, RFC 3629); dropped rather than rendered.
	default:
		b.runes = append(b.runes, r)
	}
}

// InsertMissingTextMarker appends U+FFFD to the buffer for one
// T140block the receiver could not recover (RFC 4103 §5.3, ITU-T
// T.140 Addendum 1).
func (b *Buffer) InsertMissingTextMarker() {
	b.runes = append(b.runes, MissingTextMarker)
}

// String returns the text assembled so far.
func (b *Buffer) String() string { return string(b.runes) }

// Len returns the number of assembled characters (runes, not octets).
func (b *Buffer) Len() int { return len(b.runes) }
