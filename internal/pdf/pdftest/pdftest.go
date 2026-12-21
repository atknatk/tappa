// Package pdftest reads back the files internal/pdf writes, for tests only (no product code imports it): it checks the
// file's structure the way a viewer finds objects -- the cross-reference table's offsets, measured -- and extracts the
// drawn text through each font's ToUnicode map, the way a viewer's copy and search do.
//
// It parses the bytes on its own and shares no code with the writer, so a writer defect is not mirrored by the
// reader. It reads the subset of PDF internal/pdf writes (a classic xref table, one content operator per run of
// text), not PDF in general.
package pdftest

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

var (
	objectHead = regexp.MustCompile(`(?m)^(\d+) 0 obj\n`)
	startXref  = regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`)
	xrefHead   = regexp.MustCompile(`^xref\n0 (\d+)\n`)
	trailerRe  = regexp.MustCompile(`(?s)trailer\n<<(.*?)>>\nstartxref`)
	sizeRe     = regexp.MustCompile(`/Size (\d+)`)
	rootRe     = regexp.MustCompile(`/Root (\d+) 0 R`)
	lengthRe   = regexp.MustCompile(`/Length (\d+)`)
	kidsRe     = regexp.MustCompile(`/Kids \[([^\]]*)\]`)
	refRe      = regexp.MustCompile(`(\d+) 0 R`)
	pagesRe    = regexp.MustCompile(`/Pages (\d+) 0 R`)
	contentsRe = regexp.MustCompile(`/Contents (\d+) 0 R`)
	resRe      = regexp.MustCompile(`/Resources (\d+) 0 R`)
	fontRefRe  = regexp.MustCompile(`/F(\d+) (\d+) 0 R`)
	baseFontRe = regexp.MustCompile(`/BaseFont /([^\s/]+)`)
	toUniRe    = regexp.MustCompile(`/ToUnicode (\d+) 0 R`)
	fontNameRe = regexp.MustCompile(`/FontName /([^\s/]+)`)
	bfcharRe   = regexp.MustCompile(`<([0-9A-F]{4})> <([0-9A-F]+)>`)
)

// File is a parsed PDF: its objects by number, as the cross-reference table locates them.
type File struct {
	data    []byte
	objects map[int][]byte
	root    int
}

// Parse checks the structure and returns the file. Every check is measured on the bytes:
//   - the header and the end-of-file marker;
//   - startxref is the offset of the "xref" keyword;
//   - every in-use entry's offset is where "N 0 obj" begins, for that N, and every object in the file has its entry;
//   - the trailer's /Size is the table's;
//   - every stream's /Length is the number of bytes between "stream\n" and "\nendstream";
//   - /Root is a catalog.
func Parse(data []byte) (*File, error) {
	if !bytes.HasPrefix(data, []byte("%PDF-1.")) {
		return nil, errors.New("pdftest: no PDF header")
	}
	m := startXref.FindSubmatch(data)
	if m == nil {
		return nil, errors.New("pdftest: no startxref at the end")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if xref <= 0 || xref >= len(data) {
		return nil, fmt.Errorf("pdftest: startxref %d outside the file", xref)
	}
	head := xrefHead.FindSubmatch(data[xref:])
	if head == nil {
		return nil, fmt.Errorf("pdftest: startxref %d does not point at the xref keyword", xref)
	}
	size, _ := strconv.Atoi(string(head[1]))
	table := data[xref+len(head[0]):]
	if len(table) < 20*size {
		return nil, errors.New("pdftest: the xref table is short")
	}
	f := &File{data: data, objects: map[int][]byte{}}
	if string(table[:20]) != "0000000000 65535 f \n" {
		return nil, fmt.Errorf("pdftest: entry 0 is %q", table[:20])
	}
	offsets := map[int]int{}
	for n := 1; n < size; n++ {
		e := string(table[20*n : 20*n+20])
		if len(e) != 20 || e[10:] != " 00000 n \n" {
			return nil, fmt.Errorf("pdftest: entry %d is %q", n, e)
		}
		off, err := strconv.Atoi(e[:10])
		if err != nil || off <= 0 || off >= xref {
			return nil, fmt.Errorf("pdftest: entry %d offset %q", n, e[:10])
		}
		want := fmt.Sprintf("%d 0 obj\n", n)
		if !bytes.HasPrefix(data[off:], []byte(want)) {
			return nil, fmt.Errorf("pdftest: entry %d points at %q, not %q", n, firstLine(data[off:]), strings.TrimSpace(want))
		}
		offsets[n] = off
		end := bytes.Index(data[off:], []byte("\nendobj\n"))
		if end < 0 {
			return nil, fmt.Errorf("pdftest: object %d has no endobj", n)
		}
		f.objects[n] = data[off+len(want) : off+end]
	}
	found := objectHead.FindAllSubmatchIndex(data[:xref], -1)
	if len(found) != size-1 {
		return nil, fmt.Errorf("pdftest: %d objects in the file, %d in the table", len(found), size-1)
	}
	for _, at := range found {
		n, _ := strconv.Atoi(string(data[at[2]:at[3]]))
		if offsets[n] != at[0] {
			return nil, fmt.Errorf("pdftest: object %d is at %d, the table says %d", n, at[0], offsets[n])
		}
	}
	tr := trailerRe.FindSubmatch(data[xref:])
	if tr == nil {
		return nil, errors.New("pdftest: no trailer")
	}
	if sm := sizeRe.FindSubmatch(tr[1]); sm == nil || string(sm[1]) != strconv.Itoa(size) {
		return nil, fmt.Errorf("pdftest: trailer /Size is not %d", size)
	}
	rm := rootRe.FindSubmatch(tr[1])
	if rm == nil {
		return nil, errors.New("pdftest: no /Root")
	}
	f.root, _ = strconv.Atoi(string(rm[1]))
	if !bytes.Contains(f.objects[f.root], []byte("/Type /Catalog")) {
		return nil, errors.New("pdftest: /Root is not a catalog")
	}
	for n, body := range f.objects {
		if _, err := streamOf(body); err != nil {
			return nil, fmt.Errorf("pdftest: object %d: %w", n, err)
		}
	}
	return f, nil
}

func firstLine(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

// rawStream is a stream object's bytes as stored; nil for an object that is not a stream. It checks /Length.
func rawStream(body []byte) ([]byte, bool, error) {
	i := bytes.Index(body, []byte(">>\nstream\n"))
	if i < 0 {
		return nil, false, nil
	}
	dict, rest := body[:i], body[i+len(">>\nstream\n"):]
	if !bytes.HasSuffix(rest, []byte("\nendstream")) {
		return nil, false, errors.New("the stream does not end with endstream")
	}
	data := rest[:len(rest)-len("\nendstream")]
	lm := lengthRe.FindSubmatch(dict)
	if lm == nil {
		return nil, false, errors.New("the stream has no /Length")
	}
	if n, _ := strconv.Atoi(string(lm[1])); n != len(data) {
		return nil, false, fmt.Errorf("/Length %d, the stream holds %d bytes", n, len(data))
	}
	return data, bytes.Contains(dict, []byte("/FlateDecode")), nil
}

// streamOf is a stream object's decoded bytes (nil for an object that is not a stream).
func streamOf(body []byte) ([]byte, error) {
	data, flate, err := rawStream(body)
	if err != nil || data == nil || !flate {
		return data, err
	}
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("inflate: %w", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("inflate: %w", err)
	}
	return out, nil
}

// ProgramName is the font name (without the subset tag) whose descriptor embeds object n as its FontFile2; "" when
// none does.
func (f *File) ProgramName(n int) string {
	ref := []byte(fmt.Sprintf("/FontFile2 %d 0 R", n))
	for _, body := range f.objects {
		if !bytes.Contains(body, ref) {
			continue
		}
		if m := fontNameRe.FindSubmatch(body); m != nil {
			name := string(m[1])
			if i := strings.IndexByte(name, '+'); i == 6 {
				name = name[7:]
			}
			return name
		}
	}
	return ""
}

// Object is object n's body (between "N 0 obj" and "endobj").
func (f *File) Object(n int) []byte { return f.objects[n] }

// Stream is object n's decoded stream.
func (f *File) Stream(n int) ([]byte, error) { return streamOf(f.objects[n]) }

// Objects is every object number, in order.
func (f *File) Objects() []int {
	out := make([]int, 0, len(f.objects))
	for n := range f.objects {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Run is one drawn run of text, as extracted.
type Run struct {
	Page int
	Text string
	// Font is the font's PostScript name, without the subset tag.
	Font    string
	Size    string
	X, Y    float64
	Oblique bool
}

// font is one resource font: its name and its ToUnicode map.
type font struct {
	name    string
	unicode map[uint16]string
}

// Pages is the number of pages.
func (f *File) Pages() int { return len(f.pageObjects()) }

func (f *File) pageObjects() []int {
	pm := pagesRe.FindSubmatch(f.objects[f.root])
	if pm == nil {
		return nil
	}
	tree, _ := strconv.Atoi(string(pm[1]))
	km := kidsRe.FindSubmatch(f.objects[tree])
	if km == nil {
		return nil
	}
	var out []int
	for _, r := range refRe.FindAllSubmatch(km[1], -1) {
		n, _ := strconv.Atoi(string(r[1]))
		out = append(out, n)
	}
	return out
}

// Runs is every run of text, page by page, in drawing order. A glyph with no ToUnicode entry extracts as U+FFFD.
func (f *File) Runs() ([]Run, error) {
	var out []Run
	for i, page := range f.pageObjects() {
		body := f.objects[page]
		cm, rm := contentsRe.FindSubmatch(body), resRe.FindSubmatch(body)
		if cm == nil || rm == nil {
			return nil, fmt.Errorf("pdftest: page %d has no contents or resources", i+1)
		}
		cn, _ := strconv.Atoi(string(cm[1]))
		rn, _ := strconv.Atoi(string(rm[1]))
		fonts, err := f.fonts(rn)
		if err != nil {
			return nil, err
		}
		content, err := f.Stream(cn)
		if err != nil {
			return nil, err
		}
		runs, err := runsOf(content, fonts)
		if err != nil {
			return nil, fmt.Errorf("pdftest: page %d: %w", i+1, err)
		}
		for _, r := range runs {
			r.Page = i + 1
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *File) fonts(resources int) (map[string]font, error) {
	out := map[string]font{}
	for _, m := range fontRefRe.FindAllSubmatch(f.objects[resources], -1) {
		n, _ := strconv.Atoi(string(m[2]))
		body := f.objects[n]
		bm, tm := baseFontRe.FindSubmatch(body), toUniRe.FindSubmatch(body)
		if bm == nil || tm == nil {
			return nil, fmt.Errorf("pdftest: font %d has no BaseFont or no ToUnicode", n)
		}
		name := string(bm[1])
		if i := strings.IndexByte(name, '+'); i == 6 {
			name = name[7:]
		}
		tn, _ := strconv.Atoi(string(tm[1]))
		cmap, err := f.Stream(tn)
		if err != nil {
			return nil, err
		}
		u := map[uint16]string{}
		for _, e := range bfcharRe.FindAllSubmatch(cmap, -1) {
			g, _ := strconv.ParseUint(string(e[1]), 16, 16)
			var units []uint16
			for j := 0; j+4 <= len(e[2]); j += 4 {
				v, _ := strconv.ParseUint(string(e[2][j:j+4]), 16, 16)
				units = append(units, uint16(v))
			}
			u[uint16(g)] = string(utf16.Decode(units))
		}
		out["F"+string(m[1])] = font{name: name, unicode: u}
	}
	return out, nil
}

// runsOf reads the content stream's text operators: Tf sets the font, Tm the position and slant, Tj draws.
func runsOf(content []byte, fonts map[string]font) ([]Run, error) {
	var out []Run
	var stack []string
	var cur font
	var size string
	var x, y float64
	var oblique bool
	for _, tok := range tokens(string(content)) {
		switch tok {
		case "Tf":
			if len(stack) < 2 {
				return nil, errors.New("an operand-less Tf")
			}
			ft, ok := fonts[strings.TrimPrefix(stack[len(stack)-2], "/")]
			if !ok {
				return nil, fmt.Errorf("a Tf naming %s, not a resource", stack[len(stack)-2])
			}
			cur, size = ft, stack[len(stack)-1]
		case "Tm":
			if len(stack) < 6 {
				return nil, errors.New("an operand-less Tm")
			}
			m := stack[len(stack)-6:]
			oblique = m[2] != "0"
			x, _ = strconv.ParseFloat(m[4], 64)
			y, _ = strconv.ParseFloat(m[5], 64)
		case "Tj":
			if len(stack) < 1 || !strings.HasPrefix(stack[len(stack)-1], "<") {
				return nil, errors.New("a Tj without a hex string")
			}
			hexs := strings.Trim(stack[len(stack)-1], "<>")
			var b strings.Builder
			for j := 0; j+4 <= len(hexs); j += 4 {
				g, err := strconv.ParseUint(hexs[j:j+4], 16, 16)
				if err != nil {
					return nil, fmt.Errorf("a Tj glyph %q", hexs[j:j+4])
				}
				if s, ok := cur.unicode[uint16(g)]; ok {
					b.WriteString(s)
				} else {
					b.WriteRune('�')
				}
			}
			out = append(out, Run{Text: b.String(), Font: cur.name, Size: size, X: x, Y: y, Oblique: oblique})
		}
		if isOperator(tok) {
			stack = stack[:0]
		} else {
			stack = append(stack, tok)
		}
	}
	return out, nil
}

// tokens splits a content stream at white space; a hex string is one token.
func tokens(s string) []string { return strings.Fields(s) }

func isOperator(tok string) bool {
	if tok == "" || tok[0] == '/' || tok[0] == '<' || tok[0] == '[' {
		return false
	}
	_, err := strconv.ParseFloat(tok, 64)
	return err != nil
}

// Texts is every run's text, in drawing order.
func Texts(runs []Run) []string {
	out := make([]string, len(runs))
	for i, r := range runs {
		out[i] = r.Text
	}
	return out
}
