package ledger

// paritypath_db_test.go -- M17-32 against real Postgres (CLAUDE.md §8): the parity path's reads through the
// readers that serve them -- Hours (the report and its CSV), Timesheet (/v1), OwnHours (My hours), Anomalies and
// The Pass's "left open" -- with the switch off and on over one fixture.
//
// EVERY TEST BUILDS ITS OWN TENANT (cpNewWorld) and turns the switch on for that tenant alone.

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// ppRow is one record the parity tests write: a verdict other than ok, a review, practice, a venue.
type ppRow struct {
	dir      string
	at       time.Time
	verdict  string // "" = ok
	review   string // "", "approved", "rejected"
	practice bool
	venue    uuid.UUID // uuid.Nil = the world's venue
	noVenue  bool      // location_id NULL: a record with no area (WH-14)
	source   string    // direction_source; "" = NULL
	day      *time.Time
}

// write writes one record as the owner in the tenant's context and returns its id. A refused verdict carries no
// direction (00014); a flag is queued.
func (w *cpWorld) write(person uuid.UUID, r ppRow) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	verdict := r.verdict
	if verdict == "" {
		verdict = "ok"
	}
	var dir any = r.dir
	if verdict == "reject" || verdict == "ignored" {
		dir = nil
	}
	var venue any = r.venue
	switch {
	case r.noVenue:
		venue = nil
	case r.venue == uuid.Nil:
		venue = w.venue
	}
	var source any
	if r.source != "" {
		source = r.source
	}
	w.ownerTx(func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `INSERT INTO transactions (id, tenant_id, employee_id, location_id, occurred_at, created_at,
		                                                        verdict, channel, type, business_day_start, practice, queued, direction_source)
		                              VALUES ($1, $2, $3, $4, $5, $5, $6, 'nfc', $7, $8, $9, $6 = 'flag', $10)`,
			id, w.tenant, person, venue, r.at, verdict, dir, r.day, r.practice, source); err != nil {
			return err
		}
		if r.review != "" {
			_, err := tx.Exec(w.ctx, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, $4)`,
				w.tenant, id, w.admin, r.review)
			return err
		}
		return nil
	})
	return id
}

// void voids a record as the owner (00147's belt: an active owner of the business), with a reason.
func (w *cpWorld) void(record uuid.UUID) {
	w.t.Helper()
	w.ownerTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'wrong punch', $3)`,
			w.tenant, record, w.admin)
		return err
	})
}

// ownerTx runs fn as the owner in the tenant's context and commits.
func (w *cpWorld) ownerTx(fn func(tx pgx.Tx) error) {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		_ = tx.Rollback(w.ctx)
		w.t.Fatal(err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback(w.ctx)
		w.t.Fatalf("owner write: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// parity turns the switch on (or off) for this world's tenant alone.
func (w *cpWorld) parity(on bool) {
	if !on {
		w.r.UseParity(nil)
		return
	}
	tenant := w.tenant
	w.r.UseParity(func(id uuid.UUID) bool { return id == tenant })
}

// hours is the report of the world's week through Hours, the view given.
func (w *cpWorld) hours(view permission.View) ReportScreen {
	w.t.Helper()
	s, err := w.r.Hours(w.ctx, w.tenant, ReportFilter{Day: w.week.FirstDay, View: view})
	if err != nil {
		w.t.Fatalf("Hours: %v", err)
	}
	return s
}

func (w *cpWorld) person(s ReportScreen, id uuid.UUID) (PersonHours, bool) {
	for _, p := range s.People {
		if p.EmployeeID == id {
			return p, true
		}
	}
	return PersonHours{}, false
}

func (w *cpWorld) monday() workweek.Date { return w.week.FirstDay }

// TestParityPath_TheTwinReadsTheChainOffAndParityOn is the card's twin: one fixture read with the switch off and on.
// Monday 09:00 in, 12:00 in (a second check-in), 17:00 out:
//
//	off  the chain: the 09:00 check-in is open, 12:00-17:00 is a shift -- 300 minutes, one open entry
//	on   the parity: (09:00, 12:00) is a pair, 17:00 the open punch recorded `out` -- 180 minutes, one check-in
//	     missing; the report says it is the parity's
//
// and a plain Tuesday 09:00-17:00 is 480 minutes on both.
func TestParityPath_TheTwinReadsTheChainOffAndParityOn(t *testing.T) {
	w := cpNewWorld(t)
	p := w.employee("Twin")
	for _, r := range []ppRow{
		{dir: "in", at: w.day(0, 9, 0)}, {dir: "in", at: w.day(0, 12, 0)}, {dir: "out", at: w.day(0, 17, 0)},
		{dir: "in", at: w.day(1, 9, 0)}, {dir: "out", at: w.day(1, 17, 0)},
	} {
		w.write(p, r)
	}
	off, _ := w.person(w.hours(permission.ViewAll()), p)
	if off.Daily[0] != 300*time.Minute || off.Daily[1] != 480*time.Minute || off.Open != 1 || off.OutWithoutIn != 0 {
		t.Errorf("off: Monday %v, Tuesday %v, open %d, check-in missing %d; want 5h, 8h, 1, 0", off.Daily[0], off.Daily[1], off.Open, off.OutWithoutIn)
	}
	w.parity(true)
	screen := w.hours(permission.ViewAll())
	on, _ := w.person(screen, p)
	if !screen.Parity || on.Daily[0] != 180*time.Minute || on.Daily[1] != 480*time.Minute || on.Open != 0 || on.OutWithoutIn != 1 {
		t.Errorf("on: parity %v, Monday %v, Tuesday %v, open %d, check-in missing %d; want true, 3h, 8h, 0, 1",
			screen.Parity, on.Daily[0], on.Daily[1], on.Open, on.OutWithoutIn)
	}
	w.parity(false)
	if again := w.hours(permission.ViewAll()); again.Parity {
		t.Error("the switch off again still reads the parity")
	}
}

// TestParityPath_FourReadersOneMinute: the report (and so its CSV), /v1/timesheets, My hours and the Odd shapes
// lists read the one computation (M17-32 B5: the twin shape, where the two algorithms disagree). Monday 09:00 in,
// 12:00 in, 17:00 out is 180 minutes on the parity path (09:00-12:00 by index; 17:00 is the day's open punch,
// recorded `out`, so "check-in missing") and 300 on the chain (12:00-17:00; 09:00 a check-in its own next record
// does not close, so "checkout missing"). A night person, Tuesday 22:00 in, Wednesday 03:00 out, is 300 minutes on
// TUESDAY's business day (the 05:00 cutoff) on the parity path. Every reader, on both paths, gives the same minutes.
func TestParityPath_FourReadersOneMinute(t *testing.T) {
	w := cpNewWorld(t)
	if _, err := w.owner.Exec(w.ctx, `UPDATE tenants SET staff_hours_weeks = 4 WHERE id = $1`, w.tenant); err != nil {
		t.Fatal(err)
	}
	twin, night := w.employee("Twin"), w.employee("Four")
	w.write(twin, ppRow{dir: "in", at: w.day(0, 9, 0)})
	w.write(twin, ppRow{dir: "in", at: w.day(0, 12, 0)})
	twinOut := w.write(twin, ppRow{dir: "out", at: w.day(0, 17, 0)})
	w.write(night, ppRow{dir: "in", at: w.day(1, 22, 0)})
	w.write(night, ppRow{dir: "out", at: w.day(2, 3, 0)})

	readers := func(p uuid.UUID) map[string]PersonHours {
		report, _ := w.person(w.hours(permission.ViewAll()), p)
		page, err := w.r.Timesheet(w.ctx, w.tenant, TimesheetQuery{From: w.monday(), To: w.monday().AddDays(6), Limit: 10, Bound: 10 * time.Second})
		if err != nil {
			t.Fatalf("Timesheet: %v", err)
		}
		var api PersonHours
		for _, pp := range page.People {
			if pp.Employee.ID == p {
				api = pp.Hours
			}
		}
		own, err := w.r.OwnHours(w.ctx, w.tenant, OwnQuery{EmployeeID: p, Week: w.monday(), Cap: 1000})
		if err != nil {
			t.Fatalf("OwnHours: %v", err)
		}
		return map[string]PersonHours{"report": report, "/v1": api, "my hours": {Daily: own.Daily, Worked: own.Worked}}
	}
	check := func(path string, p uuid.UUID, day int, want time.Duration) {
		t.Helper()
		for name, h := range readers(p) {
			if len(h.Daily) != 7 || h.Daily[day] != want || h.Worked != want {
				t.Errorf("%s, %s: days %v, worked %v; want %v on day %d alone", path, name, h.Daily, h.Worked, want, day)
			}
		}
	}
	odd := func() (open, inMissing []uuid.UUID) {
		t.Helper()
		s, err := w.r.Anomalies(w.ctx, w.tenant, ReportFilter{Day: w.monday(), View: permission.ViewAll()})
		if err != nil {
			t.Fatalf("Anomalies: %v", err)
		}
		for _, o := range s.Open {
			if strings.HasPrefix(o.EmployeeName, "Twin ") {
				open = append(open, o.ID)
			}
		}
		for _, o := range s.InMissing {
			if strings.HasPrefix(o.EmployeeName, "Twin ") {
				inMissing = append(inMissing, o.ID)
			}
		}
		return open, inMissing
	}

	w.parity(true)
	check("parity", twin, 0, 180*time.Minute)
	check("parity", night, 1, 300*time.Minute)
	if open, inMissing := odd(); len(open) != 0 || !slices.Equal(inMissing, []uuid.UUID{twinOut}) {
		t.Errorf("parity: the twin's odd shapes are open %v, check-in missing %v; want the 17:00 checkout on check-in missing alone", open, inMissing)
	}
	w.parity(false)
	check("chain", twin, 0, 300*time.Minute)
	check("chain", night, 1, 300*time.Minute)
	if open, inMissing := odd(); len(open) != 1 || len(inMissing) != 0 {
		t.Errorf("chain: the twin's odd shapes are open %v, check-in missing %v; want the 09:00 check-in on checkout missing alone", open, inMissing)
	}
}

// TestParityPath_TheCountableSet is FD-10 through the one statement (ListCountablePunches): a voided record is not
// read, practice and the undirected verdicts (reject, ignored) are not read; an ok, a pending flag and a refused flag
// are. Each is its own record, so a predicate taken out of the statement turns this red.
//
// End to end through Hours, the counts it leads to: the pending pair is awaiting, the refused pair refused, and M17-29's
// cost case (09:00 in, 12:00 out voided, 17:00 out) is 480 minutes -- on the parity path AND on the chain, whose
// statements carry the same anti-join (choice 4).
func TestParityPath_TheCountableSet(t *testing.T) {
	w := cpNewWorld(t)
	p := w.employee("Countable")
	ok := w.write(p, ppRow{dir: "in", at: w.day(0, 9, 0)})
	okOut := w.write(p, ppRow{dir: "out", at: w.day(0, 17, 0)})
	pendIn := w.write(p, ppRow{dir: "in", at: w.day(1, 9, 0), verdict: "flag"})
	pendOut := w.write(p, ppRow{dir: "out", at: w.day(1, 17, 0), verdict: "flag"})
	refIn := w.write(p, ppRow{dir: "in", at: w.day(2, 9, 0)})
	refOut := w.write(p, ppRow{dir: "out", at: w.day(2, 17, 0), verdict: "flag", review: "rejected"})
	practice := w.write(p, ppRow{dir: "in", at: w.day(3, 9, 0), practice: true})
	reject := w.write(p, ppRow{at: w.day(3, 10, 0), verdict: "reject"})
	ignored := w.write(p, ppRow{at: w.day(3, 11, 0), verdict: "ignored"})
	costIn := w.write(p, ppRow{dir: "in", at: w.day(4, 9, 0)})
	voided := w.write(p, ppRow{dir: "out", at: w.day(4, 12, 0)})
	costOut := w.write(p, ppRow{dir: "out", at: w.day(4, 17, 0)})
	w.void(voided)

	var read []uuid.UUID
	if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, extra, err := readCountable(ctx, store.New(tx), w.tenant, workweek.WeekOf(w.monday()).Range(), w.zone, permission.ViewAll(), nil, ReportEventCap)
		for _, e := range extra {
			read = append(read, e.id)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{ok, okOut, pendIn, pendOut, refIn, refOut, costIn, costOut}
	for _, id := range want {
		if !slices.Contains(read, id) {
			t.Errorf("record %v is not read; the countable set holds ok, pending and refused flags", id)
		}
	}
	for name, id := range map[string]uuid.UUID{"voided": voided, "practice": practice, "reject": reject, "ignored": ignored} {
		if slices.Contains(read, id) {
			t.Errorf("the %s record is read; it is in no count", name)
		}
	}
	if len(read) != len(want) {
		t.Errorf("read %d records; want %d", len(read), len(want))
	}

	w.parity(true)
	on, _ := w.person(w.hours(permission.ViewAll()), p)
	if on.Daily[0] != 480*time.Minute || on.Daily[1] != 0 || on.Daily[2] != 0 || on.Daily[4] != 480*time.Minute {
		t.Errorf("parity days %v; want Monday 8h, Tuesday and Wednesday 0, Friday 8h (the void raises it from 3h)", on.Daily)
	}
	if on.Awaiting != 480*time.Minute || on.Refused != 480*time.Minute {
		t.Errorf("parity awaiting %v, refused %v; want 8h, 8h", on.Awaiting, on.Refused)
	}
	w.parity(false)
	off, _ := w.person(w.hours(permission.ViewAll()), p)
	if off.Daily[4] != 480*time.Minute {
		t.Errorf("chain Friday %v; want 8h -- the chain's statements leave the voided record out too", off.Daily[4])
	}
}

// TestParityPath_TheWidenedRead is HR-REF §4.3.2/1: the Sunday OF the week, 22:00 in, the next Monday 03:00 out, is
// Sunday's business day and in the week (300 minutes); the Sunday BEFORE the week, 22:00 in, Monday 03:00 out, is
// the previous week's -- its Monday 03:00 punch is read (the widening) and not counted here.
func TestParityPath_TheWidenedRead(t *testing.T) {
	w := cpNewWorld(t)
	late, early := w.employee("Late Sunday"), w.employee("Sunday before")
	w.write(late, ppRow{dir: "in", at: w.day(6, 22, 0)})
	w.write(late, ppRow{dir: "out", at: w.day(7, 3, 0)})
	w.write(early, ppRow{dir: "in", at: w.day(-1, 22, 0)})
	w.write(early, ppRow{dir: "out", at: w.day(0, 3, 0)})
	w.parity(true)
	s := w.hours(permission.ViewAll())
	if ph, ok := w.person(s, late); !ok || ph.Daily[6] != 300*time.Minute || ph.Worked != 300*time.Minute {
		t.Errorf("the week's Sunday night: %+v; want Sunday 5h", ph)
	}
	if ph, ok := w.person(s, early); ok {
		t.Errorf("the Sunday before the week is in it: %+v", ph)
	}
}

// TestParityPath_TheBusinessDayIsReadNotFrozen is ADR 0052 K2: a record whose frozen business_day_start is not the
// day the resolver gives is bucketed by the resolver on the parity path; the chain still reads the frozen one.
// Monday 23:00 in (frozen Monday 05:00), Tuesday 04:00 out frozen on Tuesday 03:00 -- what a 03:00 cutoff, since
// changed to the business's 05:00, left on it:
//
//	parity  the resolver puts 04:00 on Monday's business day -- one pair, 300 minutes on Monday
//	chain   the frozen days differ -- ADR 0032 §A.6 (b): the check-in open, the checkout's check-in missing, 0 minutes
func TestParityPath_TheBusinessDayIsReadNotFrozen(t *testing.T) {
	w := cpNewWorld(t)
	p := w.employee("Frozen")
	in, out := w.day(0, 23, 0), w.day(1, 4, 0)
	tuesday := w.day(1, 3, 0)
	w.write(p, ppRow{dir: "in", at: in, day: w.s(in)})
	w.write(p, ppRow{dir: "out", at: out, day: &tuesday})
	chain, _ := w.person(w.hours(permission.ViewAll()), p)
	if chain.Worked != 0 || chain.Open != 1 || chain.OutWithoutIn != 1 {
		t.Errorf("chain: worked %v, open %d, check-in missing %d; want 0, 1, 1 (the frozen days, unchanged)", chain.Worked, chain.Open, chain.OutWithoutIn)
	}
	w.parity(true)
	on, _ := w.person(w.hours(permission.ViewAll()), p)
	if on.Daily[0] != 300*time.Minute || on.Open != 0 || on.OutWithoutIn != 0 {
		t.Errorf("parity: Monday %v, open %d, check-in missing %d; want 5h, 0, 0", on.Daily[0], on.Open, on.OutWithoutIn)
	}
}

// TestParityPath_TheScopeIsInTheStatement is M17-04 on the parity path: a branch manager's view (venue A) reads the
// punches at A of the people whose profile is A; a punch at B is in no figure of that view, and head office's view
// reads both. The predicate is in ListCountablePunches, before its LIMIT.
func TestParityPath_TheScopeIsInTheStatement(t *testing.T) {
	w := cpNewWorld(t)
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-32 other venue') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	p := w.employee("Scoped")
	w.write(p, ppRow{dir: "in", at: w.day(0, 9, 0)})
	w.write(p, ppRow{dir: "out", at: w.day(0, 17, 0)})
	w.write(p, ppRow{dir: "in", at: w.day(1, 9, 0), venue: other})
	w.write(p, ppRow{dir: "out", at: w.day(1, 17, 0), venue: other})
	w.parity(true)
	branch, _ := w.person(w.hours(permission.ViewOf(w.venue)), p)
	if branch.Daily[0] != 480*time.Minute || branch.Daily[1] != 0 || branch.Worked != 480*time.Minute {
		t.Errorf("the branch view: %v; want Monday 8h and nothing at the other venue", branch.Daily)
	}
	all, _ := w.person(w.hours(permission.ViewAll()), p)
	if all.Worked != 960*time.Minute {
		t.Errorf("head office: worked %v; want 16h", all.Worked)
	}
	if none := w.hours(permission.ViewOf(other)); len(none.People) != 0 {
		t.Errorf("the other venue's view reads a person whose profile is elsewhere: %+v", none.People)
	}
}

// otherVenue opens a second venue of the world's business: out of a venue-A branch manager's view.
func (w *cpWorld) otherVenue() uuid.UUID {
	w.t.Helper()
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-32 other venue') RETURNING id`, w.tenant).Scan(&other); err != nil {
		w.t.Fatal(err)
	}
	return other
}

// TestParityPath_RowsOutOfViewDoNotSpendTheBranchsCap (M17-32 security review, LOW): ReportEventCap+1 records at a
// venue out of the branch's view are cut by the scope predicate BEFORE the statement's LIMIT, so the branch's read is
// whole -- Truncated false, Monday's 8 h in full. CONTROL: head office's view reads them and is Truncated.
func TestParityPath_RowsOutOfViewDoNotSpendTheBranchsCap(t *testing.T) {
	w := cpNewWorld(t)
	other := w.otherVenue()
	p := w.employee("Capped")
	w.write(p, ppRow{dir: "in", at: w.day(0, 9, 0)})
	w.write(p, ppRow{dir: "out", at: w.day(0, 17, 0)})
	// One statement: the cap's worth of alternating records at the other venue, ten seconds apart from Monday 00:00
	// (about 56 hours, inside the week).
	w.ownerTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, created_at, verdict, channel, type, practice, queued)
		                          SELECT $1, $2, $3, $4::timestamptz + i * interval '10 seconds', $4::timestamptz + i * interval '10 seconds',
		                                 'ok', 'nfc', CASE WHEN i % 2 = 0 THEN 'in' ELSE 'out' END, false, false
		                          FROM generate_series(1, $5::int) AS i`,
			w.tenant, p, other, w.day(0, 0, 0), ReportEventCap+1)
		return err
	})
	w.parity(true)
	if all := w.hours(permission.ViewAll()); !all.Truncated {
		t.Fatal("CONTROL: head office's view of the cap's worth of records is not Truncated -- the fixture reached nothing")
	}
	s := w.hours(permission.ViewOf(w.venue))
	branch, ok := w.person(s, p)
	if s.Truncated || !ok || branch.Worked != 480*time.Minute || branch.Daily[0] != 480*time.Minute {
		t.Errorf("the branch view: Truncated %v, %+v; want not truncated and Monday's 8h in full", s.Truncated, branch.Daily)
	}
}

// TestParityPath_AnOutOfViewPunchInTheWidenedReadIsNotRead (M17-32 security review, LOW): the read is widened by
// 24 hours past the week (TheWidenedRead), and the scope predicate binds the widened rows too. Sunday 22:00 in at
// the branch's venue, the next Monday 03:00 out at the other venue -- the week's Sunday business day by the 05:00
// cutoff. The branch view reads Sunday as an open day with no minutes; read with the other venue's punch it would be
// a 5 h pair. CONTROL: head office's view pairs them.
func TestParityPath_AnOutOfViewPunchInTheWidenedReadIsNotRead(t *testing.T) {
	w := cpNewWorld(t)
	other := w.otherVenue()
	p := w.employee("Widened")
	w.write(p, ppRow{dir: "in", at: w.day(6, 22, 0)})
	w.write(p, ppRow{dir: "out", at: w.day(7, 3, 0), venue: other})
	w.parity(true)
	if all, _ := w.person(w.hours(permission.ViewAll()), p); all.Daily[6] != 300*time.Minute {
		t.Fatalf("CONTROL: head office's Sunday is %v; want the 5h pair across midnight", all.Daily[6])
	}
	branch, ok := w.person(w.hours(permission.ViewOf(w.venue)), p)
	if !ok || branch.Daily[6] != 0 || branch.Worked != 0 || branch.Open != 1 {
		t.Errorf("the branch view: %+v (open %d); want Sunday open with no minutes -- the Monday 03:00 punch is out of view", branch.Daily, branch.Open)
	}
}

// TestParityPath_TheOddShapesListsAreTheOpenDays: on the parity path Anomalies' two lists are the parity's open
// days by recorded direction (Q74) -- Monday's lone check-in on "checkout missing", Tuesday's lone checkout on
// "check-in missing" -- and the record named is the open punch.
func TestParityPath_TheOddShapesListsAreTheOpenDays(t *testing.T) {
	w := cpNewWorld(t)
	p := w.employee("Odd")
	in := w.write(p, ppRow{dir: "in", at: w.day(0, 9, 0)})
	out := w.write(p, ppRow{dir: "out", at: w.day(1, 17, 0)})
	w.parity(true)
	s, err := w.r.Anomalies(w.ctx, w.tenant, ReportFilter{Day: w.monday(), View: permission.ViewAll()})
	if err != nil {
		t.Fatalf("Anomalies: %v", err)
	}
	if len(s.Open) != 1 || s.Open[0].ID != in || len(s.InMissing) != 1 || s.InMissing[0].ID != out {
		t.Errorf("open %+v, check-in missing %+v; want the Monday check-in and the Tuesday checkout", s.Open, s.InMissing)
	}
}

// TestParityPath_LeftOpenIsYesterdaysOpenBusinessDays is The Pass's "left open" on the parity path: yesterday's
// business days whose open punch was recorded `in` -- the Odd shapes list's definition -- as of the reader's clock.
// Monday 09:00 in alone, Monday 23:00 in + Tuesday 02:00 out (one pair of Monday's business day), and the twin
// shape (M17-32 B5): Monday 09:00 in, 12:00 in, 17:00 out, read on Tuesday. On the parity path the twin's open
// punch is the 17:00 checkout, so left open is the lone check-in alone (1); on the chain the twin's 09:00 check-in
// is open too (2).
func TestParityPath_LeftOpenIsYesterdaysOpenBusinessDays(t *testing.T) {
	w := cpNewWorld(t)
	alone, night, twin := w.employee("Left open"), w.employee("Night"), w.employee("Twin")
	w.write(alone, ppRow{dir: "in", at: w.day(0, 9, 0)})
	w.write(night, ppRow{dir: "in", at: w.day(0, 23, 0)})
	w.write(night, ppRow{dir: "out", at: w.day(1, 2, 0)})
	w.write(twin, ppRow{dir: "in", at: w.day(0, 9, 0)})
	w.write(twin, ppRow{dir: "in", at: w.day(0, 12, 0)})
	w.write(twin, ppRow{dir: "out", at: w.day(0, 17, 0)})
	w.r.now = func() time.Time { return w.day(1, 12, 0) }
	read := func() LeftOpen {
		var out Screen
		out.Zone = w.zone
		if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			w.r.passWidgets(ctx, tx, w.tenant, permission.ViewAll(), &out)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out.LeftOpen
	}
	w.parity(true)
	if got := read(); got.State != Measured || got.N != 1 || got.Capped || got.Day != w.monday() {
		t.Errorf("parity: %+v; want Measured, 1, not capped, Monday", got)
	}
	w.parity(false)
	if got := read(); got.State != Measured || got.N != 2 || got.Capped {
		t.Errorf("chain: %+v; want Measured, 2 (the lone check-in and the twin's 09:00), not capped", got)
	}
}

// TestParityPath_WH04_CrossAreaThroughTheOnePath is the card's D test, WH-04 end to end: 09:00 in at A, 17:00 out at
// B is one 480-minute pair behind the cross-area expansion's 0-minute pair -- one shift, and the venue of the pair is
// the check-in's. (RW warnings are Work Hours' screen, M17-34; the report carries no warning.)
func TestParityPath_WH04_CrossAreaThroughTheOnePath(t *testing.T) {
	w := cpNewWorld(t)
	var b uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-32 WH-04 B') RETURNING id`, w.tenant).Scan(&b); err != nil {
		t.Fatal(err)
	}
	p := w.employee("WH-04")
	w.write(p, ppRow{dir: "in", at: w.day(0, 9, 0)})
	w.write(p, ppRow{dir: "out", at: w.day(0, 17, 0), venue: b})
	w.parity(true)
	s := w.hours(permission.ViewAll())
	ph, _ := w.person(s, p)
	if ph.Worked != 480*time.Minute || ph.Shifts != 1 {
		t.Errorf("WH-04: worked %v, shifts %d; want 8h and one shift", ph.Worked, ph.Shifts)
	}
	if len(s.Venues) != 1 || s.Venues[0].LocationID != w.venue || s.Venues[0].Worked != 480*time.Minute {
		t.Errorf("WH-04: venues %+v; want the check-in's venue alone with 8h", s.Venues)
	}
}

// TestCountMaskedOpenCheckIns_AVoidedRecordIsInNeitherCount is M17-32 B4's voided-row case, on the chain's copy: a
// voided check-in a training row follows is counted nowhere (the outer query's anti-join), and a voided checkout
// closes nothing, so the check-in it would have closed is still open (the LATERAL's). The control, unvoided, is
// {1 1}; with the two voids it is {1 0}. Then the parity path: the same week reads no tally at all.
func TestCountMaskedOpenCheckIns_AVoidedRecordIsInNeitherCount(t *testing.T) {
	w := cpNewWorld(t)
	mon := func(hh, mm int) time.Time { return w.day(0, hh, mm) }
	tapped := func(dir string, at time.Time) cpRow { return cpRow{id: uuid.New(), dir: dir, at: at, day: w.s(at)} }
	voidedIn := tapped("in", mon(9, 0))
	w.chain(w.employee("Voided masked"), []cpRow{voidedIn, {dir: "in", at: mon(10, 0), practice: true}})
	voidedOut := tapped("out", mon(17, 0))
	w.chain(w.employee("Closed by a voided out"), []cpRow{tapped("in", mon(9, 0)), {dir: "in", at: mon(12, 0), practice: true}, voidedOut})
	count := func() store.CountMaskedOpenCheckInsRow {
		var got store.CountMaskedOpenCheckInsRow
		if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			got, err = store.New(tx).CountMaskedOpenCheckIns(ctx, store.CountMaskedOpenCheckInsParams{ScopeAll: true, TenantID: w.tenant, FromAt: w.week.From, ToAt: w.week.To})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := count(); got.StillOpen != 1 || got.ClosedByItsCheckout != 1 {
		t.Fatalf("PREMISE: unvoided, CountMaskedOpenCheckIns = %+v; want {1 1}", got)
	}
	w.void(voidedIn.id)
	w.void(voidedOut.id)
	if got := count(); got.StillOpen != 1 || got.ClosedByItsCheckout != 0 {
		t.Errorf("voided, CountMaskedOpenCheckIns = %+v; want {StillOpen:1 ClosedByItsCheckout:0}", got)
	}
	w.parity(true)
	s, err := w.r.Anomalies(w.ctx, w.tenant, ReportFilter{Day: w.monday(), View: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	if s.Masked != (MaskedOpenTally{}) {
		t.Errorf("parity path: Masked = %+v; the parity path reads no masked tally", s.Masked)
	}
}

// TestPresenceGap_MeasuredOnTheFixture is M17-32 B6's measurement: presenceGapAt over the seed fixture's Kebab
// Factory (test/fixtures/seed.sql, which CI loads after migrating), at every hour of the last day of its records.
// The numbers are logged, not asserted -- the gap is a question M17-37 carries. What is asserted is that, when it
// runs, every instant was computed and the counts are consistent (each side's only-count is at most its set).
//
// IT SKIPS IN CI, AND THAT IS MEASURED, NOT A WAIVER (run 50998035488 on 1119ce84): the seed writes no record
// (test/fixtures/seed.sql has no INSERT INTO transactions, scripts/seed.sh none either), and make seed-timesheets,
// which CI does not run, fills its own business, not Kebab Factory. What Kebab Factory holds in CI is other
// packages' run-stamped rows, there or not by package order -- no fixture to measure. The number M17-37 reads comes
// from a database that holds Kebab Factory's history: a developer's dev database, this test run alone against it.
func TestPresenceGap_MeasuredOnTheFixture(t *testing.T) {
	w := cpNewWorld(t)
	kf := uuid.MustParse("10000000-0000-4000-8000-000000000001")
	var latest *time.Time
	if err := w.owner.QueryRow(w.ctx, `SELECT max(occurred_at) FROM transactions WHERE tenant_id = $1 AND type IS NOT NULL AND NOT practice`, kf).Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if latest == nil {
		t.Skip("Kebab Factory has no directed record in this database: the seed writes none (CI included), so the " +
			"presence gap is measured on a dev database that holds its history -- see this test's comment")
	}
	var zoneName string
	if err := w.owner.QueryRow(w.ctx, `SELECT timezone FROM tenants WHERE id = $1`, kf).Scan(&zoneName); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(zoneName)
	if err != nil {
		t.Fatal(err)
	}
	var sum PresenceGap
	instants, worst := 0, PresenceGap{}
	for h := 23; h >= 0; h-- {
		now := latest.Add(time.Minute - time.Duration(h)*time.Hour)
		var gap PresenceGap
		if err := w.data.WithTenant(w.ctx, kf, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			gap, err = presenceGapAt(ctx, tx, kf, zone, now)
			return err
		}); err != nil {
			t.Fatalf("presenceGapAt %v: %v", now, err)
		}
		if gap.InsideOnly > gap.Inside || gap.ParityOnly > gap.ParityOpen {
			t.Errorf("%v: %+v; an only-count is larger than its set", now, gap)
		}
		instants++
		sum.Inside, sum.ParityOpen = sum.Inside+gap.Inside, sum.ParityOpen+gap.ParityOpen
		sum.InsideOnly, sum.ParityOnly = sum.InsideOnly+gap.InsideOnly, sum.ParityOnly+gap.ParityOnly
		sum.Truncated = sum.Truncated || gap.Truncated
		if gap.InsideOnly+gap.ParityOnly > worst.InsideOnly+worst.ParityOnly {
			worst = gap
		}
	}
	if instants != 24 {
		t.Fatalf("measured %d instants, want 24", instants)
	}
	t.Logf("M17-32 B6 presence gap, seed Kebab Factory, 24 hourly instants up to %v: inside %d, parity open %d, inside only %d, parity only %d, truncated %v; worst instant %+v",
		latest.Add(time.Minute), sum.Inside, sum.ParityOpen, sum.InsideOnly, sum.ParityOnly, sum.Truncated, worst)
}

// throughTheOnePath is one person's parity.Result as every reader of the single path computes it: the countable
// read, its events, the cutoffs, CountableClass and ParityDays (M17-32 B1) -- the inputs M17-34 and M17-31 build.
func (w *cpWorld) throughTheOnePath(person uuid.UUID) parity.Result {
	w.t.Helper()
	rng := workweek.WeekOf(w.monday()).Range()
	var res parity.Result
	if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		rows, extra, err := readCountable(ctx, q, w.tenant, rng, w.zone, permission.ViewAll(), nil, ReportEventCap)
		if err != nil {
			return err
		}
		sites, err := siteVenuesFor(ctx, tx, false)
		if err != nil {
			return err
		}
		evs, _ := countableEvents(rows, extra, w.zone.String(), sites)
		cutoffs, err := readCutoffs(ctx, q, w.tenant, evs)
		if err != nil {
			return err
		}
		days, err := ParityDays(parityPunches(evs, CountableClass), map[uuid.UUID]workweek.CutoffOf{person: cutoffOf(cutoffs, person)}, rng, w.zone, nil)
		res = days[person]
		return err
	}); err != nil {
		w.t.Fatal(err)
	}
	return res
}

// TestParityPath_WH14_ANullAreaNeverExpandsThroughTheOnePath is B1's WH-14 end to end: 08:00 in at A, 12:00 and
// 13:00 with no location, 17:00 out at B. A record with no area never expands: two pairs, neither an expansion,
// 480 minutes. (The total alone cannot tell -- expansion pairs are 0 minutes -- so the pairs are read.)
func TestParityPath_WH14_ANullAreaNeverExpandsThroughTheOnePath(t *testing.T) {
	w := cpNewWorld(t)
	p := w.employee("WH-14")
	w.write(p, ppRow{dir: "in", at: w.day(0, 8, 0)})
	w.write(p, ppRow{dir: "out", at: w.day(0, 12, 0), noVenue: true})
	w.write(p, ppRow{dir: "in", at: w.day(0, 13, 0), noVenue: true})
	w.write(p, ppRow{dir: "out", at: w.day(0, 17, 0), venue: w.otherVenue()})
	res := w.throughTheOnePath(p)
	if len(res.Days) != 1 {
		t.Fatalf("WH-14: %d days; want Monday alone", len(res.Days))
	}
	d := res.Days[0]
	if len(d.Pairs) != 2 || d.Pairs[0].Expansion || d.Pairs[1].Expansion || d.TotalMinutes != 480 {
		t.Errorf("WH-14: pairs %+v, total %d; want two pairs, no expansion, 480", d.Pairs, d.TotalMinutes)
	}
}

// TestParityPath_RW_TheWarningsThroughTheOnePath is B1's RW end to end, two cases on two days: RW-02 (b) (Monday
// 08:00 in, 17:00 in -- the second is the pair's out by index, so parity_mismatch on it) and RW-06 (a) (Tuesday 08:00
// in chosen by the employee, 17:00 out -- employee_direction on the first though the role agrees). The warnings
// come from the recorded type and direction_source the countable read carries; they change no minute.
func TestParityPath_RW_TheWarningsThroughTheOnePath(t *testing.T) {
	w := cpNewWorld(t)
	p := w.employee("RW")
	w.write(p, ppRow{dir: "in", at: w.day(0, 8, 0)})
	mismatch := w.write(p, ppRow{dir: "in", at: w.day(0, 17, 0)})
	chosen := w.write(p, ppRow{dir: "in", at: w.day(1, 8, 0), source: "employee"})
	w.write(p, ppRow{dir: "out", at: w.day(1, 17, 0), source: "auto"})
	res := w.throughTheOnePath(p)
	if len(res.Days) != 2 {
		t.Fatalf("RW: %d days; want Monday and Tuesday", len(res.Days))
	}
	want := []struct {
		name string
		kind parity.WarningKind
		id   uuid.UUID
	}{{"RW-02 (b)", parity.ParityMismatch, mismatch}, {"RW-06 (a)", parity.EmployeeDirection, chosen}}
	for i, c := range want {
		d := res.Days[i]
		if len(d.Warnings) != 1 || d.Warnings[0].Kind != c.kind || d.Warnings[0].PunchID != [16]byte(c.id) {
			t.Errorf("%s: warnings %+v; want one %v on %v", c.name, d.Warnings, c.kind, c.id)
		}
		if d.TotalMinutes != 540 {
			t.Errorf("%s: %d minutes; want 540 (a warning changes no minute)", c.name, d.TotalMinutes)
		}
	}
}
