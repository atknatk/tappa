package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// parts unzips an .xlsx into its parts, in the archive's order.
func parts(t *testing.T, b []byte) ([]string, map[string]string) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var names []string
	out := map[string]string{}
	for _, f := range z.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, f.Name)
		out[f.Name] = string(body)
	}
	return names, out
}

// wellFormed reads a part back through encoding/xml to its end.
func wellFormed(body string) error {
	d := xml.NewDecoder(strings.NewReader(body))
	for {
		_, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// sheetCells is the sheet part's cells read back: reference, style, type, text, and whether a formula is there.
type readCell struct {
	Ref   string    `xml:"r,attr"`
	Style string    `xml:"s,attr"`
	Type  string    `xml:"t,attr"`
	F     *struct{} `xml:"f"`
	Text  string    `xml:"is>t"`
}

func sheetCells(t *testing.T, body string) []readCell {
	t.Helper()
	var ws struct {
		Rows []struct {
			R     string     `xml:"r,attr"`
			Cells []readCell `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal([]byte(body), &ws); err != nil {
		t.Fatalf("the sheet does not read back: %v", err)
	}
	var out []readCell
	for _, r := range ws.Rows {
		out = append(out, r.Cells...)
	}
	return out
}

func sample() Sheet {
	return Sheet{
		Name: "Valletta",
		Rows: [][]Cell{
			{{"Employee Name", Header}, {"Mon 02 Nov", Header}, {"Total Hours", Header}, {"Signature", Header}},
			{{"Maria Borġ", Table}, {"8h 0m", Table}, {"8h 0m", Table}, {"", Table}},
			{},
			{{"Week of 2 Nov is locked; 3 records arrived after the lock.", Plain}},
		},
		FreezeRows: 1, FreezeCols: 1,
		Widths: []int{36, 13, 14, 24},
	}
}

// TestWrite_EveryPartReadsBackAsXML: the six parts, in their fixed order, each well-formed; the sheet's cells are the
// rows' text in their looks, the name in the workbook, the panes frozen.
func TestWrite_EveryPartReadsBackAsXML(t *testing.T) {
	b, err := Write(sample())
	if err != nil {
		t.Fatal(err)
	}
	names, body := parts(t, b)
	want := []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml"}
	if !slices.Equal(names, want) {
		t.Fatalf("parts %v; want %v", names, want)
	}
	for _, n := range names {
		if err := wellFormed(body[n]); err != nil {
			t.Errorf("%s is not well-formed XML: %v", n, err)
		}
	}
	cells := sheetCells(t, body["xl/worksheets/sheet1.xml"])
	got := map[string]readCell{}
	for _, c := range cells {
		got[c.Ref] = c
	}
	for ref, w := range map[string]readCell{
		"A1": {Style: "2", Type: "inlineStr", Text: "Employee Name"},
		"A2": {Style: "1", Type: "inlineStr", Text: "Maria Borġ"},
		"D2": {Style: "1"},
		"A4": {Type: "inlineStr", Text: "Week of 2 Nov is locked; 3 records arrived after the lock."},
	} {
		c := got[ref]
		if c.Style != w.Style || c.Type != w.Type || c.Text != w.Text || c.F != nil {
			t.Errorf("%s: %+v; want %+v", ref, c, w)
		}
	}
	if !strings.Contains(body["xl/workbook.xml"], `<sheet name="Valletta"`) {
		t.Errorf("the workbook does not name the sheet: %s", body["xl/workbook.xml"])
	}
	if !strings.Contains(body["xl/worksheets/sheet1.xml"], `<pane xSplit="1" ySplit="1" topLeftCell="B2" activePane="bottomRight" state="frozen"/>`) {
		t.Errorf("the panes are not frozen: %s", body["xl/worksheets/sheet1.xml"])
	}
}

// TestWrite_TheColumnsHaveTheirWidths (M17-36 Kabul 2, found by the B5 render check: without <cols> every centred header
// and name was clipped on both sides): one <col> a column, in order, each a custom width, between the panes and the
// data as the schema orders them. CONTROL: a sheet with no widths writes no <cols> -- the application's default.
func TestWrite_TheColumnsHaveTheirWidths(t *testing.T) {
	b, err := Write(sample())
	if err != nil {
		t.Fatal(err)
	}
	_, body := parts(t, b)
	sheet := body["xl/worksheets/sheet1.xml"]
	want := `</sheetViews><cols><col min="1" max="1" width="36" customWidth="1"/><col min="2" max="2" width="13" customWidth="1"/>` +
		`<col min="3" max="3" width="14" customWidth="1"/><col min="4" max="4" width="24" customWidth="1"/></cols><sheetData>`
	if !strings.Contains(sheet, want) {
		t.Errorf("the sheet does not carry the widths in place:\n%s", sheet)
	}
	bare := sample()
	bare.Widths = nil
	if b, err = Write(bare); err != nil {
		t.Fatal(err)
	}
	if _, body = parts(t, b); strings.Contains(body["xl/worksheets/sheet1.xml"], "<cols>") {
		t.Error("CONTROL: a sheet with no widths wrote <cols>")
	}
}

// TestWrite_TheSameSheetIsTheSameBytes: twice the same input, the same bytes -- no clock, no map order.
func TestWrite_TheSameSheetIsTheSameBytes(t *testing.T) {
	a, err := Write(sample())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Write(sample())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("two writes of one sheet differ")
	}
	z, _ := zip.NewReader(bytes.NewReader(a), int64(len(a)))
	for _, f := range z.File {
		if !f.Modified.Equal(zipTime) {
			t.Errorf("%s is stamped %v; want the fixed %v", f.Name, f.Modified, zipTime)
		}
	}
}

// TestWrite_AValueIsNeverAFormula: the four spreadsheet-trigger prefixes are inline text with no <f> element, and
// the raw part holds no formula element at all. CONTROL: the reader does see a formula when one is there.
func TestWrite_AValueIsNeverAFormula(t *testing.T) {
	control := sheetCells(t, `<worksheet><sheetData><row r="1"><c r="A1"><f>1+1</f></c></row></sheetData></worksheet>`)
	if len(control) != 1 || control[0].F == nil {
		t.Fatal("CONTROL FAILED: the reader does not see a formula")
	}
	values := []string{"=1+1", "+1", "-1", "@SUM(A1)", "=HYPERLINK(\"http://x\")"}
	var row []Cell
	for _, v := range values {
		row = append(row, Cell{v, Table})
	}
	b, err := Write(Sheet{Name: "x", Rows: [][]Cell{row}})
	if err != nil {
		t.Fatal(err)
	}
	_, body := parts(t, b)
	sheet := body["xl/worksheets/sheet1.xml"]
	if strings.Contains(sheet, "<f>") || strings.Contains(sheet, "<f ") {
		t.Errorf("the sheet holds a formula element: %s", sheet)
	}
	for i, c := range sheetCells(t, sheet) {
		if c.Type != "inlineStr" || c.F != nil || c.Text != values[i] {
			t.Errorf("%q: %+v; want inline text", values[i], c)
		}
	}
}

// TestWrite_NoValueBreaksAPart: markup, quotes, ampersands, a control character and an invalid byte in a cell and in
// the sheet's name leave every part well-formed; the control character reads back as U+FFFD.
func TestWrite_NoValueBreaksAPart(t *testing.T) {
	hostile := []string{`</t></is></c><c><f>1</f>`, `"quoted" & 'single' <b>`, "bell\a", "bad\xffbyte", "  leading and trailing  "}
	var row []Cell
	for _, v := range hostile {
		row = append(row, Cell{v, Table})
	}
	b, err := Write(Sheet{Name: `a"<b>&'c`, Rows: [][]Cell{row}})
	if err != nil {
		t.Fatal(err)
	}
	_, body := parts(t, b)
	for n, part := range body {
		if err := wellFormed(part); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	cells := sheetCells(t, body["xl/worksheets/sheet1.xml"])
	if len(cells) != len(hostile) {
		t.Fatalf("%d cells; want %d", len(cells), len(hostile))
	}
	if cells[0].Text != hostile[0] || cells[1].Text != hostile[1] || cells[4].Text != hostile[4] {
		t.Errorf("text changed on the way: %q, %q, %q", cells[0].Text, cells[1].Text, cells[4].Text)
	}
	if cells[2].Text != "bell�" {
		t.Errorf("a control character reads back as %q; want U+FFFD", cells[2].Text)
	}
}

func TestSheetName(t *testing.T) {
	long := strings.Repeat("ħ", 40)
	tests := []struct{ name, in, want string }{
		{"ordinary", "Valletta · Kitchen", "Valletta · Kitchen"},
		{"the forbidden characters", `a[b]c:d*e?f/g\h`, "abcdefgh"},
		{"control characters", "Bar\x00\t\nOne", "BarOne"},
		{"apostrophes at the ends", "'Kitchen'", "Kitchen"},
		{"31 characters, counted as characters", long, strings.Repeat("ħ", 31)},
		{"empty falls back", "", "Work hours"},
		{"only forbidden falls back", "[]:*?/\\", "Work hours"},
		{"only spaces falls back", "   ", "Work hours"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SheetName(tt.in, "Work hours"); got != tt.want {
				t.Errorf("SheetName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSlug(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Valletta Kitchen", "valletta-kitchen"},
		{"Ħamrun / Bar #2", "amrun-bar-2"},
		{"--a--b--", "a-b"},
		{"\r\nContent-Type: x", "content-type-x"},
		{"żżż", "unit"},
		{"", "unit"},
	}
	for _, tt := range tests {
		if got := Slug(tt.in, "unit"); got != tt.want {
			t.Errorf("Slug(%q) = %q, want %q", tt.in, got, tt.want)
		}
		for _, r := range Slug(tt.in, "unit") {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				t.Errorf("Slug(%q) holds %q", tt.in, r)
			}
		}
	}
}

func TestColumn(t *testing.T) {
	for n, want := range map[int]string{1: "A", 26: "Z", 27: "AA", 52: "AZ", 53: "BA", 702: "ZZ", 703: "AAA", MaxColumns: "XFD"} {
		if got := Column(n); got != want {
			t.Errorf("Column(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestWrite_Refuses: no name, a name SheetName would change, a negative freeze, an unknown look, a row wider than a
// sheet, a cell longer than Excel holds.
// TestSheetName_IsIdempotent: Write refuses a name SheetName would change, so SheetName's own output must be one it
// leaves alone -- including names whose ends only come clean in a second pass, or after the cut.
func TestSheetName_IsIdempotent(t *testing.T) {
	cut := strings.Repeat("a", 29) + " '" + "xyz"
	tests := []struct{ name, in, want string }{
		{"an apostrophe behind a space", "' 'x", "x"},
		{"the cut leaves a space and an apostrophe", cut, strings.Repeat("a", 29)},
		{"apostrophes alone", "'''", "Work hours"},
		{"spaces and apostrophes alone", " ' ' ", "Work hours"},
		{"ordinary", "Valletta · Kitchen", "Valletta · Kitchen"},
		{"the forbidden characters", `a[b]c:d*e?f/g\h`, "abcdefgh"},
		{"apostrophes at the ends", "'Kitchen'", "Kitchen"},
		{"31 characters", strings.Repeat("ħ", 40), strings.Repeat("ħ", 31)},
		{"31 units: an emoji is two, never split", strings.Repeat("😀", 20), strings.Repeat("😀", 15)},
		{"31 units: an emoji past the 30th unit is dropped whole", strings.Repeat("a", 30) + "😀", strings.Repeat("a", 30)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			once := SheetName(tt.in, "Work hours")
			if once != tt.want {
				t.Errorf("SheetName(%q) = %q, want %q", tt.in, once, tt.want)
			}
			if twice := SheetName(once, "Work hours"); twice != once {
				t.Errorf("SheetName(SheetName(%q)) = %q, not %q", tt.in, twice, once)
			}
		})
	}
}

func TestWrite_Refuses(t *testing.T) {
	wide := make([]Cell, MaxColumns+1)
	for name, s := range map[string]Sheet{
		"no name":                           {},
		"negative freeze":                   {Name: "x", FreezeRows: -1},
		"unknown look":                      {Name: "x", Rows: [][]Cell{{{"a", Look(9)}}}},
		"too wide":                          {Name: "x", Rows: [][]Cell{wide}},
		"a dirty name":                      {Name: "a[b]"},
		"a long name":                       {Name: strings.Repeat("n", MaxSheetName+1)},
		"a name of 32 units":                {Name: strings.Repeat("😀", 16)},
		"an edge space":                     {Name: " Valletta"},
		"an edge apostrophe behind a space": {Name: "'x"},
		"an emoji cell":                     {Name: "x", Rows: [][]Cell{{{strings.Repeat("😀", MaxCellText/2+1), Table}}}},
		"a long cell":                       {Name: "x", Rows: [][]Cell{{{strings.Repeat("ħ", MaxCellText+1), Table}}}},
		"a zero width":                      {Name: "x", Widths: []int{12, 0}},
		"a width past Excel's":              {Name: "x", Widths: []int{MaxColumnWidth + 1}},
		"more widths than columns":          {Name: "x", Widths: make([]int, MaxColumns+1)},
	} {
		if _, err := Write(s); err == nil {
			t.Errorf("%s: written", name)
		}
	}
	if _, err := Write(Sheet{Name: SheetName(strings.Repeat("a", 29)+" 'xyz", "x"), Rows: [][]Cell{{{strings.Repeat("ħ", MaxCellText), Table}}}}); err != nil {
		t.Errorf("CONTROL: a SheetName name and a cell at the limit are refused: %v", err)
	}
	if _, err := Write(Sheet{Name: SheetName("' 'x", "x"), Rows: [][]Cell{{{strings.Repeat("😀", MaxCellText/2), Table}}}}); err != nil {
		t.Errorf("CONTROL: an emoji cell at the limit (two units each) is refused: %v", err)
	}
	if _, err := Write(Sheet{Name: "x", Rows: [][]Cell{make([]Cell, MaxColumns)}}); err != nil {
		t.Errorf("CONTROL: a row exactly as wide as a sheet is refused: %v", err)
	}
	if _, err := Write(Sheet{Name: "x", Widths: []int{1, MaxColumnWidth}}); err != nil {
		t.Errorf("CONTROL: the narrowest and the widest column are refused: %v", err)
	}
}

// TestXLSX_ImportsTheStandardLibraryAlone: CLAUDE.md §1 -- no dependency, not even an internal package.
func TestXLSX_ImportsTheStandardLibraryAlone(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), e.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			seen++
			path, _ := strconv.Unquote(imp.Path.Value)
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s", e.Name(), path)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no import read: the scan is blind")
	}
}
