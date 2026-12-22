package parity

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// The cases are written in Malta wall-clock time (PAGES §D's convention): UTC+2 in summer, UTC+1 in winter.
var malta = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		panic("test zone: " + err.Error())
	}
	return loc
}()

// The test's areas. Their byte order is C < A < B, on purpose: a day's Areas sorted by letter would not pass.
var (
	areaA = [16]byte{0: 0x50, 15: 0x0a}
	areaB = [16]byte{0: 0x90, 15: 0x0b}
	areaC = [16]byte{0: 0x10, 15: 0x0c}
)

// letter names an area in a case's expected strings; "_" is no area (the document's "null").
func letter(a [16]byte) string {
	switch a {
	case areaA:
		return "A"
	case areaB:
		return "B"
	case areaC:
		return "C"
	case noArea:
		return "_"
	}
	return "?"
}

// caseDay is the calendar day a case's bare "HH:MM" is on.
const caseDay = "2026-06-10"

// day reads a test row's date; a malformed literal is a broken test, not a case.
func day(s string) workweek.Date {
	d, err := workweek.ParseDate(s)
	if err != nil {
		panic("test date " + s + ": " + err.Error())
	}
	return d
}

// at reads a test row's Malta wall clock: "HH:MM", "HH:MM:SS" (on caseDay) or with a "YYYY-MM-DD " prefix.
func at(s string) time.Time {
	if len(s) <= len("15:04:05") {
		s = caseDay + " " + s
	}
	layout := "2006-01-02 15:04"
	if strings.Count(s, ":") == 2 {
		layout = "2006-01-02 15:04:05"
	}
	t, err := time.ParseInLocation(layout, s, malta)
	if err != nil {
		panic("test time " + s + ": " + err.Error())
	}
	return t
}

// id is the n-th punch's id. Ids grow with n, so "P1" sorts before "P2" on the same instant unless a case
// says otherwise.
func id(n int) [16]byte { return [16]byte{14: byte(n >> 8), 15: byte(n)} }

// name is the case's name of a punch id: "P<n>".
func name(i [16]byte) string { return fmt.Sprintf("P%d", int(i[14])<<8|int(i[15])) }

// opt sets a field of a test punch.
type opt func(*Punch)

var (
	in       opt = func(p *Punch) { p.Direction = In }
	out      opt = func(p *Punch) { p.Direction = Out }
	auto     opt = func(p *Punch) { p.Source = Auto }
	employee opt = func(p *Punch) { p.Source = Employee }
	pending  opt = func(p *Punch) { p.Class = Pending }
	listed   opt = func(p *Punch) { p.Class = Listed }
	inA      opt = area(areaA)
	inB      opt = area(areaB)
	inC      opt = area(areaC)
)

// area is a punch at area a.
func area(a [16]byte) opt { return func(p *Punch) { p.Area = a } }

// dir is a punch whose transactions.type reads s (through the closed parse).
func dir(s string) opt { return func(p *Punch) { p.Direction = ParseDirection(s) } }

// pn is punch Pn at the wall clock ts: Counted, no area, no direction, unless an opt says otherwise.
func pn(n int, ts string, opts ...opt) Punch {
	p := Punch{ID: id(n), At: at(ts), Class: Counted}
	for _, o := range opts {
		o(&p)
	}
	return p
}

// hm is an end's case form: Malta "HH:MM" and the area's letter.
func hm(e End) string { return e.At.In(malta).Format("15:04") + letter(e.Area) }

// show writes pairs in the case form: "08:00A-12:00A 240", "08:00A-08:00A 0 exp", "13:00A-open 0".
func show(pairs []Pair) []string {
	var out []string
	for _, p := range pairs {
		switch {
		case p.Open:
			out = append(out, fmt.Sprintf("%s-open %d", hm(p.In), p.Minutes))
		case p.Expansion:
			out = append(out, fmt.Sprintf("%s-%s %d exp", hm(p.In), hm(p.Out), p.Minutes))
		default:
			out = append(out, fmt.Sprintf("%s-%s %d", hm(p.In), hm(p.Out), p.Minutes))
		}
	}
	return out
}

// showWarnings writes warnings in the case form: "P1 parity_mismatch role:in dir:out src:auto".
func showWarnings(ws []Warning) []string {
	var out []string
	for _, w := range ws {
		out = append(out, fmt.Sprintf("%s %s role:%s dir:%s src:%s", name(w.PunchID), w.Kind, w.Role, w.Direction, w.Source))
	}
	return out
}

// constant is a cutoff that every day resolves to h.
func constant(h time.Duration) workweek.CutoffOf {
	return func(workweek.Date) (time.Duration, bool) { return h, true }
}

// oneDay is caseDay's input with the 05:00 cutoff: the WH and RW cases' "all punches below are in one work
// day" (every punch from 05:00 to 04:59 the next morning is).
func oneDay(punches ...Punch) Input {
	return Input{
		Punches: punches,
		Range:   workweek.Range{From: day(caseDay), Through: day(caseDay)},
		Zone:    malta,
		Cutoff:  constant(5 * time.Hour),
	}
}

// compute runs the engine and fails the test on an error.
func compute(t *testing.T, in Input) Result {
	t.Helper()
	res, err := Compute(in)
	if err != nil {
		t.Fatalf("Compute: %v", err)
	}
	return res
}

// only is the result's one day; a case that expects one day and gets another count is a failure.
func only(t *testing.T, res Result) Day {
	t.Helper()
	if len(res.Days) != 1 {
		t.Fatalf("got %d days (%v), want 1", len(res.Days), dates(res))
	}
	return res.Days[0]
}

// dates are the result's business days.
func dates(res Result) []string {
	var ds []string
	for _, d := range res.Days {
		ds = append(ds, d.Date.String())
	}
	return ds
}

// sorted is a copy of punches in the engine's order.
func sorted(punches []Punch) []Punch {
	s := slices.Clone(punches)
	slices.SortStableFunc(s, before)
	return s
}
