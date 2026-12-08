// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

// Package lzfse decodes and encodes LZFSE streams, the compression format
// of Apple's Compression framework (COMPRESSION_LZFSE), in pure Go.
//
// A stream is a sequence of blocks, each starting with a 4-byte magic:
// "bvx-" (uncompressed), "bvxn" (LZVN), "bvx1" (LZFSE with uncompressed
// tables), "bvx2" (LZFSE with compressed tables), ended by "bvx$".
package lzfse

import "errors"

var (
	// ErrTruncated reports a stream that ends before its end-of-stream block.
	ErrTruncated = errors.New("lzfse: truncated input")
	// ErrCorrupt reports a stream that is not valid LZFSE.
	ErrCorrupt = errors.New("lzfse: corrupt input")
)

// Block magics, little-endian.
const (
	magicEndOfStream  = 0x24787662 // bvx$
	magicUncompressed = 0x2d787662 // bvx-
	magicCompressedV1 = 0x31787662 // bvx1
	magicCompressedV2 = 0x32787662 // bvx2
	magicLZVN         = 0x6e787662 // bvxn
)

// Format constants from lzfse_internal.h and lzfse_tunables.h.
const (
	lSymbols       = 20
	mSymbols       = 20
	dSymbols       = 64
	literalSymbols = 256
	lStates        = 64
	mStates        = 64
	dStates        = 256
	literalStates  = 1024

	matchesPerBlock  = 10000
	literalsPerBlock = 4 * matchesPerBlock

	maxLValue = 315
	maxMValue = 2359
	maxDValue = 262139

	// Inputs shorter than this are encoded with LZVN instead of LZFSE.
	lzvnThreshold = 4096
	// Inputs shorter than this are stored uncompressed.
	lzvnMinSrcSize = 8

	v1HeaderSize      = 772 // sizeof(lzfse_compressed_block_header_v1)
	v2FixedHeaderSize = 32  // lzfse_compressed_block_header_v2 up to freq
)

// L, M and D values are coded as an FSE symbol giving a base value plus
// extra raw bits.
var (
	lExtraBits = [lSymbols]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 5, 8,
	}
	lBaseValue = [lSymbols]int32{
		0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 20, 28, 60,
	}
	mExtraBits = [mSymbols]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 5, 8, 11,
	}
	mBaseValue = [mSymbols]int32{
		0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 24, 56, 312,
	}
	dExtraBits = [dSymbols]uint8{
		0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3,
		4, 4, 4, 4, 5, 5, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7,
		8, 8, 8, 8, 9, 9, 9, 9, 10, 10, 10, 10, 11, 11, 11, 11,
		12, 12, 12, 12, 13, 13, 13, 13, 14, 14, 14, 14, 15, 15, 15, 15,
	}
	dBaseValue = [dSymbols]int32{
		0, 1, 2, 3, 4, 6, 8, 10, 12, 16,
		20, 24, 28, 36, 44, 52, 60, 76, 92, 108,
		124, 156, 188, 220, 252, 316, 380, 444, 508, 636,
		764, 892, 1020, 1276, 1532, 1788, 2044, 2556, 3068, 3580,
		4092, 5116, 6140, 7164, 8188, 10236, 12284, 14332, 16380, 20476,
		24572, 28668, 32764, 40956, 49148, 57340, 65532, 81916, 98300, 114684,
		131068, 163836, 196604, 229372,
	}
)

// Symbol lookup for the encoder (lzfse_encode_tables.h). The reference
// hard-codes these tables; they are derived here from the base values,
// which gives the same result: the largest symbol whose base is <= value.
var (
	lSymbolOf [maxLValue + 1]uint8
	mSymbolOf [maxMValue + 1]uint8
	// dSymbolIndex mirrors d_base_from_value: four ranges of D, each
	// quantized to 64 slots.
	dSymbolIndex [256]uint8
)

func init() {
	fill := func(dst []uint8, base []int32) {
		sym := 0
		for v := range dst {
			for sym+1 < len(base) && int(base[sym+1]) <= v {
				sym++
			}
			dst[v] = uint8(sym)
		}
	}
	fill(lSymbolOf[:], lBaseValue[:])
	fill(mSymbolOf[:], mBaseValue[:])
	for i := range dSymbolIndex {
		dSymbolIndex[i] = dSymbolSearch(dIndexValue(i))
	}
}

// dSymbolSearch returns the largest D symbol whose base is <= v.
func dSymbolSearch(v int32) uint8 {
	sym := 0
	for sym+1 < dSymbols && dBaseValue[sym+1] <= v {
		sym++
	}
	return uint8(sym)
}

// dIndexValue is the smallest D value mapped to slot i of dSymbolIndex.
func dIndexValue(i int) int32 {
	switch {
	case i < 64:
		return int32(i)
	case i < 128:
		return int32(60 + (i-64)<<4)
	case i < 192:
		return int32(1020 + (i-128)<<8)
	default:
		return int32(16380 + (i-192)<<12)
	}
}

// dSymbolOf returns the D symbol for a distance in [0, maxDValue].
func dSymbolOf(v int32) uint8 {
	var i int32
	switch {
	case v < 60:
		i = v
	case v < 1020:
		i = (v-60)>>4 + 64
	case v < 16380:
		i = (v-1020)>>8 + 128
	default:
		i = (v-16380)>>12 + 192
	}
	return dSymbolIndex[i&255]
}
