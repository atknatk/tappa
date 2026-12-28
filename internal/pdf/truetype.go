package pdf

// truetype.go -- THE TRUETYPE READER: just enough of a TrueType ("glyf") font to lay text out (advance widths, the
// Unicode cmap) and to embed a subset of it (head, hhea, maxp, hmtx, loca, glyf and the hinting tables). A CFF
// ("OTTO") font is refused: PDF embeds it differently and no font the product ships needs it.
//
// Every offset read from the file is bounds-checked: a font is an input, and a short or lying table is an error,
// never a panic.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrFont is a font this reader cannot use: not TrueType, a required table missing, or a table that does not fit.
var ErrFont = errors.New("pdf: not a TrueType font this writer reads")

// Face is a parsed TrueType font. It is immutable after ParseFace and safe for concurrent use; a document records the
// glyphs it draws on its own Font (Document.AddFont), never on the Face.
type Face struct {
	data       []byte
	tables     map[string][]byte
	name       string
	unitsPerEm int64
	bbox       [4]int64
	ascent     int64
	descent    int64
	capHeight  int64
	italic     int64
	fixedPitch bool
	numGlyphs  int
	advances   []uint16
	cmap       map[rune]uint16
	loca       []uint32
}

// The tables a TrueType outline font cannot do without, and the tables a subset carries over unchanged when present:
// the hinting programs, and cmap, OS/2, post and name, so the subset is a whole font -- this reader and a viewer's
// font engine accept it, and its PostScript name travels with it.
var (
	requiredTables = []string{"head", "hhea", "maxp", "hmtx", "loca", "glyf", "cmap"}
	carriedTables  = []string{"cvt ", "fpgm", "prep", "cmap", "OS/2", "post", "name"}
)

// maxCmapMappings bounds the characters a cmap may map, summed over its groups or segments, before any is read: a
// font is an input, and a subtable of overlapping full-range segments would otherwise cost billions of steps. Unicode
// has 1 114 112 code points; a font that maps more than this many is refused.
const maxCmapMappings = 1 << 18

// ParseFace reads a TrueType font. The bytes are kept, not copied: the caller does not change them afterwards.
func ParseFace(data []byte) (*Face, error) {
	f := &Face{data: data, tables: map[string][]byte{}}
	if len(data) < 12 {
		return nil, fmt.Errorf("%w: too short", ErrFont)
	}
	switch v := binary.BigEndian.Uint32(data); v {
	case 0x00010000, 0x74727565: // 1.0 and 'true'
	default:
		return nil, fmt.Errorf("%w: sfnt version %08x", ErrFont, v)
	}
	n := int(binary.BigEndian.Uint16(data[4:]))
	if 12+16*n > len(data) {
		return nil, fmt.Errorf("%w: the table directory does not fit", ErrFont)
	}
	for i := range n {
		e := data[12+16*i:]
		tag := string(e[:4])
		off, length := uint64(binary.BigEndian.Uint32(e[8:])), uint64(binary.BigEndian.Uint32(e[12:]))
		if off+length > uint64(len(data)) {
			return nil, fmt.Errorf("%w: table %q does not fit", ErrFont, tag)
		}
		f.tables[tag] = data[off : off+length]
	}
	for _, t := range requiredTables {
		if _, ok := f.tables[t]; !ok {
			return nil, fmt.Errorf("%w: no %q table", ErrFont, t)
		}
	}
	if err := f.readHead(); err != nil {
		return nil, err
	}
	if err := f.readMetrics(); err != nil {
		return nil, err
	}
	if err := f.readLoca(); err != nil {
		return nil, err
	}
	if err := f.readCmap(); err != nil {
		return nil, err
	}
	f.readOptional()
	return f, nil
}

func i16(b []byte, at int) int64 { return int64(int16(binary.BigEndian.Uint16(b[at:]))) }

func (f *Face) readHead() error {
	head := f.tables["head"]
	if len(head) < 54 {
		return fmt.Errorf("%w: head is short", ErrFont)
	}
	f.unitsPerEm = int64(binary.BigEndian.Uint16(head[18:]))
	if f.unitsPerEm < 16 || f.unitsPerEm > 16384 {
		return fmt.Errorf("%w: unitsPerEm %d", ErrFont, f.unitsPerEm)
	}
	f.bbox = [4]int64{i16(head, 36), i16(head, 38), i16(head, 40), i16(head, 42)}
	maxp := f.tables["maxp"]
	if len(maxp) < 6 {
		return fmt.Errorf("%w: maxp is short", ErrFont)
	}
	f.numGlyphs = int(binary.BigEndian.Uint16(maxp[4:]))
	if f.numGlyphs == 0 {
		return fmt.Errorf("%w: no glyphs", ErrFont)
	}
	return nil
}

func (f *Face) readMetrics() error {
	hhea := f.tables["hhea"]
	if len(hhea) < 36 {
		return fmt.Errorf("%w: hhea is short", ErrFont)
	}
	f.ascent, f.descent = i16(hhea, 4), i16(hhea, 6)
	metrics := int(binary.BigEndian.Uint16(hhea[34:]))
	hmtx := f.tables["hmtx"]
	if metrics == 0 || metrics > f.numGlyphs || len(hmtx) < 4*metrics {
		return fmt.Errorf("%w: hmtx does not fit", ErrFont)
	}
	f.advances = make([]uint16, f.numGlyphs)
	for g := range f.numGlyphs {
		// The glyphs after the last long metric share its advance (the table's own rule).
		f.advances[g] = binary.BigEndian.Uint16(hmtx[4*min(g, metrics-1):])
	}
	return nil
}

func (f *Face) readLoca() error {
	format := i16(f.tables["head"], 50)
	loca, glyf := f.tables["loca"], f.tables["glyf"]
	f.loca = make([]uint32, f.numGlyphs+1)
	for g := range f.numGlyphs + 1 {
		switch format {
		case 0:
			if len(loca) < 2*(g+1) {
				return fmt.Errorf("%w: loca is short", ErrFont)
			}
			f.loca[g] = 2 * uint32(binary.BigEndian.Uint16(loca[2*g:]))
		case 1:
			if len(loca) < 4*(g+1) {
				return fmt.Errorf("%w: loca is short", ErrFont)
			}
			f.loca[g] = binary.BigEndian.Uint32(loca[4*g:])
		default:
			return fmt.Errorf("%w: indexToLocFormat %d", ErrFont, format)
		}
		if f.loca[g] > uint32(len(glyf)) || (g > 0 && f.loca[g] < f.loca[g-1]) {
			return fmt.Errorf("%w: loca points outside glyf", ErrFont)
		}
	}
	return nil
}

// readCmap reads the Unicode mapping: a (3,10) format 12 subtable when there is one (it covers every plane), else a
// (3,1) or (0,3) format 4.
func (f *Face) readCmap() error {
	cmap := f.tables["cmap"]
	if len(cmap) < 4 {
		return fmt.Errorf("%w: cmap is short", ErrFont)
	}
	n := int(binary.BigEndian.Uint16(cmap[2:]))
	if 4+8*n > len(cmap) {
		return fmt.Errorf("%w: cmap directory does not fit", ErrFont)
	}
	var full, bmp []byte
	for i := range n {
		e := cmap[4+8*i:]
		platform, encoding := binary.BigEndian.Uint16(e), binary.BigEndian.Uint16(e[2:])
		off := uint64(binary.BigEndian.Uint32(e[4:]))
		if off+4 > uint64(len(cmap)) {
			return fmt.Errorf("%w: cmap subtable outside the table", ErrFont)
		}
		sub := cmap[off:]
		format := binary.BigEndian.Uint16(sub)
		switch {
		case platform == 3 && encoding == 10 && format == 12:
			full = sub
		case (platform == 3 && encoding == 1 || platform == 0 && encoding == 3) && format == 4 && bmp == nil:
			bmp = sub
		}
	}
	f.cmap = map[rune]uint16{}
	switch {
	case full != nil:
		return f.readCmap12(full)
	case bmp != nil:
		return f.readCmap4(bmp)
	}
	return fmt.Errorf("%w: no Unicode cmap", ErrFont)
}

func (f *Face) put(r rune, gid uint32) {
	if gid != 0 && gid < uint32(f.numGlyphs) {
		f.cmap[r] = uint16(gid)
	}
}

func (f *Face) readCmap12(sub []byte) error {
	if len(sub) < 16 {
		return fmt.Errorf("%w: cmap 12 is short", ErrFont)
	}
	groups := uint64(binary.BigEndian.Uint32(sub[12:]))
	if 16+12*groups > uint64(len(sub)) {
		return fmt.Errorf("%w: cmap 12 groups do not fit", ErrFont)
	}
	var total uint64
	for i := range groups {
		g := sub[16+12*i:]
		start, end := binary.BigEndian.Uint32(g), binary.BigEndian.Uint32(g[4:])
		if end < start || end > 0x10FFFF {
			return fmt.Errorf("%w: cmap 12 group out of range", ErrFont)
		}
		if total += uint64(end-start) + 1; total > maxCmapMappings {
			return fmt.Errorf("%w: cmap 12 maps too many characters", ErrFont)
		}
	}
	for i := range groups {
		g := sub[16+12*i:]
		start, end, first := binary.BigEndian.Uint32(g), binary.BigEndian.Uint32(g[4:]), binary.BigEndian.Uint32(g[8:])
		for c := start; c <= end; c++ {
			f.put(rune(c), first+(c-start))
		}
	}
	return nil
}

func (f *Face) readCmap4(sub []byte) error {
	if len(sub) < 14 {
		return fmt.Errorf("%w: cmap 4 is short", ErrFont)
	}
	segs := int(binary.BigEndian.Uint16(sub[6:])) / 2
	ends, starts := 14, 16+2*segs
	deltas, ranges := starts+2*segs, starts+4*segs
	if ranges+2*segs > len(sub) {
		return fmt.Errorf("%w: cmap 4 segments do not fit", ErrFont)
	}
	var total int
	for i := range segs {
		end, start := int(binary.BigEndian.Uint16(sub[ends+2*i:])), int(binary.BigEndian.Uint16(sub[starts+2*i:]))
		if end >= start {
			if total += end - start + 1; total > maxCmapMappings {
				return fmt.Errorf("%w: cmap 4 maps too many characters", ErrFont)
			}
		}
	}
	for i := range segs {
		end := uint32(binary.BigEndian.Uint16(sub[ends+2*i:]))
		start := uint32(binary.BigEndian.Uint16(sub[starts+2*i:]))
		delta := uint32(binary.BigEndian.Uint16(sub[deltas+2*i:]))
		rangeAt := ranges + 2*i
		rangeOff := uint32(binary.BigEndian.Uint16(sub[rangeAt:]))
		for c := start; c <= end && c != 0xFFFF; c++ {
			if rangeOff == 0 {
				f.put(rune(c), (c+delta)&0xFFFF)
				continue
			}
			at := uint64(rangeAt) + uint64(rangeOff) + 2*uint64(c-start)
			if at+2 > uint64(len(sub)) {
				return fmt.Errorf("%w: cmap 4 glyph index outside the table", ErrFont)
			}
			if g := uint32(binary.BigEndian.Uint16(sub[at:])); g != 0 {
				f.put(rune(c), (g+delta)&0xFFFF)
			}
		}
	}
	return nil
}

// readOptional reads what the font descriptor names and a font may omit: the cap height (OS/2 version 2 and later),
// the italic angle and the fixed pitch (post), the PostScript name (name, ID 6).
func (f *Face) readOptional() {
	f.capHeight = f.ascent
	if os2 := f.tables["OS/2"]; len(os2) >= 90 && binary.BigEndian.Uint16(os2) >= 2 {
		f.capHeight = i16(os2, 88)
	}
	if post := f.tables["post"]; len(post) >= 16 {
		f.italic = int64(int32(binary.BigEndian.Uint32(post[4:]))) >> 16
		f.fixedPitch = binary.BigEndian.Uint32(post[12:]) != 0
	}
	f.name = postScriptName(f.tables["name"])
}

// postScriptName is name ID 6, reduced to the characters a PDF name and a subset tag accept; "Font" when there is none.
func postScriptName(name []byte) string {
	if len(name) >= 6 {
		count, store := int(binary.BigEndian.Uint16(name[2:])), int(binary.BigEndian.Uint16(name[4:]))
		for i := range count {
			at := 6 + 12*i
			if at+12 > len(name) {
				break
			}
			r := name[at:]
			platform, id := binary.BigEndian.Uint16(r), binary.BigEndian.Uint16(r[6:])
			length, off := int(binary.BigEndian.Uint16(r[8:])), int(binary.BigEndian.Uint16(r[10:]))
			if id != 6 || store+off+length > len(name) {
				continue
			}
			raw := name[store+off : store+off+length]
			var b strings.Builder
			step := 1
			if platform == 0 || platform == 3 {
				step = 2 // UTF-16BE; the PostScript name is ASCII, so the low byte is the character
			}
			for j := step - 1; j < len(raw); j += step {
				c := raw[j]
				if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
					b.WriteByte(c)
				}
			}
			if b.Len() > 0 {
				return b.String()
			}
		}
	}
	return "Font"
}

// Glyph is r's glyph id; false when the font has none (the text then draws .notdef, glyph 0).
func (f *Face) Glyph(r rune) (uint16, bool) {
	g, ok := f.cmap[r]
	return g, ok
}

// Name is the font's PostScript name.
func (f *Face) Name() string { return f.name }

// glyph is one glyph's outline bytes.
func (f *Face) glyph(g uint16) []byte {
	if int(g) >= f.numGlyphs {
		return nil
	}
	return f.tables["glyf"][f.loca[g]:f.loca[g+1]]
}

// The composite glyph flags (the 'glyf' table's).
const (
	argsAreWords   = 0x0001
	haveScale      = 0x0008
	moreComponents = 0x0020
	haveXYScale    = 0x0040
	haveTwoByTwo   = 0x0080
)

// components are a composite glyph's parts (ċ is c and a dot): a subset that kept ċ and not its parts would draw
// nothing.
func (f *Face) components(g uint16) ([]uint16, error) {
	b := f.glyph(g)
	if len(b) < 10 || int16(binary.BigEndian.Uint16(b)) >= 0 {
		return nil, nil
	}
	var out []uint16
	at := 10
	for {
		if at+4 > len(b) {
			return nil, fmt.Errorf("%w: a composite glyph is short", ErrFont)
		}
		flags := binary.BigEndian.Uint16(b[at:])
		out = append(out, binary.BigEndian.Uint16(b[at+2:]))
		at += 4
		if flags&argsAreWords != 0 {
			at += 4
		} else {
			at += 2
		}
		switch {
		case flags&haveScale != 0:
			at += 2
		case flags&haveXYScale != 0:
			at += 4
		case flags&haveTwoByTwo != 0:
			at += 8
		}
		if flags&moreComponents == 0 {
			return out, nil
		}
	}
}

// subset is the font with only the glyphs in keep (and .notdef, and every composite's parts) drawn: glyph ids do not
// change, every other glyph is empty. glyf and loca are rewritten (long offsets); head, hhea, maxp and hmtx (ISO 32000-1
// §9.9) and carriedTables are kept as they are. The result is a valid sfnt with its checksums.
func (f *Face) subset(keep []uint16) ([]byte, error) {
	kept := map[uint16]bool{0: true}
	queue := append([]uint16{0}, keep...)
	for len(queue) > 0 {
		g := queue[0]
		queue = queue[1:]
		if int(g) >= f.numGlyphs {
			return nil, fmt.Errorf("%w: glyph %d outside the font", ErrFont, g)
		}
		kept[g] = true
		parts, err := f.components(g)
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			if !kept[p] {
				kept[p] = true
				queue = append(queue, p)
			}
		}
	}
	var glyf []byte
	loca := make([]byte, 4*(f.numGlyphs+1))
	for g := range f.numGlyphs {
		binary.BigEndian.PutUint32(loca[4*g:], uint32(len(glyf)))
		if kept[uint16(g)] {
			glyf = append(glyf, f.glyph(uint16(g))...)
			for len(glyf)%4 != 0 {
				glyf = append(glyf, 0)
			}
		}
	}
	binary.BigEndian.PutUint32(loca[4*f.numGlyphs:], uint32(len(glyf)))

	head := append([]byte(nil), f.tables["head"]...)
	binary.BigEndian.PutUint32(head[8:], 0)  // checkSumAdjustment, set below
	binary.BigEndian.PutUint16(head[50:], 1) // long loca offsets
	tables := map[string][]byte{
		"head": head, "hhea": f.tables["hhea"], "maxp": f.tables["maxp"], "hmtx": f.tables["hmtx"],
		"loca": loca, "glyf": glyf,
	}
	for _, t := range carriedTables {
		if b, ok := f.tables[t]; ok {
			tables[t] = b
		}
	}
	return sfnt(tables), nil
}

// sfnt writes a TrueType file: the directory in tag order, every table 4-byte aligned with its checksum, and head's
// checkSumAdjustment making the whole file sum to 0xB1B0AFBA.
func sfnt(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	n := len(tags)
	pow := 1
	for pow*2 <= n {
		pow *= 2
	}
	selector := 0
	for 1<<(selector+1) <= pow {
		selector++
	}
	out := make([]byte, 12+16*n)
	binary.BigEndian.PutUint32(out, 0x00010000)
	binary.BigEndian.PutUint16(out[4:], uint16(n))
	binary.BigEndian.PutUint16(out[6:], uint16(pow*16))
	binary.BigEndian.PutUint16(out[8:], uint16(selector))
	binary.BigEndian.PutUint16(out[10:], uint16(n*16-pow*16))
	headAt := 0
	for i, t := range tags {
		b := tables[t]
		e := out[12+16*i:]
		copy(e, t)
		binary.BigEndian.PutUint32(e[4:], checksum(b))
		binary.BigEndian.PutUint32(e[8:], uint32(len(out)))
		binary.BigEndian.PutUint32(e[12:], uint32(len(b)))
		if t == "head" {
			headAt = len(out)
		}
		out = append(out, b...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	binary.BigEndian.PutUint32(out[headAt+8:], 0xB1B0AFBA-checksum(out))
	return out
}

// checksum is the sfnt table checksum: the sum of big-endian uint32 words, the tail zero-padded.
func checksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i < len(b); i += 4 {
		var w [4]byte
		copy(w[:], b[i:])
		sum += binary.BigEndian.Uint32(w[:])
	}
	return sum
}
