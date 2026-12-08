// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

// LZFSE encoder, ported from lzfse_encode.c and lzfse_encode_base.c. The
// output buffer grows as needed, so the reference's "destination full"
// paths do not exist. Positions are absolute offsets into src; the
// reference's translation of offsets for inputs of 4 GiB and more is
// modelled by the window fields base and srcEnd.

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// Match search tunables (lzfse_tunables.h), the values Apple ships.
const (
	hashBits  = 14
	hashWidth = 4
	goodMatch = 40 // matches at least this long are emitted at once

	hashValues     = 1 << hashBits
	maxMatchLength = 100 * maxMValue
	invalidPos     = -4 * maxDValue
)

// Encode compresses src into an LZFSE stream, choosing the block type as
// the reference lzfse_encode_buffer does: inputs shorter than 8 bytes are
// stored uncompressed, inputs shorter than 4096 bytes are LZVN encoded
// ("bvxn"), larger ones LZFSE encoded ("bvx2"). If the result does not
// shrink the data (LZVN payload not smaller than the input, or the LZFSE
// stream larger than the uncompressed stream) the input is stored
// uncompressed ("bvx-").
func Encode(src []byte) []byte {
	n := len(src)
	switch {
	case n < lzvnMinSrcSize:
	case n < lzvnThreshold:
		payload := lzvnEncode(src)
		if len(payload) < n {
			out := make([]byte, 0, 12+len(payload)+4)
			out = binary.LittleEndian.AppendUint32(out, magicLZVN)
			out = binary.LittleEndian.AppendUint32(out, uint32(n))
			out = binary.LittleEndian.AppendUint32(out, uint32(len(payload)))
			out = append(out, payload...)
			return binary.LittleEndian.AppendUint32(out, magicEndOfStream)
		}
	default:
		if out, ok := lzfseEncode(src); ok && len(out) <= n+12 {
			return out
		}
	}
	return encodeUncompressed(src)
}

// encodeUncompressed stores src in "bvx-" blocks.
func encodeUncompressed(src []byte) []byte {
	out := make([]byte, 0, len(src)+12)
	for first := true; first || len(src) > 0; first = false {
		n := min(len(src), math.MaxInt32-1)
		out = binary.LittleEndian.AppendUint32(out, magicUncompressed)
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
		out = append(out, src[:n]...)
		src = src[n:]
	}
	return binary.LittleEndian.AppendUint32(out, magicEndOfStream)
}

// historySet is one line of the match history: the last hashWidth
// positions whose 4 bytes hashed here, and those 4 bytes.
type historySet struct {
	pos   [hashWidth]int
	value [hashWidth]uint32
}

// lzfseMatch is a match of length bytes at pos copying from ref < pos.
type lzfseMatch struct {
	pos, ref, length int
}

// lzfseEncoder is lzfse_encoder_state.
type lzfseEncoder struct {
	src        []byte
	srcLiteral int // next byte not yet covered by a pushed L, M, D
	srcEncodeI int // next position to search
	// The reference works on a window of src: offsets below base were
	// translated away (lzfse_encode_translate), srcEnd is the end of the
	// current call of lzfse_encode_base.
	base, srcEnd int
	dst          []byte
	pending      lzfseMatch

	nMatches  int
	nLiterals int
	lValues   [matchesPerBlock]uint32
	mValues   [matchesPerBlock]uint32
	dValues   [matchesPerBlock]uint32
	literals  [literalsPerBlock]byte
	history   [hashValues]historySet
}

// lzfseEncode returns the complete stream (blocks and end-of-stream) for
// src. ok is false only if a match could not be stored even in an empty
// block, which the reference treats as a failure too.
func lzfseEncode(src []byte) (out []byte, ok bool) {
	s := &lzfseEncoder{src: src, dst: make([]byte, 0, len(src)/2+64)}
	line := historySet{}
	for i := range line.pos {
		line.pos[i] = invalidPos
	}
	for i := range s.history {
		s.history[i] = line
	}
	// lzfse_encode_buffer: inputs of 4 GiB and more go through the encoder
	// in windows of encoderBlockSize, which bounds match lengths and
	// backward expansion at window edges.
	n := len(src)
	if uint64(n) >= chunkThreshold {
		s.srcEnd = encoderBlockSize
		if !s.encodeBase() {
			return nil, false
		}
		remaining := n - encoderBlockSize
		for remaining >= encoderBlockSize {
			s.srcEnd = s.base + 2*encoderBlockSize
			if !s.encodeBase() {
				return nil, false
			}
			s.base += encoderBlockSize
			remaining -= encoderBlockSize
		}
	}
	s.srcEnd = n
	if !s.encodeBase() || !s.finish() {
		return nil, false
	}
	return s.dst, true
}

const encoderBlockSize = 262144

// chunkThreshold is the input size from which the reference switches to
// windows; a variable so that tests can exercise that path.
var chunkThreshold uint64 = 0xffffffff

func hashX(x uint32) uint32 { return (x * 2654435761) >> (32 - hashBits) }

// encodeBase is the match search front end (lzfse_encode_base).
func (s *lzfseEncoder) encodeBase() bool {
	src := s.src
	end := s.srcEnd - 8 // 8 bytes of margin at the end
	for ; s.srcEncodeI < end; s.srcEncodeI++ {
		pos := s.srcEncodeI
		x := load4(src, pos)
		line := &s.history[hashX(x)]
		h := *line
		ok := true
		if pos >= s.srcLiteral { // else still covered by a previous match
			ok = s.searchAt(pos, x, &h)
		}
		if !ok {
			return false
		}
		// Component 0 is the most recent.
		*line = historySet{
			pos:   [hashWidth]int{pos, h.pos[0], h.pos[1], h.pos[2]},
			value: [hashWidth]uint32{x, h.value[0], h.value[1], h.value[2]},
		}
	}
	return true
}

// searchAt looks for a match at pos among the history line h and feeds the
// result to the pending-match heuristic.
func (s *lzfseEncoder) searchAt(pos int, x uint32, h *historySet) bool {
	src := s.src
	incoming := lzfseMatch{pos: pos}
	// Only matches of 4 bytes or more are considered.
	for k := range hashWidth {
		if h.value[k] != x {
			continue
		}
		ref := h.pos[k]
		if ref+maxDValue < pos {
			continue // too far (or the invalid initial position)
		}
		length := 4
		maxLength := s.srcEnd - pos - 8 // stay clear of the end of the window
		for length < maxLength {
			d := binary.LittleEndian.Uint64(src[ref+length:]) ^ binary.LittleEndian.Uint64(src[pos+length:])
			if d == 0 {
				length += 8
				continue
			}
			length += bits.TrailingZeros64(d) >> 3
			break
		}
		if length > incoming.length {
			incoming.length = length
			incoming.ref = ref
		}
	}

	if incoming.length == 0 {
		// Do not let the literal backlog grow too large for a block.
		if pos-s.srcLiteral > 8*maxLValue {
			if s.pending.length > 0 {
				if !s.backendMatch(s.pending) {
					return false
				}
				s.pending = lzfseMatch{}
			} else if !s.backendLiterals(maxLValue) {
				return false
			}
		}
		return true
	}

	// Limit the forward length; backward expansion is bounded by the
	// literal backlog above.
	incoming.length = min(incoming.length, maxMatchLength)
	for incoming.pos > s.srcLiteral && incoming.ref > s.base && src[incoming.ref-1] == src[incoming.pos-1] {
		incoming.pos--
		incoming.ref--
	}
	incoming.length += pos - incoming.pos

	// Match filtering heuristic (from LZVN).
	switch {
	case incoming.length >= goodMatch:
		if !s.backendMatch(incoming) {
			return false
		}
		s.pending = lzfseMatch{}
	case s.pending.length == 0:
		s.pending = incoming
	case s.pending.pos+s.pending.length <= incoming.pos:
		// No overlap: emit pending, keep incoming.
		if !s.backendMatch(s.pending) {
			return false
		}
		s.pending = incoming
	default:
		// Overlap: emit the longer one.
		best := s.pending
		if incoming.length > s.pending.length {
			best = incoming
		}
		if !s.backendMatch(best) {
			return false
		}
		s.pending = lzfseMatch{}
	}
	return true
}

// finish emits the pending match, the trailing literals, the last block and
// the end-of-stream marker (lzfse_encode_finish).
func (s *lzfseEncoder) finish() bool {
	if s.pending.length > 0 {
		if !s.backendMatch(s.pending) {
			return false
		}
		s.pending = lzfseMatch{}
	}
	if l := len(s.src) - s.srcLiteral; l > 0 && !s.backendLiterals(l) {
		return false
	}
	s.encodeMatches()
	s.dst = binary.LittleEndian.AppendUint32(s.dst, magicEndOfStream)
	return true
}

// backendMatch stores match, first writing out the current block if it is
// full.
func (s *lzfseEncoder) backendMatch(match lzfseMatch) bool {
	if s.pushMatch(match) {
		return true
	}
	s.encodeMatches()
	return s.pushMatch(match)
}

// backendLiterals stores the next l bytes as literals, as a match of
// length 0 at distance 1.
func (s *lzfseEncoder) backendLiterals(l int) bool {
	pos := s.srcLiteral + l
	return s.backendMatch(lzfseMatch{pos: pos, ref: pos - 1})
}

// pushMatch splits match into L, M, D triplets within the encodable
// ranges and stores them. On failure (block full) the state is unchanged.
func (s *lzfseEncoder) pushMatch(match lzfseMatch) bool {
	nMatches0, nLiterals0, srcLiteral0 := s.nMatches, s.nLiterals, s.srcLiteral
	l := match.pos - s.srcLiteral
	m := match.length
	d := match.pos - match.ref
	ok := true
	for ok && l > maxLValue {
		// D=1 is the most frequent distance; it is not used with M=0.
		ok = s.pushLMD(maxLValue, 0, 1)
		l -= maxLValue
	}
	for ok && m > maxMValue {
		ok = s.pushLMD(l, maxMValue, d)
		l = 0
		m -= maxMValue
	}
	if ok && (l > 0 || m > 0) {
		ok = s.pushLMD(l, m, d)
	}
	if !ok {
		s.nMatches, s.nLiterals, s.srcLiteral = nMatches0, nLiterals0, srcLiteral0
	}
	return ok
}

// pushLMD stores one triplet and its literals, if the block has room.
func (s *lzfseEncoder) pushLMD(l, m, d int) bool {
	// The margins match the reference, which copies literals 16 bytes at a
	// time and pads them to a multiple of 4.
	if s.nMatches+1+8 > matchesPerBlock || s.nLiterals+l+16 > literalsPerBlock {
		return false
	}
	n := s.nMatches
	s.nMatches++
	s.lValues[n] = uint32(l)
	s.mValues[n] = uint32(m)
	s.dValues[n] = uint32(d)
	copy(s.literals[s.nLiterals:], s.src[s.srcLiteral:s.srcLiteral+l])
	s.nLiterals += l
	s.srcLiteral += l + m
	return true
}

// encodeMatches writes the stored triplets and literals as a "bvx2" block
// and empties the block state (lzfse_encode_matches).
func (s *lzfseEncoder) encodeMatches() {
	if s.nLiterals == 0 && s.nMatches == 0 {
		return
	}
	// Four interleaved literal streams: pad with zeros to a multiple of 4.
	for s.nLiterals&3 != 0 {
		s.literals[s.nLiterals] = 0
		s.nLiterals++
	}
	lValues := s.lValues[:s.nMatches]
	mValues := s.mValues[:s.nMatches]
	dValues := s.dValues[:s.nMatches]
	literals := s.literals[:s.nLiterals]

	// A distance equal to the previous one is coded as 0.
	var dPrev uint32
	for i, d := range dValues {
		if d == dPrev {
			dValues[i] = 0
		} else {
			dPrev = d
		}
	}

	var (
		lOcc       [lSymbols]uint32
		mOcc       [mSymbols]uint32
		dOcc       [dSymbols]uint32
		literalOcc [literalSymbols]uint32
		lSum, mSum uint32
	)
	for _, l := range lValues {
		lSum += l
		lOcc[lSymbolOf[l]]++
	}
	for _, m := range mValues {
		mSum += m
		mOcc[mSymbolOf[m]]++
	}
	for _, d := range dValues {
		dOcc[dSymbolOf(int32(d))]++
	}
	for _, c := range literals {
		literalOcc[c]++
	}

	var h blockHeader
	h.nMatches = uint32(s.nMatches)
	h.nLiterals = uint32(s.nLiterals)
	fseNormalizeFreq(lStates, lOcc[:], h.lFreq())
	fseNormalizeFreq(mStates, mOcc[:], h.mFreq())
	fseNormalizeFreq(dStates, dOcc[:], h.dFreq())
	fseNormalizeFreq(literalStates, literalOcc[:], h.literalFreq())
	freqTable := encodeFreqTable(&h)

	var (
		lEncoder       [lSymbols]fseEncoderEntry
		mEncoder       [mSymbols]fseEncoderEntry
		dEncoder       [dSymbols]fseEncoderEntry
		literalEncoder [literalSymbols]fseEncoderEntry
	)
	fseInitEncoderTable(lStates, h.lFreq(), lEncoder[:])
	fseInitEncoderTable(mStates, h.mFreq(), mEncoder[:])
	fseInitEncoderTable(dStates, h.dFreq(), dEncoder[:])
	fseInitEncoderTable(literalStates, h.literalFreq(), literalEncoder[:])

	// Payloads are written after the header, which is assembled last.
	headerSize := v2FixedHeaderSize + len(freqTable)
	blockStart := len(s.dst)
	s.dst = append(s.dst, make([]byte, headerSize)...)

	// Literals, encoded last to first so that they decode first to last.
	{
		var out fseOutStream
		var st [4]int
		litStart := len(s.dst)
		for i := len(literals); i > 0; {
			i -= 4
			fseEncode(&st[3], literalEncoder[literals[i+3]], &out)
			fseEncode(&st[2], literalEncoder[literals[i+2]], &out)
			fseEncode(&st[1], literalEncoder[literals[i+1]], &out)
			fseEncode(&st[0], literalEncoder[literals[i+0]], &out)
			s.dst = out.flush(s.dst)
		}
		s.dst = out.finish(s.dst)
		h.literalBits = int32(out.nbits)
		h.nLiteralPayloadBytes = uint32(len(s.dst) - litStart)
		for i := range st {
			h.literalState[i] = uint16(st[i])
		}
	}

	// L, M, D triplets, last to first, after 8 bytes of zero padding that
	// lets the decoder read ahead.
	{
		var out fseOutStream
		var lState, mState, dState int
		lmdStart := len(s.dst)
		s.dst = append(s.dst, 0, 0, 0, 0, 0, 0, 0, 0)
		for i := len(lValues) - 1; i >= 0; i-- {
			d := int32(dValues[i])
			dSym := dSymbolOf(d)
			out.push(int(dExtraBits[dSym]), uint64(d-dBaseValue[dSym]))
			fseEncode(&dState, dEncoder[dSym], &out)

			m := int32(mValues[i])
			mSym := mSymbolOf[m]
			out.push(int(mExtraBits[mSym]), uint64(m-mBaseValue[mSym]))
			fseEncode(&mState, mEncoder[mSym], &out)

			l := int32(lValues[i])
			lSym := lSymbolOf[l]
			out.push(int(lExtraBits[lSym]), uint64(l-lBaseValue[lSym]))
			fseEncode(&lState, lEncoder[lSym], &out)

			s.dst = out.flush(s.dst)
		}
		s.dst = out.finish(s.dst)
		h.lmdBits = int32(out.nbits)
		h.nLMDPayloadBytes = uint32(len(s.dst) - lmdStart)
		h.lState, h.mState, h.dState = uint16(lState), uint16(mState), uint16(dState)
	}

	// Header (lzfse_encode_v1_state).
	hdr := s.dst[blockStart : blockStart+headerSize]
	le := binary.LittleEndian
	le.PutUint32(hdr[0:], magicCompressedV2)
	le.PutUint32(hdr[4:], lSum+mSum)
	le.PutUint64(hdr[8:], uint64(h.nLiterals)|
		uint64(h.nLiteralPayloadBytes)<<20|
		uint64(h.nMatches)<<40|
		uint64(7+h.literalBits)<<60)
	le.PutUint64(hdr[16:], uint64(h.literalState[0])|
		uint64(h.literalState[1])<<10|
		uint64(h.literalState[2])<<20|
		uint64(h.literalState[3])<<30|
		uint64(h.nLMDPayloadBytes)<<40|
		uint64(7+h.lmdBits)<<60)
	le.PutUint64(hdr[24:], uint64(headerSize)|
		uint64(h.lState)<<32|
		uint64(h.mState)<<42|
		uint64(h.dState)<<52)
	copy(hdr[v2FixedHeaderSize:], freqTable)

	s.nLiterals = 0
	s.nMatches = 0
}

// encodeFreqTable packs the four frequency tables with the fixed code of
// v2 headers (lzfse_encode_v1_freq_table).
func encodeFreqTable(h *blockHeader) []byte {
	var out []byte
	var accum uint32
	accumBits := 0
	for _, f := range h.freq {
		b, n := encodeFreqValue(int(f))
		accum |= b << uint(accumBits)
		accumBits += n
		for accumBits >= 8 {
			out = append(out, byte(accum))
			accum >>= 8
			accumBits -= 8
		}
	}
	if accumBits > 0 {
		out = append(out, byte(accum))
	}
	return out
}

// encodeFreqValue returns the code for one frequency (0-1047), read from
// the least significant bit, and its length.
func encodeFreqValue(v int) (uint32, int) {
	switch v {
	case 0:
		return 0, 2
	case 1:
		return 2, 2
	case 2:
		return 1, 3
	case 3:
		return 5, 3
	case 4:
		return 3, 5
	case 5:
		return 11, 5
	case 6:
		return 19, 5
	case 7:
		return 27, 5
	}
	if v < 24 {
		return 7 + uint32(v-8)<<4, 8
	}
	return uint32(v-24)<<4 + 15, 14
}
