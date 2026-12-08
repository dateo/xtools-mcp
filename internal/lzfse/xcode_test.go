// Go port of Apple's lzfse reference implementation
// (https://github.com/lzfse/lzfse), Copyright (c) 2015-2016, Apple Inc.
// Licensed under the BSD 3-Clause license; see LICENSE-lzfse.

package lzfse

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"testing"
)

// testdata/xcode-icon.mlec is the 1024x1024 app icon record from an
// Assets.car that Xcode 16.4's actool wrote; iconSHA256 is the SHA-256 of
// the icon's PNG as premultiplied BGRA rows, which the record must decode
// to. The icon is a private app's, so the file is not in the repository
// (.gitignore): the tests that need it skip without it.
const (
	mlecPath   = "testdata/xcode-icon.mlec"
	iconSHA256 = "dff5258c435433c35be184defd2395427f868341617a8606cbd2fa1aa4aec60b"
	celmSize   = 7685 // Xcode's MLEC payload for the 1024x1024 icon
)

// appleChunk is one KCBC chunk of an MLEC record: rows of pixels
// compressed as a complete LZFSE stream.
type appleChunk struct {
	rows   int
	stream []byte
}

// firstMLEC returns the chunks of the first MLEC record in Assets.car, or
// nil if the file is absent. Layout: "MLEC", flags, compression (4 =
// LZFSE), chunk count, then per chunk "KCBC", 0, 0, rows, length, stream.
func firstMLEC(t *testing.T) []appleChunk {
	data, err := os.ReadFile(mlecPath)
	if err != nil {
		if t != nil {
			t.Skipf("%v: Xcode's record is kept outside the repository", err)
		}
		return nil
	}
	fail := func(msg string) []appleChunk {
		if t != nil {
			t.Fatal(msg)
		}
		return nil
	}
	le := binary.LittleEndian
	i := bytes.Index(data, []byte("MLEC"))
	if i < 0 || len(data) < i+16 {
		return fail("no MLEC record in Assets.car")
	}
	if le.Uint32(data[i+8:]) != 4 {
		return fail("MLEC compression is not LZFSE (4)")
	}
	n := int(le.Uint32(data[i+12:]))
	p := i + 16
	var chunks []appleChunk
	for range n {
		if len(data) < p+20 || string(data[p:p+4]) != "KCBC" {
			return fail("bad KCBC chunk header")
		}
		rows, length := int(le.Uint32(data[p+12:])), int(le.Uint32(data[p+16:]))
		p += 20
		if len(data) < p+length {
			return fail("KCBC chunk runs past the file")
		}
		chunks = append(chunks, appleChunk{rows: rows, stream: data[p : p+length]})
		p += length
	}
	return chunks
}

// appleChunks returns just the compressed streams, for fuzz seeds.
func appleChunks(t *testing.T) [][]byte {
	var s [][]byte
	for _, c := range firstMLEC(t) {
		s = append(s, c.stream)
	}
	return s
}

func decodeAppleIcon(t *testing.T) ([]appleChunk, []byte) {
	t.Helper()
	chunks := firstMLEC(t)
	var pixels []byte
	for i, c := range chunks {
		if string(c.stream[:4]) != "bvx2" {
			t.Errorf("chunk %d starts with %q, want bvx2", i, c.stream[:4])
		}
		out, err := Decode(c.stream)
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		if len(out) != c.rows*4096 {
			t.Fatalf("chunk %d: %d bytes, want %d rows * 4096", i, len(out), c.rows)
		}
		pixels = append(pixels, out...)
	}
	if len(pixels) != 1024*1024*4 {
		t.Fatalf("decoded %d bytes, want %d", len(pixels), 1024*1024*4)
	}
	return chunks, pixels
}

// TestAppleAssetsCar decodes Xcode's LZFSE chunks and checks the pixels
// against the source PNG's, by hash.
func TestAppleAssetsCar(t *testing.T) {
	_, pixels := decodeAppleIcon(t)

	sum := sha256.Sum256(pixels)
	if got := hex.EncodeToString(sum[:]); got != iconSHA256 {
		t.Errorf("decoded pixels: SHA-256 %s, want %s", got, iconSHA256)
	}
}

// TestAppleReencode re-encodes Xcode's decoded chunks with this encoder,
// decodes them again and compares the sizes with Xcode's.
func TestAppleReencode(t *testing.T) {
	chunks, pixels := decodeAppleIcon(t)
	total := 16 // MLEC header
	off := 0
	for i, c := range chunks {
		raw := pixels[off : off+c.rows*4096]
		off += c.rows * 4096
		enc := Encode(raw)
		dec, err := Decode(enc)
		if err != nil || !bytes.Equal(dec, raw) {
			t.Fatalf("chunk %d: re-encoded stream does not round trip: %v", i, err)
		}
		t.Logf("chunk %d (%d rows): Xcode %d bytes, ours %d bytes %s", i, c.rows, len(c.stream), len(enc), compact(blockTypes(t, enc)))
		// The 1-row chunk has no long runs, where Apple's shipping encoder
		// splits matches differently from the open-source one; there the
		// output is the same, byte for byte.
		if c.rows == 1 && !bytes.Equal(enc, c.stream) {
			t.Errorf("chunk %d: re-encoding differs from Xcode's bytes", i)
		}
		total += 20 + len(enc)
	}
	t.Logf("MLEC payload: Xcode %d bytes, ours %d bytes", celmSize, total)
}
