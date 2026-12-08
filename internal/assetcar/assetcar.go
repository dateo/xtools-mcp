// Package assetcar writes a compiled asset catalog (Assets.car) holding an
// app icon, laid out like the one Xcode 16.4's actool writes for an
// AppIcon.appiconset with a single 1024x1024 image: a multi-size image set
// (MSIS) per idiom and the 1024 image itself, LZFSE-framed BGRA rows.
//
// The layout follows a reference catalog that actool made; the BOM container
// and the CSI rendition header follow xcbuild's libbom and libcar (BSD).
package assetcar

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"math"
	"sort"

	"github.com/dateo/xtools-mcp/internal/lzfse"
)

// Idiom values of the CoreUI idiom attribute.
const (
	IdiomPhone = 1
	IdiomPad   = 2
)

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
	partMultisizeSet = 218
	partIconImage    = 220
	layoutScale      = 12   // one part, scaled
	layoutMultisize  = 1010 // multi-size image set
	iconIdentifier   = 6849
	rowsPerChunk     = 341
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

// Write returns the Assets.car bytes for the icon.
func Write(ic Icon) ([]byte, error) {
	b := ic.Image.Bounds()
	if b.Dx() != 1024 || b.Dy() != 1024 {
		return nil, fmt.Errorf("the icon must be 1024x1024, is %dx%d", b.Dx(), b.Dy())
	}
	if len(ic.Idioms) == 0 {
		return nil, fmt.Errorf("no idioms")
	}
	pixels := bgraPremultiplied(ic.Image)
	imageData := celm(pixels, 1024, 1024)

	var st bom
	st.add("CARHEADER", carHeader(2*len(ic.Idioms)))

	renditions := map[string][]byte{}
	for _, idiom := range ic.Idioms {
		set := key(map[uint32]uint16{attrScale: 1, attrIdiom: idiom, attrIdentifier: iconIdentifier, attrElement: elementImage, attrPart: partMultisizeSet})
		renditions[string(set)] = csi(csiIn{layout: layoutMultisize, name: ic.Name, info: [][]byte{composition(0), bitmapInfo()}, data: msis()})
		img := key(map[uint32]uint16{attrScale: 1, attrIdiom: idiom, attrDimension2: 1, attrIdentifier: iconIdentifier, attrElement: elementImage, attrPart: partIconImage})
		renditions[string(img)] = csi(csiIn{
			width: 1024, height: 1024, scale: 100, pixelFormat: "ARGB", colorSpace: 1,
			layout: layoutScale, name: ic.FileName,
			info: [][]byte{slices(1024, 1024), metrics(1024, 1024), composition(1), bitmapInfo(), bytesPerRow(1024 * 4)},
			data: imageData,
		})
	}
	st.tree("RENDITIONS", 4096, false, renditions)

	facet := map[string][]byte{ic.Name: facetValue(map[uint32]uint16{attrElement: elementImage, attrPart: partIconImage, attrIdentifier: iconIdentifier})}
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
	for _, s := range []string{"", ic.DeploymentTarget, ic.Platform, "xtools-mcp assetcar"} {
		meta.Write(fixed(s, 256))
	}
	st.add("EXTENDED_METADATA", meta.Bytes())

	// BITMAPKEYS: the identifier's bitmap key, as actool writes it for an app icon.
	bk := new(bytes.Buffer)
	le(bk, uint32(1), uint32(0), uint32(40), uint32(9))
	for _, v := range []uint32{math.MaxUint32, 1, 2, 6, 1, 3, math.MaxUint32, math.MaxUint32, math.MaxUint32} {
		le(bk, v)
	}
	st.inlineKeyTree("BITMAPKEYS", 1024, map[uint32][]byte{iconIdentifier: bk.Bytes()})

	return st.bytes(), nil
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
	le(w, uint32(1), uint32(0), in.width, in.height, in.scale)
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
// one KCBC chunk per 341 rows, each a complete LZFSE stream.
func celm(pixels []byte, width, height int) []byte {
	stride := width * 4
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

// bgraPremultiplied returns the image's pixels as premultiplied BGRA rows.
func bgraPremultiplied(img image.Image) []byte {
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy())) // RGBA is premultiplied
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	out := make([]byte, len(rgba.Pix))
	for i := 0; i < len(out); i += 4 {
		out[i], out[i+1], out[i+2], out[i+3] = rgba.Pix[i+2], rgba.Pix[i+1], rgba.Pix[i], rgba.Pix[i+3]
	}
	return out
}
