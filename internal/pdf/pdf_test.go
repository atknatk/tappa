package pdf_test

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"testing"

	"github.com/atknatk/tappa/internal/pdf"
	"github.com/atknatk/tappa/internal/pdf/fonts"
	"github.com/atknatk/tappa/internal/pdf/pdftest"
)

// The writer is read back by pdftest, which parses the bytes on its own: the structure a viewer relies on (the
// cross-reference offsets, measured), the text a viewer copies (through ToUnicode), and the embedded font programs.

const maltese = "Ċensu Ġużeppi Ħabib Żammit ċ ġ ħ ż"

func faces(t *testing.T) (words, mono *pdf.Face) {
	t.Helper()
	w, err := pdf.ParseFace(fonts.SpaceGroteskRegular())
	if err != nil {
		t.Fatalf("parse Space Grotesk: %v", err)
	}
	m, err := pdf.ParseFace(fonts.PlexMonoRegular())
	if err != nil {
		t.Fatalf("parse Plex Mono: %v", err)
	}
	return w, m
}

// sample is a two-page document: words, numbers, an oblique run, a filled rectangle and a line.
func sample(t *testing.T) []byte {
	t.Helper()
	words, mono := faces(t)
	d := pdf.New()
	d.SetTitle("Ħal Qormi Weekly Employee Schedule")
	w, m := d.AddFont(words), d.AddFont(mono)
	p := d.AddPage(pdf.A4Landscape)
	p.Rect(pdf.Pt(28), pdf.Pt(500), pdf.Pt(200), pdf.Pt(16), pdf.Color{R: 0xED, G: 0xF0, B: 0xEA})
	p.Line(pdf.Pt(28), pdf.Pt(500), pdf.Pt(228), pdf.Pt(500), 500, pdf.Color{R: 0xC9, G: 0xD2, B: 0xC8})
	p.Text(pdf.Pt(32), pdf.Pt(505), maltese, pdf.TextStyle{Font: w, Size: pdf.Pt(8), Color: pdf.Color{R: 0x15, G: 0x22, B: 0x19}})
	p.Text(pdf.Pt(32), pdf.Pt(490), "09:00 - 17:30", pdf.TextStyle{Font: m, Size: pdf.Pt(8)})
	q := d.AddPage(pdf.A4Landscape)
	q.Text(pdf.Pt(32), pdf.Pt(505), "Not planned", pdf.TextStyle{Font: w, Size: pdf.Pt(8), Oblique: true})
	out, err := d.Bytes()
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	return out
}

// TestPDF_TheCrossReferenceOffsetsAreMeasured: the file parses -- every xref entry's offset is measured to be its
// object's "N 0 obj", every object has its entry, /Size and every stream's /Length agree -- and the check is not
// vacuous: one byte inserted before an object breaks it, and so does a wrong startxref.
func TestPDF_TheCrossReferenceOffsetsAreMeasured(t *testing.T) {
	out := sample(t)
	f, err := pdftest.Parse(out)
	if err != nil {
		t.Fatalf("the file does not parse: %v", err)
	}
	if f.Pages() != 2 {
		t.Errorf("%d pages, want 2", f.Pages())
	}
	at := bytes.Index(out, []byte("\n2 0 obj\n"))
	if at < 0 {
		t.Fatal("no object 2")
	}
	shifted := slices.Concat(out[:at], []byte(" "), out[at:])
	if _, err := pdftest.Parse(shifted); err == nil {
		t.Error("a file whose objects moved one byte still parses: the offsets are not measured")
	}
	end := bytes.LastIndex(out, []byte("startxref\n"))
	bad := slices.Concat(out[:end], []byte("startxref\n17\n%%EOF\n"))
	if _, err := pdftest.Parse(bad); err == nil {
		t.Error("a wrong startxref still parses")
	}
}

// TestPDF_AMalteseNameExtractsAsItself: the text a viewer extracts through ToUnicode is the text drawn, ċ ġ ħ ż
// included -- in both families -- and the oblique run is told apart.
func TestPDF_AMalteseNameExtractsAsItself(t *testing.T) {
	f, err := pdftest.Parse(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	runs, err := f.Runs()
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	want := []string{maltese, "09:00 - 17:30", "Not planned"}
	if got := pdftest.Texts(runs); !slices.Equal(got, want) {
		t.Fatalf("extracted %q, want %q", got, want)
	}
	if runs[0].Font != "SpaceGrotesk-Regular" || runs[1].Font != "IBMPlexMono" && runs[1].Font != "IBMPlexMono-Regular" {
		t.Errorf("the runs' fonts are %q and %q", runs[0].Font, runs[1].Font)
	}
	if runs[0].Oblique || !runs[2].Oblique || runs[2].Page != 2 {
		t.Errorf("the oblique run is not told apart: %+v", runs)
	}
	if runs[0].X != 32 || runs[0].Y != 505 || runs[0].Size != "8" {
		t.Errorf("the first run is at (%v, %v) size %s", runs[0].X, runs[0].Y, runs[0].Size)
	}
}

// TestPDF_TheSubsetKeepsOnlyTheDrawnGlyphs: each embedded program is a TrueType file the reader accepts, whose
// checksums hold, with the drawn glyphs (and a composite's parts) kept and an undrawn one empty -- glyph ids unchanged.
func TestPDF_TheSubsetKeepsOnlyTheDrawnGlyphs(t *testing.T) {
	words, _ := faces(t)
	f, err := pdftest.Parse(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	programs, grotesk := 0, 0
	for _, n := range f.Objects() {
		if !bytes.Contains(f.Object(n), []byte("/Length1 ")) {
			continue
		}
		programs++
		prog, err := f.Stream(n)
		if err != nil {
			t.Fatalf("object %d: %v", n, err)
		}
		if !bytes.Contains(f.Object(n), []byte("/Length1 "+strconv.Itoa(len(prog))+" ")) {
			t.Errorf("object %d: /Length1 is not the program's length %d", n, len(prog))
		}
		if pdf.Checksum(prog) != 0xB1B0AFBA {
			t.Errorf("object %d: the font's checkSumAdjustment does not hold", n)
		}
		sub, err := pdf.ParseFace(prog)
		if err != nil {
			t.Fatalf("object %d: the subset does not parse: %v", n, err)
		}
		if sub.Name() != f.ProgramName(n) {
			t.Errorf("object %d: the subset's own name is %q, its descriptor's %q", n, sub.Name(), f.ProgramName(n))
		}
		if f.ProgramName(n) != "SpaceGrotesk-Regular" {
			continue
		}
		grotesk++
		for _, r := range "ĊŻħm" {
			want, _ := words.Glyph(r)
			if got, ok := sub.Glyph(r); !ok || got != want {
				t.Errorf("the subset maps %q to glyph %d, the font to %d", r, got, want)
			}
		}
		for _, r := range "ĊŻħm" {
			g, ok := words.Glyph(r)
			if !ok || pdf.GlyphLen(sub, g) == 0 {
				t.Errorf("the subset lost %q (glyph %d)", r, g)
			}
		}
		g, _ := words.Glyph('Q')
		if pdf.GlyphLen(words, g) == 0 || pdf.GlyphLen(sub, g) != 0 {
			t.Errorf("the undrawn Q is %d bytes in the subset, want 0 (%d in the font)", pdf.GlyphLen(sub, g), pdf.GlyphLen(words, g))
		}
	}
	if programs != 2 || grotesk != 1 {
		t.Errorf("%d embedded programs (%d Space Grotesk), want 2 (1)", programs, grotesk)
	}
}

// TestPDF_TheSameDrawingIsTheSameBytes: no clock, no randomness -- the subset tag and the file identifier are hashes.
func TestPDF_TheSameDrawingIsTheSameBytes(t *testing.T) {
	if !bytes.Equal(sample(t), sample(t)) {
		t.Error("two writes of one drawing differ")
	}
}

// TestPDF_AFontOfAnotherDocumentIsRefused: drawing with another document's Font fails the write, never a broken file.
func TestPDF_AFontOfAnotherDocumentIsRefused(t *testing.T) {
	words, _ := faces(t)
	other := pdf.New().AddFont(words)
	d := pdf.New()
	d.AddPage(pdf.A4Portrait).Text(0, 0, "x", pdf.TextStyle{Font: other, Size: pdf.Pt(8)})
	if _, err := d.Bytes(); !errors.Is(err, pdf.ErrForeignFont) {
		t.Errorf("Bytes: %v, want ErrForeignFont", err)
	}
}

// TestPDF_AnEmptyDocumentHasOnePage: a PDF has at least one page.
func TestPDF_AnEmptyDocumentHasOnePage(t *testing.T) {
	out, err := pdf.New().Bytes()
	if err != nil {
		t.Fatal(err)
	}
	f, err := pdftest.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if f.Pages() != 1 {
		t.Errorf("%d pages, want 1", f.Pages())
	}
}

// TestFont_WidthIsTheAdvances: Plex Mono is 600 units to the em, so five characters at 10 pt are 30 pt; a width is
// integer arithmetic.
func TestFont_WidthIsTheAdvances(t *testing.T) {
	_, mono := faces(t)
	f := pdf.New().AddFont(mono)
	if got := f.Width("00:00", pdf.Pt(10)); got != pdf.Pt(30) {
		t.Errorf("Width = %d, want %d", got, pdf.Pt(30))
	}
	if !f.Covers(maltese) || f.Covers("中") {
		t.Error("Covers does not tell a Maltese name from a character the font lacks")
	}
}

func TestNum(t *testing.T) {
	tests := []struct {
		name string
		in   pdf.Length
		want string
	}{
		{"whole", pdf.Pt(12), "12"},
		{"half", 12500, "12.5"},
		{"thousandths", 82, "0.082"},
		{"negative", -82, "-0.082"},
		{"zero", 0, "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pdf.Num(tt.in); got != tt.want {
				t.Errorf("Num(%d) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseFace_RefusesWhatIsNotTrueType(t *testing.T) {
	good := fonts.PlexMonoBold()
	tests := []struct {
		name string
		in   []byte
	}{
		{"empty", nil},
		{"cff", append([]byte("OTTO"), good[4:]...)},
		{"truncated", good[:4096]},
		{"no directory", good[:12]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := pdf.ParseFace(tt.in); !errors.Is(err, pdf.ErrFont) {
				t.Errorf("ParseFace: %v, want ErrFont", err)
			}
		})
	}
	for name, b := range map[string][]byte{
		"SpaceGrotesk-Regular": fonts.SpaceGroteskRegular(), "SpaceGrotesk-Bold": fonts.SpaceGroteskBold(),
		"IBMPlexMono": fonts.PlexMonoRegular(), "IBMPlexMono-Bold": fonts.PlexMonoBold(),
	} {
		f, err := pdf.ParseFace(b)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, r := range "ĊċĠġĦħŻż·—" {
			if _, ok := f.Glyph(r); !ok {
				t.Errorf("%s has no glyph for %q", name, r)
			}
		}
	}
}

// TestFonts_TheLicencesTravelWithTheFiles: the OFL texts are embedded beside the fonts.
func TestFonts_TheLicencesTravelWithTheFiles(t *testing.T) {
	l := fonts.Licences()
	if len(l) != 2 {
		t.Fatalf("%d licences, want 2", len(l))
	}
	for _, s := range l {
		if !bytes.Contains([]byte(s), []byte("SIL OPEN FONT LICENSE Version 1.1")) {
			t.Error("a licence text is not the OFL 1.1")
		}
	}
}

// TestParseFace_BoundsTheCharactersACmapMaps: a subtable that maps more characters than the bound, summed over its
// groups (format 12) or segments (format 4), is refused before one is read; a small one parses (the control).
func TestParseFace_BoundsTheCharactersACmapMaps(t *testing.T) {
	be16 := func(b []byte, v int) []byte { return append(b, byte(v>>8), byte(v)) }
	be32 := func(b []byte, v int) []byte { return append(b, byte(v>>24), byte(v>>16), byte(v>>8), byte(v)) }
	format12 := func(groups [][2]int) []byte {
		b := be16(nil, 12)
		b = be16(b, 0)
		b = be32(b, 16+12*len(groups))
		b = be32(b, 0)
		b = be32(b, len(groups))
		for _, g := range groups {
			b = be32(be32(be32(b, g[0]), g[1]), 1)
		}
		return b
	}
	format4 := func(segs [][2]int) []byte {
		b := be16(nil, 4)
		b = be16(b, 16+8*len(segs))
		b = be16(b, 0)
		b = be16(b, 2*len(segs))
		b = be16(be16(be16(b, 0), 0), 0)
		for _, s := range segs {
			b = be16(b, s[1])
		}
		b = be16(b, 0)
		for _, s := range segs {
			b = be16(b, s[0])
		}
		for range segs {
			b = be16(b, 1)
		}
		for range segs {
			b = be16(b, 0)
		}
		return b
	}
	over := pdf.MaxCmapMappings/0x10000 + 1
	var full12, full4 [][2]int
	for range over {
		full12 = append(full12, [2]int{0, 0xFFFF})
		full4 = append(full4, [2]int{0, 0xFFFE})
	}
	tests := []struct {
		name string
		sub  []byte
		bad  bool
	}{
		{"format 12 over the bound", format12(full12), true},
		{"format 4 over the bound", format4(full4), true},
		{"format 12 small", format12([][2]int{{0x41, 0x5A}}), false},
		{"format 4 small", format4([][2]int{{0x41, 0x5A}}), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := pdf.ReadCmap(tt.sub, 100)
			if tt.bad != errors.Is(err, pdf.ErrFont) || !tt.bad && err != nil {
				t.Errorf("ReadCmap: %v, want refused %v", err, tt.bad)
			}
		})
	}
}
