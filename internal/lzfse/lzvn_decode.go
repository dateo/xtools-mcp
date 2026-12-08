// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

// LZVN block decoder, ported from lzvn_decode_base.c.
//
// LZVN opcodes (L = literal length, M = match length, D = match distance):
//
//	sml_d  LLMMMDDD DDDDDDDD LITERAL         L 0-3, M 3-10, D < 2048
//	med_d  101LLMMM DDDDDDMM DDDDDDDD LITERAL L 0-3, M 3-34, D < 16384
//	lrg_d  LLMMM111 DDDDDDDD DDDDDDDD LITERAL L 0-3, M 3-10, D < 65536
//	pre_d  LLMMM110 LITERAL                  as sml_d, previous D
//	sml_m  1111MMMM                          M 1-15, previous D
//	lrg_m  11110000 MMMMMMMM                 M 16-271, previous D
//	sml_l  1110LLLL LITERAL                  L 1-15
//	lrg_l  11100000 LLLLLLLL LITERAL         L 16-271
//	nop    00001110 or 00010110
//	eos    00000110 followed by 7 bytes (end of stream)

import (
	"encoding/binary"
	"fmt"
)

// lzvnDecode appends the nRaw bytes encoded by the LZVN payload src to dst.
// Matches may refer back into data already in dst. The payload must end
// with an end-of-stream opcode exactly at its end and produce exactly nRaw
// bytes, as the reference block decoder requires.
func lzvnDecode(dst, src []byte, nRaw uint32) ([]byte, error) {
	limit := len(dst) + int(nRaw)
	d := 0 // previous match distance; 0 means none yet
	i := 0
	for i < len(src) {
		opc := src[i]
		avail := len(src) - i
		var l, m, opLen int
		switch {
		case opc >= 0xf0: // sml_m, lrg_m
			opLen, m = 1, int(opc&0xf)
			if opc == 0xf0 {
				if avail <= 2 {
					return nil, ErrTruncated
				}
				opLen, m = 2, int(src[i+1])+16
			}
		case opc >= 0xe0: // sml_l, lrg_l
			opLen, l = 1, int(opc&0xf)
			if opc == 0xe0 {
				if avail <= 2 {
					return nil, ErrTruncated
				}
				opLen, l = 2, int(src[i+1])+16
			}
		case opc >= 0xd0 || (opc >= 0x70 && opc < 0x80):
			return nil, fmt.Errorf("%w: undefined LZVN opcode %#02x", ErrCorrupt, opc)
		case opc >= 0xa0 && opc < 0xc0: // med_d
			opLen, l = 3, int(opc>>3)&3
			if avail <= opLen+l {
				return nil, ErrTruncated
			}
			opc23 := int(binary.LittleEndian.Uint16(src[i+1:]))
			m = (int(opc&7)<<2 | opc23&3) + 3
			d = opc23 >> 2
		case opc&7 == 7: // lrg_d
			opLen, l, m = 3, int(opc>>6), int(opc>>3)&7+3
			if avail <= opLen+l {
				return nil, ErrTruncated
			}
			d = int(binary.LittleEndian.Uint16(src[i+1:]))
		case opc == 0x06: // eos
			if avail < 8 {
				return nil, ErrTruncated
			}
			if avail != 8 || len(dst) != limit {
				return nil, fmt.Errorf("%w: LZVN block size mismatch", ErrCorrupt)
			}
			return dst, nil
		case opc == 0x0e || opc == 0x16: // nop
			if avail <= 1 {
				return nil, ErrTruncated
			}
			i++
			continue
		case opc&7 == 6: // pre_d
			if opc < 0x40 {
				return nil, fmt.Errorf("%w: undefined LZVN opcode %#02x", ErrCorrupt, opc)
			}
			opLen, l, m = 1, int(opc>>6), int(opc>>3)&7+3
		default: // sml_d
			opLen, l, m = 2, int(opc>>6), int(opc>>3)&7+3
			if avail <= opLen+l {
				return nil, ErrTruncated
			}
			d = int(opc&7)<<8 | int(src[i+1])
		}
		// Every opcode is followed by at least one more (the eos).
		if avail <= opLen+l {
			return nil, ErrTruncated
		}
		i += opLen
		if l > 0 {
			if len(dst)+l > limit {
				return nil, fmt.Errorf("%w: LZVN output exceeds block size", ErrCorrupt)
			}
			dst = append(dst, src[i:i+l]...)
			i += l
		}
		if m > 0 {
			if d == 0 || d > len(dst) {
				return nil, fmt.Errorf("%w: LZVN match distance %d out of range", ErrCorrupt, d)
			}
			if len(dst)+m > limit {
				return nil, fmt.Errorf("%w: LZVN output exceeds block size", ErrCorrupt)
			}
			dst = appendMatch(dst, d, m)
		}
	}
	return nil, ErrTruncated
}
