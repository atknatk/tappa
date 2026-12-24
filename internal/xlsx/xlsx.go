// Package xlsx writes a one-sheet spreadsheet (Office Open XML, SpreadsheetML) with the standard library alone
// (archive/zip + encoding/xml; CLAUDE.md §1, M17-36 choice 2). It knows rows of cells and three looks -- plain, a
// table cell (thin border, centred) and a header cell (the same, bold) -- and frozen panes. It reads no database and
// computes no figure: the caller hands it the text.
//
// Every string is an inline string (t="inlineStr") and no cell carries a formula, so a value that starts with "=",
// "+", "-" or "@" is text, never evaluated -- the spreadsheet counterpart of the CSV injection (ADR 0046) is closed
// by the format rather than by escaping. Every text goes through one escape (encoding/xml's EscapeText, which also
// turns a character XML 1.0 forbids into U+FFFD), so no value can break a part. The parts are written in a fixed order
// with a fixed timestamp: the same sheet is the same bytes.
package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Look is a cell's format.
type Look uint8

const (
	// Plain is no border and the default alignment (a note line under a table).
	Plain Look = iota
	// Table is a table cell: a thin border on every side, centred.
	Table
	// Header is a table cell in bold.
	Header
)

// Cell is one cell: its text (empty is an empty cell, still drawn in its look) and its look.
type Cell struct {
	Text string
	Look Look
}

// Sheet is the workbook's one sheet. Name is used as given: clean it with SheetName first. FreezeRows and FreezeCols
// keep that many top rows and left columns in view (0 freezes nothing). Widths are the columns' widths, column A
// first, in characters of the default font (whole characters: no float); a column past the list keeps the
// application's default width, which clips a centred text longer than about eight characters on both sides (M17-36
// Kabul 2, found by the B5 render check).
type Sheet struct {
	Name                   string
	Rows                   [][]Cell
	FreezeRows, FreezeCols int
	Widths                 []int
}

// MaxColumnWidth is the widest column Excel draws, in characters.
const MaxColumnWidth = 255

// zipTime is every part's timestamp: fixed, so the bytes do not depend on when the file was written.
var zipTime = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

// MaxSheetName is Excel's sheet-name limit, in UTF-16 code units (an emoji is two), as Excel counts it.
const MaxSheetName = 31

// SheetName is name made a valid sheet name: the characters Excel forbids ([ ] : * ? / \) and every control
// character are dropped, an apostrophe may not start or end it, spaces at the ends are trimmed, and it is cut to
// MaxSheetName UTF-16 units. An empty result is fallback. It is idempotent -- SheetName(SheetName(x)) is SheetName(x)
// (Write's check depends on it): the ends are trimmed until nothing more comes off, and again after the cut, which can
// leave a space or an apostrophe at the new end.
func SheetName(name, fallback string) string {
	var b strings.Builder
	for _, r := range name {
		if strings.ContainsRune(`[]:*?/\`, r) || unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		b.WriteRune(r)
	}
	s := trimEnds(b.String())
	if utf16Len(s) > MaxSheetName {
		// The cut is at a whole character: a pair of units is never split.
		n, end := 0, 0
		for i, r := range s {
			if n+utf16.RuneLen(r) > MaxSheetName {
				break
			}
			n += utf16.RuneLen(r)
			end = i + utf8.RuneLen(r)
		}
		s = trimEnds(s[:end])
	}
	if s == "" {
		return fallback
	}
	return s
}

// trimEnds takes spaces and apostrophes off both ends until neither end has one: "' 'x" is "x", not "'x".
func trimEnds(s string) string {
	for {
		t := strings.TrimSpace(strings.Trim(s, "'"))
		if t == s {
			return s
		}
		s = t
	}
}

// Slug is s as a file-name part: lower-case ASCII letters and digits, every other run of characters one hyphen, no
// hyphen at the ends. An empty result is fallback. A name outside ASCII becomes hyphens: the file name carries no
// person's or unit's name in a form a header could be broken by (the Content-Disposition carries only this).
func Slug(s, fallback string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "" {
		return fallback
	}
	return out
}

// Column is the column's letters for a 1-based index: 1 A, 26 Z, 27 AA.
func Column(n int) string {
	var out []byte
	for n > 0 {
		n--
		out = append([]byte{byte('A' + n%26)}, out...)
		n /= 26
	}
	return string(out)
}

// MaxCellText is the longest text a cell holds (Excel's 32,767), in UTF-16 code units: Excel counts a character
// outside the Basic Multilingual Plane (an emoji) as two.
const MaxCellText = 32767

// utf16Len is s's length in UTF-16 code units (an invalid byte counts as U+FFFD, one unit).
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// MaxColumns is the widest sheet written (Excel's XFD); a wider one is refused.
const MaxColumns = 16384

// Write is the sheet as an .xlsx file.
func Write(s Sheet) ([]byte, error) {
	if s.Name == "" {
		return nil, errors.New("xlsx: the sheet has no name")
	}
	// The name is used as given, so it must already be one SheetName leaves alone: Excel refuses to open a workbook whose
	// sheet name holds []:*?/\ or runs past 31 characters (security LOW, M17-36 review).
	if SheetName(s.Name, "") != s.Name {
		return nil, errors.New("xlsx: the sheet name is not a clean sheet name (use SheetName)")
	}
	if s.FreezeRows < 0 || s.FreezeCols < 0 {
		return nil, errors.New("xlsx: a negative freeze")
	}
	if len(s.Widths) > MaxColumns {
		return nil, fmt.Errorf("xlsx: %d column widths for a sheet of %d columns", len(s.Widths), MaxColumns)
	}
	for i, w := range s.Widths {
		if w < 1 || w > MaxColumnWidth {
			return nil, fmt.Errorf("xlsx: column %s is %d characters wide, want 1 to %d", Column(i+1), w, MaxColumnWidth)
		}
	}
	for _, row := range s.Rows {
		if len(row) > MaxColumns {
			return nil, fmt.Errorf("xlsx: a row of %d cells is wider than a sheet", len(row))
		}
		for _, c := range row {
			if c.Look > Header {
				return nil, fmt.Errorf("xlsx: unknown look %d", c.Look)
			}
			// Excel's limit is 32,767 characters a cell; past it the file opens with the text cut or not at all.
			if n := utf16Len(c.Text); n > MaxCellText {
				return nil, fmt.Errorf("xlsx: a cell of %d UTF-16 units is longer than a cell holds", n)
			}
		}
	}
	sheet, err := sheetXML(s)
	if err != nil {
		return nil, err
	}
	workbook, err := workbookXML(s.Name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, p := range []struct {
		name string
		body []byte
	}{
		{"[Content_Types].xml", []byte(contentTypes)},
		{"_rels/.rels", []byte(rootRels)},
		{"xl/workbook.xml", workbook},
		{"xl/_rels/workbook.xml.rels", []byte(workbookRels)},
		{"xl/styles.xml", []byte(styles)},
		{"xl/worksheets/sheet1.xml", sheet},
	} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: p.name, Method: zip.Deflate, Modified: zipTime})
		if err != nil {
			return nil, fmt.Errorf("xlsx: %w", err)
		}
		if _, err := w.Write(p.body); err != nil {
			return nil, fmt.Errorf("xlsx: %w", err)
		}
	}
	if err := z.Close(); err != nil {
		return nil, fmt.Errorf("xlsx: %w", err)
	}
	return buf.Bytes(), nil
}

// escape writes s through the one escape every text takes.
func escape(w io.Writer, s string) error {
	return xml.EscapeText(w, []byte(s))
}

func workbookXML(name string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="`)
	if err := escape(&b, name); err != nil {
		return nil, fmt.Errorf("xlsx: %w", err)
	}
	b.WriteString(`" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	return b.Bytes(), nil
}

func sheetXML(s Sheet) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if s.FreezeRows > 0 || s.FreezeCols > 0 {
		b.WriteString(`<sheetViews><sheetView workbookViewId="0"><pane`)
		if s.FreezeCols > 0 {
			b.WriteString(` xSplit="` + strconv.Itoa(s.FreezeCols) + `"`)
		}
		if s.FreezeRows > 0 {
			b.WriteString(` ySplit="` + strconv.Itoa(s.FreezeRows) + `"`)
		}
		pane := "bottomRight"
		switch {
		case s.FreezeCols == 0:
			pane = "bottomLeft"
		case s.FreezeRows == 0:
			pane = "topRight"
		}
		b.WriteString(` topLeftCell="` + Column(s.FreezeCols+1) + strconv.Itoa(s.FreezeRows+1) + `" activePane="` + pane + `" state="frozen"/></sheetView></sheetViews>`)
	}
	// <cols> comes after <sheetViews> and before <sheetData> (the schema's order). One <col> a column, in order: the
	// same widths are the same bytes.
	if len(s.Widths) > 0 {
		b.WriteString(`<cols>`)
		for i, w := range s.Widths {
			n := strconv.Itoa(i + 1)
			b.WriteString(`<col min="` + n + `" max="` + n + `" width="` + strconv.Itoa(w) + `" customWidth="1"/>`)
		}
		b.WriteString(`</cols>`)
	}
	b.WriteString(`<sheetData>`)
	for i, row := range s.Rows {
		r := strconv.Itoa(i + 1)
		b.WriteString(`<row r="` + r + `">`)
		for j, c := range row {
			ref := Column(j+1) + r
			style := ""
			if c.Look != Plain {
				style = ` s="` + strconv.Itoa(int(c.Look)) + `"`
			}
			if c.Text == "" {
				b.WriteString(`<c r="` + ref + `"` + style + `/>`)
				continue
			}
			b.WriteString(`<c r="` + ref + `"` + style + ` t="inlineStr"><is><t xml:space="preserve">`)
			if err := escape(&b, c.Text); err != nil {
				return nil, fmt.Errorf("xlsx: %w", err)
			}
			b.WriteString(`</t></is></c>`)
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData></worksheet>`)
	return b.Bytes(), nil
}

const contentTypes = xml.Header + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
	`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
	`<Default Extension="xml" ContentType="application/xml"/>` +
	`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
	`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
	`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
	`</Types>`

const rootRels = xml.Header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
	`</Relationships>`

const workbookRels = xml.Header + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
	`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
	`</Relationships>`

// styles are the three looks, in Look's order: cellXfs 0 Plain, 1 Table, 2 Header. The two fills are the ones the
// format requires first (none, gray125).
const styles = xml.Header + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
	`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
	`<borders count="2"><border><left/><right/><top/><bottom/><diagonal/></border>` +
	`<border><left style="thin"/><right style="thin"/><top style="thin"/><bottom style="thin"/><diagonal/></border></borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="3">` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
	`<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` +
	`<xf numFmtId="0" fontId="1" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1" applyAlignment="1"><alignment horizontal="center" vertical="center"/></xf>` +
	`</cellXfs>` +
	`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
	`</styleSheet>`
