package leave

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestMarkDB_TheOrder (M17-22 choice 2; the disclosure rule): every step measured alone, each with its positive
// control.
func TestMarkDB_TheOrder(t *testing.T) {
	w := newLeaveWorld(t)

	// A person homed at B (profile and unit): out of branch A's scope.
	atB := uuid.New()
	w.person(atB, &w.venueB, "active", "full_time", nil)
	w.unit(atB, w.venueB, w.base.AddDays(-7*60))

	t.Run("an unknown person and an out-of-scope profile get the same 404", func(t *testing.T) {
		_, unknown := w.mark(w.branchA, uuid.New(), "annual", w.day(0), w.day(0))
		_, outside := w.mark(w.branchA, atB, "annual", w.day(0), w.day(0))
		wantIs(t, unknown, ErrUnknownPerson, "an unknown person")
		wantIs(t, outside, ErrUnknownPerson, "a person homed out of scope")
		if unknown.Error() != outside.Error() {
			t.Errorf("the two answers differ: %q and %q", unknown, outside)
		}
		// CONTROL: branch B reaches the same person.
		if _, err := w.mark(w.branchB, atB, "weekly_off", w.day(0), w.day(0)); err != nil {
			t.Errorf("CONTROL: branch B marks its own person: %v", err)
		}
	})

	t.Run("an over-long range is 400 before the person is read", func(t *testing.T) {
		_, err := w.mark(w.owner, uuid.New(), "annual", w.day(0), w.day(366))
		wantIs(t, err, ErrInvalid, "367 days for an unknown person")
		// CONTROL: 366 days is the boundary, and the unknown person is then told.
		_, err = w.mark(w.owner, uuid.New(), "annual", w.day(0), w.day(365))
		wantIs(t, err, ErrUnknownPerson, "366 days for an unknown person")
	})

	t.Run("a type that is off is 400 before the person is read", func(t *testing.T) {
		off := newLeaveWorld(t)
		off.types(func(code string) (bool, bool, any, any) {
			active, approval, full, half := preset(code)
			if code == "unpaid" {
				active = false
			}
			return active, approval, full, half
		})
		_, err := off.mark(off.owner, uuid.New(), "unpaid", off.day(0), off.day(0))
		wantIs(t, err, ErrTypeOff, "unpaid turned off, an unknown person")
		// CONTROL: an open type for the same unknown person reaches the person.
		_, err = off.mark(off.owner, uuid.New(), "annual", off.day(0), off.day(0))
		wantIs(t, err, ErrUnknownPerson, "annual, an unknown person")
	})

	t.Run("a readable archived person is 409, outside employment 409 with the date", func(t *testing.T) {
		archived := uuid.New()
		w.person(archived, &w.venueA, "deactivated", "full_time", nil)
		w.unit(archived, w.venueA, w.base.AddDays(-7*60))
		_, err := w.mark(w.branchA, archived, "annual", w.day(1), w.day(1))
		wantIs(t, err, ErrArchived, "archived, readable")
		// CONTROL: the same archived person homed out of scope is the one 404.
		hidden := uuid.New()
		w.person(hidden, &w.venueB, "deactivated", "full_time", nil)
		_, err = w.mark(w.branchA, hidden, "annual", w.day(1), w.day(1))
		wantIs(t, err, ErrUnknownPerson, "archived, not readable")

		leaver := uuid.New()
		last := w.day(2)
		w.person(leaver, &w.venueA, "active", "full_time", &last)
		w.unit(leaver, w.venueA, w.base.AddDays(-7*60))
		_, err = w.mark(w.branchA, leaver, "annual", w.day(3), w.day(3))
		var e *EmploymentError
		if !errors.As(err, &e) || e.Date != w.day(3) {
			t.Errorf("a day after the termination: %v, want the EmploymentError of %s", err, w.day(3))
		}
	})

	t.Run("a readable person whose unit is out of scope on a day is 403, dateless", func(t *testing.T) {
		moved := uuid.New()
		w.person(moved, &w.venueA, "active", "full_time", nil)
		w.unit(moved, w.venueA, w.base.AddDays(-7*60))
		w.unit(moved, w.venueB, w.base.AddDays(7)) // B from the week after base
		_, err := w.mark(w.branchA, moved, "annual", w.day(7), w.day(7))
		wantIs(t, err, ErrDaysOutOfView, "a day in B's week")
		if err != nil && err.Error() != ErrDaysOutOfView.Error() {
			t.Errorf("the answer carries more than the sentinel: %q", err)
		}
		// CONTROL: the A week alone passes.
		if _, err := w.mark(w.branchA, moved, "weekly_off", w.day(6), w.day(6)); err != nil {
			t.Errorf("CONTROL: the A week: %v", err)
		}
	})
}

// TestMarkDB_PunchesOnTheDay (step 7, third eye O4 and O2): the set that refuses a day.
func TestMarkDB_PunchesOnTheDay(t *testing.T) {
	w := newLeaveWorld(t)
	cases := []struct {
		name  string
		row   punchRow
		block bool
	}{
		{"ok", punchRow{verdict: "ok"}, true},
		{"a pending flag", punchRow{verdict: "flag"}, true},
		{"an approved flag", punchRow{verdict: "flag", review: "approved"}, true},
		{"a manual row", punchRow{verdict: "ok", channel: "manual"}, true},
		{"a punch at a venue out of the marker's scope", punchRow{verdict: "ok", venue: w.venueB}, true},
		{"a rejected flag", punchRow{verdict: "flag", review: "rejected"}, false},
		{"reject", punchRow{verdict: "reject"}, false},
		{"ignored", punchRow{verdict: "ignored"}, false},
		{"practice", punchRow{verdict: "ok", practice: true}, false},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := w.day(i * 7) // a week each: no gate (the weekly-off cap) meets another case
			row := c.row
			row.person, row.at = w.employee, w.at(d)
			if row.venue == uuid.Nil {
				row.venue = w.venueA
			}
			w.punch(row)
			before := w.recordCount()
			_, err := w.mark(w.branchA, w.employee, "weekly_off", d, d)
			if c.block {
				wantIs(t, err, ErrPunchesOnDay, c.name)
				if after := w.recordCount(); after != before {
					t.Errorf("the refused mark wrote %d record(s)", after-before)
				}
				if err != nil && err.Error() != ErrPunchesOnDay.Error() {
					t.Errorf("the 409 carries more than the sentinel: %q", err)
				}
			} else if err != nil {
				t.Errorf("%s: %v, want the day marked", c.name, err)
			}
		})
	}

	t.Run("a night checkout belongs to its business day", func(t *testing.T) {
		d := w.day(70)
		start := workweek.StartOfDay(d, w.zone).Add(5 * time.Hour)
		// 02:00 of the next calendar day, its business day d's.
		w.punch(punchRow{person: w.employee, venue: w.venueA, at: workweek.StartOfDay(d.AddDays(1), w.zone).Add(2 * time.Hour), verdict: "ok", dayStart: &start})
		_, err := w.mark(w.branchA, w.employee, "weekly_off", d, d)
		wantIs(t, err, ErrPunchesOnDay, "the business day")
		if _, err := w.mark(w.branchA, w.employee, "weekly_off", d.AddDays(1), d.AddDays(1)); err != nil {
			t.Errorf("the calendar day after: %v, want it marked", err)
		}
		// A row without a business day falls on its local calendar day.
		e := w.day(77)
		w.punch(punchRow{person: w.employee, venue: w.venueA, at: workweek.StartOfDay(e, w.zone).Add(30 * time.Minute), verdict: "flag"})
		_, err = w.mark(w.branchA, w.employee, "weekly_off", e, e)
		wantIs(t, err, ErrPunchesOnDay, "a NULL business day at 00:30 local")
	})
}

// TestMarkDB_Overlap (step 8; second round D2).
func TestMarkDB_Overlap(t *testing.T) {
	w := newLeaveWorld(t)
	for i, born := range []string{"planned", "pending", "approved"} {
		t.Run(born, func(t *testing.T) {
			d := w.day(i)
			if born == "planned" {
				w.planned(w.employee, "sick", d, w.owner)
			} else {
				w.record(rec{person: w.employee, code: "sick", from: d, to: d, born: born})
			}
			_, err := w.mark(w.branchA, w.employee, "weekly_off", d, d)
			var o *OverlapError
			if !errors.As(err, &o) || o.Code != leaverules.Sick {
				t.Errorf("%s: %v, want the OverlapError naming sick", born, err)
			}
		})
	}

	t.Run("a range reaching out of the view is named by no type", func(t *testing.T) {
		moved := uuid.New()
		w.person(moved, &w.venueA, "active", "full_time", nil)
		w.unit(moved, w.venueA, w.base.AddDays(-7*60))
		w.unit(moved, w.venueB, w.base.AddDays(14))
		w.record(rec{person: moved, code: "sick", from: w.day(12), to: w.day(15), born: "approved"})
		_, err := w.mark(w.branchA, moved, "weekly_off", w.day(12), w.day(12))
		var o *OverlapError
		if errors.As(err, &o) || !errors.Is(err, ErrOverlap) {
			t.Errorf("an overlap partly out of view: %v, want the typeless ErrOverlap", err)
		}
		// CONTROL: head office sees the whole range and is told the type.
		_, err = w.mark(w.head, moved, "weekly_off", w.day(12), w.day(12))
		if !errors.As(err, &o) {
			t.Errorf("CONTROL: head office: %v, want the named overlap", err)
		}
	})

	t.Run("rejected and cancelled records do not overlap", func(t *testing.T) {
		for i, end := range []string{"rejected", "cancelled"} {
			d := w.day(21 + i)
			id := w.record(rec{person: w.employee, code: "sick", from: d, to: d, born: "pending", by: w.branchA})
			w.step(id, end, w.owner)
			if _, err := w.mark(w.branchA, w.employee, "weekly_off", d, d); err != nil {
				t.Errorf("over a %s record: %v", end, err)
			}
		}
	})
}

// TestMarkDB_BirthStatus (choice 7, Q90 (b)) end to end: the table test is birth_test.go.
func TestMarkDB_BirthStatus(t *testing.T) {
	w := newLeaveWorld(t)
	cases := []struct {
		who  uuid.UUID
		code string
		want leaverules.Status
	}{
		{w.branchA, "annual", leaverules.Pending},
		{w.branchA, "sick", leaverules.Pending},
		{w.branchA, "weekly_off", leaverules.Approved},
		{w.head, "annual", leaverules.Approved},
		{w.owner, "sick", leaverules.Approved},
	}
	for i, c := range cases {
		got := w.mustMark(c.who, w.employee, c.code, w.day(7*i))
		if got.Status != c.want {
			t.Errorf("case %d (%s): born %v, want %v", i, c.code, got.Status, c.want)
		}
		if s := w.state(got.RecordID); s != statusWord(c.want) {
			t.Errorf("case %d: the database's state %q, want %q", i, s, statusWord(c.want))
		}
	}

	t.Run("requires_approval on: head office's write is pending too", func(t *testing.T) {
		r := newLeaveWorld(t)
		r.types(func(code string) (bool, bool, any, any) {
			active, _, full, half := preset(code)
			return active, code == "annual", full, half
		})
		if got := r.mustMark(r.head, r.employee, "annual", r.day(0)); got.Status != leaverules.Pending {
			t.Errorf("head office's annual with approval required: %v, want pending", got.Status)
		}
	})
}

// TestMarkDB_Gates (step 9, the Actual side).
func TestMarkDB_Gates(t *testing.T) {
	gateOf := func(err error) leaverules.Reason {
		var g *GateError
		if errors.As(err, &g) {
			return g.Reason
		}
		return leaverules.NoReason
	}

	t.Run("the employment type", func(t *testing.T) {
		w := newLeaveWorld(t)
		for _, c := range []struct {
			typ, code string
			want      leaverules.Reason
		}{
			{"part_time", "annual", leaverules.ReasonOnlyDayOff},
			{"probation", "sick", leaverules.ReasonOnlyDayOff},
			{"full_time", "day_off", leaverules.ReasonNoDayOffForFullTime},
			{"", "annual", leaverules.ReasonNoEmploymentType},
		} {
			p := uuid.New()
			w.person(p, &w.venueA, "active", c.typ, nil)
			_, err := w.mark(w.owner, p, c.code, w.day(0), w.day(0))
			if got := gateOf(err); got != c.want {
				t.Errorf("%q x %s: %v, want %v", c.typ, c.code, err, c.want)
			}
		}
		// CONTROL: part time takes Day Off.
		p := uuid.New()
		w.person(p, &w.venueA, "active", "part_time", nil)
		if _, err := w.mark(w.owner, p, "day_off", w.day(0), w.day(0)); err != nil {
			t.Errorf("CONTROL: part time's Day Off: %v", err)
		}
	})

	t.Run("the weekly-off cap counts every weekly off of the week, in every unit", func(t *testing.T) {
		w := newLeaveWorld(t)
		// The person's home unit is venue A. One weekly off the plan gave at venue B -- another unit, where the person
		// was planned as a visitor -- confirmed to pending (pending counts on the actual side, planned does not), and
		// one marked in Work Hours, approved.
		visit := w.plannedAt(w.employee, "weekly_off", w.day(0), w.owner, w.venueB)
		w.step(visit, "submitted", w.owner)
		w.record(rec{person: w.employee, code: "weekly_off", from: w.day(1), to: w.day(1), born: "approved"})
		_, err := w.mark(w.owner, w.employee, "weekly_off", w.day(2), w.day(2))
		if got := gateOf(err); got != leaverules.ReasonWeeklyOffCap {
			t.Errorf("a third weekly off: %v, want the cap", err)
		}
		// CONTROL: the next week is free.
		if _, err := w.mark(w.owner, w.employee, "weekly_off", w.day(7), w.day(7)); err != nil {
			t.Errorf("CONTROL: next week: %v", err)
		}
	})

	t.Run("the single annual counter counts a planned label", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.exec(`INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 1, $3, $4)`,
			w.tenant, w.employee, pgDay(workweek.Date{Year: w.base.Year, Month: time.January, Day: 1}), w.owner)
		w.planned(w.employee, "annual", w.day(0), w.owner)
		_, err := w.mark(w.owner, w.employee, "annual", w.day(1), w.day(1))
		if got := gateOf(err); got != leaverules.ReasonAnnualUsedUp {
			t.Errorf("a second annual day of a one-day allowance: %v, want used up", err)
		}
		// Unpaid opens once annual leave is used up.
		if _, err := w.mark(w.owner, w.employee, "unpaid", w.day(1), w.day(1)); err != nil {
			t.Errorf("unpaid after annual is used up: %v", err)
		}
	})

	t.Run("unpaid is locked until a condition opens it", func(t *testing.T) {
		w := newLeaveWorld(t)
		_, err := w.mark(w.owner, w.employee, "unpaid", w.day(0), w.day(0))
		if got := gateOf(err); got != leaverules.ReasonUnpaidLocked {
			t.Errorf("unpaid with annual left: %v, want locked", err)
		}
		// The other condition: the sick limit blocks the day.
		s := newLeaveWorld(t)
		s.types(sickLimit(1))
		s.record(rec{person: s.employee, code: "sick", from: s.day(0), to: s.day(0), born: "approved"})
		if _, err := s.mark(s.owner, s.employee, "unpaid", s.day(1), s.day(1)); err != nil {
			t.Errorf("unpaid once the sick limit blocks the day: %v", err)
		}
	})

	t.Run("the sick limit counts pending and approved, not planned", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(sickLimit(2))
		w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		w.planned(w.employee, "sick", w.day(1), w.owner)
		// Planned does not count: the second day of two is open.
		if _, err := w.mark(w.owner, w.employee, "sick", w.day(2), w.day(2)); err != nil {
			t.Fatalf("the second counted sick day: %v", err)
		}
		_, err := w.mark(w.owner, w.employee, "sick", w.day(3), w.day(3))
		if got := gateOf(err); got != leaverules.ReasonSickLimit {
			t.Errorf("a third counted sick day: %v, want the sick limit", err)
		}
	})

	t.Run("a backdated day that pushes a later one out is refused", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(sickLimit(1))
		w.record(rec{person: w.employee, code: "sick", from: w.day(10), to: w.day(10), born: "approved"})
		_, err := w.mark(w.owner, w.employee, "sick", w.day(3), w.day(3))
		if got := gateOf(err); got != leaverules.ReasonSickLimit {
			t.Errorf("a backdated sick day before the full one: %v, want the sick limit (LL-09)", err)
		}
	})
}

// TestMarkDB_ABranchMarksOneDay (M17-22 round 3, security hardening): a reader who is not head office marks one day --
// a range is ErrInvalid before anything of the person is read, so an unknown person, a person homed out of scope and
// the branch's own person get the same answer; head office marks a range (CONTROL), and so does the branch one day.
func TestMarkDB_ABranchMarksOneDay(t *testing.T) {
	w := newLeaveWorld(t)
	atB := uuid.New()
	w.person(atB, &w.venueB, "active", "full_time", nil)
	w.unit(atB, w.venueB, w.base.AddDays(-7*60))
	before := w.recordCount()
	var answers []error
	for _, p := range []uuid.UUID{w.employee, uuid.New(), atB} {
		_, err := w.mark(w.branchA, p, "sick", w.day(0), w.day(1))
		wantIs(t, err, ErrInvalid, "branch A's two-day range")
		answers = append(answers, err)
	}
	for i := 1; i < len(answers); i++ {
		if answers[i] == nil || answers[0] == nil || answers[i].Error() != answers[0].Error() {
			t.Errorf("the range refusals differ by the person: %v and %v", answers[0], answers[i])
		}
	}
	if after := w.recordCount(); after != before {
		t.Errorf("the refusals wrote %d record(s)", after-before)
	}
	// CONTROL: head office marks the same range; the branch marks one day.
	if _, err := w.mark(w.head, w.employee, "sick", w.day(0), w.day(1)); err != nil {
		t.Errorf("CONTROL: head office's range: %v", err)
	}
	if _, err := w.mark(w.branchA, w.employee, "weekly_off", w.day(2), w.day(2)); err != nil {
		t.Errorf("CONTROL: branch A's one day: %v", err)
	}
}

// TestMarkDB_PunchesAfterThePersonAndTheView (third eye Y1, round 2): the punch 409 (step 7) and the overlap (step 8)
// come after the person (step 4) and the days' view (step 5). Moving them earlier leaves every other test green; these
// two go red -- a punch and a live record on the day of a person the marker may not read would answer 409, and a punch
// on a readable person's out-of-view day would answer 409 instead of 403.
func TestMarkDB_PunchesAfterThePersonAndTheView(t *testing.T) {
	w := newLeaveWorld(t)

	t.Run("an out-of-scope profile with a punch and a live record is the uniform 404", func(t *testing.T) {
		atB := uuid.New()
		w.person(atB, &w.venueB, "active", "full_time", nil)
		w.unit(atB, w.venueB, w.base.AddDays(-7*60))
		w.punch(punchRow{person: atB, venue: w.venueB, at: w.at(w.day(0)), verdict: "ok"})
		w.record(rec{person: atB, code: "weekly_off", from: w.day(0), to: w.day(0), born: "approved", by: w.branchB})
		_, unknown := w.mark(w.branchA, uuid.New(), "weekly_off", w.day(0), w.day(0))
		_, outside := w.mark(w.branchA, atB, "weekly_off", w.day(0), w.day(0))
		wantIs(t, outside, ErrUnknownPerson, "branch A's mark of B's person with a punch and a record")
		if unknown == nil || outside == nil || unknown.Error() != outside.Error() {
			t.Errorf("the two answers differ: %v and %v", unknown, outside)
		}
		// CONTROL: the owner, who reads everyone, meets the punch.
		_, err := w.mark(w.owner, atB, "weekly_off", w.day(0), w.day(0))
		wantIs(t, err, ErrPunchesOnDay, "CONTROL: the owner")
	})

	t.Run("a readable person's out-of-view day with a punch is 403", func(t *testing.T) {
		moved := uuid.New()
		w.person(moved, &w.venueA, "active", "full_time", nil) // profile at A: branch A reads the person
		w.unit(moved, w.venueA, w.base.AddDays(-7*60))
		w.unit(moved, w.venueB, w.base.AddDays(7)) // the week of day(7) is B's
		w.punch(punchRow{person: moved, venue: w.venueB, at: w.at(w.day(7)), verdict: "ok"})
		_, err := w.mark(w.branchA, moved, "weekly_off", w.day(7), w.day(7))
		wantIs(t, err, ErrDaysOutOfView, "branch A's mark of the day at B")
		// CONTROL: branch B, whose day it is, meets the punch.
		_, err = w.mark(w.branchB, moved, "weekly_off", w.day(7), w.day(7))
		wantIs(t, err, ErrPunchesOnDay, "CONTROL: branch B")
	})
}

// TestMarkDB_GateWithheld (M17-22 rounds 2 and 3, security): a branch reader's sick, maternity and unpaid refusals are
// one neutral answer WHATEVER the person's records are -- the same bytes for a person with a sick day out of its view,
// a person whose sick day is in its view, and (unpaid) a person with no leave at all. A choice that turned on the data
// (round 2's) answered "does this person have sick leave elsewhere"; a mutation that reintroduces it makes the three
// answers differ. Owner and head office keep the typed reason.
func TestMarkDB_GateWithheld(t *testing.T) {
	gateOf := func(err error) leaverules.Reason {
		var g *GateError
		if errors.As(err, &g) {
			return g.Reason
		}
		return leaverules.NoReason
	}
	// world: moved is homed at A from day(off) and at B from day(off+7), with one approved sick day in the B week (out
	// of A's view); stayed has the same sick day and never moved (in A's view); clean has no leave. off keeps the two
	// weeks in one calendar year (sick's period).
	world := func(t *testing.T, sickFull int) (w *leaveWorld, moved, stayed, clean uuid.UUID, off int) {
		w = newLeaveWorld(t)
		w.types(sickLimit(sickFull))
		if w.day(13).Year != w.day(0).Year {
			off = 14
		}
		moved, stayed, clean = uuid.New(), uuid.New(), uuid.New()
		for _, p := range []uuid.UUID{moved, stayed, clean} {
			w.person(p, &w.venueA, "active", "full_time", nil)
			w.unit(p, w.venueA, w.day(off))
		}
		for _, p := range []uuid.UUID{moved, stayed} {
			w.record(rec{person: p, code: "sick", from: w.day(off + 7), to: w.day(off + 7), born: "approved"})
		}
		w.unit(moved, w.venueB, w.day(off+7))
		return w, moved, stayed, clean, off
	}
	same := func(t *testing.T, what string, errs ...error) {
		t.Helper()
		for _, err := range errs {
			wantIs(t, err, ErrGateWithheld, what)
			if gateOf(err) != leaverules.NoReason || errors.Is(err, ErrGate) {
				t.Errorf("%s: the neutral refusal carries a reason: %v", what, err)
			}
		}
		for i := 1; i < len(errs); i++ {
			if errs[i] == nil || errs[0] == nil || errs[i].Error() != errs[0].Error() {
				t.Errorf("%s: the answers differ by the person's records: %v and %v", what, errs[0], errs[i])
			}
		}
	}

	t.Run("the sick limit", func(t *testing.T) {
		w, moved, stayed, _, off := world(t, 1)
		d := w.day(off + 1)
		before := w.recordCount()
		_, elsewhere := w.mark(w.branchA, moved, "sick", d, d)
		_, ownView := w.mark(w.branchA, stayed, "sick", d, d)
		same(t, "branch A's sick day past the limit", elsewhere, ownView)
		if after := w.recordCount(); after != before {
			t.Errorf("the refusals wrote %d record(s)", after-before)
		}
		for _, who := range []uuid.UUID{w.owner, w.head} {
			for _, p := range []uuid.UUID{moved, stayed} {
				if _, err := w.mark(who, p, "sick", d, d); gateOf(err) != leaverules.ReasonSickLimit {
					t.Errorf("%s's refusal: %v, want the typed sick limit", who, err)
				}
			}
		}
	})

	t.Run("unpaid's lock", func(t *testing.T) {
		w, moved, stayed, clean, off := world(t, 2) // one sick day of two: the limit is not reached, unpaid stays locked
		d := w.day(off + 1)
		_, elsewhere := w.mark(w.branchA, moved, "unpaid", d, d)
		_, ownView := w.mark(w.branchA, stayed, "unpaid", d, d)
		_, none := w.mark(w.branchA, clean, "unpaid", d, d)
		same(t, "branch A's unpaid day", elsewhere, ownView, none)
		for _, p := range []uuid.UUID{moved, clean} {
			if _, err := w.mark(w.owner, p, "unpaid", d, d); gateOf(err) != leaverules.ReasonUnpaidLocked {
				t.Errorf("the owner's refusal: %v, want the typed unpaid lock", err)
			}
		}
	})

	t.Run("an old out-of-view record changes nothing for either role (third eye R2-1)", func(t *testing.T) {
		w, _, _, clean, off := world(t, 1)
		// old: homed at B a year before day(off), then at A; one approved sick day 371 days back -- out of A's
		// view, and out of the counted period (sick's is the calendar year).
		old := uuid.New()
		w.person(old, &w.venueA, "active", "full_time", nil)
		w.unit(old, w.venueB, w.day(off-7*56))
		w.unit(old, w.venueA, w.day(off))
		w.record(rec{person: old, code: "sick", from: w.day(off - 7*53), to: w.day(off - 7*53), born: "approved"})
		d := w.day(off + 1)
		_, withOld := w.mark(w.branchA, old, "unpaid", d, d)
		_, without := w.mark(w.branchA, clean, "unpaid", d, d)
		same(t, "branch A's unpaid day, with and without an old hidden record", withOld, without)
		for _, p := range []uuid.UUID{old, clean} {
			if _, err := w.mark(w.owner, p, "unpaid", d, d); gateOf(err) != leaverules.ReasonUnpaidLocked {
				t.Errorf("the owner's refusal: %v, want the typed unpaid lock", err)
			}
		}
		// The old day counts nothing this year: branch A's sick day of a one-day limit is accepted for both.
		for _, p := range []uuid.UUID{old, clean} {
			if _, err := w.mark(w.branchA, p, "sick", d, d); err != nil {
				t.Errorf("branch A's first sick day this year: %v, want it accepted", err)
			}
		}
	})

	t.Run("annual stays typed for a branch (the named cost)", func(t *testing.T) {
		w, _, _, clean, off := world(t, 15)
		w.exec(`INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 1, $3, $4)`,
			w.tenant, clean, pgDay(workweek.Date{Year: w.day(off).Year, Month: time.January, Day: 1}), w.owner)
		w.record(rec{person: clean, code: "annual", from: w.day(off + 2), to: w.day(off + 2), born: "approved"})
		d := w.day(off + 1)
		if _, err := w.mark(w.branchA, clean, "annual", d, d); gateOf(err) != leaverules.ReasonAnnualUsedUp {
			t.Errorf("branch A's annual refusal: %v, want the typed used-up reason", err)
		}
	})
}

// TestMarkDB_Q92a (Q92 (a), user decision 2026-12-21): a countable punch on an approved sick day takes it out of the
// counter; the record stays live.
func TestMarkDB_Q92a(t *testing.T) {
	w := newLeaveWorld(t)
	w.types(sickLimit(1))
	first := w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
	w.punch(punchRow{person: w.employee, venue: w.venueA, at: w.at(w.day(0)), verdict: "ok"})
	if _, err := w.mark(w.owner, w.employee, "sick", w.day(1), w.day(1)); err != nil {
		t.Errorf("the next sick day after a punched one: %v, want it open (the punched day counts nothing)", err)
	}
	if s := w.state(first); s != stateApproved {
		t.Errorf("the punched record is %q, want it live (approved)", s)
	}
	// CONTROL: a pending flag is not countable -- the same set-up with one keeps the day counted.
	c := newLeaveWorld(t)
	c.types(sickLimit(1))
	c.record(rec{person: c.employee, code: "sick", from: c.day(0), to: c.day(0), born: "approved"})
	c.punch(punchRow{person: c.employee, venue: c.venueA, at: c.at(c.day(0)), verdict: "flag"})
	if _, err := c.mark(c.owner, c.employee, "sick", c.day(1), c.day(1)); !errors.Is(err, ErrGate) {
		t.Errorf("CONTROL: a pending flag on the sick day: %v, want the sick limit", err)
	}
}

// TestMarkDB_Q93a (Q93 (a), user decision 2026-12-21): an unplanned Sunday's sick mark counts toward the limit.
func TestMarkDB_Q93a(t *testing.T) {
	w := newLeaveWorld(t)
	w.types(sickLimit(1))
	sunday := w.day(6)
	if sunday.Weekday() != time.Sunday {
		t.Fatalf("PREMISE: %s is not a Sunday", sunday)
	}
	w.mustMark(w.owner, w.employee, "sick", sunday)
	if _, err := w.mark(w.owner, w.employee, "sick", w.day(7), w.day(7)); !errors.Is(err, ErrGate) {
		t.Errorf("the Monday after a sick Sunday: %v, want the sick limit (the Sunday counted)", err)
	}
}
