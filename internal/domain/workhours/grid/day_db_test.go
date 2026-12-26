package grid_test

import (
	"context"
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
	"github.com/atknatk/tappa/test/fixtures"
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
	gridLockWait(t, "PREMISE: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, tenant.Unit{LocationID: w.a}, w.week)
		return err
	})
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

// planAt writes, as the owner, one live slice of the person at venue on the week's day i under one replace entry, as the
// plan's writes leave it. No trigger is set aside: the plan lock (shift_plan_week_is_open, 00142's INSERT trigger and
// 00143's commit triggers) and the actor belt (shift_plan_names_the_actor) bind the tappa_app session alone, so the
// owner may plan the world's past week; the shape belts (a created child under its parent, one unit, one writer) run.
func (w *gridWorld) planAt(person, venue uuid.UUID, i int, start, end string) {
	w.t.Helper()
	d := w.week.Monday().AddDays(i).String()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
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
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// partnerVenueName is the partner business's venue: a name no other fixture uses, so a scan for it is exact.
const partnerVenueName = "M1735-PARTNER-KITCHEN"

// partner makes a second business with one venue and one plaque there, and puts it and the world's business in one new
// holding (internal/handler/holding_db_test.go's holdingOf: as the owner, the memberships joined ten minutes ago -- the
// holding's gate reads the membership at the server's clock -- and removed when the test ends). It returns the
// partner's tenant, venue and plaque.
func (w *gridWorld) partner() (peerTenant, peerVenue uuid.UUID, plaque string) {
	w.t.Helper()
	peerTenant = uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-35 partner', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		peerTenant, "VAT-M1735-"+peerTenant.String())
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, $2) RETURNING id`, peerTenant, partnerVenueName).Scan(&peerVenue); err != nil {
		w.t.Fatal(err)
	}
	plaque = strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:14])
	if err := fixtures.LoadPlaque(w.ctx, w.owner, fixtures.Plaque{UID: plaque, TenantID: peerTenant, Wall: peerVenue, Key: make([]byte, 44), LastCtr: 1000}); err != nil {
		w.t.Fatal(err)
	}
	var h uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO holdings (name) VALUES ($1) RETURNING id`, "m17-35 day "+uuid.NewString()[:8]).Scan(&h); err != nil {
		w.t.Fatalf("holding: %v", err)
	}
	w.t.Cleanup(func() {
		bg := context.Background()
		if _, err := w.owner.Exec(bg, `DELETE FROM holding_members WHERE holding_id = $1`, h); err != nil {
			w.t.Errorf("cleanup memberships: %v", err)
		}
		if _, err := w.owner.Exec(bg, `DELETE FROM holdings WHERE id = $1`, h); err != nil {
			w.t.Errorf("cleanup holding: %v", err)
		}
	})
	for _, member := range []uuid.UUID{w.tenant, peerTenant} {
		w.exec(`INSERT INTO holding_members (holding_id, member_tenant_id, joined_at) VALUES ($1, $2, clock_timestamp() - interval '10 minutes')`, h, member)
	}
	return peerTenant, peerVenue, plaque
}

// partnerPunch writes the person's NFC check-out on the week's day i at hh:00 on the partner's plaque: a holding
// tap's employer row (no location_id, the site columns naming the peer), as the owner and with every trigger
// running -- the holding's site gate, its projection (holding_feed) and the feed's (punch_feed) -- exactly the row the
// tap path writes for a peer's plaque (internal/domain/ledger/holding_db_test.go's row()).
func (w *gridWorld) partnerPunch(person, peerTenant, peerVenue uuid.UUID, plaque string, i, hh int) {
	w.t.Helper()
	d := w.week.Monday().AddDays(i)
	at := time.Date(d.Year, time.Month(d.Month), d.Day, hh, 0, 0, 0, w.zone)
	w.exec(`INSERT INTO transactions (tenant_id, employee_id, occurred_at, verdict, channel, type, sun_valid, ctr, site_tenant_id, site_location_id, site_tag_uid)
	        VALUES ($1, $2, $3, 'ok', 'nfc', 'out', true, 1000, $4, $5, $6)`, w.tenant, person, at, peerTenant, peerVenue, plaque)
}

// TestDayDB_ABranchSeesAnOtherUnitsSliceAndNothingElseOfIt (B3, choice 8, Q99 (b), K-39), on a real holding.
//
// THE PLANNED DAY: the A branch reader opens a visitor (homed at B, out of its scope) on a day the person has a
// 10:00-14:00 slice at B; the modal's planned day is exactly that slice, by its times and unit.
//
// THE PARTNER, WITH ITS POSITIVE CONTROL: unit mode never lists a partner punch for anyone (it lists U's punches,
// UnitOf), so the partner is measured in the elsewhere box: a person homed at A, a pair at A and a check-out on the
// partner's plaque that day. Head office's elsewhere list carries the partner's punch -- Partner, the peer venue's id
// and its name resolved through holding_site_locations (the membership is live); the A branch's answer has the punch in
// no field and neither the name nor the id anywhere.
//
// NOT HERE: workhours.Day carries no leave record -- the labels and the rejected reasons are leave's readers, called
// by the handler. Their surface is pinned by TestWorkDay_ABranchIsDrawnTheOtherUnitsSliceAlone and
// TestWorkDay_TheOtherUnitsLabelIsTypedOnlyInView (the handler) and by leave's own view tests:
// TestEditorDB_ACoverFromAnotherBranch (another unit's label typed only in view), TestRejectedLeaveDB_TheLineAndItsReason
// and TestRejectedLeave_TheReasonIsTheWritersAndHeadOffices (the reason's readers).
func TestDayDB_ABranchSeesAnOtherUnitsSliceAndNothingElseOfIt(t *testing.T) {
	w, _, _ := newGridWorld(t)
	svc := w.labelled()
	p := w.person(w.b)
	w.tap(p, w.a, 2, 7, "in")
	w.tap(p, w.a, 2, 9, "out")
	w.planAt(p, w.b, 2, "10:00", "14:00")

	d, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayUnit, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Shifts) != 1 || d.Shifts[0].Start != 600 || d.Shifts[0].End != 840 || d.Shifts[0].Unit != "m17-34 B" {
		t.Errorf("the branch's planned day %+v, want exactly the B slice 10:00-14:00 at m17-34 B", d.Shifts)
	}
	head, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayUnit, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if len(head.Shifts) != 1 {
		t.Errorf("CONTROL: head office's planned day %+v, want the B slice", head.Shifts)
	}

	peerTenant, peerVenue, plaque := w.partner()
	h := w.person(w.a)
	w.tap(h, w.a, 2, 9, "in")
	w.tap(h, w.a, 2, 12, "out")
	w.partnerPunch(h, peerTenant, peerVenue, plaque, 2, 15)
	partnerOf := func(d workhours.Day) *workhours.DayPunch {
		for _, r := range d.Rows {
			for _, s := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
				if s != nil && (s.Partner || s.VenueID == peerVenue || s.VenueName == partnerVenueName) {
					return s
				}
			}
		}
		return nil
	}
	headAway, err := svc.Day(w.ctx, w.dayQuery(h, 2, workhours.DayElsewhere, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if got := partnerOf(headAway); got == nil || !got.Partner || got.VenueID != peerVenue || got.VenueName != partnerVenueName {
		t.Errorf("CONTROL: head office's elsewhere list holds %+v, want the partner's check-out (Partner, venue %s, named %q)",
			got, peerVenue, partnerVenueName)
	}
	branchAway, err := svc.Day(w.ctx, w.dayQuery(h, 2, workhours.DayElsewhere, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatal(err)
	}
	if got := partnerOf(branchAway); got != nil {
		t.Errorf("the branch's elsewhere list holds the partner's punch %+v", got)
	}
	all := fmt.Sprintf("%+v", branchAway)
	for _, leak := range []string{partnerVenueName, peerVenue.String(), peerTenant.String()} {
		if strings.Contains(all, leak) {
			t.Errorf("the branch's elsewhere answer carries %q", leak)
		}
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
