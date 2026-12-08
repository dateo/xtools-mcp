package assetcar

import (
	"bytes"
	"encoding/binary"
	"sort"
)

// bom builds a BOMStore file: a 512-byte header, the blocks, the named
// variables, then the block index. All BOM fields are big-endian.
type bom struct {
	blocks [][]byte // block 0 is the null block
	vars   []bomVar
}

type bomVar struct {
	name  string
	index uint32
}

func (b *bom) block(data []byte) uint32 {
	if len(b.blocks) == 0 {
		b.blocks = append(b.blocks, nil)
	}
	b.blocks = append(b.blocks, data)
	return uint32(len(b.blocks) - 1)
}

func (b *bom) add(name string, data []byte) {
	b.vars = append(b.vars, bomVar{name, b.block(data)})
}

func be(w *bytes.Buffer, vs ...any) {
	for _, v := range vs {
		_ = binary.Write(w, binary.BigEndian, v)
	}
}

// tree adds a B+ tree with a single leaf, its keys sorted bytewise.
func (b *bom) tree(name string, nodeSize uint32, _ bool, entries map[string][]byte) {
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys) // bytewise, as BOM trees order their keys
	type pair struct{ value, key uint32 }
	var pairs []pair
	for _, k := range keys {
		kb := b.block([]byte(k))
		vb := b.block(entries[k])
		pairs = append(pairs, pair{vb, kb})
	}
	leaf := new(bytes.Buffer)
	be(leaf, uint16(1), uint16(len(pairs)), uint32(0), uint32(0))
	for _, p := range pairs {
		be(leaf, p.value, p.key)
	}
	b.addTree(name, nodeSize, 0, leaf, len(pairs))
}

// inlineKeyTree adds a tree whose keys are numbers stored in the leaf
// itself, not block indexes (BITMAPKEYS).
func (b *bom) inlineKeyTree(name string, nodeSize uint32, entries map[uint32][]byte) {
	keys := make([]uint32, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	leaf := new(bytes.Buffer)
	be(leaf, uint16(1), uint16(len(keys)), uint32(0), uint32(0))
	for _, k := range keys {
		be(leaf, b.block(entries[k]), k)
	}
	b.addTree(name, nodeSize, 1, leaf, len(keys))
}

func (b *bom) addTree(name string, nodeSize uint32, flag uint8, leaf *bytes.Buffer, count int) {
	if leaf.Len() < int(nodeSize) {
		leaf.Write(make([]byte, int(nodeSize)-leaf.Len()))
	}
	child := b.block(leaf.Bytes())
	t := new(bytes.Buffer)
	t.WriteString("tree")
	be(t, uint32(1), child, nodeSize, uint32(count), flag)
	t.Write(make([]byte, 8))
	b.add(name, t.Bytes())
}

func (b *bom) bytes() []byte {
	out := new(bytes.Buffer)
	out.Write(make([]byte, 512))
	align := func() {
		if r := out.Len() % 16; r != 0 {
			out.Write(make([]byte, 16-r))
		}
	}
	type loc struct{ addr, length uint32 }
	locs := make([]loc, len(b.blocks))
	for i, data := range b.blocks {
		if i == 0 {
			continue
		}
		align()
		locs[i] = loc{uint32(out.Len()), uint32(len(data))}
		out.Write(data)
	}

	align()
	varsOffset := out.Len()
	be(out, uint32(len(b.vars)))
	for _, v := range b.vars {
		be(out, v.index, uint8(len(v.name)))
		out.WriteString(v.name)
	}
	varsLength := out.Len() - varsOffset

	align()
	indexOffset := out.Len()
	be(out, uint32(len(locs)))
	for _, l := range locs {
		be(out, l.addr, l.length)
	}
	be(out, uint32(2), uint32(0), uint32(0), uint32(0), uint32(0)) // empty free list
	indexLength := out.Len() - indexOffset

	data := out.Bytes()
	h := new(bytes.Buffer)
	h.WriteString("BOMStore")
	be(h, uint32(1), uint32(len(b.blocks)-1), uint32(indexOffset), uint32(indexLength), uint32(varsOffset), uint32(varsLength))
	copy(data, h.Bytes())
	return data
}
