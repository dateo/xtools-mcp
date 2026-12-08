// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

// Finite State Entropy coding (tANS, after Jarek Duda), ported from
// lzfse_fse.h and lzfse_fse.c. Only the 64-bit stream variant exists here;
// it is the one Apple's 64-bit builds use, and both variants produce the
// same bit stream.

import (
	"encoding/binary"
	"math/bits"
)

// fseShift returns k such that nstates <= f<<k < 2*nstates
// (__builtin_clz(f) - __builtin_clz(nstates) in the reference).
func fseShift(nstates, f int) int {
	return bits.Len32(uint32(nstates)) - bits.Len32(uint32(f))
}

// fseInStream reads a bit stream backwards, from the end of buf towards lo.
type fseInStream struct {
	accum uint64
	nbits int // valid bits in accum, in [56, 63] after a flush
	buf   []byte
	pos   int  // next byte to read is buf[pos-1]
	lo    int  // reads must not go below buf[lo]
	bad   bool // more bits were pulled than the stream held
}

// init loads the first 7 or 8 bytes before end. n in [-7, 0] is the number
// of padding bits the encoder left in the last byte (fse_in_checked_init64).
func (s *fseInStream) init(n int, buf []byte, end, lo int) bool {
	s.buf, s.lo = buf, lo
	if n != 0 {
		if end < lo+8 {
			return false
		}
		end -= 8
		s.accum = binary.LittleEndian.Uint64(buf[end:])
		s.nbits = n + 64
	} else {
		if end < lo+7 {
			return false
		}
		end -= 7
		s.accum = uint64(binary.LittleEndian.Uint32(buf[end:])) |
			uint64(binary.LittleEndian.Uint32(buf[end+3:]))<<24
		s.nbits = 56
	}
	s.pos = end
	return s.nbits >= 56 && s.nbits < 64 && s.accum>>uint(s.nbits) == 0
}

// flush refills the accumulator to between 56 and 63 bits
// (fse_in_checked_flush64).
func (s *fseInStream) flush() bool {
	n := (63 - s.nbits) &^ 7
	nb := n >> 3
	if s.pos-nb < s.lo {
		return false
	}
	s.pos -= nb
	var incoming uint64
	for i := nb - 1; i >= 0; i-- {
		incoming = incoming<<8 | uint64(s.buf[s.pos+i])
	}
	s.accum = s.accum<<uint(n) | incoming
	s.nbits += n
	return true
}

// pull removes and returns the top n bits of the accumulator.
func (s *fseInStream) pull(n int) uint64 {
	if n > s.nbits {
		s.bad = true
		n = s.nbits
	}
	s.nbits -= n
	r := s.accum >> uint(s.nbits)
	s.accum &= 1<<uint(s.nbits) - 1
	return r
}

// fseOutStream accumulates bits for the encoder (fse_out_stream64).
type fseOutStream struct {
	accum uint64
	nbits int
}

func (s *fseOutStream) push(n int, b uint64) {
	s.accum |= b << uint(s.nbits)
	s.nbits += n
}

// flush appends the complete bytes of the accumulator to dst, leaving 0 to 7
// bits behind.
func (s *fseOutStream) flush(dst []byte) []byte {
	n := s.nbits &^ 7
	for i := 0; i < n; i += 8 {
		dst = append(dst, byte(s.accum>>uint(i)))
	}
	s.accum >>= uint(n)
	s.nbits -= n
	return dst
}

// finish appends the remaining bits, zero padded to a byte; afterwards nbits
// is in [-7, 0], the value the decoder needs to skip the padding.
func (s *fseOutStream) finish(dst []byte) []byte {
	n := (s.nbits + 7) &^ 7
	for i := 0; i < n; i += 8 {
		dst = append(dst, byte(s.accum>>uint(i)))
	}
	s.accum = 0
	s.nbits -= n
	return dst
}

// fseDecoderEntry is one state of a symbol (literal) decoder table.
type fseDecoderEntry struct {
	k      uint8 // bits to read
	symbol uint8
	delta  int16 // base of the next state
}

// fseValueDecoderEntry is one state of an L, M or D decoder table; the
// decoded symbol is already expanded to its base value and extra bits.
type fseValueDecoderEntry struct {
	totalBits uint8 // state bits + extra value bits
	valueBits uint8 // extra value bits
	delta     int16 // base of the next state
	vbase     int32 // value base
}

// fseCheckFreq reports whether the frequencies sum to at most nstates.
func fseCheckFreq(freq []uint16, nstates int) bool {
	sum := 0
	for _, f := range freq {
		sum += int(f)
	}
	return sum <= nstates
}

// fseInitDecoderTable fills t[0:nstates] from the normalized frequencies.
// The caller has checked that they sum to at most nstates; states left
// over stay zero (they decode symbol 0 and read no bits).
func fseInitDecoderTable(nstates int, freq []uint16, t []fseDecoderEntry) {
	n := 0
	for i, f16 := range freq {
		f := int(f16)
		if f == 0 {
			continue
		}
		k := fseShift(nstates, f)
		j0 := ((2 * nstates) >> uint(k)) - f
		for j := 0; j < f; j++ {
			e := fseDecoderEntry{symbol: uint8(i)}
			if j < j0 {
				e.k = uint8(k)
				e.delta = int16(((f + j) << uint(k)) - nstates)
			} else {
				e.k = uint8(k - 1)
				e.delta = int16((j - j0) << uint(k-1))
			}
			t[n] = e
			n++
		}
	}
}

// fseInitValueDecoderTable is fseInitDecoderTable for L, M and D tables.
func fseInitValueDecoderTable(nstates int, freq []uint16, vbits []uint8, vbase []int32, t []fseValueDecoderEntry) {
	n := 0
	for i, f16 := range freq {
		f := int(f16)
		if f == 0 {
			continue
		}
		k := fseShift(nstates, f)
		j0 := ((2 * nstates) >> uint(k)) - f
		for j := 0; j < f; j++ {
			e := fseValueDecoderEntry{valueBits: vbits[i], vbase: vbase[i]}
			if j < j0 {
				e.totalBits = uint8(k) + e.valueBits
				e.delta = int16(((f + j) << uint(k)) - nstates)
			} else {
				e.totalBits = uint8(k-1) + e.valueBits
				e.delta = int16((j - j0) << uint(k-1))
			}
			t[n] = e
			n++
		}
	}
}

// decode returns the next symbol and advances *state. By construction of
// the table the new state stays below the table size.
func (s *fseInStream) decode(state *uint16, t []fseDecoderEntry) uint8 {
	e := t[*state]
	*state = uint16(int(e.delta) + int(s.pull(int(e.k))))
	return e.symbol
}

// valueDecode returns the next L, M or D value and advances *state.
func (s *fseInStream) valueDecode(state *uint16, t []fseValueDecoderEntry) int32 {
	e := t[*state]
	v := uint32(s.pull(int(e.totalBits)))
	*state = uint16(int(e.delta) + int(v>>e.valueBits))
	return e.vbase + int32(v&(1<<e.valueBits-1))
}

// fseEncoderEntry is the encoder table entry for one symbol.
type fseEncoderEntry struct {
	s0     int // first state requiring a k-bit shift
	k      int // states >= s0 shift k bits, others k-1
	delta0 int // next state increment if state >= s0
	delta1 int // next state increment if state < s0
}

func fseInitEncoderTable(nstates int, freq []uint16, t []fseEncoderEntry) {
	offset := 0
	for i, f16 := range freq {
		f := int(f16)
		if f == 0 {
			continue
		}
		k := fseShift(nstates, f)
		t[i].s0 = (f << uint(k)) - nstates
		t[i].k = k
		t[i].delta0 = offset - f + (nstates >> uint(k))
		if k > 0 { // with k == 0 every state is >= s0 == 0
			t[i].delta1 = offset - f + (nstates >> uint(k-1))
		}
		offset += f
	}
}

// fseEncode writes the state bits for symbol and advances *state.
func fseEncode(state *int, e fseEncoderEntry, out *fseOutStream) {
	s := *state
	nbits, delta := e.k-1, e.delta1
	if s >= e.s0 {
		nbits, delta = e.k, e.delta0
	}
	out.push(nbits, uint64(s)&(1<<uint(nbits)-1))
	*state = delta + (s >> uint(nbits))
}

// fseNormalizeFreq scales the occurrence counts t to frequencies summing
// to nstates, keeping every used symbol at frequency >= 1.
func fseNormalizeFreq(nstates int, t []uint32, freq []uint16) {
	var sCount uint32
	remaining := nstates
	maxFreq, maxFreqSym := 0, 0
	shift := uint(bits.LeadingZeros32(uint32(nstates)) - 1)
	for _, v := range t {
		sCount += v
	}
	var step uint32
	if sCount != 0 {
		step = (uint32(1) << 31) / sCount
	}
	for i, v := range t {
		f := int((((v * step) >> shift) + 1) >> 1)
		if f == 0 && v != 0 {
			f = 1
		}
		freq[i] = uint16(f)
		remaining -= f
		if f > maxFreq {
			maxFreq = f
			maxFreqSym = i
		}
	}
	if -remaining < maxFreq>>2 {
		freq[maxFreqSym] = uint16(int(freq[maxFreqSym]) + remaining)
	} else {
		fseAdjustFreqs(freq, -remaining)
	}
}

func fseAdjustFreqs(freq []uint16, overrun int) {
	for shift := 3; overrun != 0 && shift >= 0; shift-- {
		for sym := range freq {
			if freq[sym] > 1 {
				n := (int(freq[sym]) - 1) >> uint(shift)
				if n > overrun {
					n = overrun
				}
				freq[sym] -= uint16(n)
				overrun -= n
				if overrun == 0 {
					break
				}
			}
		}
	}
}
