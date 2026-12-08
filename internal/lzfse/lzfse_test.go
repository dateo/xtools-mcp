// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// blockTypes lists the block magics of a stream, e.g. ["bvx2", "bvx$"].
func blockTypes(t *testing.T, stream []byte) []string {
	t.Helper()
	var types []string
	pos := 0
	le := binary.LittleEndian
	for pos+4 <= len(stream) {
		magic := le.Uint32(stream[pos:])
		types = append(types, string(stream[pos:pos+4]))
		switch magic {
		case magicEndOfStream:
			return types
		case magicUncompressed:
			pos += 8 + int(le.Uint32(stream[pos+4:]))
		case magicLZVN:
			pos += 12 + int(le.Uint32(stream[pos+8:]))
		case magicCompressedV2:
			h, ok := parseV2Header(stream[pos : pos+int(le.Uint32(stream[pos+24:]))])
			if !ok {
				t.Fatalf("bad v2 header at %d", pos)
			}
			pos += int(le.Uint32(stream[pos+24:])) + int(h.nLiteralPayloadBytes+h.nLMDPayloadBytes)
		default:
			t.Fatalf("unexpected magic %q at %d", stream[pos:pos+4], pos)
		}
	}
	t.Fatalf("stream has no end-of-stream block")
	return nil
}

func textLike(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 1))
	words := strings.Fields(`the quick brown fox jumps over lazy dog lorem ipsum dolor sit amet
		func return package import struct interface Apple LZFSE LZVN finite state entropy
		asset catalog rendition pixel premultiplied BGRA icon Xcode compression block`)
	var b bytes.Buffer
	for b.Len() < n {
		b.WriteString(words[r.IntN(len(words))])
		if r.IntN(12) == 0 {
			b.WriteString(".\n")
		} else {
			b.WriteByte(' ')
		}
	}
	return b.Bytes()[:n]
}

func randomBytes(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 2))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func repetitive(n int) []byte {
	b := make([]byte, n)
	pattern := []byte("abcabcabdabcabcabe")
	for i := range b {
		b[i] = pattern[i%len(pattern)]
	}
	return b
}

// skewed has a few frequent byte values and short repeats, so both the
// literal and the L/M/D tables are exercised.
func skewed(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 3))
	b := make([]byte, 0, n)
	for len(b) < n {
		if len(b) > 64 && r.IntN(3) == 0 {
			d := 1 + r.IntN(min(len(b), 70000))
			m := 3 + r.IntN(300)
			for i := 0; i < m && len(b) < n; i++ {
				b = append(b, b[len(b)-d])
			}
			continue
		}
		b = append(b, byte(r.NormFloat64()*6)+'a')
	}
	return b
}

func roundTrip(t *testing.T, name string, in []byte) []byte {
	t.Helper()
	enc := Encode(in)
	dec, err := Decode(enc)
	if err != nil {
		t.Fatalf("%s: Decode(Encode(%d bytes)): %v", name, len(in), err)
	}
	if !bytes.Equal(dec, in) {
		t.Fatalf("%s: round trip of %d bytes differs", name, len(in))
	}
	return enc
}

func TestRoundTrip(t *testing.T) {
	sizes := []int{0, 1, 7, 8, 9, 15, 16, 17, 100, 271, 272, 400, 1000, 4095, 4096, 4097,
		65535, 65536, 65537, 200000, 1<<20 + 7}
	gens := map[string]func(int) []byte{
		"zeros":      func(n int) []byte { return make([]byte, n) },
		"random":     func(n int) []byte { return randomBytes(n, uint64(n)) },
		"repetitive": repetitive,
		"text":       func(n int) []byte { return textLike(n, uint64(n)) },
		"skewed":     func(n int) []byte { return skewed(n, uint64(n)) },
	}
	for name, gen := range gens {
		for _, n := range sizes {
			t.Run(fmt.Sprintf("%s/%d", name, n), func(t *testing.T) {
				in := gen(n)
				enc := roundTrip(t, name, in)
				types := blockTypes(t, enc)
				first := types[0]
				switch {
				case n < 8 || name == "random":
					if first != "bvx-" {
						t.Errorf("block types %v, want bvx-", types)
					}
				case n < 4096 && n >= 100 && name != "skewed":
					if first != "bvxn" {
						t.Errorf("block types %v, want bvxn", types)
					}
				case n >= 4096:
					if first != "bvx2" {
						t.Errorf("block types %v, want bvx2", types)
					}
				}
				t.Logf("%d -> %d bytes %v", n, len(enc), compact(types))
			})
		}
	}
}

func compact(types []string) string {
	counts := map[string]int{}
	var order []string
	for _, ty := range types {
		if counts[ty] == 0 {
			order = append(order, ty)
		}
		counts[ty]++
	}
	var parts []string
	for _, ty := range order {
		parts = append(parts, fmt.Sprintf("%s×%d", ty, counts[ty]))
	}
	return strings.Join(parts, " ")
}

// TestMultiBlock checks that matches reach back across block boundaries:
// many short matches fill the 10000-match block limit several times.
func TestMultiBlock(t *testing.T) {
	in := skewed(3<<20, 42)
	enc := roundTrip(t, "skewed", in)
	types := blockTypes(t, enc)
	if len(types) < 3 {
		t.Fatalf("want several bvx2 blocks, got %v", types)
	}
	t.Logf("%d -> %d bytes %s", len(in), len(enc), compact(types))
}

// TestConcatenatedStream decodes blocks of all three kinds in one stream.
func TestConcatenatedStream(t *testing.T) {
	parts := [][]byte{textLike(5000, 1), []byte("short"), textLike(1000, 2), randomBytes(300, 3)}
	var stream, want []byte
	for _, p := range parts {
		enc := Encode(p)
		stream = append(stream, enc[:len(enc)-4]...) // drop bvx$
		want = append(want, p...)
	}
	stream = binary.LittleEndian.AppendUint32(stream, magicEndOfStream)
	got, err := Decode(stream)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("concatenated stream: err %v, equal %v", err, bytes.Equal(got, want))
	}
}

// toV1 rewrites every bvx2 block of stream as a bvx1 block (uncompressed
// tables), the other header layout the decoder accepts.
func toV1(t *testing.T, stream []byte) []byte {
	t.Helper()
	le := binary.LittleEndian
	var out []byte
	pos := 0
	for {
		magic := le.Uint32(stream[pos:])
		if magic == magicEndOfStream {
			return append(out, stream[pos:pos+4]...)
		}
		if magic != magicCompressedV2 {
			t.Fatalf("toV1: unexpected block %q", stream[pos:pos+4])
		}
		size := int(le.Uint32(stream[pos+24:]))
		h, ok := parseV2Header(stream[pos : pos+size])
		if !ok {
			t.Fatal("toV1: bad header")
		}
		b := make([]byte, v1HeaderSize)
		le.PutUint32(b[0:], magicCompressedV1)
		copy(b[4:8], stream[pos+4:pos+8]) // n_raw_bytes
		le.PutUint32(b[8:], h.nLiteralPayloadBytes+h.nLMDPayloadBytes)
		le.PutUint32(b[12:], h.nLiterals)
		le.PutUint32(b[16:], h.nMatches)
		le.PutUint32(b[20:], h.nLiteralPayloadBytes)
		le.PutUint32(b[24:], h.nLMDPayloadBytes)
		le.PutUint32(b[28:], uint32(h.literalBits))
		for i, s := range h.literalState {
			le.PutUint16(b[32+2*i:], s)
		}
		le.PutUint32(b[40:], uint32(h.lmdBits))
		le.PutUint16(b[44:], h.lState)
		le.PutUint16(b[46:], h.mState)
		le.PutUint16(b[48:], h.dState)
		for i, f := range h.freq {
			le.PutUint16(b[50+2*i:], f)
		}
		out = append(out, b...)
		payload := int(h.nLiteralPayloadBytes + h.nLMDPayloadBytes)
		out = append(out, stream[pos+size:pos+size+payload]...)
		pos += size + payload
	}
}

func TestDecodeV1(t *testing.T) {
	for _, in := range [][]byte{textLike(100000, 9), skewed(1<<20, 5)} {
		v1 := toV1(t, Encode(in))
		got, err := Decode(v1)
		if err != nil || !bytes.Equal(got, in) {
			t.Fatalf("bvx1: err %v, equal %v", err, bytes.Equal(got, in))
		}
	}
}

// TestLZVNOpcodes decodes a hand-written LZVN block with opcodes the
// encoder never emits (nop) next to the common ones.
func TestLZVNOpcodes(t *testing.T) {
	payload := []byte{
		0xe3, 'a', 'b', 'c', // sml_l "abc"
		0x0e,       // nop
		0x18, 0x03, // sml_d L=0 M=6 D=3 -> "abcabc"
		0xf2,       // sml_m M=2, previous D -> "ab"
		0x16,       // nop
		0xe0, 0x00, // lrg_l L=16
	}
	payload = append(payload, []byte("0123456789abcdef")...)
	payload = append(payload, 0xa0|0<<3|0, 0x02<<2|0x00, 0x00) // med_d L=0 M=3 D=2 -> "efe"
	payload = append(payload, 0x06, 0, 0, 0, 0, 0, 0, 0)
	want := "abc" + "abcabc" + "ab" + "0123456789abcdef" + "efe"
	stream := binary.LittleEndian.AppendUint32(nil, magicLZVN)
	stream = binary.LittleEndian.AppendUint32(stream, uint32(len(want)))
	stream = binary.LittleEndian.AppendUint32(stream, uint32(len(payload)))
	stream = append(stream, payload...)
	stream = binary.LittleEndian.AppendUint32(stream, magicEndOfStream)
	got, err := Decode(stream)
	if err != nil || string(got) != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	// One raw byte too few or too many is an error.
	for _, delta := range []int{-1, 1} {
		bad := bytes.Clone(stream)
		binary.LittleEndian.PutUint32(bad[4:], uint32(len(want)+delta))
		if _, err := Decode(bad); err == nil {
			t.Errorf("n_raw_bytes off by %d: no error", delta)
		}
	}
}

func TestDSymbolOf(t *testing.T) {
	for v := int32(0); v <= maxDValue; v++ {
		if got, want := dSymbolOf(v), dSymbolSearch(v); got != want {
			t.Fatalf("dSymbolOf(%d) = %d, want %d", v, got, want)
		}
	}
	// Spot checks against lzfse_encode_tables.h.
	for v, want := range map[int32]uint8{4: 4, 5: 4, 6: 5, 59: 15, 60: 16, 76: 17, 1020: 32, 16380: 48, 262139: 63} {
		if got := dSymbolOf(v); got != want {
			t.Errorf("dSymbolOf(%d) = %d, want %d", v, got, want)
		}
	}
	if lSymbolOf[19] != 16 || lSymbolOf[60] != 19 || mSymbolOf[311] != 18 || mSymbolOf[312] != 19 {
		t.Error("L/M symbol tables disagree with lzfse_encode_tables.h")
	}
}

func TestDecodeErrors(t *testing.T) {
	inputs := [][]byte{
		textLike(3000, 1),  // bvxn
		textLike(50000, 2), // bvx2
		randomBytes(5000, 3),
		[]byte("tiny"),
	}
	for _, in := range inputs {
		enc := Encode(in)
		// Every strict prefix is truncated.
		for n := range len(enc) {
			if _, err := Decode(enc[:n]); err == nil {
				t.Fatalf("prefix %d of %d decoded without error", n, len(enc))
			}
		}
		// Single byte corruptions must not panic; most must fail or at
		// least not loop.
		r := rand.New(rand.NewPCG(uint64(len(in)), 7))
		for range 2000 {
			bad := bytes.Clone(enc)
			bad[r.IntN(len(bad))] ^= byte(1 + r.IntN(255))
			_, _ = Decode(bad)
		}
	}
	if _, err := Decode([]byte("bvx?")); !errors.Is(err, ErrCorrupt) {
		t.Errorf("unknown magic: %v", err)
	}
	if _, err := Decode(nil); !errors.Is(err, ErrTruncated) {
		t.Errorf("empty input: %v", err)
	}
}

// TestWindowedEncoder runs the reference's path for huge inputs (windows of
// 256 KiB) on small ones.
func TestWindowedEncoder(t *testing.T) {
	saved := chunkThreshold
	chunkThreshold = encoderBlockSize
	defer func() { chunkThreshold = saved }()
	for _, n := range []int{encoderBlockSize, encoderBlockSize + 1, 3*encoderBlockSize + 12345} {
		for _, in := range [][]byte{make([]byte, n), skewed(n, uint64(n)), textLike(n, 4)} {
			roundTrip(t, "windowed", in)
		}
	}
}
