package leave

// plan_db_test.go -- M17-23's label arm through the REAL shift plan write and the real leave half, against real
// Postgres (CLAUDE.md §8). The tests live here, not in internal/domain/shifts: leave imports shifts (the consumer's
// interfaces and types), so a shifts test cannot reach this package.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// plan is the shift plan with this world's leave as its label half, grid reader and log reader (main.go's wiring).
func (w *leaveWorld) plan() *shifts.Service {
	w.t.Helper()
	p, err := shifts.New(w.data, shifts.WithLabels(w.svc), shifts.WithLeave(w.svc), shifts.WithLogLabels(w.svc))
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

// press is one replace of days by admin for person at venue's own unit: label "" is the slice arm.
func (w *leaveWorld) press(p *shifts.Service, admin, person, venue uuid.UUID, label string, days []workweek.Date, sl ...shiftplan.Shift) (shifts.Written, error) {
	return p.ReplaceDays(context.Background(), w.as(admin), shifts.ReplaceDays{
		EmployeeID: person, Unit: shifts.Unit{LocationID: venue}, Dates: days, Slices: sl, Label: shifts.LabelKind(label),
	})
}

// mustPress is press that must pass (a test's premise).
func (w *leaveWorld) mustPress(p *shifts.Service, admin, person, venue uuid.UUID, label string, days []workweek.Date, sl ...shiftplan.Shift) shifts.Written {
	w.t.Helper()
	got, err := w.press(p, admin, person, venue, label, days, sl...)
	if err != nil {
		w.t.Fatalf("PREMISE: the press %q on %v at %s: %v", label, days, venue, err)
	}
	return got
}

func one(d workweek.Date) []workweek.Date { return []workweek.Date{d} }

// planGate is a typed gate refusal's reason; NoReason for any other answer.
func planGate(err error) leaverules.Reason {
	var g *GateError
	if errors.As(err, &g) {
		return g.Reason
	}
	return leaverules.NoReason
}

var (
	nineToOne  = shiftplan.Shift{Start: 9 * 60, End: 13 * 60}
	twoToSix   = shiftplan.Shift{Start: 14 * 60, End: 18 * 60}
	nineToFive = shiftplan.Shift{Start: 9 * 60, End: 17 * 60}
)

// liveLabel is one live roster label as the owner reads it.
type liveLabel struct {
	id, venue, entry uuid.UUID
	code             string
	day              workweek.Date
}

// labels are person's live roster labels, by day.
func (w *leaveWorld) labels(person uuid.UUID) []liveLabel {
	w.t.Helper()
	var out []liveLabel
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT r.id, r.location_id, r.plan_entry_id, r.type_code, r.start_date FROM leave_records r
		                             WHERE r.tenant_id = $1 AND r.employee_id = $2 AND r.origin = 'shift_plan'
		                               AND NOT EXISTS (SELECT 1 FROM leave_steps s WHERE s.record_id = r.id AND s.step IN ('cancelled', 'rejected'))
		                             ORDER BY r.start_date, r.id`, w.tenant, person)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l liveLabel
			var day pgtype.Date
			if err := rows.Scan(&l.id, &l.venue, &l.entry, &l.code, &day); err != nil {
				return err
			}
			l.day = dateOf(day)
			out = append(out, l)
		}
		return rows.Err()
	}); err != nil {
		w.t.Fatalf("read the labels: %v", err)
	}
	return out
}

// cancelEntry is the plan entry a record's 'cancelled' step names (uuid.Nil: none).
func (w *leaveWorld) cancelEntry(record uuid.UUID) uuid.UUID {
	w.t.Helper()
	var entry *uuid.UUID
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT plan_entry_id FROM leave_steps WHERE tenant_id = $1 AND record_id = $2 AND step = 'cancelled'`,
			w.tenant, record).Scan(&entry)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}); err != nil {
		w.t.Fatalf("read the cancel step: %v", err)
	}
	if entry == nil {
		return uuid.Nil
	}
	return *entry
}

// annualAllowance writes days of annual allowance from 1 January of base's year.
func (w *leaveWorld) annualAllowance(person uuid.UUID, days int) {
	w.t.Helper()
	w.exec(`INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, $3, $4, $5)`,
		w.tenant, person, days, pgDay(workweek.Date{Year: w.base.Year, Month: time.January, Day: 1}), w.owner)
}

// gridOf is venue's own unit's grid of base's week through view.
func (w *leaveWorld) gridOf(p *shifts.Service, venue uuid.UUID, view permission.View, divisor int) map[uuid.UUID]shifts.GridPerson {
	w.t.Helper()
	ctx := context.Background()
	u := shifts.Unit{LocationID: venue}
	units, err := p.Units(ctx, w.tenant, permission.ViewAll())
	if err != nil {
		w.t.Fatalf("read the units: %v", err)
	}
	i := slices.IndexFunc(units, func(g shifts.GridUnit) bool { return g.Is(u) })
	if i < 0 {
		w.t.Fatalf("no unit %v", u)
	}
	g, err := p.Grid(ctx, shifts.GridQuery{TenantID: w.tenant, Unit: u, Week: workweek.WeekOf(w.base), View: view, CardView: view,
		Split: view.All(), Divisor: divisor}, units[i])
	if err != nil {
		w.t.Fatalf("read the grid: %v", err)
	}
	out := map[uuid.UUID]shifts.GridPerson{}
	for _, gp := range g.People {
		out[gp.ID] = gp
	}
	return out
}

// TestPlanDB_TheGatesReadWhatTheirCodeNeeds (LL-12, LL-13, LL-14; M17-23 choice 3): each code reads only what its
// gate needs -- annual (and unpaid, whose opening is annual's usage) the allowance rows, sick and maternity the punches
// and no allowance, the rest labels neither -- and the refusal each answers. Measured by the statements the leave half
// runs (a counter on its connection).
func TestPlanDB_TheGatesReadWhatTheirCodeNeeds(t *testing.T) {
	for _, c := range []struct {
		code        string
		entitlement bool
		punches     bool
		want        func(error) bool
	}{
		// LL-12: an allowance of 0 days; the refusal names the year's most days (0) and how many are held.
		{"annual", true, true, func(err error) bool {
			var a *AnnualPlanError
			return errors.As(err, &a) && a.Allowance == 0 && a.Used == 0 && errors.Is(err, ErrGate)
		}},
		{"unpaid", true, true, func(err error) bool {
			var g *GateError
			return errors.As(err, &g) && g.Reason == leaverules.ReasonUnpaidLocked
		}},
		// LL-13: sick and maternity need no allowance row.
		{"sick", false, true, func(err error) bool { return err == nil }},
		{"maternity", false, true, func(err error) bool { return err == nil }},
		// LL-14's second half: a rest label reads no limit at all -- accepted, or (Day Off, closed to a full-time
		// person) refused by the employment type, still without a read.
		{"weekly_off", false, false, func(err error) bool { return err == nil }},
		{"day_off", false, false, func(err error) bool { return planGate(err) == leaverules.ReasonNoDayOffForFullTime }},
	} {
		t.Run(c.code, func(t *testing.T) {
			w := newLeaveWorld(t)
			if c.code == "annual" {
				w.annualAllowance(w.employee, 0)
			}
			p := w.plan()
			ents := &unitReads{match: "-- name: ListLiveAnnualEntitlements"}
			punches := &unitReads{match: "-- name: ListLeavePunches"}
			w.svc.wrap = func(inner store.DBTX) store.DBTX { return punches.wrap(ents.wrap(inner)) }
			_, err := w.press(p, w.owner, w.employee, w.venueA, c.code, one(w.day(0)))
			w.svc.wrap = nil
			if !c.want(err) {
				t.Errorf("%s: %v", c.code, err)
			}
			if got := ents.n() > 0; got != c.entitlement {
				t.Errorf("%s read the allowance rows: %v, want %v", c.code, got, c.entitlement)
			}
			if got := punches.n() > 0; got != c.punches {
				t.Errorf("%s read the punches: %v, want %v", c.code, got, c.punches)
			}
		})
	}

	t.Run("LL-14: the limit counts planned and real days together", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(sickLimit(2))
		p := w.plan()
		w.record(rec{person: w.employee, code: "sick", from: w.day(3), to: w.day(3), born: "approved"})
		w.mustPress(p, w.owner, w.employee, w.venueA, "sick", one(w.day(0)))
		_, err := w.press(p, w.owner, w.employee, w.venueA, "sick", one(w.day(1)))
		if g := planGate(err); g != leaverules.ReasonSickLimit {
			t.Errorf("a third sick day of a two-day limit (one real, one planned): %v, want the sick limit", err)
		}
	})
}

// TestPlanDB_SH16_ALabelReplacesOnlyItsUnitsSlices (SH-16; M17-23 choices 1 and 5): unit A's label removes A's slice
// of the day and leaves B's; the label is the person's, so both grids carry it -- A's cell draws it (no slice of A),
// B's cell carries it beside B's slice (the template draws B's slice first).
func TestPlanDB_SH16_ALabelReplacesOnlyItsUnitsSlices(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	d := one(w.day(0))
	w.mustPress(p, w.owner, w.employee, w.venueA, "", d, nineToOne)
	w.mustPress(p, w.owner, w.employee, w.venueB, "", d, twoToSix)

	got := w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", d)
	if len(got.Removed) != 1 || len(got.Created) != 0 || len(got.Labelled) != 1 || len(got.Unlabelled) != 0 {
		t.Fatalf("the label wrote %+v, want A's one slice removed and one label", got)
	}
	a := w.gridOf(p, w.venueA, permission.ViewAll(), 0)[w.employee].Days[0]
	if a.Label != shifts.LabelWeeklyOff || len(a.Shifts) != 0 {
		t.Errorf("A's cell: label %q, %d slice(s); want the label alone", a.Label, len(a.Shifts))
	}
	b := w.gridOf(p, w.venueB, permission.ViewAll(), 0)[w.employee].Days[0]
	if len(b.Shifts) != 1 || b.Shifts[0] != twoToSix || b.Label != shifts.LabelWeeklyOff {
		t.Errorf("B's cell: %v and label %q; want B's slice kept and the person's label carried", b.Shifts, b.Label)
	}
}

// TestPlanDB_TheLabelsLifeOnTheRoster (M17-23 choice 1): the same label again changes nothing but the log; another
// label ends the first and writes the second under one parent; the slice arm -- slices or none -- ends the unit's label.
// Every leave row of the write names the write's parent entry, and the audit rows carry the origin and no type.
func TestPlanDB_TheLabelsLifeOnTheRoster(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	d := one(w.day(0))
	first := w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", d)
	if l := w.labels(w.employee); len(l) != 1 || l[0].code != "weekly_off" || l[0].entry != first.Entry || l[0].venue != w.venueA {
		t.Fatalf("the first label: %+v, want weekly_off at A under entry %s", l, first.Entry)
	}

	again := w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", d)
	if again.Entry == uuid.Nil || len(again.Labelled) != 0 || len(again.Unlabelled) != 0 {
		t.Errorf("the same label again: %+v, want a parent and no label row (unchanged)", again)
	}
	if l := w.labels(w.employee); len(l) != 1 || l[0].id != first.Labelled[0] {
		t.Errorf("the same label again changed the label: %+v", l)
	}

	other := w.mustPress(p, w.owner, w.employee, w.venueA, "sick", d)
	if len(other.Unlabelled) != 1 || other.Unlabelled[0] != first.Labelled[0] || len(other.Labelled) != 1 {
		t.Fatalf("another label: %+v, want the first ended and one new", other)
	}
	if e := w.cancelEntry(first.Labelled[0]); e != other.Entry {
		t.Errorf("the end names entry %s, want the write's %s", e, other.Entry)
	}
	if l := w.labels(w.employee); len(l) != 1 || l[0].code != "sick" || l[0].entry != other.Entry {
		t.Errorf("after another label: %+v, want sick under %s", l, other.Entry)
	}

	slice := w.mustPress(p, w.owner, w.employee, w.venueA, "", d, nineToOne)
	if len(slice.Unlabelled) != 1 || len(slice.Created) != 1 || len(w.labels(w.employee)) != 0 {
		t.Errorf("the slice arm: %+v, want the label ended and the slice written", slice)
	}
	w.mustPress(p, w.owner, w.employee, w.venueA, "sick", d)
	if clear := w.mustPress(p, w.owner, w.employee, w.venueA, "", d); len(clear.Unlabelled) != 1 || len(w.labels(w.employee)) != 0 {
		t.Errorf("an empty slice list: %+v, want the label ended", clear)
	}

	trail := w.trailDetails()
	if len(trail[ActionMarked]) != 3 || len(trail[ActionCancelled]) != 3 {
		t.Errorf("the trail: %d marked, %d cancelled; want 3 and 3", len(trail[ActionMarked]), len(trail[ActionCancelled]))
	}
	for action, details := range trail {
		for _, d := range details {
			if !strings.Contains(d, `"origin": "shift_plan"`) && !strings.Contains(d, `"origin":"shift_plan"`) {
				t.Errorf("%s detail without the plan's origin: %s", action, d)
			}
			for _, word := range []string{"weekly_off", "day_off", "sick", "annual", "maternity", "unpaid"} {
				if strings.Contains(d, word) {
					t.Errorf("%s detail names a type: %s", action, d)
				}
			}
		}
	}
}

// TestPlanDB_OneLiveRecordADay (M17-23 step 9; Q85 (a)): another unit's label is a 409 naming that unit and the date
// (and the label, the record being in view); real leave is a 409 of its own; the slice arm is accepted beside both and
// leaves them live.
func TestPlanDB_OneLiveRecordADay(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	w.mustPress(p, w.owner, w.employee, w.venueB, "weekly_off", one(w.day(0)))
	_, err := w.press(p, w.branchA, w.employee, w.venueA, "day_off", one(w.day(0)))
	var clash *LabelClashError
	if !errors.As(err, &clash) || clash.Venue != "Venue B" || clash.Department != "" || clash.Date != w.day(0) || clash.Code != leaverules.WeeklyOff {
		t.Errorf("another unit's label: %v (%+v), want the clash naming Venue B, the day and Weekly Off", err, clash)
	}
	work := w.record(rec{person: w.employee, code: "sick", from: w.day(1), to: w.day(1), born: "approved"})
	if _, err := w.press(p, w.branchA, w.employee, w.venueA, "day_off", one(w.day(1))); !errors.Is(err, ErrRealLeaveOnDay) {
		t.Errorf("a Work Hours record: %v, want ErrRealLeaveOnDay", err)
	}
	for _, day := range []int{0, 1} {
		if _, err := w.press(p, w.branchA, w.employee, w.venueA, "", one(w.day(day)), nineToOne); err != nil {
			t.Errorf("the slice arm beside day %d's leave: %v, want it accepted", day, err)
		}
	}
	if l := w.labels(w.employee); len(l) != 1 || l[0].venue != w.venueB {
		t.Errorf("B's label after A's slices: %+v, want it live", l)
	}
	if s := w.state(work); s != stateApproved {
		t.Errorf("the Work Hours record after A's slice: %q, want approved", s)
	}
	// Round 2: a label already SUBMITTED (a branch's Confirm of a crediting label is pending) is no longer planned and
	// takes the same 409 -- which is why the sentence names neither Work Hours nor an approval.
	w.mustPress(p, w.owner, w.employee, w.venueA, "sick", one(w.day(2)))
	var submitted uuid.UUID
	for _, l := range w.labels(w.employee) {
		if l.day == w.day(2) {
			submitted = l.id
		}
	}
	if st, err := w.svc.Confirm(context.Background(), w.as(w.branchA), submitted); err != nil || st != leaverules.Pending {
		t.Fatalf("PREMISE: A's branch submits the sick label: %v, %v; want pending", st, err)
	}
	if _, err := w.press(p, w.branchA, w.employee, w.venueA, "weekly_off", one(w.day(2))); !errors.Is(err, ErrRealLeaveOnDay) {
		t.Errorf("a submitted label: %v, want ErrRealLeaveOnDay", err)
	}
}

// TestPlanDB_TheOrder (the disclosure rule; M17-14's order with M17-23's steps 7-10): each step is measured with the
// later steps' forbidden information planted, so a reordering turns the answer into the later step's.
func TestPlanDB_TheOrder(t *testing.T) {
	t.Run("the plan lock before the leave half", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := w.plan()
		past := workweek.WeekAt(time.Now(), w.zone).Prev().Monday()
		w.record(rec{person: w.employee, code: "sick", from: past, to: past, born: "approved"})
		if _, err := w.press(p, w.owner, w.employee, w.venueA, "day_off", one(past)); !errors.Is(err, shifts.ErrWeekLocked) {
			t.Errorf("a locked week with real leave on the day: %v, want ErrWeekLocked", err)
		}
	})

	t.Run("the employment before the leave half", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := w.plan()
		gone := uuid.New()
		end := w.day(-3)
		w.person(gone, &w.venueA, "active", "full_time", &end)
		w.unit(gone, w.venueA, w.base.AddDays(-7*60))
		w.record(rec{person: gone, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		if _, err := w.press(p, w.owner, gone, w.venueA, "day_off", one(w.day(0))); !errors.Is(err, shifts.ErrOutsideEmployment) {
			t.Errorf("a day after the person left, with leave on it: %v, want the employment refusal", err)
		}
	})

	t.Run("the label's view before the conflicts; the slice arm is not refused", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := w.plan()
		// Readable by branch A (profile A) but homed at B this week: a cover person.
		cover := uuid.New()
		w.person(cover, &w.venueA, "active", "full_time", nil)
		w.unit(cover, w.venueA, w.base.AddDays(-7*60))
		w.unit(cover, w.venueB, w.base)
		w.record(rec{person: cover, code: "sick", from: w.day(1), to: w.day(1), born: "approved"})
		if _, err := w.press(p, w.branchA, cover, w.venueA, "day_off", one(w.day(1))); !errors.Is(err, ErrLabelOutOfView) {
			t.Errorf("branch A's label for a cover person, real leave on the day: %v, want ErrLabelOutOfView", err)
		}
		if _, err := w.press(p, w.branchA, cover, w.venueA, "", one(w.day(0)), nineToOne); err != nil {
			t.Errorf("CONTROL: branch A's slices for the cover person: %v", err)
		}
		if _, err := w.press(p, w.owner, cover, w.venueA, "day_off", one(w.day(1))); !errors.Is(err, ErrRealLeaveOnDay) {
			t.Errorf("CONTROL: the owner's label on the same day: %v, want ErrRealLeaveOnDay", err)
		}
	})

	t.Run("an out-of-scope unit is an unknown unit, before the leave half", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := w.plan()
		w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		_, outside := w.press(p, w.branchA, w.employee, w.venueB, "day_off", one(w.day(0)))
		_, unknown := w.press(p, w.branchA, w.employee, uuid.New(), "day_off", one(w.day(0)))
		if !errors.Is(outside, shifts.ErrUnknownUnit) || !errors.Is(unknown, shifts.ErrUnknownUnit) || outside.Error() != unknown.Error() {
			t.Errorf("unit B and no unit: %v and %v, want one ErrUnknownUnit", outside, unknown)
		}
	})

	t.Run("the conflicts before the gates", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(sickLimit(1))
		p := w.plan()
		w.record(rec{person: w.employee, code: "sick", from: w.day(3), to: w.day(3), born: "approved"})
		w.plannedAt(w.employee, "weekly_off", w.day(0), w.owner, w.venueB)
		if _, err := w.press(p, w.owner, w.employee, w.venueA, "sick", one(w.day(0))); !errors.Is(err, ErrLabelClash) {
			t.Errorf("a sick label over the limit on another unit's label: %v, want the clash", err)
		}
		if _, err := w.press(p, w.owner, w.employee, w.venueA, "sick", one(w.day(1))); planGate(err) != leaverules.ReasonSickLimit {
			t.Errorf("CONTROL: the next day: %v, want the sick limit", err)
		}
	})

	t.Run("a clash with a record out of view names no type", func(t *testing.T) {
		// Today's matrix makes this unreachable (a label's view and its clash's view are the same Monday home), so the
		// mark act is widened to reach it: the rule must hold by itself.
		w := newLeaveWorld(t)
		w.svc.matrix = func(a permission.Actor, act permission.Act, tg permission.Target) permission.Decision {
			if act == permission.ActLeaveMark {
				return permission.Decision{Allow: true}
			}
			return permission.Decide(a, act, tg)
		}
		p := w.plan()
		cover := uuid.New()
		w.person(cover, &w.venueA, "active", "full_time", nil)
		w.unit(cover, w.venueA, w.base.AddDays(-7*60))
		w.unit(cover, w.venueB, w.base)
		w.plannedAt(cover, "maternity", w.day(0), w.owner, w.venueB)
		_, err := w.press(p, w.branchA, cover, w.venueA, "day_off", one(w.day(0)))
		var clash *LabelClashError
		if !errors.As(err, &clash) || clash.Code != "" || clash.Venue != "Venue B" {
			t.Errorf("branch A's clash with B's out-of-view label: %v (%+v), want the clash without a type", err, clash)
		}
		_, err = w.press(p, w.owner, cover, w.venueA, "day_off", one(w.day(0)))
		if !errors.As(err, &clash) || clash.Code != leaverules.Maternity {
			t.Errorf("CONTROL: the owner's clash: %v, want the type named", err)
		}
	})
}

// TestPlanDB_TheWithheldRuleAndTheAnnualCounter (M17-22 round 3; M17-23 step 10): a branch's limit refusal is the
// neutral one whatever the records are -- here every counted record is in its view; annual stays typed for every
// reader (the named cost), with the year's most days and how many it holds.
func TestPlanDB_TheWithheldRuleAndTheAnnualCounter(t *testing.T) {
	w := newLeaveWorld(t)
	w.types(sickLimit(1))
	w.annualAllowance(w.employee, 1)
	p := w.plan()
	w.record(rec{person: w.employee, code: "sick", from: w.day(3), to: w.day(3), born: "approved"})
	_, branch := w.press(p, w.branchA, w.employee, w.venueA, "sick", one(w.day(0)))
	_, owner := w.press(p, w.owner, w.employee, w.venueA, "sick", one(w.day(0)))
	if !errors.Is(branch, ErrGateWithheld) || planGate(owner) != leaverules.ReasonSickLimit {
		t.Errorf("the sick limit: branch %v, owner %v; want withheld and typed", branch, owner)
	}
	w.planned(w.employee, "annual", w.day(4), w.owner)
	for _, admin := range []uuid.UUID{w.branchA, w.owner} {
		_, err := w.press(p, admin, w.employee, w.venueA, "annual", one(w.day(1)))
		var a *AnnualPlanError
		if !errors.As(err, &a) || a.Year != w.day(1).Year || a.Allowance != 1 || a.Used != 1 {
			t.Errorf("a second annual day of one: %v (%+v), want the typed counter", err, a)
		}
	}
}

// TestPlanDB_Q92a (Q92 (a)): a countable punch on a planned annual day takes it out of the counter -- the next label
// fits the allowance it filled; without the punch it does not.
func TestPlanDB_Q92a(t *testing.T) {
	for _, punched := range []bool{true, false} {
		w := newLeaveWorld(t)
		w.annualAllowance(w.employee, 1)
		p := w.plan()
		w.planned(w.employee, "annual", w.day(1), w.owner)
		if punched {
			w.punch(punchRow{person: w.employee, venue: w.venueA, at: w.at(w.day(1)), verdict: "ok"})
		}
		_, err := w.press(p, w.owner, w.employee, w.venueA, "annual", one(w.day(0)))
		if punched && err != nil {
			t.Errorf("the punched day counted: %v", err)
		}
		var a *AnnualPlanError
		if !punched && !errors.As(err, &a) {
			t.Errorf("CONTROL: without the punch: %v, want the annual counter", err)
		}
	}
}

// TestPlanDB_ALinkedManagersOwnLabel (ADR 0037; M17-23 step 8): a linked manager's own planned label is written --
// a plan is gross -- and its Confirm is refused (M17-22's own-row rule).
func TestPlanDB_ALinkedManagersOwnLabel(t *testing.T) {
	w := newLeaveWorld(t)
	w.link(w.employee, w.branchA)
	p := w.plan()
	got, err := w.press(p, w.branchA, w.employee, w.venueA, "weekly_off", one(w.day(0)))
	if err != nil || len(got.Labelled) != 1 {
		t.Fatalf("the linked manager's own label: %v (%+v), want it written", err, got)
	}
	if _, err := w.svc.Confirm(context.Background(), w.as(w.branchA), got.Labelled[0]); !errors.Is(err, ErrOwnRow) {
		t.Errorf("the linked manager's Confirm of it: %v, want ErrOwnRow", err)
	}
}

// TestPlanDB_TwoUnitsLabelOneDay (-race; the locks): two units label the same person's day at once -- exactly one
// writes, the other is the 409 naming the first's unit.
func TestPlanDB_TwoUnitsLabelOneDay(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	venues := []uuid.UUID{w.venueA, w.venueB}
	errs := make([]error, len(venues))
	var wg sync.WaitGroup
	for i, v := range venues {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = w.press(p, w.owner, w.employee, v, "weekly_off", one(w.day(0)))
		}()
	}
	wg.Wait()
	ok, clashes := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrLabelClash):
			clashes++
		default:
			t.Errorf("an unexpected answer: %v", err)
		}
	}
	if ok != 1 || clashes != 1 || len(w.labels(w.employee)) != 1 {
		t.Errorf("%d written, %d clashes, %d live labels; want one of each", ok, clashes, len(w.labels(w.employee)))
	}
}

// TestPlanDB_TheGridReadsTheRecords (M17-23 choice 4): the reader opens every live record onto its days -- either
// origin, any live state -- and draws nothing for a cancelled or rejected one.
func TestPlanDB_TheGridReadsTheRecords(t *testing.T) {
	w := newLeaveWorld(t)
	w.annualAllowance(w.employee, 5)
	p := w.plan()
	w.mustPress(p, w.owner, w.employee, w.venueA, "annual", one(w.day(0)))
	w.record(rec{person: w.employee, code: "sick", from: w.day(1), to: w.day(2), born: "approved"})
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(3)))
	w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(3)))
	rejected := w.record(rec{person: w.employee, code: "maternity", from: w.day(4), to: w.day(4), born: "pending"})
	w.step(rejected, "rejected", w.owner)
	w.record(rec{person: w.employee, code: "day_off", from: w.day(5), to: w.day(5), born: "pending"})

	var got []shifts.DayLabel
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		got, err = w.svc.DayLabels(ctx, tx, w.tenant, permission.ViewAll(), []uuid.UUID{w.employee}, workweek.WeekOf(w.base).Range())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := []shifts.DayLabel{
		{EmployeeID: w.employee, Day: w.day(0), Kind: shifts.LabelAnnual, Class: shiftplan.PaidLeave, Annual: true},
		{EmployeeID: w.employee, Day: w.day(1), Kind: shifts.LabelSick, Class: shiftplan.PaidLeave},
		{EmployeeID: w.employee, Day: w.day(2), Kind: shifts.LabelSick, Class: shiftplan.PaidLeave},
		// Pending: the record is born pending (M17-34's ⏳ on the grid reads it).
		{EmployeeID: w.employee, Day: w.day(5), Kind: shifts.LabelDayOff, Class: shiftplan.RestOrUnpaid, Pending: true},
	}
	slices.SortFunc(got, func(a, b shifts.DayLabel) int { return a.Day.Compare(b.Day) })
	if !slices.Equal(got, want) {
		t.Errorf("the labels:\n got %+v\nwant %+v", got, want)
	}
}

// TestPlanDB_ALimitedVisitorCarriesNoLabel (the real reader's twin of shifts'
// TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract): a visitor homed at B, with a sick label at B, draws no label
// on A's grid through A's view; head office's grid draws it.
func TestPlanDB_ALimitedVisitorCarriesNoLabel(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	guest := uuid.New()
	w.person(guest, &w.venueB, "active", "full_time", nil)
	w.unit(guest, w.venueB, w.base.AddDays(-7*60))
	w.mustPress(p, w.owner, guest, w.venueB, "sick", one(w.day(0)))
	w.mustPress(p, w.owner, guest, w.venueA, "", one(w.day(2)), nineToOne)

	branch := w.gridOf(p, w.venueA, permission.ViewOf(w.venueA), 0)[guest]
	if !branch.Limited {
		t.Fatalf("PREMISE: the visitor is not limited on A's grid: %+v", branch)
	}
	for i, d := range branch.Days {
		if d.Label != "" {
			t.Errorf("the limited visitor's day %d draws %q", i, d.Label)
		}
	}
	if head := w.gridOf(p, w.venueA, permission.ViewAll(), 0)[guest]; head.Days[0].Label != shifts.LabelSick {
		t.Errorf("CONTROL: head office's grid: %q, want the sick label", head.Days[0].Label)
	}
}

// TestPlanDB_TheDivisorSplitsTheContract (M17-23 choice 6; Ç7): a 48 h week with one paid leave label owes 48 h less
// one leave day -- 411 minutes with the business's divisor 7 (2880 / 7), 480 with the preset's 6.
func TestPlanDB_TheDivisorSplitsTheContract(t *testing.T) {
	w := newLeaveWorld(t)
	w.annualAllowance(w.employee, 5)
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE employees SET fixed_hours = 48 WHERE tenant_id = $1 AND id = $2`, w.tenant, w.employee)
		return err
	}); err != nil {
		t.Fatalf("fixture contract: %v", err)
	}
	w.exec(`INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit) VALUES ($1, 7, 1, 24, 3, false)`, w.tenant)
	p := w.plan()
	w.mustPress(p, w.owner, w.employee, w.venueA, "", []workweek.Date{w.day(1), w.day(2), w.day(3), w.day(4), w.day(5), w.day(6)}, nineToFive)
	w.mustPress(p, w.owner, w.employee, w.venueA, "annual", one(w.day(0)))

	divisor, err := w.svc.LeaveDivisor(context.Background(), w.tenant)
	if err != nil || divisor != 7 {
		t.Fatalf("the business's divisor: %d, %v; want 7", divisor, err)
	}
	for _, c := range []struct{ divisor, fixed, overtime int64 }{{7, 2880 - 411, 411}, {6, 2880 - 480, 480}} {
		got := w.gridOf(p, w.venueA, permission.ViewAll(), int(c.divisor))[w.employee]
		if !got.Contract || got.Fixed != c.fixed || got.Overtime != c.overtime {
			t.Errorf("divisor %d: fixed %d, overtime %d; want %d and %d", c.divisor, got.Fixed, got.Overtime, c.fixed, c.overtime)
		}
	}
}

// TestPlanDB_TheLogsLabelLines (M17-23 choice 7): the plan log carries an entry's label lines; the type shows only for
// a record in the reader's view (the person's Monday home), else the line has no label.
func TestPlanDB_TheLogsLabelLines(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	first := w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(0)))
	second := w.mustPress(p, w.owner, w.employee, w.venueA, "sick", one(w.day(0)))

	read := func(view permission.View) map[uuid.UUID][]shifts.LogLabel {
		t.Helper()
		entries, _, err := p.Log(context.Background(), w.tenant, shifts.LogFilter{View: view,
			From: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatalf("read the log: %v", err)
		}
		out := map[uuid.UUID][]shifts.LogLabel{}
		for _, e := range entries {
			out[e.ID] = e.Labels
		}
		return out
	}
	all := read(permission.ViewAll())
	if l := all[first.Entry]; len(l) != 1 || l[0].Kind != shifts.LogLabelMarked || l[0].Label != shifts.LabelWeeklyOff || l[0].Day != w.day(0) {
		t.Errorf("the first entry's lines: %+v, want Marked Weekly Off", l)
	}
	l := all[second.Entry]
	if len(l) != 2 || l[0].Kind != shifts.LogLabelMarked || l[0].Label != shifts.LabelSick ||
		l[1].Kind != shifts.LogLabelRemoved || l[1].Label != shifts.LabelWeeklyOff {
		t.Errorf("the second entry's lines: %+v, want Marked Sick Leave then Removed Weekly Off", l)
	}

	// The entries are A's; a reader whose view holds A's unit but not the person's home: move the person's home to B
	// from base, so the records' Monday home is out of A's view.
	w.unit(w.employee, w.venueB, w.base)
	for _, lines := range read(permission.ViewOf(w.venueA)) {
		for _, line := range lines {
			if line.Label != "" {
				t.Errorf("a line out of view names %q", line.Label)
			}
		}
	}
	if got := read(permission.ViewOf(w.venueA))[second.Entry]; len(got) != 2 {
		t.Errorf("CONTROL: A's view keeps the lines: %+v", got)
	}
}

// TestLabelOf_IsLeaverulesClassOf: the grid's one mapping covers the closed six exactly, each code's kind is its own
// word, and the class is leaverules.ClassOf's folded onto shiftplan's two.
func TestLabelOf_IsLeaverulesClassOf(t *testing.T) {
	var codes []string
	for c := range labelOf {
		codes = append(codes, string(c))
	}
	var kinds []string
	for _, k := range shifts.LabelKinds() {
		kinds = append(kinds, string(k))
	}
	var want []string
	for _, c := range leaverules.Codes() {
		want = append(want, string(c))
	}
	slices.Sort(codes)
	slices.Sort(kinds)
	slices.Sort(want)
	if !slices.Equal(codes, want) || !slices.Equal(kinds, want) {
		t.Errorf("the mapping's codes %v, the grid's kinds %v; want %v", codes, kinds, want)
	}
	for c, l := range labelOf {
		class, ok := leaverules.ClassOf(c)
		folded := shiftplan.RestOrUnpaid
		if class == leaverules.PaidLeave {
			folded = shiftplan.PaidLeave
		}
		if !ok || l.class != folded || string(l.kind) != string(c) || l.annual != (c == leaverules.Annual) {
			t.Errorf("%s maps to %+v; ClassOf says %v", c, l, class)
		}
	}
}

// TestPlanDB_ARecordOutOfViewIsNotDrawn (round 2, security; M17-20's record view): a sick record from Friday of last
// week to Tuesday of this week, the person Moved from B to A at this week's Monday. A's branch draws the person in full
// this week, but the record touches last week, whose home was B: out of A's view over its days, it is not drawn at all
// -- by the grid or by the reader. CONTROLS: head office's grid draws it typed; a record of this week only is drawn on
// A's branch grid. MUTATION: drop DayLabels' viewShows filter and the branch grid draws "sick" on Monday and Tuesday.
func TestPlanDB_ARecordOutOfViewIsNotDrawn(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	mover := uuid.New()
	w.person(mover, &w.venueA, "active", "full_time", nil)
	w.unit(mover, w.venueB, w.base.AddDays(-7*60))
	w.unit(mover, w.venueA, w.base)
	w.record(rec{person: mover, code: "sick", from: w.day(-3), to: w.day(1), born: "approved"})
	w.record(rec{person: mover, code: "weekly_off", from: w.day(4), to: w.day(4), born: "approved"})

	branch, ok := w.gridOf(p, w.venueA, permission.ViewOf(w.venueA), 0)[mover]
	if !ok || branch.Limited || len(branch.Days) != 7 {
		t.Fatalf("PREMISE: the mover is not drawn in full on A's branch grid: %+v", branch)
	}
	for i, want := range []shifts.LabelKind{"", "", "", "", shifts.LabelWeeklyOff, "", ""} {
		if branch.Days[i].Label != want {
			t.Errorf("A's branch grid, day %d: %q, want %q", i, branch.Days[i].Label, want)
		}
	}
	head := w.gridOf(p, w.venueA, permission.ViewAll(), 0)[mover]
	if head.Days[0].Label != shifts.LabelSick || head.Days[1].Label != shifts.LabelSick || head.Days[4].Label != shifts.LabelWeeklyOff {
		t.Errorf("CONTROL: head office's grid draws %q, %q, %q; want sick, sick, weekly_off",
			head.Days[0].Label, head.Days[1].Label, head.Days[4].Label)
	}
	var got []shifts.DayLabel
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		got, err = w.svc.DayLabels(ctx, tx, w.tenant, permission.ViewOf(w.venueA), []uuid.UUID{mover}, workweek.WeekOf(w.base).Range())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Day != w.day(4) || got[0].Kind != shifts.LabelWeeklyOff {
		t.Errorf("the reader through A's view: %+v, want only the weekly off of day 4", got)
	}
}

// TestPlanDB_TheSliceArmWaitsForTheLeaveLock (round 2, R2): the slice arm takes the person's 'leave:' lock too -- it
// can cancel a label, so it must not interleave with M17-22's writers, which take only 'leave:'. Another transaction
// holds the key; the slice-arm press waits until it is released, then writes. MUTATION: skip LockPerson on the slice
// arm and the press returns while the key is held.
func TestPlanDB_TheSliceArmWaitsForTheLeaveLock(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	held, release := make(chan struct{}), make(chan struct{})
	holder := make(chan error, 1)
	go func() {
		holder <- w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('leave:' || $1::text || ':' || $2::text, 0))`,
				w.tenant.String(), w.employee.String()); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-holder:
		t.Fatalf("PREMISE: hold the person's 'leave:' key: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToOne)
		done <- err
	}()
	select {
	case err := <-done:
		close(release)
		<-holder
		t.Fatalf("the slice arm returned (%v) while another transaction held the person's 'leave:' key", err)
	case <-time.After(750 * time.Millisecond):
	}
	close(release)
	if err := <-holder; err != nil {
		t.Fatalf("the holder: %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("the slice arm after the release: %v", err)
	}
}

// TestPlanDB_TheLabelArmAndMarkRace (-race; round 2, R2): a label press and M17-22's Mark on the same person's day at
// once. The 'leave:' lock puts them one after the other (TwoUnitsLabelOneDay's two presses are serialised earlier, by
// 'shift-plan:'), so the loser reads the winner's record under the lock and answers in its own words -- the press
// ErrRealLeaveOnDay (Mark's record is not planned), Mark the typed *OverlapError (the label is) -- never 00144's TL001
// belt, which Refusal maps to a bare ErrOverlap. Five rounds, a day each. POSITIVE EVIDENCE, NOT A MUTATION TEST: the
// label arm takes 'leave:' twice (ReplaceDays -> LockPerson, PlanDays -> lockPerson) and 00144's belts take it again at
// the INSERT, so no single removal reaches the belt.
func TestPlanDB_TheLabelArmAndMarkRace(t *testing.T) {
	w := newLeaveWorld(t)
	w.annualAllowance(w.employee, 10)
	p := w.plan()
	for i := range 5 {
		d := w.day(i)
		var pressErr, markErr error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, pressErr = w.press(p, w.owner, w.employee, w.venueA, "annual", one(d))
		}()
		go func() {
			defer wg.Done()
			<-start
			_, markErr = w.mark(w.owner, w.employee, "annual", d, d)
		}()
		close(start)
		wg.Wait()
		var overlap *OverlapError
		switch {
		case pressErr == nil && errors.As(markErr, &overlap) && overlap.Code == leaverules.Annual:
		case markErr == nil && errors.Is(pressErr, ErrRealLeaveOnDay):
		default:
			t.Errorf("day %s: the press %v, Mark %v; want one written and the other's own answer", d, pressErr, markErr)
		}
	}
}
