package shifts

// grid_db_test.go -- the Shifts page's reads (M17-16) against REAL Postgres, as tappa_app: the grid's row set (the
// dated unit on the week's Monday, the employment window, the visitors), the contract split end to end (PA-04,
// PA-05), and the scope of the picker and the log.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// home writes one dated home-unit row (M17-08's table), the owner as its writer and the transaction's actor.
func (w *planWorld) home(person uuid.UUID, u Unit, from workweek.Date) {
	w.t.Helper()
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, created_by)
		                        VALUES ($1, $2, $3, $4, $5, $6)`, w.tenant, person, u.LocationID, u.DepartmentID, pgDay(from), w.owner)
		return err
	}); err != nil {
		w.t.Fatalf("fixture home unit: %v", err)
	}
}

// contract sets the person's weekly contract hours (a protected card field: the owner marks the transaction).
func (w *planWorld) contract(person uuid.UUID, hours string) {
	w.t.Helper()
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE employees SET fixed_hours = $3::numeric WHERE tenant_id = $1 AND id = $2`, w.tenant, person, hours)
		return err
	}); err != nil {
		w.t.Fatalf("fixture contract: %v", err)
	}
}

// gridUnit is the picker's unit for u, read through the service (the names are the database's).
func (w *planWorld) gridUnit(u Unit) GridUnit {
	w.t.Helper()
	units, err := w.svc.Units(context.Background(), w.tenant, permission.ViewAll())
	if err != nil {
		w.t.Fatalf("read the units: %v", err)
	}
	for _, g := range units {
		if g.Is(u) {
			return g
		}
	}
	w.t.Fatalf("no unit %v among %v", u, units)
	return GridUnit{}
}

func (w *planWorld) grid(u Unit, wk workweek.Week, view permission.View, split bool) Grid {
	w.t.Helper()
	g, err := w.svc.Grid(context.Background(), GridQuery{TenantID: w.tenant, Unit: u, Week: wk, View: view, CardView: view, Split: split}, w.gridUnit(u))
	if err != nil {
		w.t.Fatalf("read the grid: %v", err)
	}
	return g
}

func peopleOf(g Grid) map[uuid.UUID]GridPerson {
	out := map[uuid.UUID]GridPerson{}
	for _, p := range g.People {
		out[p.ID] = p
	}
	return out
}

// fakeLabels answers fixed labels.
type fakeLabels struct{ labels []DayLabel }

func (f fakeLabels) DayLabels(context.Context, uuid.UUID, []uuid.UUID, workweek.Range) ([]DayLabel, error) {
	return f.labels, nil
}

// TestGridDB_TheRowsAreTheDatedUnitsAndTheVisitors (HR-REF §2.3, §2.12/2, §2.12/12): unit A's week draws the person
// whose dated unit on Monday is A; not the one who moved to B on that Monday, not the one whose employment ended the
// day before, and a person homed at B with a live row in A as a visitor named by the home unit -- limited for a view
// without B, full for head office's. The profile venue decides nothing: the moved person's employees row still says A.
func TestGridDB_TheRowsAreTheDatedUnitsAndTheVisitors(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := wk.Monday()
	moved, gone, guest := uuid.New(), uuid.New(), uuid.New()
	w.person(moved, w.venueA, "active", "", "")
	w.person(gone, w.venueA, "active", "", mon.AddDays(-1).String())
	w.person(guest, w.venueB, "active", "", "")
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	w.home(moved, w.unitA(), wk.Prev().Monday())
	w.home(moved, w.unitB(), mon)
	w.home(gone, w.unitA(), wk.Prev().Monday())
	w.home(guest, w.unitB(), wk.Prev().Monday())
	if _, err := w.writeFor(guest, w.ownerActor(), w.unitA(), []workweek.Date{mon.AddDays(2)}, slice(t, "10:00", "18:00")); err != nil {
		t.Fatalf("PREMISE: the visitor's row: %v", err)
	}

	g := w.grid(w.unitA(), wk, permission.ViewOf(w.venueA), false)
	got := peopleOf(g)
	if len(got) != 2 {
		t.Fatalf("unit A's week draws %d people, want 2 (the home person and the visitor): %v", len(got), got)
	}
	if p, ok := got[w.employee]; !ok || p.Visitor {
		t.Error("the person homed at A on Monday is not home staff")
	}
	if _, ok := got[moved]; ok {
		t.Error("the person who moved to B on Monday is drawn at A (the profile venue decided)")
	}
	if _, ok := got[gone]; ok {
		t.Error("a person whose employment ended before the week is drawn")
	}
	v, ok := got[guest]
	if !ok || !v.Visitor || v.HomeUnit != "Venue B" || !v.Limited || v.Position != "" || v.CardInView {
		t.Errorf("the visitor for A's view: %+v, want a limited visitor from Venue B", v)
	}
	if v.Planned != 480 || v.Shifts != 1 || v.Days[2].Minutes != 480 || len(v.Days[2].Shifts) != 1 {
		t.Errorf("the visitor's figures: %+v", v)
	}
	if g.Footer.Employees != 2 || g.Footer.Shifts != 1 || g.Footer.PlannedMinutes != 480 || g.DayMinutes[2] != 480 {
		t.Errorf("the footer: %+v, days %v", g.Footer, g.DayMinutes)
	}
	if g.Locked || g.NextLocked {
		t.Error("a week two weeks ahead reads as locked")
	}
	if full := peopleOf(w.grid(w.unitA(), wk, permission.ViewAll(), false))[guest]; full.Limited || !full.CardInView {
		t.Errorf("head office's visitor is limited: %+v", full)
	}
	if b := peopleOf(w.grid(w.unitB(), wk, permission.ViewAll(), false)); len(b) != 2 {
		t.Errorf("unit B's week draws %d people, want the moved person and the visitor's home row", len(b))
	}
}

// TestGridDB_TheSplitIsTheUnitsShare (PA-04, PA-05 end to end; the card's choice of UnitShare.Fixed): a 48 h person
// homed at A with 18 h at A and 33 h at B reads A 1080 / 0 and B 1800 / 180; with one paid leave day (a label from
// the reader, M17-23's interface) A 1080 / 0 and B 1320 / 660. A row always reads Planned = Fixed + Overtime.
func TestGridDB_TheSplitIsTheUnitsShare(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	days := wk.Days()
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	w.contract(w.employee, "48")
	w.mustWrite(w.unitA(), days[0:3], slice(t, "09:00", "15:00"))
	w.mustWrite(w.unitB(), days[3:6], slice(t, "08:00", "19:00"))

	check := func(what string, u Unit, planned, fixed, overtime int64) {
		t.Helper()
		p, ok := peopleOf(w.grid(u, wk, permission.ViewAll(), true))[w.employee]
		if !ok || !p.Contract || p.Planned != planned || p.Fixed != fixed || p.Overtime != overtime {
			t.Errorf("%s: %+v, want planned %d fixed %d overtime %d", what, p, planned, fixed, overtime)
		}
		if p.Fixed+p.Overtime != p.Planned {
			t.Errorf("%s: Fixed %d + Overtime %d is not Planned %d", what, p.Fixed, p.Overtime, p.Planned)
		}
	}
	check("PA-04 at A", w.unitA(), 1080, 1080, 0)
	check("PA-04 at B", w.unitB(), 1980, 1800, 180)

	labels := fakeLabels{labels: []DayLabel{{EmployeeID: w.employee, Day: days[6], Kind: LabelAnnual, Class: shiftplan.PaidLeave, Annual: true}}}
	svc, err := New(w.data, WithLabels(labels))
	if err != nil {
		t.Fatal(err)
	}
	w.svc = svc
	check("PA-05 at A", w.unitA(), 1080, 1080, 0)
	check("PA-05 at B", w.unitB(), 1980, 1320, 660)
	if p := peopleOf(w.grid(w.unitA(), wk, permission.ViewAll(), true))[w.employee]; p.Days[6].Label != LabelAnnual {
		t.Errorf("the labelled Sunday: %+v", p.Days[6])
	}
	if p := peopleOf(w.grid(w.unitA(), wk, permission.ViewAll(), false))[w.employee]; p.Fixed != 0 || p.Overtime != 0 {
		t.Errorf("without the split the row carries Fixed/Overtime: %+v", p)
	}
}

// TestGridDB_ThePickerAndTheLogAreTheView: a branch view's units are its venue's own unit and its departments, never
// another venue's; its log holds the entries of its venue alone, and the writers it offers are those entries'.
func TestGridDB_ThePickerAndTheLogAreTheView(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	units, err := w.svc.Units(context.Background(), w.tenant, permission.ViewOf(w.venueA))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range units {
		if u.LocationID != w.venueA {
			t.Errorf("the branch picker offers %s", u.Name())
		}
		names = append(names, u.Name())
	}
	if !slices.Equal(names, []string{"Venue A", "Venue A · Kitchen A"}) {
		t.Errorf("the branch picker is %v", names)
	}
	if none, err := w.svc.Units(context.Background(), w.tenant, permission.View{}); err != nil || len(none) != 0 {
		t.Errorf("the empty view offers %v (%v)", none, err)
	}

	days := wk.Days()
	w.mustWrite(w.unitA(), days[0:1], slice(t, "09:00", "17:00"))
	w.mustWrite(w.unitB(), days[1:2], slice(t, "09:00", "17:00"))
	from, until := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	entries, writers, err := w.svc.Log(context.Background(), w.tenant, LogFilter{View: permission.ViewOf(w.venueA), From: from, Until: until})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Unit != "Venue A" || entries[0].Kind != LogReplaceDays || entries[0].Created != 1 {
		t.Fatalf("the branch log: %+v", entries)
	}
	if len(entries[0].Children) != 1 || entries[0].Children[0].Kind != "created" || entries[0].Children[0].Day != wk.Monday() {
		t.Errorf("the entry's children: %+v", entries[0].Children)
	}
	if len(writers) != 1 || writers[0].ID != w.owner {
		t.Errorf("the writers: %+v", writers)
	}
	all, _, err := w.svc.Log(context.Background(), w.tenant, LogFilter{View: permission.ViewAll(), From: from, Until: until, Kind: LogReplaceDays})
	if err != nil || len(all) != 2 || !all[0].At.After(all[1].At) && !all[0].At.Equal(all[1].At) {
		t.Errorf("head office's log: %d entries (%v), want both, newest first", len(all), err)
	}
	if empty, _, err := w.svc.Log(context.Background(), w.tenant, LogFilter{View: permission.View{}, From: from, Until: until}); err != nil || len(empty) != 0 {
		t.Errorf("the empty view's log: %d (%v)", len(empty), err)
	}
	if _, _, err := w.svc.Log(context.Background(), w.tenant, LogFilter{View: permission.ViewAll(), From: until, Until: from}); err == nil {
		t.Error("a reversed range was read")
	}
}
