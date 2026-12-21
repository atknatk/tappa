package pdf

// GlyphLen is one glyph's outline length in a face: the subset test reads it on the embedded program.
func GlyphLen(f *Face, g uint16) int { return len(f.glyph(g)) }

// Checksum is the sfnt checksum of b.
func Checksum(b []byte) uint32 { return checksum(b) }

// Num prints a Length the way the content stream does.
func Num(v Length) string { return num(v) }
