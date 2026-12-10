// Package assetcar writes a compiled asset catalog (Assets.car): an app
// icon, image sets and color sets, and reads such a catalog back.
//
// The icon is laid out like the one Xcode 16.4's actool writes for an
// AppIcon.appiconset with a single 1024x1024 image: a multi-size image set
// (MSIS) per idiom and the 1024 image itself, LZFSE-framed BGRA rows. Image
// and color renditions follow the same reference catalog's conventions
// (element 85, the key format, BITMAPKEYS) with the parts, flags and color
// records that xtool-org/AssetKit (MIT) checked against actool 27.0: part
// 181 for images, 217 for colors, a "COLR" record with actool's color
// space IDs.
//
// The BOM container and the CSI rendition header follow xcbuild's libbom
// and libcar (BSD).
package assetcar

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/draw"
	"math"
	"sort"

	"github.com/dateo/xtools-mcp/internal/lzfse"
)

// Idiom values of the CoreUI idiom attribute.
const (
	IdiomUniversal = 0
	IdiomPhone     = 1
	IdiomPad       = 2
)

// Appearance values of the CoreUI appearance attribute, as APPEARANCEKEYS
// names them (UIAppearanceAny, UIAppearanceDark).
type Appearance uint16

const (
	AppearanceAny  Appearance = 0
	AppearanceDark Appearance = 1
)

// ColorSpace is the color space ID of a named color, as actool writes it.
type ColorSpace uint32

const (
	SRGB               ColorSpace = 1
	GrayGamma22        ColorSpace = 2
	DisplayP3          ColorSpace = 3
	ExtendedSRGB       ColorSpace = 4
	ExtendedLinearSRGB ColorSpace = 5
	ExtendedGray       ColorSpace = 6
)

// Gray reports whether the space takes two components (white, alpha)
// instead of four (red, green, blue, alpha).
func (s ColorSpace) Gray() bool { return s == GrayGamma22 || s == ExtendedGray }

// CoreUI attribute identifiers used in the key format.
const (
	attrScale        = 12
	attrLocalization = 13
	attrAppearance   = 7
	attrIdiom        = 15
	attrSubtype      = 16
	attrDimension2   = 9
	attrIdentifier   = 17
	attrElement      = 1
	attrPart         = 2
)

// The key format actool writes: one uint16 per attribute in each rendition key.
var keyFormat = []uint32{attrAppearance, attrLocalization, attrScale, attrIdiom, attrSubtype, attrDimension2, attrIdentifier, attrElement, attrPart}

const (
	elementImage     = 85
	partImage        = 181
	partColor        = 217
	partMultisizeSet = 218
	partIconImage    = 220
	layoutScale      = 12   // one part, scaled
	layoutColor      = 1009 // named color
	layoutMultisize  = 1010 // multi-size image set
	flagImage        = 0x10 // rendition flag of image-set bitmaps
	iconIdentifier   = 6849
	chunkBytes       = 341 * 1024 * 4 // pixel bytes per KCBC chunk, as actool cuts the 1024 icon
)

// Icon is the input: the 1024x1024 icon and where it applies.
type Icon struct {
	Name             string // the set's name, e.g. AppIcon; becomes CFBundleIconName
	FileName         string // name recorded in the rendition, e.g. AppIcon.png
	Image            image.Image
	Idioms           []uint16 // IdiomPhone, IdiomPad
	DeploymentTarget string   // e.g. 17.0
	Platform         string   // e.g. ios
}

// Image is one rendition of an image set.
type Image struct {
	Name       string // the set's name, which UIImage(named:) takes
	FileName   string // the source file, recorded in the rendition
	Idiom      uint16 // IdiomUniversal, IdiomPhone, IdiomPad
	Scale      int    // 1, 2, 3; 0 for a single-scale image, which any scale may use
	Appearance Appearance
	Image      image.Image
}

// Color is one rendition of a color set.
type Color struct {
	Name       string // the set's name, which UIColor(named:) takes
	Idiom      uint16
	Appearance Appearance
	Space      ColorSpace
	Components []float64 // red, green, blue, alpha; or white, alpha in a gray space
}

// Catalog is what goes into one Assets.car.
type Catalog struct {
	Icon             *Icon
	Images           []Image
	Colors           []Color
	DeploymentTarget string // e.g. 17.0
	Platform         string // e.g. ios
}

// Write returns the Assets.car bytes for the icon alone.
func Write(ic Icon) ([]byte, error) {
	return WriteCatalog(Catalog{Icon: &ic, DeploymentTarget: ic.DeploymentTarget, Platform: ic.Platform})
}

// WriteCatalog returns the Assets.car bytes for a catalog. A catalog with
// only an icon gives the same bytes as Write.
func WriteCatalog(c Catalog) ([]byte, error) {
	if c.Icon == nil && len(c.Images) == 0 && len(c.Colors) == 0 {
		return nil, fmt.Errorf("the catalog is empty")
	}
	renditions := map[string][]byte{}
	byID := map[uint16][][]byte{} // identifier -> its rendition keys
	put := func(name string, id uint16, attrs map[uint32]uint16, value []byte) error {
		k := key(attrs)
		if _, dup := renditions[string(k)]; dup {
			return fmt.Errorf("%s: two renditions for the same idiom, scale and appearance", name)
		}
		renditions[string(k)] = value
		byID[id] = append(byID[id], k)
		return nil
	}
	facet := map[string][]byte{}

	if ic := c.Icon; ic != nil {
		b := ic.Image.Bounds()
		if b.Dx() != 1024 || b.Dy() != 1024 {
			return nil, fmt.Errorf("the icon must be 1024x1024, is %dx%d", b.Dx(), b.Dy())
		}
		if len(ic.Idioms) == 0 {
			return nil, fmt.Errorf("no idioms")
		}
		imageData := celm(bgraPremultiplied(ic.Image, 1024*4), 1024, 1024*4)
		for _, idiom := range ic.Idioms {
			set := map[uint32]uint16{attrScale: 1, attrIdiom: idiom, attrIdentifier: iconIdentifier, attrElement: elementImage, attrPart: partMultisizeSet}
			if err := put(ic.Name, iconIdentifier, set, csi(csiIn{layout: layoutMultisize, name: ic.Name, info: [][]byte{composition(0), bitmapInfo()}, data: msis()})); err != nil {
				return nil, err
			}
			img := map[uint32]uint16{attrScale: 1, attrIdiom: idiom, attrDimension2: 1, attrIdentifier: iconIdentifier, attrElement: elementImage, attrPart: partIconImage}
			if err := put(ic.Name, iconIdentifier, img, csi(csiIn{
				width: 1024, height: 1024, scale: 100, pixelFormat: "ARGB", colorSpace: 1,
				layout: layoutScale, name: ic.FileName,
				info: [][]byte{slices(1024, 1024), metrics(1024, 1024), composition(1), bitmapInfo(), bytesPerRow(1024 * 4)},
				data: imageData,
			})); err != nil {
				return nil, err
			}
		}
		facet[ic.Name] = facetValue(map[uint32]uint16{attrElement: elementImage, attrPart: partIconImage, attrIdentifier: iconIdentifier})
	}

	ids, err := identifiers(c, facet)
	if err != nil {
		return nil, err
	}

	for _, im := range c.Images {
		if im.Scale < 0 || im.Scale > 3 {
			return nil, fmt.Errorf("%s: scale %d", im.Name, im.Scale)
		}
		b := im.Image.Bounds()
		w, h := b.Dx(), b.Dy()
		if w <= 0 || h <= 0 {
			return nil, fmt.Errorf("%s: the image is empty", im.Name)
		}
		stride := (w*4 + 15) &^ 15 // rows aligned to 16 bytes, as actool declares them
		attrs := map[uint32]uint16{attrAppearance: uint16(im.Appearance), attrScale: uint16(im.Scale), attrIdiom: im.Idiom, attrIdentifier: ids[im.Name], attrElement: elementImage, attrPart: partImage}
		if err := put(im.Name, ids[im.Name], attrs, csi(csiIn{
			flags: flagImage, width: uint32(w), height: uint32(h), scale: uint32(max(im.Scale, 1)) * 100,
			pixelFormat: "ARGB", colorSpace: 1, layout: layoutScale, name: im.FileName,
			info: [][]byte{slices(uint32(w), uint32(h)), metrics(uint32(w), uint32(h)), composition(1), bitmapInfo(), bytesPerRow(uint32(stride))},
			data: celm(bgraPremultiplied(im.Image, stride), h, stride),
		})); err != nil {
			return nil, err
		}
	}
	for _, co := range c.Colors {
		want := 4
		if co.Space.Gray() {
			want = 2
		}
		if co.Space < SRGB || co.Space > ExtendedGray {
			return nil, fmt.Errorf("%s: color space %d", co.Name, co.Space)
		}
		if len(co.Components) != want {
			return nil, fmt.Errorf("%s: %d color components, want %d", co.Name, len(co.Components), want)
		}
		attrs := map[uint32]uint16{attrAppearance: uint16(co.Appearance), attrScale: 1, attrIdiom: co.Idiom, attrIdentifier: ids[co.Name], attrElement: elementImage, attrPart: partColor}
		if err := put(co.Name, ids[co.Name], attrs, csi(csiIn{layout: layoutColor, name: co.Name, info: [][]byte{composition(0), bitmapInfo()}, data: colr(co)})); err != nil {
			return nil, err
		}
	}

	var st bom
	st.add("CARHEADER", carHeader(len(renditions)))
	st.tree("RENDITIONS", 4096, false, renditions)
	st.tree("FACETKEYS", 4096, false, facet)

	st.tree("APPEARANCEKEYS", 4096, false, map[string][]byte{
		"UIAppearanceAny":  {0, 0},
		"UIAppearanceDark": {1, 0},
	})

	kf := new(bytes.Buffer)
	kf.WriteString("tmfk")
	le(kf, uint32(0), uint32(len(keyFormat)))
	for _, a := range keyFormat {
		le(kf, a)
	}
	st.add("KEYFORMAT", kf.Bytes())

	meta := new(bytes.Buffer)
	meta.WriteString("META")
	for _, s := range []string{"", c.DeploymentTarget, c.Platform, "xtools-mcp assetcar"} {
		meta.Write(fixed(s, 256))
	}
	st.add("EXTENDED_METADATA", meta.Bytes())

	bitmapKeys := map[uint32][]byte{}
	for id, keys := range byID {
		bitmapKeys[uint32(id)] = bitmapKey(keys)
	}
	if c.Icon != nil {
		// The icon keeps the entry of actool's phone-and-pad reference
		// whatever its idioms, as App Store Connect took it.
		bitmapKeys[iconIdentifier] = iconBitmapKey
	}
	st.inlineKeyTree("BITMAPKEYS", 1024, bitmapKeys)

	return st.bytes(), nil
}

// identifiers gives each image and color set an identifier and adds its
// facet: the CRC-32 of the name cut to 16 bits, or the next free one on a
// clash; going through the names in order keeps the result stable.
func identifiers(c Catalog, facet map[string][]byte) (map[string]uint16, error) {
	part := map[string]uint16{}
	for _, im := range c.Images {
		part[im.Name] = partImage
	}
	for _, co := range c.Colors {
		if p, ok := part[co.Name]; ok && p != partColor {
			return nil, fmt.Errorf("%q is both an image set and a color set", co.Name)
		}
		part[co.Name] = partColor
	}
	names := make([]string, 0, len(part))
	for n := range part {
		if n == "" {
			return nil, fmt.Errorf("a set has no name")
		}
		if _, ok := facet[n]; ok {
			return nil, fmt.Errorf("%q is both the app icon and another set", n)
		}
		names = append(names, n)
	}
	sort.Strings(names)
	used := map[uint16]bool{0: true, iconIdentifier: true}
	ids := map[string]uint16{}
	for _, n := range names {
		id := uint16(crc32.ChecksumIEEE([]byte(n)))
		for used[id] {
			id++
		}
		used[id] = true
		ids[n] = id
		facet[n] = facetValue(map[uint32]uint16{attrElement: elementImage, attrPart: part[n], attrIdentifier: id})
	}
	return ids, nil
}

// bitmapKey is an identifier's BITMAPKEYS entry: per key attribute, a mask
// of the values its renditions use (bit n for value n), or all ones for
// the attributes actool leaves open (appearance, identifier, element,
// part). For a phone-and-pad icon this gives the entry actool wrote; the
// values AssetKit took from actool 27.0 for image and color sets fit it
// too. Without an entry, UIImage(named:) finds nothing on a device.
var iconBitmapKey = func() []byte {
	w := new(bytes.Buffer)
	le(w, uint32(1), uint32(0), uint32(40), uint32(9))
	for _, v := range []uint32{math.MaxUint32, 1, 2, 6, 1, 3, math.MaxUint32, math.MaxUint32, math.MaxUint32} {
		le(w, v)
	}
	return w.Bytes()
}()

func bitmapKey(keys [][]byte) []byte {
	masks := make([]uint32, len(keyFormat))
	for i, a := range keyFormat {
		switch a {
		case attrAppearance, attrIdentifier, attrElement, attrPart:
			masks[i] = math.MaxUint32
			continue
		}
		for _, k := range keys {
			v := binary.LittleEndian.Uint16(k[2*i:])
			if v >= 32 {
				masks[i] = math.MaxUint32
				break
			}
			masks[i] |= 1 << v
		}
	}
	w := new(bytes.Buffer)
	le(w, uint32(1), uint32(0), uint32(4+4*len(masks)), uint32(len(masks)))
	for _, m := range masks {
		le(w, m)
	}
	return w.Bytes()
}

// colr is a named color's data: "COLR" (stored reversed), version 1, the
// color space ID, the component count, then the components, each rounded
// to float32 and stored as float64, as actool does.
func colr(c Color) []byte {
	w := new(bytes.Buffer)
	w.WriteString("RLOC")
	le(w, uint32(1), uint32(c.Space), uint32(len(c.Components)))
	for _, v := range c.Components {
		le(w, float64(float32(v)))
	}
	return w.Bytes()
}

func le(w *bytes.Buffer, vs ...any) {
	for _, v := range vs {
		_ = binary.Write(w, binary.LittleEndian, v)
	}
}

func fixed(s string, n int) []byte {
	b := make([]byte, n)
	copy(b, s)
	return b
}

func carHeader(renditions int) []byte {
	w := new(bytes.Buffer)
	w.WriteString("RATC")
	le(w, uint32(918), uint32(17), uint32(0), uint32(renditions))
	w.Write(fixed("@(#)PROGRAM:CoreUI  PROJECT:CoreUI-918.3\n", 128))
	w.Write(fixed("xtools-mcp assetcar", 256))
	w.Write(make([]byte, 16)) // uuid
	le(w, uint32(0), uint32(2), uint32(1), uint32(2))
	return w.Bytes()
}

func key(attrs map[uint32]uint16) []byte {
	w := new(bytes.Buffer)
	for _, a := range keyFormat {
		le(w, attrs[a])
	}
	return w.Bytes()
}

func facetValue(attrs map[uint32]uint16) []byte {
	ids := make([]int, 0, len(attrs))
	for a := range attrs {
		ids = append(ids, int(a))
	}
	sort.Ints(ids)
	w := new(bytes.Buffer)
	le(w, uint16(0), uint16(0), uint16(len(ids)))
	for _, a := range ids {
		le(w, uint16(a), attrs[uint32(a)])
	}
	return w.Bytes()
}

type csiIn struct {
	flags                uint32
	width, height, scale uint32
	pixelFormat          string
	colorSpace           uint32
	layout               uint16
	name                 string
	info                 [][]byte
	data                 []byte
}

// csi is a Core Theme Structured Image: a 184-byte header, the info
// sections, then the data.
func csi(in csiIn) []byte {
	info := bytes.Join(in.info, nil)
	w := new(bytes.Buffer)
	w.WriteString("ISTC")
	le(w, uint32(1), in.flags, in.width, in.height, in.scale)
	pf := make([]byte, 4)
	if in.pixelFormat != "" {
		for i := 0; i < 4; i++ { // stored reversed, like the other magics
			pf[i] = in.pixelFormat[3-i]
		}
	}
	w.Write(pf)
	le(w, in.colorSpace, uint32(0), in.layout, uint16(0))
	w.Write(fixed(in.name, 128))
	le(w, uint32(len(info)), uint32(1), uint32(0), uint32(len(in.data)))
	w.Write(info)
	w.Write(in.data)
	return w.Bytes()
}

func section(magic uint32, body ...any) []byte {
	b := new(bytes.Buffer)
	le(b, body...)
	w := new(bytes.Buffer)
	le(w, magic, uint32(b.Len()))
	w.Write(b.Bytes())
	return w.Bytes()
}

func slices(wd, ht uint32) []byte { return section(1001, uint32(1), uint32(0), uint32(0), wd, ht) }
func metrics(wd, ht uint32) []byte {
	return section(1003, uint32(1), uint32(0), uint32(0), uint32(0), uint32(0), wd, ht)
}
func composition(opacity float32) []byte {
	return section(1004, uint32(0), opacity)
}
func bitmapInfo() []byte          { return section(1006, uint32(1)) }
func bytesPerRow(n uint32) []byte { return section(1007, n) }

// msis lists the sizes of a multi-size image set: one 1024x1024 entry,
// stored under dimension2 = 1.
func msis() []byte {
	w := new(bytes.Buffer)
	w.WriteString("SISM")
	le(w, uint32(1), uint32(1), uint32(1024), uint32(1024), uint16(1), uint16(0))
	return w.Bytes()
}

// celm frames the pixel rows like actool: CELM with compression 4 (LZFSE),
// chunks of about 1.4 MB of rows (341 rows of the 1024 icon), each a
// complete LZFSE stream behind a KCBC header.
func celm(pixels []byte, height, stride int) []byte {
	rowsPerChunk := max(1, chunkBytes/stride)
	var chunks [][]byte
	for y := 0; y < height; y += rowsPerChunk {
		rows := min(rowsPerChunk, height-y)
		raw := pixels[y*stride : (y+rows)*stride]
		stream := lzfse.Encode(raw)
		c := new(bytes.Buffer)
		c.WriteString("KCBC")
		le(c, uint32(0), uint32(0), uint32(rows), uint32(len(stream)))
		c.Write(stream)
		chunks = append(chunks, c.Bytes())
	}
	w := new(bytes.Buffer)
	w.WriteString("MLEC")
	le(w, uint32(3), uint32(4), uint32(len(chunks)))
	for _, c := range chunks {
		w.Write(c)
	}
	return w.Bytes()
}

// bgraPremultiplied returns the image's pixels as premultiplied BGRA rows
// of stride bytes, the padding zero.
func bgraPremultiplied(img image.Image, stride int) []byte {
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy())) // RGBA is premultiplied
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	out := make([]byte, stride*b.Dy())
	for y := 0; y < b.Dy(); y++ {
		src := rgba.Pix[y*rgba.Stride : y*rgba.Stride+b.Dx()*4]
		dst := out[y*stride:]
		for i := 0; i < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], src[i+3]
		}
	}
	return out
}
