package assetcar

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pattern is a w x h image whose pixels depend on seed, half transparent.
func pattern(w, h int, seed uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x*7) + seed, uint8(y*3) ^ seed, uint8(x + y), uint8(128 + (x+y)%128)})
		}
	}
	return img
}

// unpadded drops the row padding of decoded pixels.
func unpadded(px []byte, w, h int, stride uint32) []byte {
	var out []byte
	for y := 0; y < h; y++ {
		out = append(out, px[y*int(stride):y*int(stride)+w*4]...)
	}
	return out
}

func find(t *testing.T, c *Contents, facet string, part uint16, scale uint16, app Appearance) Rendition {
	t.Helper()
	for _, r := range c.Renditions {
		if r.Facet == facet && r.Attr(AttrPart) == part && r.Attr(AttrScale) == scale && Appearance(r.Attr(AttrAppearance)) == app {
			return r
		}
	}
	t.Fatalf("no rendition of %s (part %d, scale %d, appearance %d)", facet, part, scale, app)
	return Rendition{}
}

// TestImagesRoundTrip writes image sets of each kind and reads them back:
// keys, header, stride and the exact premultiplied BGRA pixels.
func TestImagesRoundTrip(t *testing.T) {
	images := []Image{
		{Name: "Logo", FileName: "logo.png", Scale: 1, Image: pattern(20, 10, 1)},
		{Name: "Logo", FileName: "logo@2x.png", Scale: 2, Image: pattern(40, 20, 2)},
		{Name: "Logo", FileName: "logo@3x.png", Scale: 3, Image: pattern(60, 30, 3)},
		{Name: "Logo", FileName: "logo-dark@2x.png", Scale: 2, Appearance: AppearanceDark, Image: pattern(40, 20, 4)},
		{Name: "Odd", FileName: "odd.png", Scale: 0, Image: pattern(27, 5, 5)}, // single scale, 108-byte rows padded to 112
		{Name: "Pad/Only", FileName: "pad.png", Scale: 2, Idiom: IdiomPad, Image: pattern(3, 700, 6)},
	}
	car, err := WriteCatalog(Catalog{Images: images, DeploymentTarget: "17.0", Platform: "ios"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Read(car)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Renditions) != len(images) {
		t.Fatalf("%d renditions, want %d", len(c.Renditions), len(images))
	}
	for _, im := range images {
		r := find(t, c, im.Name, partImage, uint16(im.Scale), im.Appearance)
		w, h := im.Image.Bounds().Dx(), im.Image.Bounds().Dy()
		if r.Attr(AttrIdiom) != im.Idiom || r.Attr(AttrElement) != elementImage || r.Layout != layoutScale || r.Flags != flagImage || r.PixelFormat != "ARGB" {
			t.Errorf("%s: idiom %d element %d layout %d flags %#x format %q", im.FileName, r.Attr(AttrIdiom), r.Attr(AttrElement), r.Layout, r.Flags, r.PixelFormat)
		}
		if r.FileName != im.FileName || r.Width != uint32(w) || r.Height != uint32(h) || r.ScaleFactor != uint32(max(im.Scale, 1))*100 {
			t.Errorf("%s: header %q %dx%d scale %d", im.FileName, r.FileName, r.Width, r.Height, r.ScaleFactor)
		}
		if r.BytesPerRow%16 != 0 || r.BytesPerRow < uint32(w*4) || r.BytesPerRow >= uint32(w*4+16) {
			t.Errorf("%s: %d bytes per row for width %d", im.FileName, r.BytesPerRow, w)
		}
		want := bgraPremultiplied(im.Image, w*4)
		if got := unpadded(r.Pixels, w, h, r.BytesPerRow); !bytes.Equal(got, want) {
			t.Errorf("%s: pixels differ", im.FileName)
		}
		f := c.Facets[im.Name]
		if f[attrElement] != elementImage || f[attrPart] != partImage || f[attrIdentifier] != r.Attr(AttrIdentifier) {
			t.Errorf("%s: facet %v", im.Name, f)
		}
	}
	if c.Facets["Logo"][attrIdentifier] == c.Facets["Odd"][attrIdentifier] {
		t.Error("two sets share an identifier")
	}
	if c.Appearances["UIAppearanceAny"] != 0 || c.Appearances["UIAppearanceDark"] != 1 {
		t.Errorf("appearance keys %v", c.Appearances)
	}

	// BITMAPKEYS: one entry per set; the scale mask of Logo has 1x, 2x, 3x.
	logo := c.BitmapKeys[uint32(c.Facets["Logo"][attrIdentifier])]
	if len(logo) != 52 {
		t.Fatalf("Logo bitmap key: %x", logo)
	}
	masks := func(b []byte) []uint32 {
		var m []uint32
		for i := 16; i < len(b); i += 4 {
			m = append(m, binary.LittleEndian.Uint32(b[i:]))
		}
		return m
	}
	m := masks(logo)
	if m[2] != 0b1110 || m[3] != 1 || m[0] != math.MaxUint32 {
		t.Errorf("Logo bitmap key masks %v", m)
	}
	if m := masks(c.BitmapKeys[uint32(c.Facets["Pad/Only"][attrIdentifier])]); m[2] != 0b100 || m[3] != 0b100 {
		t.Errorf("Pad/Only bitmap key masks %v", m)
	}
}

// TestColorsRoundTrip writes color sets in each space and appearance and
// reads the COLR records back.
func TestColorsRoundTrip(t *testing.T) {
	colors := []Color{
		{Name: "AccentColor", Space: SRGB, Components: []float64{0x1F / 255.0, 0x5F / 255.0, 0xD1 / 255.0, 1}},
		{Name: "AccentColor", Space: SRGB, Appearance: AppearanceDark, Components: []float64{0.36, 0.584, 0.949, 1}},
		{Name: "Brand", Space: DisplayP3, Components: []float64{1, 0.2, 0.1, 0.5}},
		{Name: "Gray", Space: GrayGamma22, Components: []float64{0.5, 1}},
		{Name: "Bright", Space: ExtendedSRGB, Idiom: IdiomPhone, Components: []float64{1.1, -0.1, 0, 1}},
	}
	car, err := WriteCatalog(Catalog{Colors: colors})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Read(car)
	if err != nil {
		t.Fatal(err)
	}
	for _, co := range colors {
		r := find(t, c, co.Name, partColor, 1, co.Appearance)
		if r.Layout != layoutColor || r.Color == nil || r.Attr(AttrIdiom) != co.Idiom || r.FileName != co.Name || r.Width != 0 || r.ScaleFactor != 0 {
			t.Fatalf("%s: rendition %+v", co.Name, r)
		}
		if r.Color.Space != co.Space || len(r.Color.Components) != len(co.Components) {
			t.Fatalf("%s: color %+v", co.Name, r.Color)
		}
		for i, v := range co.Components {
			if got := r.Color.Components[i]; got != float64(float32(v)) {
				t.Errorf("%s: component %d is %v, want %v", co.Name, i, got, float32(v))
			}
		}
		if c.Facets[co.Name][attrPart] != partColor {
			t.Errorf("%s: facet %v", co.Name, c.Facets[co.Name])
		}
		if len(c.BitmapKeys[uint32(r.Attr(AttrIdentifier))]) != 52 {
			t.Errorf("%s: no bitmap key", co.Name)
		}
	}
}

// TestIconWithSets keeps the icon renditions when sets are added.
func TestIconWithSets(t *testing.T) {
	car, err := WriteCatalog(Catalog{
		Icon:   &Icon{Name: "AppIcon", FileName: "AppIcon.png", Image: testIcon(), Idioms: []uint16{IdiomPhone}},
		Images: []Image{{Name: "Logo", FileName: "logo.png", Scale: 2, Image: pattern(8, 8, 0)}},
		Colors: []Color{{Name: "AccentColor", Space: SRGB, Components: []float64{1, 0, 0, 1}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Read(car)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Renditions) != 4 || c.Facets["AppIcon"][attrIdentifier] != iconIdentifier || !bytes.Equal(c.BitmapKeys[iconIdentifier], iconBitmapKey) {
		t.Fatalf("%d renditions, facets %v", len(c.Renditions), c.Facets)
	}
	icon := find(t, c, "AppIcon", partIconImage, 1, AppearanceAny)
	if !bytes.Equal(icon.Pixels, bgraPremultiplied(testIcon(), 4096)) {
		t.Error("icon pixels differ")
	}
}

func TestWriteCatalogErrors(t *testing.T) {
	for _, c := range []Catalog{
		{},
		{Images: []Image{{Name: "A", Scale: 1, Image: pattern(2, 2, 0)}}, Colors: []Color{{Name: "A", Space: SRGB, Components: []float64{0, 0, 0, 1}}}},
		{Images: []Image{{Name: "A", Scale: 1, Image: pattern(2, 2, 0)}, {Name: "A", Scale: 1, Image: pattern(2, 2, 1)}}},
		{Colors: []Color{{Name: "G", Space: GrayGamma22, Components: []float64{0, 0, 0, 1}}}},
	} {
		if _, err := WriteCatalog(c); err == nil {
			t.Errorf("no error for %+v", c)
		}
	}
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, b.String())
}

// TestLoad reads an .xcassets folder as Xcode writes it: sets in groups
// and namespaces, the supported traits, and warnings for the rest.
func TestLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Assets.xcassets")
	writeFile(t, filepath.Join(dir, "Contents.json"), `{"info":{"author":"xcode","version":1}}`)
	writeFile(t, filepath.Join(dir, "AccentColor.colorset/Contents.json"), `{"colors":[
	  {"color":{"color-space":"srgb","components":{"alpha":"1.000","blue":"0xD1","green":"0x5F","red":"0x1F"}},"idiom":"universal"},
	  {"appearances":[{"appearance":"luminosity","value":"dark"}],"color":{"color-space":"display-p3","components":{"alpha":"0.500","blue":"242","green":"0.584","red":"0.361"}},"idiom":"universal"},
	  {"color":{"platform":"ios","reference":"systemBlueColor"},"idiom":"iphone"}]}`)
	writeFile(t, filepath.Join(dir, "Gray.colorset/Contents.json"), `{"colors":[{"color":{"color-space":"gray-gamma-22","components":{"white":"0.250","alpha":"1.000"}},"idiom":"universal"}]}`)
	writeFile(t, filepath.Join(dir, "Logo.imageset/Contents.json"), `{"images":[
	  {"filename":"logo.png","idiom":"universal","scale":"1x"},
	  {"filename":"logo@2x.png","idiom":"universal","scale":"2x"},
	  {"filename":"logo-dark@2x.png","idiom":"universal","scale":"2x","appearances":[{"appearance":"luminosity","value":"dark"}]},
	  {"idiom":"universal","scale":"3x"},
	  {"filename":"logo.png","idiom":"mac","scale":"1x"}],
	  "properties":{"template-rendering-intent":"template"}}`)
	writePNG(t, filepath.Join(dir, "Logo.imageset/logo.png"), pattern(4, 4, 1))
	writePNG(t, filepath.Join(dir, "Logo.imageset/logo@2x.png"), pattern(8, 8, 2))
	writePNG(t, filepath.Join(dir, "Logo.imageset/logo-dark@2x.png"), pattern(8, 8, 3))
	writeFile(t, filepath.Join(dir, "Group/Contents.json"), `{"info":{"version":1}}`)
	writeFile(t, filepath.Join(dir, "Group/Plain.imageset/Contents.json"), `{"images":[{"filename":"p.png","idiom":"universal"}]}`)
	writePNG(t, filepath.Join(dir, "Group/Plain.imageset/p.png"), pattern(5, 3, 4))
	writeFile(t, filepath.Join(dir, "Icons/Contents.json"), `{"properties":{"provides-namespace":true}}`)
	writeFile(t, filepath.Join(dir, "Icons/Star.imageset/Contents.json"), `{"images":[{"filename":"star.png","idiom":"iphone","scale":"3x"}]}`)
	writePNG(t, filepath.Join(dir, "Icons/Star.imageset/star.png"), pattern(9, 9, 5))
	writeFile(t, filepath.Join(dir, "Vector.imageset/Contents.json"), `{"images":[{"filename":"v.svg","idiom":"universal"}],"properties":{"preserves-vector-representation":true}}`)
	writeFile(t, filepath.Join(dir, "Config.dataset/Contents.json"), `{"data":[{"filename":"c.json","idiom":"universal"}]}`)
	writeFile(t, filepath.Join(dir, "Gear.symbolset/Contents.json"), `{}`)
	writeFile(t, filepath.Join(dir, "AppIcon.appiconset/Contents.json"), `{"images":[]}`)

	cat, notes, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	type img struct {
		name  string
		scale int
		app   Appearance
		idiom uint16
	}
	var got []img
	for _, im := range cat.Images {
		got = append(got, img{im.Name, im.Scale, im.Appearance, im.Idiom})
	}
	// A group without a namespace adds nothing to the name; one with adds its own.
	want := []img{{"Plain", 0, 0, 0}, {"Icons/Star", 3, 0, IdiomPhone}, {"Logo", 1, 0, 0}, {"Logo", 2, 0, 0}, {"Logo", 2, AppearanceDark, 0}}
	if len(got) != len(want) {
		t.Fatalf("images %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("image %d: %v, want %v", i, got[i], want[i])
		}
	}
	if len(cat.Colors) != 3 {
		t.Fatalf("colors %+v", cat.Colors)
	}
	accent, dark, gray := cat.Colors[0], cat.Colors[1], cat.Colors[2]
	if accent.Name != "AccentColor" || accent.Space != SRGB || accent.Components[2] != 0xD1/255.0 || accent.Components[3] != 1 {
		t.Errorf("accent %+v", accent)
	}
	if dark.Appearance != AppearanceDark || dark.Space != DisplayP3 || dark.Components[2] != 242/255.0 || dark.Components[0] != 0.361 || dark.Components[3] != 0.5 {
		t.Errorf("dark accent %+v", dark)
	}
	if gray.Space != GrayGamma22 || len(gray.Components) != 2 || gray.Components[0] != 0.25 {
		t.Errorf("gray %+v", gray)
	}

	var text []string
	for _, n := range notes {
		text = append(text, n.String())
	}
	all := strings.Join(text, "\n")
	for _, w := range []string{
		"warning: Assets.xcassets/AccentColor.colorset (color 3): system color references are not supported; left out",
		"warning: Assets.xcassets/Logo.imageset: template rendering is not recorded",
		"warning: Assets.xcassets/Vector.imageset/v.svg: only PNG and JPEG images are supported",
		"warning: Assets.xcassets/Vector.imageset: no image to compile",
		"warning: Assets.xcassets/Config.dataset: data sets are not supported; left out",
		"warning: Assets.xcassets/Gear.symbolset: symbol images (SF Symbols-style) are not supported; left out",
		"note: Assets.xcassets/AppIcon.appiconset: app icon sets are not compiled here",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("notes lack %q:\n%s", w, all)
		}
	}

	// The loaded catalog compiles and reads back.
	car, err := WriteCatalog(cat)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Read(car)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Renditions) != len(cat.Images)+len(cat.Colors) {
		t.Errorf("%d renditions", len(c.Renditions))
	}
}

func TestLoadDuplicateNames(t *testing.T) {
	root := t.TempDir()
	for _, cat := range []string{"A.xcassets", "B.xcassets"} {
		writeFile(t, filepath.Join(root, cat, "Tint.colorset/Contents.json"), `{"colors":[{"color":{"components":{"red":"1.0","green":"0.0","blue":"0.0","alpha":"1.0"}},"idiom":"universal"}]}`)
	}
	cat, notes, err := Load(filepath.Join(root, "A.xcassets"), filepath.Join(root, "B.xcassets"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Colors) != 1 || len(notes) != 1 || !strings.Contains(notes[0].String(), `B.xcassets/Tint.colorset: the name "Tint" is taken by A.xcassets/Tint.colorset`) {
		t.Errorf("colors %d, notes %v", len(cat.Colors), notes)
	}
}

func TestComponent(t *testing.T) {
	for _, tc := range []struct {
		in    any
		alpha bool
		want  float64
	}{
		{"0xFF", false, 1}, {"255", false, 1}, {"0.500", false, 0.5}, {"1.000", true, 1}, {"1", true, 1},
		{"0x80", true, 128 / 255.0}, {nil, true, 1}, {"-0.25", false, -0.25}, {0.75, false, 0.75},
	} {
		got, err := component(tc.in, tc.alpha)
		if err != nil || got != tc.want {
			t.Errorf("component(%v, %v) = %v, %v; want %v", tc.in, tc.alpha, got, err, tc.want)
		}
	}
	for _, bad := range []any{nil, "x", "0x1FF", true} {
		if _, err := component(bad, false); err == nil {
			t.Errorf("component(%v) gave no error", bad)
		}
	}
}
