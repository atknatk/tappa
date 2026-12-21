package pdf

// GlyphLen is one glyph's outline length in a face: the subset test reads it on the embedded program.
func GlyphLen(f *Face, g uint16) int { return len(f.glyph(g)) }

// Checksum is the sfnt checksum of b.
func Checksum(b []byte) uint32 { return checksum(b) }

// Num prints a Length the way the content stream does.
func Num(v Length) string { return num(v) }

// MaxCmapMappings is the cmap bound.
const MaxCmapMappings = maxCmapMappings

// ReadCmap parses one cmap subtable (format 4 or 12) for a font of glyphs glyphs: the bound's test hands it a
// subtable no real font carries.
func ReadCmap(sub []byte, glyphs int) error {
	f := &Face{numGlyphs: glyphs, cmap: map[rune]uint16{}}
	if len(sub) >= 2 && sub[1] == 12 {
		return f.readCmap12(sub)
	}
	return f.readCmap4(sub)
}
