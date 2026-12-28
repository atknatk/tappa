package pdf

import (
	"strings"
	"unicode/utf8"
)

// The table layout of the server's PDFs (moved out of the Shifts export, M17-36 choice 1): rows of cells, each cell a
// list of lines, wrapped to their columns, paginated under a repeated header and ruled. It knows no palette and no
// page furniture: the caller's TableStyle names the measures and the two colours, and the caller draws the title.

// Line is one line of a cell.
type Line struct {
	Text  string
	Style TextStyle
}

// Row is one table row: a cell per column, each a list of lines; Fill paints the row; Height is set by Fit.
type Row struct {
	Cells  [][]Line
	Fill   bool
	Height Length
}

// TableStyle is a table's measures and colours: the cell padding, the line step and the baseline inside it, the rule's
// width, the fill of a filled row and the rules' colour.
type TableStyle struct {
	PadX, PadY, LineStep, Baseline, Rule Length
	Fill, RuleColor                      Color
}

// Fit wraps every cell's lines to its column and sets the row's height from its tallest cell.
func (ts TableStyle) Fit(row Row, widths []Length) Row {
	lines := 1
	for i, cell := range row.Cells {
		var fitted []Line
		for _, t := range cell {
			for _, l := range Wrap(t.Text, t.Style, widths[i]-2*ts.PadX) {
				fitted = append(fitted, Line{l, t.Style})
			}
		}
		row.Cells[i] = fitted
		lines = max(lines, len(fitted))
	}
	row.Height = 2*ts.PadY + Length(lines)*ts.LineStep
	return row
}

// DrawRow draws a row whose top is top (measured from the page's top edge), its fill and its lower rule.
func (ts TableStyle) DrawRow(p *Page, x0, top Length, row Row, widths []Length) {
	h := p.Size().H
	if row.Fill {
		p.Rect(x0, h-top-row.Height, Sum(widths), row.Height, ts.Fill)
	}
	x := x0
	for i, cell := range row.Cells {
		for k, t := range cell {
			p.Text(x+ts.PadX, h-(top+ts.PadY+Length(k)*ts.LineStep+ts.Baseline), t.Text, t.Style)
		}
		x += widths[i]
	}
	p.Line(x0, h-top-row.Height, x0+Sum(widths), h-top-row.Height, ts.Rule, ts.RuleColor)
}

// DrawGrid draws the table's top rule and its column lines, from top to bottom (both measured from the page's top
// edge).
func (ts TableStyle) DrawGrid(p *Page, x0, top, bottom Length, widths []Length) {
	h := p.Size().H
	right := x0 + Sum(widths)
	p.Line(x0, h-top, right, h-top, ts.Rule, ts.RuleColor)
	x := x0
	for _, w := range append([]Length{0}, widths...) {
		x += w
		p.Line(x, h-top, x, h-bottom, ts.Rule, ts.RuleColor)
	}
}

// Paginate splits body into pages: the first row of a page starts at start (below the header the caller repeats), and
// a row that would cross bottom starts the next page. A page holds at least one row, so a row taller than a page is
// drawn rather than lost. An empty body is one empty page.
func Paginate(body []Row, start, bottom Length) [][]Row {
	var chunks [][]Row
	var cur []Row
	y := start
	for _, row := range body {
		if len(cur) > 0 && y+row.Height > bottom {
			chunks = append(chunks, cur)
			cur, y = nil, start
		}
		cur = append(cur, row)
		y += row.Height
	}
	return append(chunks, cur)
}

// Wrap breaks s into lines no wider than w, at spaces; a word wider than w alone is broken between characters.
func Wrap(s string, st TextStyle, w Length) []string {
	fits := func(t string) bool { return st.Font.Width(t, st.Size) <= w }
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && fits(line+" "+word) {
			line += " " + word
			continue
		}
		if line != "" {
			out = append(out, line)
			line = ""
		}
		for !fits(word) {
			cut := 0
			for i := range word {
				if i > 0 && !fits(word[:i]) {
					break
				}
				cut = i
			}
			if cut == 0 {
				_, cut = utf8.DecodeRuneInString(word)
			}
			out = append(out, word[:cut])
			word = word[cut:]
		}
		line = word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// Sum is the lengths' sum.
func Sum(ls []Length) Length {
	var s Length
	for _, l := range ls {
		s += l
	}
	return s
}
