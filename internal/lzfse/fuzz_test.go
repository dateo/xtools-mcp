// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

import (
	"bytes"
	"testing"
)

func fuzzSeeds() [][]byte {
	return [][]byte{
		nil,
		[]byte("a"),
		[]byte("abcabcabcabcabcabcabc"),
		textLike(300, 1),
		textLike(5000, 2),
		repetitive(9000),
		skewed(20000, 3),
		randomBytes(600, 4),
	}
}

func FuzzRoundTrip(f *testing.F) {
	for _, s := range fuzzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		enc := Encode(in)
		dec, err := Decode(enc)
		if err != nil {
			t.Fatalf("Decode(Encode(%d bytes)): %v", len(in), err)
		}
		if !bytes.Equal(dec, in) {
			t.Fatalf("round trip of %d bytes differs", len(in))
		}
	})
}

// FuzzDecode feeds arbitrary bytes to Decode, which must return an error
// or data, never panic or hang. Seeds are valid streams of every kind.
func FuzzDecode(f *testing.F) {
	for _, s := range fuzzSeeds() {
		f.Add(Encode(s))
	}
	for _, chunk := range appleChunks(nil) {
		f.Add(chunk)
	}
	f.Fuzz(func(t *testing.T, stream []byte) {
		out, err := Decode(stream)
		if err == nil {
			// Whatever decodes must survive a round trip of its own.
			again, err := Decode(Encode(out))
			if err != nil || !bytes.Equal(again, out) {
				t.Fatalf("re-encode of decoded data failed: %v", err)
			}
		}
	})
}
