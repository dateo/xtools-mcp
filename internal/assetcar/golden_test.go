package assetcar

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"testing"
)

// testIcon is a 1024x1024 pattern with every channel varying.
func testIcon() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(x ^ y), uint8(255 - x%7)})
		}
	}
	return img
}

// TestIconGolden pins the icon-only output to the bytes the icon writer
// gave before image and color sets were added (SHA-256 and length taken
// from that version), so App Store icons stay what Apple accepted.
func TestIconGolden(t *testing.T) {
	img := testIcon()
	for _, tc := range []struct {
		idioms []uint16
		sum    string
		size   int
	}{
		{[]uint16{IdiomPhone}, "94b9349de9dbabe675a2e3e040931c4d3874ea90ecb90d247a201718a28e98d1", 3691616},
		{[]uint16{IdiomPhone, IdiomPad}, "39ef93b4ca9eefbbe22c1710455052c86cc751e84ec9c170e762e2b696176f4c", 7367264},
	} {
		car, err := Write(Icon{Name: "AppIcon", FileName: "AppIcon.png", Image: img, Idioms: tc.idioms, DeploymentTarget: "17.0", Platform: "ios"})
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(car)
		if got := hex.EncodeToString(sum[:]); got != tc.sum || len(car) != tc.size {
			t.Errorf("idioms %v: sha256 %s, %d bytes; want %s, %d bytes", tc.idioms, got, len(car), tc.sum, tc.size)
		}
	}
}
