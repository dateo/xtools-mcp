// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

// LZVN encoder, ported from lzvn_encode_base.c. The output buffer grows as
// needed, so the reference's "destination full" paths do not exist here;
// the caller rejects outputs that do not shrink the input.

import (
	"encoding/binary"
	"math/bits"
)

const (
	lzvnHashBits          = 14
	lzvnHashValues        = 1 << lzvnHashBits
	lzvnMaxDistance       = 0xffff
	lzvnMinMargin         = 8   // bytes kept between the search point and the end
	lzvnMaxLiteralBacklog = 400 // emit literals once this many are pending
)

// lzvnEntry is one hash table line: the last four positions whose 3-byte
// prefix hashed here, and the 4 bytes found at each.
type lzvnEntry struct {
	indices [4]int32
	values  [4]uint32
}

type lzvnMatch struct {
	mBegin int // first byte of the match (current position)
	mEnd   int // first byte after the match
	m      int // match length, mEnd - mBegin
	d      int // match distance
	k      int // gain: m minus the bytes needed to store the distance
}

type lzvnEncoder struct {
	src        []byte
	srcLiteral int // next byte not yet emitted
	dst        []byte
	pending    lzvnMatch
	dPrev      int
	table      []lzvnEntry
}

func load4(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }

// lzvnHash hashes the low 3 bytes of i.
func lzvnHash(i uint32) uint32 {
	i &= 0xffffff
	h := (i * (1 + 1<<6 + 1<<12)) >> 12
	return h & (lzvnHashValues - 1)
}

// trailingZeroBytes returns how many low-order bytes of x are zero (0-4).
func trailingZeroBytes(x uint32) int {
	if x == 0 {
		return 4
	}
	return bits.TrailingZeros32(x) >> 3
}

// findMatch tries to grow the n (<= 4) bytes known to match between
// mBegin and the earlier m0Begin into a match of at least 3 bytes, expanding
// forwards and backwards over pending literals (lzvn_find_matchN).
func (e *lzvnEncoder) findMatch(m0Begin, mBegin, n int) (lzvnMatch, bool) {
	if n < 3 {
		return lzvnMatch{}, false
	}
	d := mBegin - m0Begin
	if d <= 0 || d > lzvnMaxDistance {
		return lzvnMatch{}, false
	}
	src := e.src
	mEnd := mBegin + n
	for n == 4 && mEnd+4 < len(src) {
		n = trailingZeroBytes(load4(src, mEnd) ^ load4(src, mEnd-d))
		mEnd += n
	}
	for m0Begin > 0 && mBegin > e.srcLiteral && src[mBegin-1] == src[m0Begin-1] {
		m0Begin--
		mBegin--
	}
	m := mEnd - mBegin
	k := m - 3
	if d < 0x600 {
		k = m - 2
	}
	return lzvnMatch{mBegin: mBegin, mEnd: mEnd, m: m, d: d, k: k}, true
}

// better reports whether candidate should replace best.
func better(candidate, best lzvnMatch) bool {
	return candidate.k > best.k || (candidate.k == best.k && candidate.mEnd > best.mEnd+1)
}

// emitMatch emits the literals before match and the match itself.
func (e *lzvnEncoder) emitMatch(match lzvnMatch) {
	l := match.mBegin - e.srcLiteral
	e.dst = lzvnEmit(e.dst, e.src[e.srcLiteral:match.mBegin], l, match.m, match.d, e.dPrev)
	e.dPrev = match.d
	e.srcLiteral = match.mEnd
}

// emitLiteral emits the next n bytes as literals.
func (e *lzvnEncoder) emitLiteral(n int) {
	e.dst = lzvnEmitLiteral(e.dst, e.src[e.srcLiteral:e.srcLiteral+n])
	e.srcLiteral += n
}

// lzvnEmitLiteral appends literal-only opcodes for p.
func lzvnEmitLiteral(q, p []byte) []byte {
	for len(p) > 15 {
		x := min(len(p), 271)
		q = append(q, 0xe0, byte(x-16))
		q = append(q, p[:x]...)
		p = p[x:]
	}
	if len(p) > 0 {
		q = append(q, 0xe0+byte(len(p)))
		q = append(q, p...)
	}
	return q
}

// lzvnEmit appends the opcodes for literals p (len l) followed by a match of
// length m >= 3 at distance d.
func lzvnEmit(q, p []byte, l, m, d, dPrev int) []byte {
	for l > 15 {
		x := min(l, 271)
		q = append(q, 0xe0, byte(x-16))
		q = append(q, p[:x]...)
		p = p[x:]
		l -= x
	}
	if l > 3 {
		q = append(q, 0xe0+byte(l))
		q = append(q, p[:l]...)
		p = p[l:]
		l = 0
	}
	// Here 0 <= l <= 3; the first part of the match goes in the same opcode.
	x := min(m, 10-2*l)
	m -= x
	x -= 3
	lit := p[:l]
	switch {
	case d == dPrev:
		if l == 0 {
			q = append(q, byte(0xf0+x+3)) // sml_m
		} else {
			q = append(q, byte(l<<6+x<<3+6)) // pre_d
		}
	case d < 2048-2*256:
		q = append(q, byte(d>>8+l<<6+x<<3), byte(d)) // sml_d
	case d >= 1<<14 || m == 0 || x+3+m > 34:
		q = append(q, byte(l<<6+x<<3+7), byte(d), byte(d>>8)) // lrg_d
	default:
		x += m // med_d takes the whole match
		m = 0
		v := d<<2 | x&3
		q = append(q, byte(0xa0+x>>2+l<<3), byte(v), byte(v>>8))
	}
	q = append(q, lit...)
	for m > 15 {
		x := min(m, 271)
		q = append(q, 0xf0, byte(x-16)) // lrg_m
		m -= x
	}
	if m > 0 {
		q = append(q, 0xf0+byte(m)) // sml_m
	}
	return q
}

// lzvnEncode returns the LZVN payload for src, end-of-stream opcode
// included (lzvn_encode_buffer with an unbounded destination).
func lzvnEncode(src []byte) []byte {
	e := lzvnEncoder{src: src, dst: make([]byte, 0, len(src)+16)}
	if len(src) >= lzvnMinSrcSize {
		e.table = make([]lzvnEntry, lzvnHashValues)
		v := load4(src, 0)
		for u := range e.table {
			e.table[u] = lzvnEntry{values: [4]uint32{v, v, v, v}}
		}
		e.encode(len(src) - lzvnMinMargin)
	}
	// A pending match is dropped here, as in the reference: its bytes go
	// out as literals.
	e.emitLiteral(len(src) - e.srcLiteral)
	return append(e.dst, 0x06, 0, 0, 0, 0, 0, 0, 0)
}

// encode runs the match search over positions [0, end) (lzvn_encode).
func (e *lzvnEncoder) encode(end int) {
	src := e.src
	for cur := 0; cur < end; cur++ {
		vi := load4(src, cur)
		h := lzvnHash(vi)
		entry := e.table[h]
		// Newest first; the oldest entry drops out.
		e.table[h] = lzvnEntry{
			indices: [4]int32{int32(cur), entry.indices[0], entry.indices[1], entry.indices[2]},
			values:  [4]uint32{vi, entry.values[0], entry.values[1], entry.values[2]},
		}
		if cur < e.srcLiteral {
			continue // still inside the last emitted match
		}

		var incoming lzvnMatch
		for k := range 4 {
			n := trailingZeroBytes(entry.values[k] ^ vi)
			if m, ok := e.findMatch(int(entry.indices[k]), cur, n); ok && better(m, incoming) {
				incoming = m
			}
		}
		if e.dPrev != 0 {
			m0 := cur - e.dPrev
			n := trailingZeroBytes(load4(src, cur) ^ load4(src, m0))
			if m, ok := e.findMatch(m0, cur, n); ok {
				m.k = m.m - 1 // reusing the distance costs nothing
				if better(m, incoming) {
					incoming = m
				}
			}
		}

		if incoming.m == 0 {
			if cur-e.srcLiteral >= lzvnMaxLiteralBacklog {
				if e.pending.m != 0 {
					e.emitMatch(e.pending)
					e.pending = lzvnMatch{}
				} else {
					e.emitLiteral(271)
				}
			}
			continue
		}
		switch {
		case e.pending.m == 0:
			e.pending = incoming
		case e.pending.mEnd <= incoming.mBegin:
			// No overlap: emit pending, keep incoming.
			e.emitMatch(e.pending)
			e.pending = incoming
		default:
			// Overlap: emit the better one, drop the other.
			if incoming.k > e.pending.k {
				e.pending = incoming
			}
			e.emitMatch(e.pending)
			e.pending = lzvnMatch{}
		}
	}
}
