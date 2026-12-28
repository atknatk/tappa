// Package pdf is a minimal PDF writer on the standard library alone (M17-18, user decision Q63 (b): no dependency;
// streams compressed with compress/zlib). It draws text, filled rectangles and lines on pages and embeds TrueType
// fonts as Unicode (Type0 / CIDFontType2, Identity-H) subsets with a ToUnicode map, so a Maltese name (ċ ġ ħ ż) both
// prints and extracts as itself. It knows nothing of shifts or people: the weekly schedule (M17-18) and the person's
// PDF (M17-36) lay their pages out on top of it.
//
// LENGTHS ARE INTEGERS: thousandths of a PostScript point (Length). A layout is exact arithmetic and the output is
// byte-stable for the same input -- no creation date, the subset tag and the file identifier are hashes of the
// content -- so a test can compare files.
//
// The output is PDF 1.7 with a classic cross-reference table (ISO 32000-1 §7.5.4), one object per line of the table.
package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Length is a distance in thousandths of a PostScript point (1/72 inch).
type Length int64

// Point is one PostScript point.
const Point Length = 1000

// Pt is n points.
func Pt(n int64) Length { return Length(n) * Point }

// Size is a page's width and height.
type Size struct{ W, H Length }

// A4Landscape is 297 x 210 mm.
var A4Landscape = Size{W: 841890, H: 595276}

// A4Portrait is 210 x 297 mm.
var A4Portrait = Size{W: 595276, H: 841890}

// Color is an sRGB colour.
type Color struct{ R, G, B uint8 }

// ErrForeignFont is text drawn with a Font another Document registered.
var ErrForeignFont = errors.New("pdf: a font of another document")

// Document is one PDF being built. It is not safe for concurrent use.
type Document struct {
	title string
	fonts []*Font
	pages []*Page
	err   error
}

// New starts a document.
func New() *Document { return &Document{} }

// SetTitle is the document's title (the viewer's window title; Info /Title).
func (d *Document) SetTitle(s string) { d.title = s }

// Font is a Face registered in one document: it records the glyphs the document draws, so only those are embedded.
type Font struct {
	face *Face
	doc  *Document
	id   int
	// used maps a drawn glyph to the first character it was drawn for (the ToUnicode entry).
	used map[uint16]rune
}

// AddFont registers face in the document.
func (d *Document) AddFont(face *Face) *Font {
	f := &Font{face: face, doc: d, id: len(d.fonts) + 1, used: map[uint16]rune{}}
	d.fonts = append(d.fonts, f)
	return f
}

// Width is s's advance at size: the sum of the glyphs' advances, no kerning.
func (f *Font) Width(s string, size Length) Length {
	var units int64
	for _, r := range s {
		g, _ := f.face.Glyph(r)
		units += int64(f.face.advances[g])
	}
	return Length(units * int64(size) / f.face.unitsPerEm)
}

// Covers reports whether every character of s has a glyph in the font.
func (f *Font) Covers(s string) bool {
	for _, r := range s {
		if _, ok := f.face.Glyph(r); !ok {
			return false
		}
	}
	return true
}

// encode is s as the content stream's hex string of two-byte glyph ids, recording every glyph drawn. A character the
// font lacks draws .notdef and has no ToUnicode entry.
func (f *Font) encode(s string) string {
	var b strings.Builder
	b.WriteByte('<')
	for _, r := range s {
		g, ok := f.face.Glyph(r)
		if ok {
			if _, seen := f.used[g]; !seen {
				f.used[g] = r
			}
		}
		fmt.Fprintf(&b, "%04X", g)
	}
	b.WriteByte('>')
	return b.String()
}

// Page is one page's drawing.
type Page struct {
	doc     *Document
	size    Size
	content bytes.Buffer
}

// AddPage appends a page.
func (d *Document) AddPage(size Size) *Page {
	p := &Page{doc: d, size: size}
	d.pages = append(d.pages, p)
	return p
}

// Size is the page's size.
func (p *Page) Size() Size { return p.size }

// TextStyle is how a run of text is drawn.
type TextStyle struct {
	Font  *Font
	Size  Length
	Color Color
	// Oblique slants the glyphs (a sheared text matrix): the italic of a family that has none.
	Oblique bool
}

// obliqueShear is the slant of an oblique run (about 11 degrees, a browser's synthetic italic).
const obliqueShear = "0.2"

// Text draws s with its baseline starting at (x, y), the origin being the page's lower left corner.
func (p *Page) Text(x, y Length, s string, st TextStyle) {
	if st.Font == nil || st.Font.doc != p.doc {
		p.doc.err = errors.Join(p.doc.err, ErrForeignFont)
		return
	}
	shear := "0"
	if st.Oblique {
		shear = obliqueShear
	}
	fmt.Fprintf(&p.content, "BT /F%d %s Tf %s rg 1 0 %s 1 %s %s Tm %s Tj ET\n",
		st.Font.id, num(st.Size), colour(st.Color), shear, num(x), num(y), st.Font.encode(s))
}

// Rect fills the rectangle whose lower left corner is (x, y).
func (p *Page) Rect(x, y, w, h Length, fill Color) {
	fmt.Fprintf(&p.content, "q %s rg %s %s %s %s re f Q\n", colour(fill), num(x), num(y), num(w), num(h))
}

// Line strokes a straight line.
func (p *Page) Line(x1, y1, x2, y2, width Length, c Color) {
	fmt.Fprintf(&p.content, "q %s w %s RG %s %s m %s %s l S Q\n", num(width), colour(c), num(x1), num(y1), num(x2), num(y2))
}

// num prints a Length in points: "12", "12.5", "-0.082".
func num(v Length) string {
	neg := v < 0
	u := uint64(v)
	if neg {
		u = -u
	}
	s := strconv.FormatUint(u/1000, 10)
	if frac := u % 1000; frac != 0 {
		s += "." + strings.TrimRight(fmt.Sprintf("%03d", frac), "0")
	}
	if neg {
		s = "-" + s
	}
	return s
}

// colour prints an sRGB colour as three components in [0, 1], three decimals.
func colour(c Color) string {
	part := func(v uint8) string { return num(Length((int64(v)*1000 + 127) / 255)) }
	return part(c.R) + " " + part(c.G) + " " + part(c.B)
}

// writer is the file being written: the bytes and each object's offset (index = object number).
type writer struct {
	buf     bytes.Buffer
	offsets []int
}

func (w *writer) begin(n int) {
	w.offsets[n] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n", n)
}

func (w *writer) object(n int, body string) {
	w.begin(n)
	w.buf.WriteString(body)
	w.buf.WriteString("\nendobj\n")
}

// stream writes a zlib-compressed stream object; dict is the dictionary's entries besides Filter and Length.
func (w *writer) stream(n int, dict string, data []byte) error {
	var z bytes.Buffer
	zw, err := zlib.NewWriterLevel(&z, zlib.BestCompression)
	if err != nil {
		return fmt.Errorf("pdf: compress: %w", err)
	}
	if _, err := zw.Write(data); err != nil {
		return fmt.Errorf("pdf: compress: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("pdf: compress: %w", err)
	}
	w.begin(n)
	fmt.Fprintf(&w.buf, "<< %s/Filter /FlateDecode /Length %d >>\nstream\n", dict, z.Len())
	w.buf.Write(z.Bytes())
	w.buf.WriteString("\nendstream\nendobj\n")
	return nil
}

// Bytes writes the document. A document with no page is given one empty A4 page (a PDF has at least one).
func (d *Document) Bytes() ([]byte, error) {
	if d.err != nil {
		return nil, d.err
	}
	if len(d.pages) == 0 {
		d.AddPage(A4Portrait)
	}
	var fonts []*Font
	for _, f := range d.fonts {
		if len(f.used) > 0 {
			fonts = append(fonts, f)
		}
	}
	// Object numbers: 1 catalog, 2 page tree, 3 info, 4 resources, then five per font, then two per page.
	const catalog, tree, info, resources = 1, 2, 3, 4
	next := 5
	fontAt := make([]int, len(fonts))
	for i := range fonts {
		fontAt[i] = next
		next += 5
	}
	pageAt := make([]int, len(d.pages))
	for i := range d.pages {
		pageAt[i] = next
		next += 2
	}
	w := &writer{offsets: make([]int, next)}
	w.buf.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")

	w.object(catalog, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", tree))
	kids := make([]string, len(d.pages))
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", pageAt[i])
	}
	w.object(tree, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	w.object(info, fmt.Sprintf("<< /Title %s >>", textString(d.title)))
	var res strings.Builder
	res.WriteString("<< /Font <<")
	for i, f := range fonts {
		fmt.Fprintf(&res, " /F%d %d 0 R", f.id, fontAt[i])
	}
	res.WriteString(" >> >>")
	w.object(resources, res.String())
	for i, f := range fonts {
		if err := f.write(w, fontAt[i]); err != nil {
			return nil, err
		}
	}
	for i, p := range d.pages {
		w.object(pageAt[i], fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s] /Resources %d 0 R /Contents %d 0 R >>",
			tree, num(p.size.W), num(p.size.H), resources, pageAt[i]+1))
		if err := w.stream(pageAt[i]+1, "", p.content.Bytes()); err != nil {
			return nil, err
		}
	}

	sum := sha256.Sum256(w.buf.Bytes())
	id := strings.ToUpper(hex.EncodeToString(sum[:16]))
	xref := w.buf.Len()
	fmt.Fprintf(&w.buf, "xref\n0 %d\n0000000000 65535 f \n", next)
	for n := 1; n < next; n++ {
		fmt.Fprintf(&w.buf, "%010d 00000 n \n", w.offsets[n])
	}
	fmt.Fprintf(&w.buf, "trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R /ID [<%s> <%s>] >>\nstartxref\n%d\n%%%%EOF\n",
		next, catalog, info, id, id, xref)
	return w.buf.Bytes(), nil
}

// textString is a PDF text string: UTF-16BE with its byte order mark, as hex (any character, no escaping).
func textString(s string) string {
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, u := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", u)
	}
	b.WriteByte('>')
	return b.String()
}

// The font descriptor's flags (ISO 32000-1 §9.8.2).
const (
	flagFixedPitch  = 1 << 0
	flagNonsymbolic = 1 << 5
)

// write writes the font's five objects from at: the Type0 font, its CIDFontType2 descendant, the descriptor, the
// subset program and the ToUnicode map.
func (f *Font) write(w *writer, at int) error {
	gids := make([]uint16, 0, len(f.used))
	for g := range f.used {
		gids = append(gids, g)
	}
	slices.Sort(gids)
	program, err := f.face.subset(gids)
	if err != nil {
		return fmt.Errorf("pdf: subset %s: %w", f.face.name, err)
	}
	// The subset tag: six capitals derived from the glyphs kept, so the same text yields the same file.
	h := sha256.New()
	for _, g := range gids {
		fmt.Fprintf(h, "%d,", g)
	}
	h.Write([]byte(f.face.name))
	digest := h.Sum(nil)
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = 'A' + digest[i]%26
	}
	base := string(tag) + "+" + f.face.name

	scale := func(v int64) int64 { return v * 1000 / f.face.unitsPerEm }
	var widths strings.Builder
	for _, g := range gids {
		fmt.Fprintf(&widths, "%d [%d] ", g, scale(int64(f.face.advances[g])))
	}
	flags := flagNonsymbolic
	if f.face.fixedPitch {
		flags |= flagFixedPitch
	}
	cid, desc, file, unicode := at+1, at+2, at+3, at+4
	w.object(at, fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>",
		base, cid, unicode))
	w.object(cid, fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor %d 0 R /DW 1000 /W [%s] /CIDToGIDMap /Identity >>",
		base, desc, strings.TrimSpace(widths.String())))
	b := f.face.bbox
	w.object(desc, fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags %d /FontBBox [%d %d %d %d] /ItalicAngle %d /Ascent %d /Descent %d /CapHeight %d /StemV 80 /FontFile2 %d 0 R >>",
		base, flags, scale(b[0]), scale(b[1]), scale(b[2]), scale(b[3]), f.face.italic, scale(f.face.ascent), scale(f.face.descent),
		scale(f.face.capHeight), file))
	if err := w.stream(file, fmt.Sprintf("/Length1 %d ", len(program)), program); err != nil {
		return err
	}
	return w.stream(unicode, "", toUnicode(gids, f.used))
}

// toUnicode is the CMap that maps each drawn glyph back to its character (ISO 32000-1 §9.10.3), in blocks of at most
// a hundred entries (the CMap format's limit).
func toUnicode(gids []uint16, used map[uint16]rune) []byte {
	var b bytes.Buffer
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	for start := 0; start < len(gids); start += 100 {
		block := gids[start:min(start+100, len(gids))]
		fmt.Fprintf(&b, "%d beginbfchar\n", len(block))
		for _, g := range block {
			fmt.Fprintf(&b, "<%04X> <", g)
			for _, u := range utf16.Encode([]rune{used[g]}) {
				fmt.Fprintf(&b, "%04X", u)
			}
			b.WriteString(">\n")
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.Bytes()
}
