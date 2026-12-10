package assetcar

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"testing"

	"github.com/dateo/xtools-mcp/internal/lzfse"
)

// TestIconPixelsRoundTrip writes a catalog and decodes each 1024 icon's
// CELM chunks back: they must give exactly the premultiplied BGRA rows.
func TestIconPixelsRoundTrip(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x ^ y), uint8(255 - x%7)})
		}
	}
	car, err := Write(Icon{Name: "AppIcon", FileName: "AppIcon.png", Image: img, Idioms: []uint16{IdiomPhone, IdiomPad}, DeploymentTarget: "17.0", Platform: "ios"})
	if err != nil {
		t.Fatal(err)
	}
	want := bgraPremultiplied(img, 1024*4)
	found := 0
	for rest := car; ; {
		i := bytes.Index(rest, []byte("MLEC"))
		if i < 0 {
			break
		}
		p := rest[i:]
		n := binary.LittleEndian.Uint32(p[12:])
		off := 16
		var got []byte
		for c := uint32(0); c < n; c++ {
			l := int(binary.LittleEndian.Uint32(p[off+16:]))
			out, err := lzfse.Decode(p[off+20 : off+20+l])
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, out...)
			off += 20 + l
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("icon %d: pixels differ", found)
		}
		found++
		rest = p[off:]
	}
	if found != 2 {
		t.Fatalf("found %d icon images, want 2", found)
	}
}
