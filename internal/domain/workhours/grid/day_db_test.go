package grid_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/permission"
)

// dayQuery is the day modal's read of person on the world's week's day i at A.
func (w *gridWorld) dayQuery(person uuid.UUID, i int, mode workhours.DayMode, view permission.View) workhours.DayQuery {
	return workhours.DayQuery{
		GridQuery:  workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: view, CardView: view},
		EmployeeID: person, Day: w.week.Monday().AddDays(i), Mode: mode,
	}
}

// TestDayDB_TheModalsFiguresAreTheGridRows: the modal's footer is the grid row's figure (one path): Wednesday's 240 at
// A in unit mode, the elsewhere box's 180 at B in elsewhere mode (scoped to B, its one other venue); the list is the
// recorded directions' picture and the window is the resolver's (the default cutoff on both ends).
func TestDayDB_TheModalsFiguresAreTheGridRows(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	p := w.person(w.a)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "out")
	w.tap(p, w.b, 2, 14, "in")
	w.tap(p, w.b, 2, 17, "out")
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewAll(), CardView: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, g, p)

	d, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayUnit, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if d.Worked != 240 || d.Row.Total != row.Total || d.Row.Cells != row.Cells || d.Locked {
		t.Errorf("unit mode: worked %d, row total %d (grid %d), locked %v; want the grid row's 240", d.Worked, d.Row.Total, row.Total, d.Locked)
	}
	if len(d.Rows) != 1 || d.Rows[0].In == nil || d.Rows[0].Out == nil || d.Rows[0].In.Direction != parity.In ||
		d.Rows[0].In.At.In(w.zone).Hour() != 9 || d.Rows[0].Out.At.In(w.zone).Hour() != 13 {
		t.Errorf("unit mode's list %+v, want one 09:00 → 13:00 pair", d.Rows)
	}
	if !d.Window || !d.End.After(d.Start) || d.End.Sub(d.Start) < 23*time.Hour {
		t.Errorf("the window %v → %v (%v), want a resolved business day", d.Start, d.End, d.Window)
	}

	e, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayElsewhere, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if e.Worked != 180 || e.ScopedTo != "m17-34 B" || len(e.Rows) != 1 || e.Rows[0].In.VenueID != w.b {
		t.Errorf("elsewhere mode: worked %d, scoped to %q, %d rows; want 180 at m17-34 B, one pair", e.Worked, e.ScopedTo, len(e.Rows))
	}
}

// TestDayDB_OnePersonAnswerForTheThreeCases is Kabul 1's reader half: a person out of the branch reader's scope, a
// person in no row of A's week and a person who does not exist get the same error (the handler's one 404), and a unit
// outside the view is the reader's refusal.
func TestDayDB_OnePersonAnswerForTheThreeCases(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	outOfScope := w.person(w.b)
	w.tap(outOfScope, w.b, 2, 9, "in")
	w.tap(outOfScope, w.b, 2, 13, "out")
	noRow := w.person(w.b)
	for name, id := range map[string]uuid.UUID{"out of scope": outOfScope, "in no row": noRow, "not there": uuid.New()} {
		if _, err := svc.Day(w.ctx, w.dayQuery(id, 2, workhours.DayUnit, permission.ViewOf(w.a))); !errors.Is(err, grid.ErrUnknownPerson) {
			t.Errorf("%s: %v, want ErrUnknownPerson", name, err)
		}
	}
	if _, err := svc.Day(w.ctx, w.dayQuery(noRow, 2, workhours.DayUnit, permission.ViewOf(w.b))); !errors.Is(err, grid.ErrInvalid) {
		t.Errorf("a unit out of view: %v, want ErrInvalid", err)
	}
}

// TestDayDB_ABranchInALockedWeekReadsItsLiveElsewhere is security requirement (a) on the database: the week is locked
// with 180 elsewhere minutes, then a late pair at B adds 60. Head office's elsewhere footer is the snapshot's 180; a
// branch reader of A gets its live box (240) -- never the snapshot's elsewhere figure, which is head office's.
func TestDayDB_ABranchInALockedWeekReadsItsLiveElsewhere(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "out")
	w.tap(p, w.b, 2, 14, "in")
	w.tap(p, w.b, 2, 17, "out")
	if _, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, tenant.Unit{LocationID: w.a}, w.week); err != nil {
		t.Fatalf("PREMISE: head office locks the week: %v", err)
	}
	w.tap(p, w.b, 2, 18, "in")
	w.tap(p, w.b, 2, 19, "out")

	head, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayElsewhere, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	branch, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayElsewhere, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatal(err)
	}
	if !head.Locked || !branch.Locked {
		t.Fatalf("PREMISE: the modal obeys the home unit's lock (head %v, branch %v)", head.Locked, branch.Locked)
	}
	if head.Worked != 180 {
		t.Errorf("head office's elsewhere footer %d, want the snapshot's 180", head.Worked)
	}
	if branch.Worked != 240 {
		t.Errorf("the branch's elsewhere footer %d, want its live 240 (the snapshot's 180 is head office's)", branch.Worked)
	}
	if len(branch.Hidden) != 1 || branch.Hidden[0].Minutes != 240 || len(branch.Rows) != 0 {
		t.Errorf("the branch's elsewhere read %+v rows, %+v sentences; want B's sentence with 240 and no rows", branch.Rows, branch.Hidden)
	}
}

// planAt writes, as the owner with the triggers set aside (the world's week is past its plan lock), one live slice of
// the person at venue on the week's day i and, when label is not "", a planned label of that code at the same venue
// on the same day -- both under one replace entry, as the plan's writes leave them.
func (w *gridWorld) planAt(person, venue uuid.UUID, i int, start, end, label string) {
	w.t.Helper()
	d := w.week.Monday().AddDays(i).String()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		w.t.Fatal(err)
	}
	var parent, shift uuid.UUID
	if err := tx.QueryRow(w.ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
	                              VALUES ($1, 'replace_days', $2, NULL, $3) RETURNING id`, w.tenant, venue, w.head).Scan(&parent); err != nil {
		w.t.Fatalf("a plan entry: %v", err)
	}
	if err := tx.QueryRow(w.ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
	                              VALUES ($1, $2, $3, NULL, $4::date, $5::time, $6::time, $7) RETURNING id`,
		w.tenant, person, venue, d, start, end, w.head).Scan(&shift); err != nil {
		w.t.Fatalf("a planned slice: %v", err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
	                             VALUES ($1, $2, 'created', $3, NULL, $4, $5)`, w.tenant, parent, venue, shift, w.head); err != nil {
		w.t.Fatalf("a created entry: %v", err)
	}
	if label != "" {
		if _, err := tx.Exec(w.ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id, plan_entry_id, created_by)
		                             VALUES ($1, $2, $3, $4::date, $4::date, 'planned', 'shift_plan', $5, $6, $7)`,
			w.tenant, person, label, d, venue, parent, w.head); err != nil {
			w.t.Fatalf("a planned label: %v", err)
		}
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// rejectedLeave writes a work-hours leave record of the person on the week's day i, rejected with reason.
func (w *gridWorld) rejectedLeave(person uuid.UUID, i int, code, reason string) {
	w.t.Helper()
	d := w.week.Monday().AddDays(i).String()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		w.t.Fatal(err)
	}
	var record uuid.UUID
	if err := tx.QueryRow(w.ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	                              VALUES ($1, $2, $3, $4::date, $4::date, 'pending', 'work_hours', $5) RETURNING id`,
		w.tenant, person, code, d, w.head).Scan(&record); err != nil {
		w.t.Fatalf("a leave record: %v", err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO leave_steps (tenant_id, record_id, step, reason, created_by) VALUES ($1, $2, 'rejected', $3, $4)`,
		w.tenant, record, reason, w.head); err != nil {
		w.t.Fatalf("its rejection: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// partnerPunch writes the person's check-out on the week's day i at hh:00 at a partner business's venue (a holding
// peer's row: no location_id, the site columns set), as the owner with the triggers set aside -- the projection and the
// holding's gate are not this test's. It returns the partner venue's id.
func (w *gridWorld) partnerPunch(person uuid.UUID, i, hh int) uuid.UUID {
	w.t.Helper()
	peerTenant, peerVenue := uuid.New(), uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-35 partner', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		peerTenant, "VAT-M1735-"+peerTenant.String())
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M1735-PARTNER-KITCHEN')`, peerVenue, peerTenant)
	d := w.week.Monday().AddDays(i)
	at := time.Date(d.Year, time.Month(d.Month), d.Day, hh, 0, 0, 0, w.zone)
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, occurred_at, verdict, channel, type, site_tenant_id, site_location_id, site_tag_uid)
	                             VALUES ($1, $2, $3, 'ok', 'qr', 'out', $4, $5, 'M1735PARTNER01')`, w.tenant, person, at, peerTenant, peerVenue); err != nil {
		w.t.Fatalf("a partner punch: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return peerVenue
}

// TestDayDB_ABranchSeesAnOtherUnitsSliceAndNothingElseOfIt (B3, choice 8, Q99 (b), K-39): the A branch reader opens a
// visitor (homed at B, out of its scope) on a day the person has a 10:00-14:00 slice at B, a planned Day Off label at
// B, a rejected leave record with a reason and a partner venue's check-out. The modal's planned day is exactly the B
// slice, by its times and unit; the label's type, the reason and the partner (its name and its id) are in no field of
// the answer. Head office's read of the same day is the control: it lists the partner's punch.
func TestDayDB_ABranchSeesAnOtherUnitsSliceAndNothingElseOfIt(t *testing.T) {
	w, _, _ := newGridWorld(t)
	svc := w.labelled()
	p := w.person(w.b)
	w.tap(p, w.a, 2, 7, "in")
	w.tap(p, w.a, 2, 9, "out")
	w.planAt(p, w.b, 2, "10:00", "14:00", "day_off")
	const reason = "M1735-REJECTED-REASON"
	w.rejectedLeave(p, 2, "annual", reason)
	peer := w.partnerPunch(p, 2, 18)

	d, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayUnit, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Shifts) != 1 || d.Shifts[0].Start != 600 || d.Shifts[0].End != 840 || d.Shifts[0].Unit != "m17-34 B" {
		t.Errorf("the branch's planned day %+v, want exactly the B slice 10:00-14:00 at m17-34 B", d.Shifts)
	}
	all := fmt.Sprintf("%+v", d)
	for _, leak := range []string{"day_off", "Day Off", reason, "M1735-PARTNER-KITCHEN", peer.String()} {
		if strings.Contains(all, leak) {
			t.Errorf("the branch's answer carries %q", leak)
		}
	}
	for _, r := range d.Rows {
		for _, s := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
			if s != nil && (s.Partner || s.VenueID == peer || s.VenueName == "M1735-PARTNER-KITCHEN") {
				t.Errorf("the branch's list holds the partner's punch %+v", s)
			}
		}
	}

	head, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayUnit, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if len(head.Shifts) != 1 {
		t.Errorf("CONTROL: head office's planned day %+v, want the B slice", head.Shifts)
	}

	// Q99 (b) WITH ITS POSITIVE CONTROL (security re-audit LOW): unit mode never lists a partner punch for anyone -- it
	// lists U's punches -- so the absence above proves nothing about the partner filter. The elsewhere box does: a person
	// homed at A with a partner check-out that day. Head office's elsewhere list carries the partner punch (Partner, the
	// peer venue's id; its name only through a holding membership, K-39, which this world has none of); the A branch's
	// carries it in no field. Workhours.Day has no label or reason field, so the label scan above is the handler test's
	// (TestWorkDay_ABranchIsDrawnTheOtherUnitsSliceAlone).
	h := w.person(w.a)
	w.tap(h, w.a, 2, 9, "in")
	w.tap(h, w.a, 2, 12, "out")
	peer2 := w.partnerPunch(h, 2, 15)
	partnerIn := func(d workhours.Day) bool {
		for _, r := range d.Rows {
			for _, s := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
				if s != nil && (s.Partner || s.VenueID == peer2) {
					return true
				}
			}
		}
		return false
	}
	headAway, err := svc.Day(w.ctx, w.dayQuery(h, 2, workhours.DayElsewhere, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if !partnerIn(headAway) {
		t.Errorf("CONTROL: head office's elsewhere list %+v, want the partner's check-out (Partner, venue %s)", headAway.Rows, peer2)
	}
	branchAway, err := svc.Day(w.ctx, w.dayQuery(h, 2, workhours.DayElsewhere, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatal(err)
	}
	if partnerIn(branchAway) || strings.Contains(fmt.Sprintf("%+v", branchAway), peer2.String()) {
		t.Errorf("the branch's elsewhere answer carries the partner: %+v", branchAway)
	}
}

// TestDayDB_AnOutOfScopeVisitorOpensWithTheUnitsPunchesAlone (N5, Kabul 1's second half): a visitor homed at B -- its
// profile out of the A branch's scope -- with a pair at A and a pair at B on the day is one of A's week row set, so the
// branch opens it: the list is A's pair alone, the footer A's 120 minutes, and no sentence names B (unit mode lists
// the unit's punches only).
func TestDayDB_AnOutOfScopeVisitorOpensWithTheUnitsPunchesAlone(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	v := w.person(w.b)
	w.tap(v, w.a, 2, 9, "in")
	w.tap(v, w.a, 2, 11, "out")
	w.tap(v, w.b, 2, 13, "in")
	w.tap(v, w.b, 2, 17, "out")
	d, err := svc.Day(w.ctx, w.dayQuery(v, 2, workhours.DayUnit, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatalf("the branch opening its visitor: %v, want the day", err)
	}
	if !d.Row.Visitor {
		t.Errorf("PREMISE: the person is A's visitor (%+v)", d.Row)
	}
	if d.Worked != 120 || len(d.Rows) != 1 || d.Rows[0].In == nil || d.Rows[0].In.VenueID != w.a || d.Rows[0].Out == nil ||
		d.Rows[0].Out.VenueID != w.a || len(d.Hidden) != 0 {
		t.Errorf("the visitor's day: worked %d, rows %+v, sentences %+v; want A's 09:00-11:00 pair alone", d.Worked, d.Rows, d.Hidden)
	}
}
