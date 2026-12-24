package handler

import (
	"encoding/xml"
	"strconv"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/xlsx"
)

// whColumnsWithoutWidth is every column a cell of the sheet part uses that no <col> gives a custom width, by its
// letters, in the order first met (none when each has one).
func whColumnsWithoutWidth(t *testing.T, sheet string) []string {
	t.Helper()
	var ws struct {
		Cols []struct {
			Min    int    `xml:"min,attr"`
			Max    int    `xml:"max,attr"`
			Width  string `xml:"width,attr"`
			Custom string `xml:"customWidth,attr"`
		} `xml:"cols>col"`
		Rows []struct {
			Cells []struct {
				Ref string `xml:"r,attr"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal([]byte(sheet), &ws); err != nil {
		t.Fatalf("the sheet does not read back: %v", err)
	}
	sized := map[int]bool{}
	for _, c := range ws.Cols {
		if w, err := strconv.Atoi(c.Width); err != nil || w < 1 || c.Custom != "1" {
			continue
		}
		for i := c.Min; i <= c.Max; i++ {
			sized[i] = true
		}
	}
	var missing []string
	seen := map[string]bool{}
	for _, r := range ws.Rows {
		for _, c := range r.Cells {
			letters := strings.TrimRight(c.Ref, "0123456789")
			n := 0
			for _, l := range letters {
				n = n*26 + int(l-'A'+1)
			}
			if !sized[n] && !seen[letters] {
				seen[letters] = true
				missing = append(missing, letters)
			}
		}
	}
	return missing
}

// TestWorkHoursFiles_EveryUsedColumnHasAWidth (M17-36 Kabul 2, found by the B5 render check: with the default width
// every centred header and name of the unit file was clipped on both sides in Quick Look): the unit file -- with and
// without Fixed Hours and Overtime -- and the person file write <cols>, and every column a cell uses has a custom
// width. CONTROL: the same sheet with its widths taken away fails the check, so the check reads the part rather than
// passing on any file.
func TestWorkHoursFiles_EveryUsedColumnHasAWidth(t *testing.T) {
	unit := whExportFixture()
	unit.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(8)}
	split := whExportFixture()
	split.Range = unit.Range
	split.Overtime, split.FixedTotal, split.OvertimeTotal = workhours.OvertimeRead, whMinutes(4800), whMinutes(-3840)
	split.Rows[0].NotComputed = true
	person := whPersonDays()
	person.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(15)}
	for name, s := range map[string]xlsx.Sheet{
		"the unit file":                         workHoursSheet(unit, "Valletta"),
		"the unit file with Fixed and Overtime": workHoursSheet(split, "Valletta"),
		"the person file":                       personSheet("Hana Home", person),
	} {
		doc, err := xlsx.Write(s)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sheet := whSheetXML(t, doc)
		if !strings.Contains(sheet, "<cols>") {
			t.Errorf("%s writes no <cols>", name)
		}
		if missing := whColumnsWithoutWidth(t, sheet); len(missing) != 0 {
			t.Errorf("%s: the columns %v have no width", name, missing)
		}
		s.Widths = nil
		if doc, err = xlsx.Write(s); err != nil {
			t.Fatal(err)
		}
		if missing := whColumnsWithoutWidth(t, whSheetXML(t, doc)); len(missing) == 0 {
			t.Errorf("CONTROL: %s without its widths passes the check", name)
		}
	}
	if len(personWidths) != len(personHeader) {
		t.Errorf("%d person widths for %d columns", len(personWidths), len(personHeader))
	}
}
