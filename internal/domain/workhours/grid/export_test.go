package grid

import (
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

func exportDay(d int) workweek.Date { return workweek.Date{Year: 2026, Month: 11, Day: d} }

// exportRow is a grid row of week w with minutes on the given days (a day of 0 minutes in punched is punched).
func exportRow(id uuid.UUID, name string, w workweek.Week, minutes map[int]int64, punched ...int) workhours.Row {
	r := workhours.Row{EmployeeID: id, Name: name}
	for i := range 7 {
		r.Cells[i].Date = w.Monday().AddDays(i)
	}
	for d, m := range minutes {
		i := dayIndex(w, exportDay(d))
		r.Cells[i].Minutes, r.Cells[i].Punched, r.Cells[i].Raw = m, true, 2
		r.Total += m
	}
	for _, d := range punched {
		i := dayIndex(w, exportDay(d))
		r.Cells[i].Punched, r.Cells[i].Raw = true, 1
	}
	return r
}

// TestExportFold_TheRangesRows (choices 3, 5): over two weeks cut by the range (Wed 4 – Tue 10 Nov), one row per person,
// alphabetical; only the range's days; a locked week's person the snapshot does not hold is After for that week and in
// no table total, while their open week stays in the table; pending counts only in an open week; a visitor with no
// figure in the range is no row, a home person with none is named; the weeks, their locks and the unplaced punches.
func TestExportFold_TheRangesRows(t *testing.T) {
	w1, w2 := workweek.WeekOf(exportDay(2)), workweek.WeekOf(exportDay(9))
	ann, bob, cal, dee, eve := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	g1 := workhours.Grid{Week: w1, Lock: workhours.Lock{Locked: true, Late: 1}, Unbucketed: 1}
	g1.Rows = []workhours.Row{
		exportRow(bob, "bob", w1, map[int]int64{3: 999, 4: 240}), // Tue 3 is outside the range
		exportRow(ann, "Ann", w1, map[int]int64{5: 60}),
		func() workhours.Row {
			r := exportRow(cal, "Cal", w1, map[int]int64{6: 30})
			r.NotInSnapshot = true
			return r
		}(),
	}
	g1.Rows[1].Cells[3].Pending = 1 // a pending record in a LOCKED week: not the open week's note
	visitor := exportRow(dee, "Dee", w2, nil)
	visitor.Visitor = true
	g2 := workhours.Grid{Week: w2, Unbucketed: 2}
	g2.Rows = []workhours.Row{
		exportRow(cal, "Cal", w2, map[int]int64{10: 120}),
		exportRow(eve, "Eve", w2, nil),
		visitor,
		exportRow(ann, "Ann", w2, map[int]int64{11: 999}), // Wed 11 is outside the range
	}
	q := workhours.ExportQuery{Unit: tenant.Unit{LocationID: uuid.New()}, Range: workweek.Range{From: exportDay(4), Through: exportDay(10)}}
	e := fold(q, []workhours.Grid{g1, g2})

	var names []string
	for _, r := range e.Rows {
		names = append(names, r.Name)
	}
	if got := len(names); got != 4 || names[0] != "Ann" || names[1] != "bob" || names[2] != "Cal" || names[3] != "Eve" {
		t.Fatalf("the table is %v, want Ann, bob, Cal, Eve (alphabetical, the visitor with nothing in range dropped)", names)
	}
	byName := map[string]workhours.ExportRow{}
	for _, r := range e.Rows {
		byName[r.Name] = r
	}
	if r := byName["bob"]; r.Total != 240 || len(r.Days) != 1 {
		t.Errorf("bob: %d minutes over %d days, want 240 over 1 (Tue 3 is outside)", r.Total, len(r.Days))
	}
	if r := byName["Ann"]; r.Total != 60 {
		t.Errorf("Ann: %d, want 60 (Wed 11 is outside)", r.Total)
	}
	if r := byName["Cal"]; r.Total != 120 || r.Days[exportDay(6)] != (workhours.ExportDay{}) {
		t.Errorf("Cal in the table: %d, days %v -- want the open week's 120 alone", r.Total, r.Days)
	}
	if r := byName["Eve"]; r.Total != 0 || len(r.Days) != 0 {
		t.Errorf("Eve: %+v, want a named row with no figure", r)
	}
	if len(e.After) != 1 || e.After[0].Name != "Cal" || e.After[0].Total != 30 {
		t.Errorf("After is %+v, want Cal's locked-week 30 minutes", e.After)
	}
	if e.Pending {
		t.Error("a pending record of a locked week raised the open week's note")
	}
	if len(e.Weeks) != 2 || !e.Weeks[0].Locked || e.Weeks[0].Late != 1 || e.Weeks[1].Locked {
		t.Errorf("weeks %+v", e.Weeks)
	}
	if e.Unbucketed != 3 {
		t.Errorf("unbucketed %d, want 3", e.Unbucketed)
	}
	g2.Rows[0].Cells[0].Pending = 1
	if !fold(q, []workhours.Grid{g1, g2}).Pending {
		t.Error("CONTROL: a pending record of an open week in the range does not raise the note")
	}
}

// TestExportFold_AWeekFilesColumns (M17-39 T15 (a)): one Monday-to-Sunday week's grid that read the columns gives each
// row -- a named home row with no figure included -- its Fixed and Overtime, the person after the lock their live
// pair, and the table the grid's sums. A TooMany read carries its state and no figure; any other range carries none.
func TestExportFold_AWeekFilesColumns(t *testing.T) {
	w := workweek.WeekOf(exportDay(2))
	ann, eve, cal := uuid.New(), uuid.New(), uuid.New()
	m := func(v int64) *int64 { return &v }
	g := workhours.Grid{Week: w, Overtime: workhours.OvertimeRead, FixedTotal: m(4800), OvertimeTotal: m(-1800)}
	a := exportRow(ann, "Ann", w, map[int]int64{3: 600})
	a.Fixed, a.Overtime = m(2400), m(600-2400)
	e := exportRow(eve, "Eve", w, nil)
	e.Fixed, e.Overtime = m(2400), m(-2400)
	c := exportRow(cal, "Cal", w, map[int]int64{4: 60})
	c.NotInSnapshot, c.Fixed, c.Overtime = true, m(2400), m(60-2400)
	g.Rows = []workhours.Row{a, e, c}
	q := workhours.ExportQuery{Unit: tenant.Unit{LocationID: uuid.New()}, Range: w.Range()}

	out := fold(q, []workhours.Grid{g})
	if out.Overtime != workhours.OvertimeRead || *out.FixedTotal != 4800 || *out.OvertimeTotal != -1800 {
		t.Errorf("the file's columns %v, sums %v / %v", out.Overtime, out.FixedTotal, out.OvertimeTotal)
	}
	if len(out.Rows) != 2 || *out.Rows[0].Fixed != 2400 || *out.Rows[0].Overtime != -1800 || *out.Rows[1].Overtime != -2400 {
		t.Errorf("the table's columns: %+v", out.Rows)
	}
	if len(out.After) != 1 || *out.After[0].Overtime != 60-2400 {
		t.Errorf("after the lock: %+v, want Cal's live pair", out.After)
	}

	tooMany := g
	tooMany.Overtime, tooMany.FixedTotal, tooMany.OvertimeTotal = workhours.OvertimeTooMany, nil, nil
	// The rows keep their pairs: a TooMany read must not copy a figure the grid did not draw.
	if got := fold(q, []workhours.Grid{tooMany}); got.Overtime != workhours.OvertimeTooMany || got.Rows[0].Fixed != nil {
		t.Errorf("a TooMany week: %v, %v", got.Overtime, got.Rows[0].Fixed)
	}
	short := q
	short.Range = workweek.Range{From: w.Monday(), Through: w.Monday().AddDays(1)}
	if got := fold(short, []workhours.Grid{g}); got.Overtime != workhours.OvertimeNotRead || got.FixedTotal != nil || got.Rows[0].Fixed != nil {
		t.Errorf("a two-day range carries the columns (%v)", got.Overtime)
	}
}

// TestOneWeek: Monday to Sunday, and nothing else, is a Week-mode range.
func TestOneWeek(t *testing.T) {
	w := workweek.WeekOf(exportDay(4))
	for _, c := range []struct {
		r    workweek.Range
		want bool
	}{
		{w.Range(), true},
		{workweek.Range{From: w.Monday(), Through: w.Sunday().AddDays(-1)}, false},
		{workweek.Range{From: w.Monday().AddDays(1), Through: w.Sunday().AddDays(1)}, false},
		{workweek.Range{From: w.Monday(), Through: w.Sunday().AddDays(7)}, false},
		{workweek.Range{}, false},
	} {
		if got := workhours.OneWeek(c.r); got != c.want {
			t.Errorf("OneWeek(%v) = %v, want %v", c.r, got, c.want)
		}
	}
}
