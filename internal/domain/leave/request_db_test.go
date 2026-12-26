package leave

// request_db_test.go -- the employee's own request (M17-56, migration 00180) against real Postgres, as tappa_app: the
// write (born pending, no writer, the link frozen), its refusals, the pending block, the decision's four eyes on a
// writerless request (Go and the database, each arm with its own CONTROL), and 00180's belts reached directly.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// requester is the world's person as a session names them (a _test.go may build one).
func (w *leaveWorld) requester(person uuid.UUID) Requester { return NewRequester(w.tenant, person) }

// request is a Request of person for code over [from, from+days].
func (w *leaveWorld) request(person uuid.UUID, code string, from, days int) (uuid.UUID, error) {
	return w.svc.Request(context.Background(), w.requester(person), RequestCmd{Code: leaveCode(code), From: w.day(from), Through: w.day(from + days)})
}

// mustRequest is request that must pass (a test's premise).
func (w *leaveWorld) mustRequest(person uuid.UUID, code string, from int) uuid.UUID {
	w.t.Helper()
	id, err := w.request(person, code, from, 0)
	if err != nil {
		w.t.Fatalf("PREMISE: the request: %v", err)
	}
	return id
}

// requestRow is the columns 00180 adds or loosens, read as the owner.
func (w *leaveWorld) requestRow(id uuid.UUID) (origin, born string, createdBy, link *uuid.UUID) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT origin, born_status, created_by, requester_link FROM leave_records WHERE tenant_id = $1 AND id = $2`,
			w.tenant, id).Scan(&origin, &born, &createdBy, &link)
	}); err != nil {
		w.t.Fatalf("read the request: %v", err)
	}
	return origin, born, createdBy, link
}

// app runs fn as tappa_app in the business's context with the two markers set as given ("" = not set). It commits on
// success: a direct write the belts let through is a finding, kept for the reader.
func (w *leaveWorld) app(actor, requester string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	return w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if actor != "" {
			if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor); err != nil {
				return err
			}
		}
		if requester != "" {
			if _, err := tx.Exec(ctx, `SELECT set_config('tappa.leave_requester', $1, true)`, requester); err != nil {
				return err
			}
		}
		return fn(ctx, tx)
	})
}

// appStep is a decision step written directly as tappa_app by decider (marked): the database's arm, Go skipped.
func (w *leaveWorld) appStep(decider, record uuid.UUID, step string) error {
	return w.app(decider.String(), "", func(ctx context.Context, tx pgx.Tx) error {
		var reason any
		if step == stepRejected {
			reason = "direct"
		}
		_, err := tx.Exec(ctx, `INSERT INTO leave_steps (tenant_id, record_id, step, reason, created_by) VALUES ($1, $2, $3, $4, $5)`,
			w.tenant, record, step, reason, decider)
		return err
	})
}

// appRequest is an employee-origin record written directly as tappa_app with the markers given and link as its column.
func (w *leaveWorld) appRequest(actor, requester string, person uuid.UUID, link *uuid.UUID, d int) error {
	return w.app(actor, requester, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, requester_link)
		                        VALUES ($1, $2, 'annual', $3, $3, 'pending', 'employee', $4)`, w.tenant, person, pgDay(w.day(d)), link)
		return err
	})
}

// wantBelt fails unless err is SQLSTATE code naming constraint ("" = none) with msg in its message.
func wantBelt(t *testing.T, err error, code, constraint, msg, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code || pg.ConstraintName != constraint || !strings.Contains(pg.Message, msg) {
		t.Errorf("%s: %v, want %s %q on %q", what, err, code, msg, constraint)
	}
}

func decided(t *testing.T, got Decided, err error, id uuid.UUID, want Failure, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if want == "" {
		if len(got.Succeeded) != 1 || got.Succeeded[0] != id {
			t.Errorf("%s: %+v, want it decided", what, got)
		}
		return
	}
	if len(got.Failed) != 1 || got.Failed[0].Reason != want {
		t.Errorf("%s: %+v, want %q", what, got, want)
	}
}

// TestRequestDB_IsBornPendingWithNoWriter (choice 2, §4.6): a request is pending even of a type that needs no approval
// (the preset's annual: the business has no type rows), names no writer, is origin employee, and its trail row names
// no actor and no type. A person with no panel login leaves requester_link NULL.
func TestRequestDB_IsBornPendingWithNoWriter(t *testing.T) {
	w := newLeaveWorld(t)
	id := w.mustRequest(w.employee, "annual", 0)
	origin, born, by, link := w.requestRow(id)
	if origin != originEmployee || born != statePending || by != nil || link != nil {
		t.Errorf("the request: origin %q, born %q, writer %v, link %v", origin, born, by, link)
	}
	if w.state(id) != statePending {
		t.Errorf("the request's state is %q", w.state(id))
	}
	d := w.trailDetails()[ActionRequested]
	if len(d) != 1 || !strings.Contains(d[0], `"origin": "employee"`) || leakedLeave(d[0]) != "" {
		t.Errorf("the trail: %v", d)
	}
	var actors int
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND actor_id IS NOT NULL`, w.tenant, ActionRequested).Scan(&actors)
	}); err != nil || actors != 0 {
		t.Errorf("the trail names an actor: %d, %v", actors, err)
	}
	// No type row was materialised by the request (it writes no configuration).
	w2 := newLeaveWorld(t)
	w2.mustRequest(w2.employee, "annual", 0)
	var rows int
	if err := w2.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM leave_types WHERE tenant_id = $1`, w2.tenant).Scan(&rows)
	}); err != nil || rows != 0 {
		t.Errorf("the request wrote %d type rows (%v)", rows, err)
	}
}

// TestRequestDB_TheLinkIsFrozenFromTheLiveRow (S1): a person bound to a panel login asks with requester_link that login.
func TestRequestDB_TheLinkIsFrozenFromTheLiveRow(t *testing.T) {
	w := newLeaveWorld(t)
	w.link(w.employee, w.owner)
	id := w.mustRequest(w.employee, "annual", 0)
	if _, _, _, link := w.requestRow(id); link == nil || *link != w.owner {
		t.Errorf("the linked person's request names %v, want the owner", link)
	}
}

// TestRequestDB_RefusalsWriteNothing (choices 4 and 8, Kabul 3): a kind outside the three, a locked week, a suspended
// business, an archived person, a day outside the employment, a punch, an overlap and a type turned off write no record.
func TestRequestDB_RefusalsWriteNothing(t *testing.T) {
	ctx := context.Background()
	t.Run("a kind outside the three", func(t *testing.T) {
		w := newLeaveWorld(t)
		for _, c := range []string{"sick", "maternity", "weekly_off"} {
			_, err := w.svc.Request(ctx, w.requester(w.employee), RequestCmd{Code: leaveCode(c), From: w.day(0), Through: w.day(0)})
			wantIs(t, err, ErrInvalid, c)
			if _, err := ParseRequest(c, w.day(0).String(), ""); !errors.Is(err, ErrInvalid) {
				t.Errorf("ParseRequest %s: %v", c, err)
			}
		}
		if n := w.recordCount(); n != 0 {
			t.Errorf("%d records written", n)
		}
	})
	t.Run("a locked week", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.exec(`INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
		        VALUES ($1, $2, NULL, $3, 'lock', $4)`, w.tenant, w.venueA, pgDay(w.base), w.owner)
		_, err := w.request(w.employee, "annual", 1, 0)
		wantIs(t, err, tenant.ErrWeekLocked, "a locked week")
		if n := w.recordCount(); n != 0 {
			t.Errorf("%d records written", n)
		}
		// CONTROL: the next week is open.
		if _, err := w.request(w.employee, "annual", 8, 0); err != nil {
			t.Errorf("CONTROL: an open week: %v", err)
		}
	})
	t.Run("a suspended business", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.exec(`UPDATE tenants SET suspended_at = now(), suspension_reason = 'security_hold' WHERE id = $1`, w.tenant)
		_, err := w.request(w.employee, "annual", 0, 0)
		wantIs(t, err, ErrSuspended, "a suspended business")
		if n := w.recordCount(); n != 0 {
			t.Errorf("%d records written", n)
		}
		w.exec(`UPDATE tenants SET suspended_at = NULL, suspension_reason = NULL WHERE id = $1`, w.tenant)
		if _, err := w.request(w.employee, "annual", 0, 0); err != nil {
			t.Errorf("CONTROL: reinstated: %v", err)
		}
	})
	t.Run("the person's own facts", func(t *testing.T) {
		w := newLeaveWorld(t)
		archived := uuid.New()
		w.person(archived, &w.venueA, "deactivated", "full_time", nil)
		_, err := w.request(archived, "annual", 0, 0)
		wantIs(t, err, ErrNoRequester, "an archived person")
		_, err = w.svc.Request(ctx, NewRequester(w.tenant, uuid.New()), RequestCmd{Code: leaverules.Annual, From: w.day(0), Through: w.day(0)})
		wantIs(t, err, ErrNoRequester, "a person not on the roster")
		_, err = w.svc.Request(ctx, Requester{}, RequestCmd{Code: leaverules.Annual, From: w.day(0), Through: w.day(0)})
		wantIs(t, err, ErrNoRequester, "the zero requester")
		leaver := uuid.New()
		last := w.day(2)
		w.person(leaver, &w.venueA, "active", "full_time", &last)
		_, err = w.request(leaver, "annual", 2, 1)
		wantIs(t, err, ErrOutsideEmployment, "past the termination date")
		w.punch(punchRow{person: w.employee, venue: w.venueA, at: w.at(w.day(3)), verdict: "ok"})
		_, err = w.request(w.employee, "annual", 3, 0)
		wantIs(t, err, ErrPunchesOnDay, "a day with a punch")
		w.record(rec{person: w.employee, code: "annual", from: w.day(5), to: w.day(5), born: "approved"})
		_, err = w.request(w.employee, "unpaid", 4, 2)
		wantIs(t, err, ErrOverlap, "an overlap")
		if n := w.recordCount(); n != 1 {
			t.Errorf("%d records, want the fixture's one", n)
		}
	})
	t.Run("a gate: annual leave used up", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.exec(`INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 1, $3, $4)`,
			w.tenant, w.employee, pgDay(workweek.Date{Year: w.day(1).Year, Month: time.January, Day: 1}), w.owner)
		w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "approved"})
		_, err := w.request(w.employee, "annual", 1, 0)
		var g *GateError
		if !errors.As(err, &g) || g.Reason != leaverules.ReasonAnnualUsedUp {
			t.Errorf("a second annual day of a one-day allowance: %v, want the gate's used up", err)
		}
		wantIs(t, err, ErrGate, "annual used up")
		if n := w.recordCount(); n != 1 {
			t.Errorf("%d records, want the fixture's one", n)
		}
		// CONTROL: unpaid opens once annual leave is used up -- the gate refused the code, not the day.
		if _, err := w.request(w.employee, "unpaid", 1, 0); err != nil {
			t.Errorf("CONTROL: unpaid after annual is used up: %v", err)
		}
	})
	t.Run("past the horizon", func(t *testing.T) {
		w := newLeaveWorld(t)
		now := time.Now()
		w.svc.now = func() time.Time { return now }
		horizon := requestHorizon(workweek.DateIn(now, w.zone))
		for _, c := range []struct {
			name          string
			from, through workweek.Date
		}{
			{"the day after the horizon", horizon.AddDays(1), horizon.AddDays(1)},
			{"a span ending past it", horizon, horizon.AddDays(1)},
		} {
			_, err := w.svc.Request(ctx, w.requester(w.employee), RequestCmd{Code: leaverules.Annual, From: c.from, Through: c.through})
			wantIs(t, err, ErrBeyondHorizon, c.name)
			wantIs(t, err, ErrInvalid, c.name)
		}
		if n := w.recordCount(); n != 0 {
			t.Errorf("%d records written past the horizon", n)
		}
		// CONTROL: exactly 18 months ahead is taken.
		if _, err := w.svc.Request(ctx, w.requester(w.employee), RequestCmd{Code: leaverules.Annual, From: horizon, Through: horizon}); err != nil {
			t.Errorf("CONTROL: exactly the horizon: %v", err)
		}
		if n := w.recordCount(); n != 1 {
			t.Errorf("CONTROL: %d records, want the one request", n)
		}
	})
	t.Run("the horizon is the business's date", func(t *testing.T) {
		// 2026-08-31 22:30 UTC is already 1 September 00:30 in Malta (CEST): the Malta business's horizon is
		// 2028-03-01, the UTC date's would be 2028-02-29.
		instant := time.Date(2026, time.August, 31, 22, 30, 0, 0, time.UTC)
		malta, utc := newLeaveWorld(t), newLeaveWorld(t)
		utc.exec(`UPDATE tenants SET timezone = 'UTC' WHERE id = $1`, utc.tenant)
		for _, w := range []*leaveWorld{malta, utc} {
			w.svc.now = func() time.Time { return instant }
		}
		day := func(m time.Month, d int) workweek.Date { return workweek.Date{Year: 2028, Month: m, Day: d} }
		ask := func(w *leaveWorld, d workweek.Date) error {
			_, err := w.svc.Request(ctx, w.requester(w.employee), RequestCmd{Code: leaverules.Annual, From: d, Through: d})
			return err
		}
		if got := requestHorizon(workweek.DateIn(instant, malta.zone)); got != day(time.March, 1) {
			t.Fatalf("the Malta date's horizon is %s, want 2028-03-01", got)
		}
		// Malta: the day after its own horizon is refused, and the UTC date's horizon would refuse its horizon day.
		wantIs(t, ask(malta, day(time.March, 2)), ErrBeyondHorizon, "Malta: the day after its horizon")
		if n := malta.recordCount(); n != 0 {
			t.Errorf("Malta: %d records written past the horizon", n)
		}
		if err := ask(malta, day(time.March, 1)); err != nil {
			t.Errorf("Malta: its own horizon (the Malta date's, not the UTC date's): %v", err)
		}
		// CONTROL: the same instant on a UTC business is the UTC date's horizon, 2028-02-29.
		wantIs(t, ask(utc, day(time.March, 1)), ErrBeyondHorizon, "CONTROL: UTC: the Malta horizon day")
		if n := utc.recordCount(); n != 0 {
			t.Errorf("CONTROL: UTC: %d records written past the horizon", n)
		}
		if err := ask(utc, day(time.February, 29)); err != nil {
			t.Errorf("CONTROL: UTC: its own horizon: %v", err)
		}
	})
	t.Run("a type turned off", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(func(code string) (bool, bool, any, any) {
			active, approval, full, half := preset(code)
			return active && code != "day_off", approval, full, half
		})
		_, err := w.request(w.employee, "day_off", 0, 0)
		wantIs(t, err, ErrTypeOff, "day off turned off")
		if n := w.recordCount(); n != 0 {
			t.Errorf("%d records written", n)
		}
	})
}

// TestRequestDB_TheRequesterSeesOnlyTheirOwn (the cookie's person, RLS): a person's list is their own requests only --
// not another person's, not another business's, not a record a manager wrote for them.
func TestRequestDB_TheRequesterSeesOnlyTheirOwn(t *testing.T) {
	ctx := context.Background()
	w := newLeaveWorld(t)
	other := newLeaveWorld(t)
	mine := w.mustRequest(w.employee, "annual", 0)
	colleague := uuid.New()
	w.person(colleague, &w.venueA, "active", "full_time", nil)
	w.unit(colleague, w.venueA, w.base.AddDays(-7*60))
	w.mustRequest(colleague, "annual", 0)
	other.mustRequest(other.employee, "annual", 0)
	w.record(rec{person: w.employee, code: "unpaid", from: w.day(9), to: w.day(9), born: "pending"})
	got, err := w.svc.OwnRequests(ctx, w.requester(w.employee))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != mine || got[0].State != RequestWaiting {
		t.Errorf("the person's list: %+v, want their one request", got)
	}
	// Another business's person named with this business's id reads nothing (RLS and the explicit tenant).
	if got, err := w.svc.OwnRequests(ctx, NewRequester(w.tenant, other.employee)); err != nil || len(got) != 0 {
		t.Errorf("another business's person read through this one: %+v, %v", got, err)
	}
}

// TestRequestDB_IsInThePendingBlockAndDecidedThroughDecide (Kabul 1): the writerless request is in head office's
// pending block (the LEFT JOIN), with no writer's name; CONTROL: a panel record beside it keeps its writer. Approval
// and rejection go through Decide; the person's list says "Not approved" and never why.
func TestRequestDB_IsInThePendingBlockAndDecidedThroughDecide(t *testing.T) {
	ctx := context.Background()
	w := newLeaveWorld(t)
	req := w.mustRequest(w.employee, "annual", 0)
	panel := w.record(rec{person: w.employee, code: "unpaid", from: w.day(2), to: w.day(2), born: "pending", by: w.branchA})
	p, err := w.svc.PendingLeave(ctx, w.as(w.head))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uuid.UUID]PendingRecord{}
	for _, r := range p.Records {
		seen[r.ID] = r
	}
	if r, ok := seen[req]; !ok || r.Writer != "" || r.Origin != originEmployee {
		t.Errorf("the request in the block: %+v (listed %v)", r, ok)
	}
	if r, ok := seen[panel]; !ok || r.Writer == "" {
		t.Errorf("CONTROL: the panel record in the block: %+v (listed %v)", r, ok)
	}
	got, err := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{req}, Approve: false, Reason: "not this week"})
	decided(t, got, err, req, "", "head office rejects the request")
	own, err := w.svc.OwnRequests(ctx, w.requester(w.employee))
	if err != nil || len(own) != 1 || own[0].State != RequestNotApproved {
		t.Errorf("the person's list after the rejection: %+v, %v", own, err)
	}
}

// TestDecideDB_AnEmployeesRequest (S1, the card's TestDecideDB sub-tests): four eyes on a writerless request reads the
// link frozen at the request. (i) and (ii) run each arm alone -- Go through Decide, the database through a direct step
// as tappa_app -- each with its CONTROL.
func TestDecideDB_AnEmployeesRequest(t *testing.T) {
	ctx := context.Background()

	t.Run("ALinkedManagerDecidingTheirEmployeeSessionRequestIsTheOwnRow", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.link(w.employee, w.head)
		req := w.mustRequest(w.employee, "annual", 0)
		got, err := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, FailOwnRow, "Go: the linked manager")
		wantBelt(t, w.appStep(w.head, req, stepApproved), "42501", "leave_not_on_own_row", "", "the database: the linked manager")
		// CONTROL: the owner, not linked, decides it.
		got, err = w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, "", "CONTROL: the owner")
	})

	t.Run("ALinkedOwnerWithAnotherApproverIsRefusedOnTheirWriterlessRequest", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.link(w.employee, w.owner)
		req := w.mustRequest(w.employee, "annual", 0)
		got, err := w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, FailWrittenByYou, "Go: the linked owner beside head office")
		wantBelt(t, w.appStep(w.owner, req, stepApproved), "23514", "leave_decision_four_eyes", "", "the database: the linked owner")
		// CONTROL: the other approver decides it, in each arm's own record.
		got, err = w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, "", "CONTROL: head office")
		req2 := w.mustRequest(w.employee, "annual", 9)
		if err := w.appStep(w.head, req2, stepApproved); err != nil {
			t.Errorf("CONTROL: head office's direct step: %v", err)
		}
	})

	t.Run("ALinkedOwnerWithNoOtherApproverDecidesStampedSelfReviewed", func(t *testing.T) {
		w := newLeaveWorldWith(t, false)
		w.link(w.employee, w.owner)
		req := w.mustRequest(w.employee, "annual", 0)
		got, err := w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, "", "the lone linked owner")
		if d := w.trailDetails()[ActionApproved]; len(d) != 1 || !strings.Contains(d[0], `"self_reviewed_own_entry": true`) {
			t.Errorf("the approval's trail: %v, want self_reviewed_own_entry", d)
		}
	})

	t.Run("AnUnlinkAfterTheRequestStillRefusesTheOwnerWhileAnotherApproverExists", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.link(w.employee, w.owner)
		req := w.mustRequest(w.employee, "annual", 0)
		w.exec(`UPDATE employees SET admin_user_id = NULL WHERE tenant_id = $1 AND id = $2`, w.tenant, w.employee)
		got, err := w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, FailWrittenByYou, "Go: the owner after an Unlink")
		wantBelt(t, w.appStep(w.owner, req, stepApproved), "23514", "leave_decision_four_eyes", "", "the database: the owner after an Unlink")
	})

	t.Run("ARequestBornUnlinkedIsDecidedWithoutFourEyesAfterALaterLink", func(t *testing.T) {
		w := newLeaveWorld(t)
		req := w.mustRequest(w.employee, "annual", 0)
		req2 := w.mustRequest(w.employee, "annual", 9)
		w.link(w.employee, w.owner)
		got, err := w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{req}, Approve: true})
		decided(t, got, err, req, "", "Go: the column decides, not the live link")
		if err := w.appStep(w.owner, req2, stepApproved); err != nil {
			t.Errorf("the database: the column decides, not the live link: %v", err)
		}
	})
}

// TestRequestDB_TheBeltsHoldTheDirectWrite (00180's actor and records belts, Go skipped): an employee-origin row is
// refused without the request marker, with another person's, beside a panel actor, and with a link that is not the
// person's live one; a panel write in a request's transaction is refused. CONTROLs: the marked, matching row passes, a
// NULL link passes for an unlinked person.
func TestRequestDB_TheBeltsHoldTheDirectWrite(t *testing.T) {
	w := newLeaveWorld(t)
	me := w.employee.String()
	const actorSentence = "names the transaction's verified requester and no panel actor"
	wantBelt(t, w.appRequest("", "", w.employee, nil, 0), "42501", "", actorSentence, "no marker")
	wantBelt(t, w.appRequest("", uuid.NewString(), w.employee, nil, 0), "42501", "", actorSentence, "another person's marker")
	wantBelt(t, w.appRequest(w.owner.String(), me, w.employee, nil, 0), "42501", "", actorSentence, "a panel actor beside the marker")
	wantBelt(t, w.appRequest("", me, w.employee, &w.owner, 0), "23514", "leave_request_names_the_link", "", "a link the person does not have")
	if err := w.appRequest("", me, w.employee, nil, 0); err != nil {
		t.Errorf("CONTROL: the marked, unlinked request: %v", err)
	}
	w.link(w.employee, w.head)
	wantBelt(t, w.appRequest("", me, w.employee, nil, 2), "23514", "leave_request_names_the_link", "", "a NULL link for a linked person")
	if err := w.appRequest("", me, w.employee, &w.head, 2); err != nil {
		t.Errorf("CONTROL: the marked request with the live link: %v", err)
	}
	err := w.app(w.owner.String(), me, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		                        VALUES ($1, $2, 'annual', $3, $3, 'pending', 'work_hours', $4)`, w.tenant, w.employee, pgDay(w.day(4)), w.owner)
		return err
	})
	wantBelt(t, err, "42501", "", "is not made in an employee's request", "a panel write in a request's transaction")
	// The CHECKs: a request names no writer, is pending, and is one of the three.
	for _, c := range []struct{ sql, constraint string }{
		{`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		  VALUES ($1, $2, 'annual', $3, $3, 'pending', 'employee', $4)`, "leave_records_writer_unless_requested"},
		{`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin)
		  VALUES ($1, $2, 'annual', $3, $3, 'approved', 'employee') RETURNING $4::uuid`, "leave_records_request_is_pending"},
		{`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin)
		  VALUES ($1, $2, 'sick', $3, $3, 'pending', 'employee') RETURNING $4::uuid`, "leave_records_request_types"},
	} {
		err := w.app("", me, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, c.sql, w.tenant, w.employee, pgDay(w.day(6)), w.owner)
			return err
		})
		wantBelt(t, err, "23514", c.constraint, "", c.constraint)
	}
}
