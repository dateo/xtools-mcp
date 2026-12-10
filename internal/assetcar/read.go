package assetcar

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"

	"github.com/dateo/xtools-mcp/internal/lzfse"
)

// Contents is what Read finds in an Assets.car.
type Contents struct {
	KeyFormat   []uint32
	Facets      map[string]map[uint16]uint16 // name -> attribute -> value
	Appearances map[string]uint16            // APPEARANCEKEYS
	BitmapKeys  map[uint32][]byte            // identifier -> entry
	Renditions  []Rendition
}

// Rendition is one rendition as Read decodes it.
type Rendition struct {
	Facet       string            // the facet whose identifier the key carries
	Key         map[uint32]uint16 // attribute -> value, as the key format lists them
	Flags       uint32
	Width       uint32
	Height      uint32
	ScaleFactor uint32 // 100 per scale
	PixelFormat string // "ARGB", or "" for colors and image sets
	ColorSpace  uint32 // of the header
	Layout      uint16
	FileName    string // the name in the header
	BytesPerRow uint32
	Pixels      []byte // decoded BGRA rows of BytesPerRow bytes, for ARGB images
	Color       *Color // decoded COLR record (Name, Idiom, Appearance left empty)
}

// Attr returns a key attribute: AttrScale etc.
func (r Rendition) Attr(a uint32) uint16 { return r.Key[a] }

// Key attributes for Rendition.Attr.
const (
	AttrAppearance = attrAppearance
	AttrScale      = attrScale
	AttrIdiom      = attrIdiom
	AttrDimension2 = attrDimension2
	AttrIdentifier = attrIdentifier
	AttrElement    = attrElement
	AttrPart       = attrPart
)

type bomReader struct {
	data   []byte
	blocks [][2]uint32
	vars   map[string]uint32
}

var bigEndian = binary.BigEndian

func (r *bomReader) block(i uint32) ([]byte, error) {
	if int(i) >= len(r.blocks) {
		return nil, fmt.Errorf("block %d of %d", i, len(r.blocks))
	}
	a := r.blocks[i]
	if uint64(a[0])+uint64(a[1]) > uint64(len(r.data)) {
		return nil, fmt.Errorf("block %d out of the file", i)
	}
	return r.data[a[0] : a[0]+a[1]], nil
}

func (r *bomReader) variable(name string) ([]byte, error) {
	i, ok := r.vars[name]
	if !ok {
		return nil, fmt.Errorf("no %s", name)
	}
	return r.block(i)
}

// tree returns a tree's entries: the key (a block, or the number itself
// in a tree with inline keys) and the value block.
func (r *bomReader) tree(name string, inline bool) ([][2][]byte, error) {
	t, err := r.variable(name)
	if err != nil {
		return nil, err
	}
	if len(t) < 21 || string(t[:4]) != "tree" {
		return nil, fmt.Errorf("%s is not a tree", name)
	}
	node, err := r.block(bigEndian.Uint32(t[8:]))
	if err != nil {
		return nil, err
	}
	for depth := 0; len(node) >= 12 && bigEndian.Uint16(node) == 0; depth++ {
		if depth > 32 || len(node) < 20 {
			return nil, fmt.Errorf("%s: bad branch", name)
		}
		if node, err = r.block(bigEndian.Uint32(node[12:])); err != nil {
			return nil, err
		}
	}
	var out [][2][]byte
	for seen := 0; ; seen++ {
		if len(node) < 12 || seen > len(r.blocks) {
			return nil, fmt.Errorf("%s: bad leaf", name)
		}
		count := int(bigEndian.Uint16(node[2:]))
		if len(node) < 12+8*count {
			return nil, fmt.Errorf("%s: leaf too short", name)
		}
		for i := 0; i < count; i++ {
			o := 12 + 8*i
			v, err := r.block(bigEndian.Uint32(node[o:]))
			if err != nil {
				return nil, err
			}
			var k []byte
			if inline {
				k = node[o+4 : o+8]
			} else if k, err = r.block(bigEndian.Uint32(node[o+4:])); err != nil {
				return nil, err
			}
			out = append(out, [2][]byte{k, v})
		}
		fwd := bigEndian.Uint32(node[4:])
		if fwd == 0 {
			return out, nil
		}
		if node, err = r.block(fwd); err != nil {
			return nil, err
		}
	}
}

// Read parses an Assets.car: the BOM container, the key format, the
// facets, appearance and bitmap keys, and every rendition, decoding
// LZFSE-framed BGRA images and named colors.
func Read(car []byte) (*Contents, error) {
	if len(car) < 32 || string(car[:8]) != "BOMStore" {
		return nil, fmt.Errorf("not a BOM file")
	}
	r := &bomReader{data: car, vars: map[string]uint32{}}
	idx, vars := bigEndian.Uint32(car[16:]), bigEndian.Uint32(car[24:])
	if int(idx)+4 > len(car) || int(vars)+4 > len(car) {
		return nil, fmt.Errorf("BOM header out of the file")
	}
	n := bigEndian.Uint32(car[idx:])
	if uint64(idx)+4+8*uint64(n) > uint64(len(car)) {
		return nil, fmt.Errorf("BOM index out of the file")
	}
	for i := uint32(0); i < n; i++ {
		o := idx + 4 + 8*i
		r.blocks = append(r.blocks, [2]uint32{bigEndian.Uint32(car[o:]), bigEndian.Uint32(car[o+4:])})
	}
	p := int(vars) + 4
	for i := uint32(0); i < bigEndian.Uint32(car[vars:]); i++ {
		if p+5 > len(car) || p+5+int(car[p+4]) > len(car) {
			return nil, fmt.Errorf("BOM variables out of the file")
		}
		l := int(car[p+4])
		r.vars[string(car[p+5:p+5+l])] = bigEndian.Uint32(car[p:])
		p += 5 + l
	}

	c := &Contents{Facets: map[string]map[uint16]uint16{}, Appearances: map[string]uint16{}, BitmapKeys: map[uint32][]byte{}}
	kf, err := r.variable("KEYFORMAT")
	if err != nil {
		return nil, err
	}
	if len(kf) < 12 || string(kf[:4]) != "tmfk" || len(kf) < 12+4*int(binary.LittleEndian.Uint32(kf[8:])) {
		return nil, fmt.Errorf("bad KEYFORMAT")
	}
	for i := 0; i < int(binary.LittleEndian.Uint32(kf[8:])); i++ {
		c.KeyFormat = append(c.KeyFormat, binary.LittleEndian.Uint32(kf[12+4*i:]))
	}

	facets, err := r.tree("FACETKEYS", false)
	if err != nil {
		return nil, err
	}
	byID := map[uint16]string{}
	for _, e := range facets {
		v := e[1]
		if len(v) < 6 || len(v) < 6+4*int(binary.LittleEndian.Uint16(v[4:])) {
			return nil, fmt.Errorf("bad facet %q", e[0])
		}
		attrs := map[uint16]uint16{}
		for i := 0; i < int(binary.LittleEndian.Uint16(v[4:])); i++ {
			attrs[binary.LittleEndian.Uint16(v[6+4*i:])] = binary.LittleEndian.Uint16(v[8+4*i:])
		}
		c.Facets[string(e[0])] = attrs
		byID[attrs[attrIdentifier]] = string(e[0])
	}
	if _, ok := r.vars["APPEARANCEKEYS"]; ok {
		app, err := r.tree("APPEARANCEKEYS", false)
		if err != nil {
			return nil, err
		}
		for _, e := range app {
			if len(e[1]) >= 2 {
				c.Appearances[string(e[0])] = binary.LittleEndian.Uint16(e[1])
			}
		}
	}
	if _, ok := r.vars["BITMAPKEYS"]; ok {
		bk, err := r.tree("BITMAPKEYS", true)
		if err != nil {
			return nil, err
		}
		for _, e := range bk {
			c.BitmapKeys[bigEndian.Uint32(e[0])] = e[1]
		}
	}

	rends, err := r.tree("RENDITIONS", false)
	if err != nil {
		return nil, err
	}
	for _, e := range rends {
		if len(e[0]) < 2*len(c.KeyFormat) {
			return nil, fmt.Errorf("rendition key of %d bytes", len(e[0]))
		}
		key := map[uint32]uint16{}
		for i, a := range c.KeyFormat {
			key[a] = binary.LittleEndian.Uint16(e[0][2*i:])
		}
		rd, err := readCSI(e[1])
		if err != nil {
			return nil, err
		}
		rd.Key = key
		rd.Facet = byID[key[attrIdentifier]]
		c.Renditions = append(c.Renditions, rd)
	}
	sort.SliceStable(c.Renditions, func(i, j int) bool { return c.Renditions[i].Facet < c.Renditions[j].Facet })
	return c, nil
}

func readCSI(v []byte) (Rendition, error) {
	l := binary.LittleEndian
	if len(v) < 184 || string(v[:4]) != "ISTC" {
		return Rendition{}, fmt.Errorf("rendition is not a CSI")
	}
	rd := Rendition{
		Flags: l.Uint32(v[8:]), Width: l.Uint32(v[12:]), Height: l.Uint32(v[16:]), ScaleFactor: l.Uint32(v[20:]),
		ColorSpace: l.Uint32(v[28:]), Layout: l.Uint16(v[36:]), FileName: cstring(v[40:168]),
	}
	if pf := v[24:28]; !bytes.Equal(pf, make([]byte, 4)) {
		rd.PixelFormat = string([]byte{pf[3], pf[2], pf[1], pf[0]})
	}
	infoLen, dataLen := int(l.Uint32(v[168:])), int(l.Uint32(v[180:]))
	if 184+infoLen+dataLen > len(v) {
		return rd, fmt.Errorf("%s: rendition longer than its block", rd.FileName)
	}
	for p := 184; p+8 <= 184+infoLen; {
		magic, n := l.Uint32(v[p:]), int(l.Uint32(v[p+4:]))
		if p+8+n > 184+infoLen {
			return rd, fmt.Errorf("%s: bad info section", rd.FileName)
		}
		if magic == 1007 && n >= 4 {
			rd.BytesPerRow = l.Uint32(v[p+8:])
		}
		p += 8 + n
	}
	data := v[184+infoLen : 184+infoLen+dataLen]
	switch {
	case rd.Layout == layoutColor:
		if len(data) < 16 || string(data[:4]) != "RLOC" || len(data) < 16+8*int(l.Uint32(data[12:])) {
			return rd, fmt.Errorf("%s: bad color", rd.FileName)
		}
		col := &Color{Space: ColorSpace(l.Uint32(data[8:]))}
		for i := 0; i < int(l.Uint32(data[12:])); i++ {
			col.Components = append(col.Components, math.Float64frombits(l.Uint64(data[16+8*i:])))
		}
		rd.Color = col
	case rd.PixelFormat == "ARGB":
		px, err := readCELM(data)
		if err != nil {
			return rd, fmt.Errorf("%s: %w", rd.FileName, err)
		}
		if uint64(len(px)) != uint64(rd.BytesPerRow)*uint64(rd.Height) || rd.BytesPerRow < 4*rd.Width {
			return rd, fmt.Errorf("%s: %d pixel bytes for %d rows of %d", rd.FileName, len(px), rd.Height, rd.BytesPerRow)
		}
		rd.Pixels = px
	}
	return rd, nil
}

// readCELM decodes "MLEC" pixel data: LZFSE streams in KCBC chunks.
func readCELM(d []byte) ([]byte, error) {
	l := binary.LittleEndian
	if len(d) < 16 || string(d[:4]) != "MLEC" || l.Uint32(d[8:]) != 4 {
		return nil, fmt.Errorf("pixel data is not LZFSE-framed MLEC")
	}
	var out []byte
	p := 16
	for c := uint32(0); c < l.Uint32(d[12:]); c++ {
		if p+20 > len(d) || string(d[p:p+4]) != "KCBC" || p+20+int(l.Uint32(d[p+16:])) > len(d) {
			return nil, fmt.Errorf("bad KCBC chunk %d", c)
		}
		n := int(l.Uint32(d[p+16:]))
		raw, err := lzfse.Decode(d[p+20 : p+20+n])
		if err != nil {
			return nil, err
		}
		out = append(out, raw...)
		p += 20 + n
	}
	return out, nil
}

func cstring(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}
