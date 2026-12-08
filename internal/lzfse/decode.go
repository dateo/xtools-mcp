// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

// Stream and LZFSE block decoder, ported from lzfse_decode_base.c. The
// reference decoder can pause when the destination buffer is full; this
// port decodes into a growing slice, so it runs every block to completion.

import (
	"encoding/binary"
	"fmt"
)

// Decode decodes a complete LZFSE stream. Bytes after the end-of-stream
// block are ignored, as in the reference decoder.
func Decode(src []byte) ([]byte, error) {
	dst := []byte{}
	pos := 0
	for {
		if len(src)-pos < 4 {
			return nil, ErrTruncated
		}
		var err error
		switch magic := binary.LittleEndian.Uint32(src[pos:]); magic {
		case magicEndOfStream:
			return dst, nil
		case magicUncompressed:
			if len(src)-pos < 8 {
				return nil, ErrTruncated
			}
			n := uint64(binary.LittleEndian.Uint32(src[pos+4:]))
			pos += 8
			if n > uint64(len(src)-pos) {
				return nil, ErrTruncated
			}
			dst = append(dst, src[pos:pos+int(n)]...)
			pos += int(n)
		case magicLZVN:
			if len(src)-pos < 12 {
				return nil, ErrTruncated
			}
			nRaw := binary.LittleEndian.Uint32(src[pos+4:])
			nPayload := uint64(binary.LittleEndian.Uint32(src[pos+8:]))
			pos += 12
			if nPayload > uint64(len(src)-pos) {
				return nil, ErrTruncated
			}
			dst, err = lzvnDecode(dst, src[pos:pos+int(nPayload)], nRaw)
			pos += int(nPayload)
		case magicCompressedV1, magicCompressedV2:
			dst, pos, err = decodeLZFSEBlock(dst, src, pos, magic)
		default:
			return nil, fmt.Errorf("%w: unknown block magic %#08x at offset %d", ErrCorrupt, magic, pos)
		}
		if err != nil {
			return nil, err
		}
	}
}

// blockHeader holds the fields of lzfse_compressed_block_header_v1; a v2
// header is unpacked into the same form.
type blockHeader struct {
	nLiterals            uint32
	nMatches             uint32
	nLiteralPayloadBytes uint32
	nLMDPayloadBytes     uint32
	literalBits          int32
	literalState         [4]uint16
	lmdBits              int32
	lState               uint16
	mState               uint16
	dState               uint16
	// Normalized frequency tables, in this order: L, M, D, literals.
	freq [lSymbols + mSymbols + dSymbols + literalSymbols]uint16
}

func (h *blockHeader) lFreq() []uint16 { return h.freq[:lSymbols] }
func (h *blockHeader) mFreq() []uint16 { return h.freq[lSymbols : lSymbols+mSymbols] }
func (h *blockHeader) dFreq() []uint16 {
	return h.freq[lSymbols+mSymbols : lSymbols+mSymbols+dSymbols]
}
func (h *blockHeader) literalFreq() []uint16 { return h.freq[lSymbols+mSymbols+dSymbols:] }

// valid mirrors lzfse_check_block_header_v1.
func (h *blockHeader) valid() bool {
	if h.nLiterals > literalsPerBlock || h.nMatches > matchesPerBlock {
		return false
	}
	for _, s := range h.literalState {
		if s >= literalStates {
			return false
		}
	}
	return h.lState < lStates && h.mState < mStates && h.dState < dStates &&
		fseCheckFreq(h.lFreq(), lStates) &&
		fseCheckFreq(h.mFreq(), mStates) &&
		fseCheckFreq(h.dFreq(), dStates) &&
		fseCheckFreq(h.literalFreq(), literalStates)
}

// parseV1Header reads the 772-byte uncompressed-table header.
func parseV1Header(b []byte) blockHeader {
	le := binary.LittleEndian
	h := blockHeader{
		nLiterals:            le.Uint32(b[12:]),
		nMatches:             le.Uint32(b[16:]),
		nLiteralPayloadBytes: le.Uint32(b[20:]),
		nLMDPayloadBytes:     le.Uint32(b[24:]),
		literalBits:          int32(le.Uint32(b[28:])),
		lmdBits:              int32(le.Uint32(b[40:])),
		lState:               le.Uint16(b[44:]),
		mState:               le.Uint16(b[46:]),
		dState:               le.Uint16(b[48:]),
	}
	for i := range h.literalState {
		h.literalState[i] = le.Uint16(b[32+2*i:])
	}
	for i := range h.freq {
		h.freq[i] = le.Uint16(b[50+2*i:])
	}
	return h
}

// field extracts nbits bits of v starting at bit offset.
func field(v uint64, offset, nbits uint) uint32 {
	return uint32((v >> offset) & (1<<nbits - 1))
}

// parseV2Header unpacks a compressed-table header; b is exactly the header
// (header_size bytes). It mirrors lzfse_decode_v1.
func parseV2Header(b []byte) (blockHeader, bool) {
	le := binary.LittleEndian
	v0, v1, v2 := le.Uint64(b[8:]), le.Uint64(b[16:]), le.Uint64(b[24:])
	h := blockHeader{
		nLiterals:            field(v0, 0, 20),
		nLiteralPayloadBytes: field(v0, 20, 20),
		nMatches:             field(v0, 40, 20),
		literalBits:          int32(field(v0, 60, 3)) - 7,
		nLMDPayloadBytes:     field(v1, 40, 20),
		lmdBits:              int32(field(v1, 60, 3)) - 7,
		lState:               uint16(field(v2, 32, 10)),
		mState:               uint16(field(v2, 42, 10)),
		dState:               uint16(field(v2, 52, 10)),
	}
	for i := range h.literalState {
		h.literalState[i] = uint16(field(v1, uint(10*i), 10))
	}
	freq := b[v2FixedHeaderSize:]
	if len(freq) == 0 {
		return h, true // tables omitted
	}
	var accum uint32
	accumBits := 0
	for i := range h.freq {
		for len(freq) > 0 && accumBits+8 <= 32 {
			accum |= uint32(freq[0]) << uint(accumBits)
			accumBits += 8
			freq = freq[1:]
		}
		value, nbits := decodeFreqValue(accum)
		if nbits > accumBits {
			return h, false
		}
		h.freq[i] = value
		accum >>= uint(nbits)
		accumBits -= nbits
	}
	// The table must end exactly at the end of the header.
	return h, accumBits < 8 && len(freq) == 0
}

// decodeFreqValue decodes one frequency of the fixed Huffman-like code of
// v2 headers and returns it with its length in bits.
func decodeFreqValue(bits uint32) (uint16, int) {
	nbitsTable := [32]int8{
		2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14,
		2, 3, 2, 5, 2, 3, 2, 8, 2, 3, 2, 5, 2, 3, 2, 14,
	}
	valueTable := [32]int8{
		0, 2, 1, 4, 0, 3, 1, -1, 0, 2, 1, 5, 0, 3, 1, -1,
		0, 2, 1, 6, 0, 3, 1, -1, 0, 2, 1, 7, 0, 3, 1, -1,
	}
	b := bits & 31
	n := int(nbitsTable[b])
	switch n {
	case 8:
		return uint16(8 + (bits>>4)&0xf), n
	case 14:
		return uint16(24 + (bits>>4)&0x3ff), n
	}
	return uint16(valueTable[b]), n
}

// decodeLZFSEBlock decodes the bvx1 or bvx2 block at src[pos:] and returns
// the extended dst and the offset of the next block.
func decodeLZFSEBlock(dst, src []byte, pos int, magic uint32) ([]byte, int, error) {
	var h blockHeader
	var headerSize uint64
	if magic == magicCompressedV2 {
		if len(src)-pos < v2FixedHeaderSize {
			return nil, 0, ErrTruncated
		}
		headerSize = uint64(binary.LittleEndian.Uint32(src[pos+24:]))
		if headerSize > uint64(len(src)-pos) {
			return nil, 0, ErrTruncated
		}
		if headerSize < v2FixedHeaderSize {
			return nil, 0, fmt.Errorf("%w: bvx2 header size %d", ErrCorrupt, headerSize)
		}
		var ok bool
		if h, ok = parseV2Header(src[pos : pos+int(headerSize)]); !ok {
			return nil, 0, fmt.Errorf("%w: bad bvx2 frequency tables", ErrCorrupt)
		}
	} else {
		if len(src)-pos < v1HeaderSize {
			return nil, 0, ErrTruncated
		}
		h = parseV1Header(src[pos : pos+v1HeaderSize])
		headerSize = v1HeaderSize
	}
	// The whole block must be present.
	if headerSize+uint64(h.nLiteralPayloadBytes)+uint64(h.nLMDPayloadBytes) > uint64(len(src)-pos) {
		return nil, 0, ErrTruncated
	}
	if !h.valid() {
		return nil, 0, fmt.Errorf("%w: bad LZFSE block header", ErrCorrupt)
	}
	litStart := pos + int(headerSize)
	lmdStart := litStart + int(h.nLiteralPayloadBytes)
	lmdEnd := lmdStart + int(h.nLMDPayloadBytes)

	var (
		literalDecoder [literalStates]fseDecoderEntry
		lDecoder       [lStates]fseValueDecoderEntry
		mDecoder       [mStates]fseValueDecoderEntry
		dDecoder       [dStates]fseValueDecoderEntry
	)
	fseInitDecoderTable(literalStates, h.literalFreq(), literalDecoder[:])
	fseInitValueDecoderTable(lStates, h.lFreq(), lExtraBits[:], lBaseValue[:], lDecoder[:])
	fseInitValueDecoderTable(mStates, h.mFreq(), mExtraBits[:], mBaseValue[:], mDecoder[:])
	fseInitValueDecoderTable(dStates, h.dFreq(), dExtraBits[:], dBaseValue[:], dDecoder[:])

	// Literals: four interleaved FSE streams, read backwards from the end of
	// the literal payload. Like the reference, the reader may look at bytes
	// before the payload (the header), so its lower bound is the start of src.
	literals := make([]byte, (h.nLiterals+3)&^3)
	var in fseInStream
	if !in.init(int(h.literalBits), src, lmdStart, 0) {
		return nil, 0, fmt.Errorf("%w: bad literal stream", ErrCorrupt)
	}
	states := h.literalState
	for i := 0; i < len(literals); i += 4 {
		if !in.flush() {
			return nil, 0, fmt.Errorf("%w: literal stream overrun", ErrCorrupt)
		}
		literals[i+0] = in.decode(&states[0], literalDecoder[:])
		literals[i+1] = in.decode(&states[1], literalDecoder[:])
		literals[i+2] = in.decode(&states[2], literalDecoder[:])
		literals[i+3] = in.decode(&states[3], literalDecoder[:])
	}

	// L, M, D triplets, read backwards from the end of the LMD payload.
	if !in.init(int(h.lmdBits), src, lmdEnd, lmdStart) {
		return nil, 0, fmt.Errorf("%w: bad LMD stream", ErrCorrupt)
	}
	lState, mState, dState := h.lState, h.mState, h.dState
	lit := 0
	var d int32 = -1 // no previous distance yet
	for range h.nMatches {
		if !in.flush() {
			return nil, 0, fmt.Errorf("%w: LMD stream overrun", ErrCorrupt)
		}
		l := int(in.valueDecode(&lState, lDecoder[:]))
		if lit+l > len(literals) {
			return nil, 0, fmt.Errorf("%w: literal run past literal buffer", ErrCorrupt)
		}
		m := int(in.valueDecode(&mState, mDecoder[:]))
		if newD := in.valueDecode(&dState, dDecoder[:]); newD != 0 {
			d = newD
		}
		// The match may reach back into earlier blocks, but not before the
		// start of the output.
		if d <= 0 || int64(d) > int64(len(dst)+l) {
			return nil, 0, fmt.Errorf("%w: match distance %d out of range", ErrCorrupt, d)
		}
		dst = append(dst, literals[lit:lit+l]...)
		lit += l
		dst = appendMatch(dst, int(d), m)
	}
	if in.bad {
		return nil, 0, fmt.Errorf("%w: bit stream exhausted", ErrCorrupt)
	}
	return dst, lmdEnd, nil
}

// appendMatch appends m bytes copied from distance d back in dst; the
// regions may overlap (d < m repeats the last d bytes). 1 <= d <= len(dst).
func appendMatch(dst []byte, d, m int) []byte {
	n := len(dst)
	if cap(dst)-n < m {
		grown := make([]byte, n, max(2*cap(dst), n+m))
		copy(grown, dst)
		dst = grown
	}
	dst = dst[:n+m]
	for i := 0; i < m; {
		i += copy(dst[n+i:n+m], dst[n+i-d:n+i])
	}
	return dst
}
