// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package subset026

import "fmt"

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) put(value uint64, bits int) error {
	if bits < 0 || bits > 64 {
		return fmt.Errorf("subset026: invalid field width %d", bits)
	}
	if bits < 64 && value >= uint64(1)<<bits {
		return fmt.Errorf("subset026: value %d exceeds %d bits", value, bits)
	}
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		if value&(uint64(1)<<i) != 0 {
			w.b[w.n/8] |= 1 << (7 - uint(w.n%8))
		}
		w.n++
	}
	return nil
}

func (w *bitWriter) appendBits(src []byte, bits int) error {
	if bits < 0 || bits > len(src)*8 {
		return fmt.Errorf("subset026: invalid bit slice length %d", bits)
	}
	for i := 0; i < bits; i++ {
		v := uint64((src[i/8] >> (7 - uint(i%8))) & 1)
		if err := w.put(v, 1); err != nil {
			return err
		}
	}
	return nil
}

func (w *bitWriter) byteAlign() {
	for w.n%8 != 0 {
		_ = w.put(0, 1)
	}
}

type bitReader struct {
	b     []byte
	pos   int
	limit int
}

func newBitReader(b []byte, bits int) *bitReader {
	if bits > len(b)*8 {
		bits = len(b) * 8
	}
	return &bitReader{b: b, limit: bits}
}

func (r *bitReader) get(bits int) (uint64, error) {
	if bits < 0 || bits > 64 || r.pos+bits > r.limit {
		return 0, fmt.Errorf("subset026: truncated %d-bit field at bit %d", bits, r.pos)
	}
	var out uint64
	for i := 0; i < bits; i++ {
		out = (out << 1) | uint64((r.b[r.pos/8]>>(7-uint(r.pos%8)))&1)
		r.pos++
	}
	return out, nil
}

func (r *bitReader) remaining() int { return r.limit - r.pos }

func sliceBits(src []byte, start, bits int) []byte {
	w := &bitWriter{}
	for i := 0; i < bits; i++ {
		v := uint64((src[(start+i)/8] >> (7 - uint((start+i)%8))) & 1)
		_ = w.put(v, 1)
	}
	return w.b
}

func setBits(dst []byte, start, bits int, value uint64) {
	for i := 0; i < bits; i++ {
		mask := byte(1 << (7 - uint((start+i)%8)))
		if value&(uint64(1)<<uint(bits-1-i)) != 0 {
			dst[(start+i)/8] |= mask
		} else {
			dst[(start+i)/8] &^= mask
		}
	}
}
