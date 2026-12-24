package shifts

// grid_db_test.go -- the Shifts page's reads (M17-16) against REAL Postgres, as tappa_app: the grid's row set (the
// dated unit on the week's Monday, the employment window, the visitors), what a limited visitor's row carries, the
// lock, the contract split end to end (PA-04, PA-05), and the scope and the filters of the picker and the log.

import (
	"context"
	"errors"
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

func idsOf(g Grid) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(g.People))
	for _, p := range g.People {
		out = append(out, p.ID)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return out
}

func sortedIDs(ids ...uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

// fakeLabels answers fixed labels whoever is asked, and records whom it was asked for.
type fakeLabels struct {
	labels []DayLabel
	asked  []uuid.UUID
}

func (f *fakeLabels) DayLabels(_ context.Context, _ pgx.Tx, _ uuid.UUID, _ permission.View, people []uuid.UUID, _ workweek.Range) ([]DayLabel, error) {
	f.asked = append(f.asked, people...)
	return f.labels, nil
}

// TestGridDB_TheRowsAreTheDatedUnitsAndTheVisitors (HR-REF §2.3, §2.12/2, §2.12/12): unit A's week draws the person
// whose dated unit on Monday is A; not the one who moved to B on that Monday -- who IS drawn at A the week before --,
// not the one whose employment ended the day before -- who IS drawn in that last week --, and a person homed at B
// with a live row in A as a visitor named by the home unit, limited for a view without B, full for head office's.
// The profile venue decides nothing: the moved person's employees row still says A.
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
	if got, want := idsOf(g), sortedIDs(w.employee, guest); !slices.Equal(got, want) {
		t.Fatalf("unit A's week draws %v, want the home person and the visitor %v", got, want)
	}
	got := peopleOf(g)
	if p := got[w.employee]; p.Visitor {
		t.Error("the person homed at A on Monday is drawn as a visitor")
	}
	v := got[guest]
	if !v.Visitor || v.HomeUnit != "Venue B" || !v.Limited || v.Position != "" || v.CardInView {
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
	if got, want := idsOf(w.grid(w.unitB(), wk, permission.ViewAll(), false)), sortedIDs(moved, guest); !slices.Equal(got, want) {
		t.Errorf("unit B's week draws %v, want the moved person and the visitor's home row %v", got, want)
	}

	// The week before: the move has not happened and the leaver is still employed (their last day is that Sunday).
	before := w.grid(w.unitA(), wk.Prev(), permission.ViewAll(), false)
	if got, want := idsOf(before), sortedIDs(w.employee, moved, gone); !slices.Equal(got, want) {
		t.Errorf("unit A's week before the move draws %v, want the home person, the moved one and the leaver %v", got, want)
	}
	if got := idsOf(w.grid(w.unitB(), wk.Prev(), permission.ViewAll(), false)); !slices.Equal(got, []uuid.UUID{guest}) {
		t.Errorf("unit B's week before the move draws %v, want the visitor alone", got)
	}
}

// TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract (the security review of M17-16): a visitor whose home venue
// is outside the view is drawn by name, code and home unit -- their ids never reach the label reader, no cell draws a
// label (a day with their row in this unit and a day without), and no contract figure is computed. Head office's
// view draws both. CONTROL: the home person's label is drawn in the same read.
func TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	days := wk.Days()
	guest := uuid.New()
	w.person(guest, w.venueB, "active", "", "")
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	w.home(guest, w.unitB(), wk.Prev().Monday())
	w.contract(guest, "48")
	if _, err := w.writeFor(guest, w.ownerActor(), w.unitA(), days[2:3], slice(t, "10:00", "18:00")); err != nil {
		t.Fatalf("PREMISE: the visitor's row: %v", err)
	}
	labels := &fakeLabels{labels: []DayLabel{
		{EmployeeID: w.employee, Day: days[0], Kind: LabelAnnual, Class: shiftplan.PaidLeave, Annual: true},
		{EmployeeID: guest, Day: days[2], Kind: LabelSick, Class: shiftplan.PaidLeave},
		{EmployeeID: guest, Day: days[4], Kind: LabelMaternity, Class: shiftplan.PaidLeave},
	}}
	svc, err := New(w.data, WithLabels(labels))
	if err != nil {
		t.Fatal(err)
	}
	w.svc = svc

	branch := peopleOf(w.grid(w.unitA(), wk, permission.ViewOf(w.venueA), true))
	if slices.Contains(labels.asked, guest) {
		t.Error("a limited visitor's id reached the label reader")
	}
	v := branch[guest]
	for i, d := range v.Days {
		if d.Label != "" {
			t.Errorf("a limited visitor's day %d draws the label %q", i, d.Label)
		}
	}
	if v.Contract || v.Fixed != 0 || v.Overtime != 0 {
		t.Errorf("a limited visitor carries a contract figure: %+v", v)
	}
	if branch[w.employee].Days[0].Label != LabelAnnual {
		t.Error("CONTROL: the home person's label is not drawn")
	}

	labels.asked = nil
	head := peopleOf(w.grid(w.unitA(), wk, permission.ViewAll(), true))[guest]
	if !slices.Contains(labels.asked, guest) || head.Days[2].Label != LabelSick || head.Days[4].Label != LabelMaternity || !head.Contract {
		t.Errorf("head office's visitor lacks the labels or the contract: %+v", head)
	}
}

// TestGridDB_AUnitOutsideTheViewIsRefused (belt and braces): the grid of a unit its own view does not show is
// ErrInvalid, before any read.
func TestGridDB_AUnitOutsideTheViewIsRefused(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	_, err := w.svc.Grid(context.Background(), GridQuery{TenantID: w.tenant, Unit: w.unitA(), Week: wk,
		View: permission.ViewOf(w.venueB), CardView: permission.ViewOf(w.venueB)}, w.gridUnit(w.unitA()))
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("unit A through B's view: %v, want ErrInvalid", err)
	}
	if _, err := w.svc.Grid(context.Background(), GridQuery{TenantID: w.tenant, Unit: w.unitA(), Week: wk,
		View: permission.ViewOf(w.venueA), CardView: permission.ViewOf(w.venueA)}, w.gridUnit(w.unitA())); err != nil {
		t.Errorf("CONTROL: unit A through A's view: %v", err)
	}
}

// TestGridDB_TheLockIsTheServersClock (PAGES §A.5): a week reads locked from its Monday's first instant in the
// business's zone, inclusive, and not a moment before; NextLocked is the next week's.
func TestGridDB_TheLockIsTheServersClock(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	for _, c := range []struct {
		name         string
		now          time.Time
		locked, next bool
	}{
		{"a moment before the Monday", wk.LockInstant(w.zone).Add(-time.Nanosecond), false, false},
		{"the Monday's first instant", wk.LockInstant(w.zone), true, false},
		{"the next Monday's first instant", wk.Next().LockInstant(w.zone), true, true},
	} {
		w.svc.now = func() time.Time { return c.now }
		g := w.grid(w.unitA(), wk, permission.ViewAll(), false)
		if g.Locked != c.locked || g.NextLocked != c.next {
			t.Errorf("%s: Locked %v NextLocked %v, want %v %v", c.name, g.Locked, g.NextLocked, c.locked, c.next)
		}
	}
}

// TestGridDB_TheSplitIsTheUnitsShare (PA-04, PA-05 end to end; the card's choice of UnitShare.Fixed): a 48 h person
// homed at A with 18 h at A and 33 h at B reads A 1080 / 0 and B 1800 / 180; with one paid leave day (a label from
// the reader, M17-23's interface) A 1080 / 0 and B 1320 / 660. A row always reads Planned = Fixed + Overtime, and
// B's footer totals are the share's -- not the planned total.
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
		g := w.grid(u, wk, permission.ViewAll(), true)
		p, ok := peopleOf(g)[w.employee]
		if !ok || !p.Contract || p.Planned != planned || p.Fixed != fixed || p.Overtime != overtime {
			t.Errorf("%s: %+v, want planned %d fixed %d overtime %d", what, p, planned, fixed, overtime)
		}
		if p.Fixed+p.Overtime != p.Planned {
			t.Errorf("%s: Fixed %d + Overtime %d is not Planned %d", what, p.Fixed, p.Overtime, p.Planned)
		}
		if g.Footer.PlannedMinutes != planned || g.FixedMinutes != fixed || g.OvertimeMinutes != overtime {
			t.Errorf("%s: footer planned %d fixed %d overtime %d, want %d %d %d", what, g.Footer.PlannedMinutes,
				g.FixedMinutes, g.OvertimeMinutes, planned, fixed, overtime)
		}
	}
	check("PA-04 at A", w.unitA(), 1080, 1080, 0)
	check("PA-04 at B", w.unitB(), 1980, 1800, 180)

	labels := &fakeLabels{labels: []DayLabel{{EmployeeID: w.employee, Day: days[6], Kind: LabelAnnual, Class: shiftplan.PaidLeave, Annual: true}}}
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
	if g := w.grid(w.unitB(), wk, permission.ViewAll(), false); g.FixedMinutes != 0 || g.OvertimeMinutes != 0 || peopleOf(g)[w.employee].Fixed != 0 {
		t.Errorf("without the split the grid carries Fixed/Overtime: %+v", g)
	}
}

// TestGridDB_ThePickerIsTheView: a branch view's units are its venue's own unit and its departments, never another
// venue's; the empty view offers nothing.
func TestGridDB_ThePickerIsTheView(t *testing.T) {
	w := newPlanWorld(t)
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
}

// logParent writes a parent entry through the owner connection (the triggers bind tappa_app alone; the precedent is
// TestReplaceDaysDB_AMismatchedRowStillClashes): kind at the venue, by writer, at the given instant, a copy naming
// its source Monday.
func (w *planWorld) logParent(kind string, venue, writer uuid.UUID, at time.Time, source workweek.Date) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	var src any
	if kind == LogCopyWeek {
		src = pgDay(source)
	}
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO shift_log (id, tenant_id, kind, location_id, source_monday, created_by, created_at)
		                        VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, w.tenant, kind, venue, src, writer, at)
		return err
	}); err != nil {
		w.t.Fatalf("fixture log entry: %v", err)
	}
	return id
}

func entryIDs(entries []LogEntry) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

// TestGridDB_TheLogsFiltersAndScope: each predicate has a case that names one entry the others keep -- the window
// (an entry a month old), the writer (two writers), the type (a replace and a copy) and the view (an entry at B) --
// newest first; a reversed range is refused; the writers offered are the view's entries'.
func TestGridDB_TheLogsFiltersAndScope(t *testing.T) {
	w := newPlanWorld(t)
	second := uuid.New()
	w.admin(second, "manager", "all")
	wk := w.planWeek(2)
	days := wk.Days()
	now := time.Now()
	replaced := w.mustWrite(w.unitA(), days[0:1], slice(t, "09:00", "17:00")).Entry
	copied := w.logParent(LogCopyWeek, w.venueA, second, now.Add(-time.Minute), wk.Prev().Monday())
	old := w.logParent(LogReplaceDays, w.venueA, w.owner, now.Add(-30*24*time.Hour), workweek.Date{})
	atB := w.logParent(LogReplaceDays, w.venueB, second, now.Add(-2*time.Minute), workweek.Date{})
	from, until := now.Add(-time.Hour), now.Add(time.Hour)
	ctx := context.Background()
	read := func(f LogFilter) ([]uuid.UUID, []LogWriter) {
		t.Helper()
		entries, writers, err := w.svc.Log(ctx, w.tenant, f)
		if err != nil {
			t.Fatalf("read the log %+v: %v", f, err)
		}
		return entryIDs(entries), writers
	}
	all, branch := permission.ViewAll(), permission.ViewOf(w.venueA)
	for _, c := range []struct {
		name string
		f    LogFilter
		want []uuid.UUID
	}{
		{"the window keeps out the month-old entry", LogFilter{View: all, From: from, Until: until}, []uuid.UUID{replaced, copied, atB}},
		{"a wider window takes it in", LogFilter{View: all, From: now.Add(-60 * 24 * time.Hour), Until: until}, []uuid.UUID{replaced, copied, atB, old}},
		{"the window's end keeps out the newer entries", LogFilter{View: all, From: now.Add(-60 * 24 * time.Hour), Until: now.Add(-24 * time.Hour)}, []uuid.UUID{old}},
		{"the writer", LogFilter{View: all, From: from, Until: until, Writer: &second}, []uuid.UUID{copied, atB}},
		{"the type: a copy", LogFilter{View: all, From: from, Until: until, Kind: LogCopyWeek}, []uuid.UUID{copied}},
		{"the type: a replace", LogFilter{View: all, From: from, Until: until, Kind: LogReplaceDays}, []uuid.UUID{replaced, atB}},
		{"the branch view keeps out B's entry", LogFilter{View: branch, From: from, Until: until}, []uuid.UUID{replaced, copied}},
		{"the empty view", LogFilter{View: permission.View{}, From: from, Until: until}, []uuid.UUID{}},
	} {
		if got, _ := read(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v (newest first)", c.name, got, c.want)
		}
	}

	entries, writers, err := w.svc.Log(ctx, w.tenant, LogFilter{View: branch, From: from, Until: until})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Kind != LogReplaceDays || entries[0].Unit != "Venue A" || entries[0].Created != 1 ||
		len(entries[0].Children) != 1 || entries[0].Children[0].Kind != "created" || entries[0].Children[0].Day != days[0] {
		t.Errorf("the branch log's newest entry: %+v", entries)
	}
	var who []uuid.UUID
	for _, wr := range writers {
		who = append(who, wr.ID)
	}
	if got, want := sortedIDs(who...), sortedIDs(w.owner, second); !slices.Equal(got, want) {
		t.Errorf("the branch log's writers: %v, want %v", got, want)
	}
	if _, onlyB := read(LogFilter{View: permission.ViewOf(w.venueB), From: from, Until: until}); len(onlyB) != 1 || onlyB[0].ID != second {
		t.Errorf("B's writers: %+v, want the second manager alone", onlyB)
	}
	if _, _, err := w.svc.Log(ctx, w.tenant, LogFilter{View: all, From: until, Until: from}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a reversed range: %v, want ErrInvalid", err)
	}
}

// TestGridDB_ACardWithNoProfileVenueOpensAtHeadOffice: the card link is the card's own rule (tenant.CardOpensIn). A
// person homed at A by the dated unit with no profile venue (K-14: an external reference stands in, as the CHECK
// employees_home_or_external_ref asks) has a linked name in head office's view -- the
// card opens for head office -- and an unlinked one in A's view, as before.
func TestGridDB_ACardWithNoProfileVenueOpensAtHeadOffice(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	bare := uuid.New()
	w.person(bare, w.venueA, "active", "", "")
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE employees SET location_id = NULL, external_ref = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, bare,
			"no-profile-"+bare.String()[:8])
		return err
	}); err != nil {
		t.Fatalf("fixture: no profile venue: %v", err)
	}
	w.home(bare, w.unitA(), wk.Prev().Monday())
	head, ok := peopleOf(w.grid(w.unitA(), wk, permission.ViewAll(), false))[bare]
	if !ok {
		t.Fatal("PREMISE: the person homed at A is not a row of A's week")
	}
	if !head.CardInView {
		t.Error("head office's view gives a person with no profile venue no card link, though the card opens for head office")
	}
	if branch := peopleOf(w.grid(w.unitA(), wk, permission.ViewOf(w.venueA), false))[bare]; branch.CardInView {
		t.Error("A's view links the card of a person with no profile venue, which the card refuses a branch")
	}
}
