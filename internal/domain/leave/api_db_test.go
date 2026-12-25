package leave

// api_db_test.go -- /v1's approved leave read (M17-45 Kabul 2-5) against REAL Postgres, as tappa_app (CLAUDE.md §8): which
// records it lists and which it never lists, each a case of its own; the class against leaverules.ClassOf for every code
// and an unknown code's whole-read failure; a cancellation after approval and a cancellation a locked week refuses; the
// window's edges and the cursor's walk; the RLS isolation without a tenant_id filter (§6). The records are laid down
// through the owner connection (fixture_db_test.go); the read is the shipped Service's.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

const apiTestBound = 5 * time.Second

// apiPage is one page of the read.
func (w *leaveWorld) apiPage(from, to workweek.Date, after *APICursor, limit int) APIPage {
	w.t.Helper()
	p, err := w.svc.ApprovedForAPI(context.Background(), w.tenant, APIQuery{From: from, To: to, After: after, Limit: limit, Bound: apiTestBound})
	if err != nil {
		w.t.Fatalf("ApprovedForAPI [%s, %s]: %v", from, to, err)
	}
	return p
}

// apiListed is the range's records by id, from one page that must hold them all, each listed once.
func (w *leaveWorld) apiListed(from, to workweek.Date) map[uuid.UUID]APIEntry {
	w.t.Helper()
	p := w.apiPage(from, to, nil, APIMaxLimit)
	if p.HasMore || p.Next != nil {
		w.t.Fatalf("one page holds the test's records, yet hasMore %v next %v", p.HasMore, p.Next)
	}
	out := make(map[uuid.UUID]APIEntry, len(p.Entries))
	for _, e := range p.Entries {
		if _, dup := out[e.ID]; dup {
			w.t.Fatalf("record %s is listed twice", e.ID)
		}
		out[e.ID] = e
	}
	return out
}

// cancelledAt is the record's cancelled step's instant, read as the owner.
func (w *leaveWorld) cancelledAt(record uuid.UUID) time.Time {
	w.t.Helper()
	var at time.Time
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT created_at FROM leave_steps WHERE tenant_id = $1 AND record_id = $2 AND step = 'cancelled'`,
			w.tenant, record).Scan(&at)
	}); err != nil {
		w.t.Fatalf("read the cancellation: %v", err)
	}
	return at
}

// newPerson is an active full-time person homed at venue A, with no unit row (the read asks for none).
func (w *leaveWorld) newPerson(termination *workweek.Date) uuid.UUID {
	w.t.Helper()
	p := uuid.New()
	w.person(p, &w.venueA, "active", "full_time", termination)
	return p
}

// apiClassFor is the class leaverules.ClassOf gives c, spelled as the wire spells it.
func apiClassFor(t *testing.T, c leaverules.Code) APIClass {
	t.Helper()
	class, ok := leaverules.ClassOf(c)
	if !ok {
		t.Fatalf("PREMISE: %s has no class", c)
	}
	switch class {
	case leaverules.Rest:
		return APIClassRest
	case leaverules.UnpaidLeave:
		return APIClassUnpaid
	case leaverules.PaidLeave:
		return APIClassPaid
	}
	t.Fatalf("PREMISE: %s's class %d is none of the three", c, class)
	return ""
}

// TestLeaveAPIDB_ReachedApprovalIsListedAndNothingElse (Kabul 2, O2, O9): the records that reached approval are listed
// -- born approved, approved by a step, a planned label confirmed (Confirm's approved step), a label submitted and then
// approved, one approved and later cancelled (status cancelled, its step's instant) -- with rest days as rest; a writer's
// and an approver's disabled membership, an archived person and a departed person (termination in the past) do not
// take a record off the list. Never listed: an unconfirmed label, a pending record, a rejected one, one cancelled before
// any approval (a Work Hours record and a label), and another business's approved record. Each is its own case.
func TestLeaveAPIDB_ReachedApprovalIsListedAndNothingElse(t *testing.T) {
	w := newLeaveWorld(t)
	v := newLeaveWorld(t)
	e := w.employee

	bornApproved := w.record(rec{person: e, code: "annual", from: w.day(7), to: w.day(7), born: "approved"})
	byStep := w.record(rec{person: e, code: "annual", from: w.day(8), to: w.day(8), born: "pending", by: w.branchA})
	w.step(byStep, "approved", w.head)
	confirmed := w.planned(e, "weekly_off", w.day(9), w.owner)
	w.step(confirmed, "approved", w.owner)
	// The same arm through the real Service.Confirm (TestConfirmDB's fixture: branch A confirms the employee's weekly
	// off), so the listing is held to what the panel writes, not only to a hand-made step.
	confirmedByService := w.planned(e, "weekly_off", w.day(21), w.owner)
	if st, err := w.svc.Confirm(context.Background(), w.as(w.branchA), confirmedByService); err != nil || st != leaverules.Approved {
		t.Fatalf("PREMISE: Service.Confirm on a weekly off: %v, %v; want approved", st, err)
	}
	submittedThenApproved := w.planned(e, "annual", w.day(10), w.owner)
	w.step(submittedThenApproved, "submitted", w.branchA)
	w.step(submittedThenApproved, "approved", w.head)
	approvedThenCancelled := w.record(rec{person: e, code: "sick", from: w.day(11), to: w.day(11), born: "approved"})
	w.step(approvedThenCancelled, "cancelled", w.owner)
	dayOff := w.record(rec{person: e, code: "day_off", from: w.day(12), to: w.day(12), born: "approved"})
	unpaid := w.record(rec{person: e, code: "unpaid", from: w.day(13), to: w.day(13), born: "approved"})

	unconfirmed := w.planned(e, "day_off", w.day(14), w.owner)
	pending := w.record(rec{person: e, code: "annual", from: w.day(15), to: w.day(15), born: "pending", by: w.branchA})
	rejected := w.record(rec{person: e, code: "annual", from: w.day(16), to: w.day(16), born: "pending", by: w.branchA})
	w.step(rejected, "rejected", w.head)
	cancelledPending := w.record(rec{person: e, code: "annual", from: w.day(17), to: w.day(17), born: "pending", by: w.branchA})
	w.step(cancelledPending, "cancelled", w.owner)
	cancelledLabel := w.planned(e, "weekly_off", w.day(18), w.owner)
	w.step(cancelledLabel, "cancelled", w.owner)

	// A writer and an approver whose memberships are disabled after the fact, and a born-approved record's writer the same.
	writer, approver, bornWriter := uuid.New(), uuid.New(), uuid.New()
	w.admin(writer, "manager", "all")
	w.admin(approver, "manager", "all")
	w.admin(bornWriter, "manager", "all")
	goneDecider := w.record(rec{person: e, code: "annual", from: w.day(19), to: w.day(19), born: "pending", by: writer})
	w.step(goneDecider, "approved", approver)
	goneWriter := w.record(rec{person: e, code: "annual", from: w.day(20), to: w.day(20), born: "approved", by: bornWriter})
	// The panel's membership write (store.SetAdminMemberStatus, adminauth.Memberships.Change's statement), as
	// internal/apikey's setMemberStatus: a raw UPDATE of admin_users here is not a plain row (cmd/opadmin's tables lock).
	for _, id := range []uuid.UUID{writer, approver, bornWriter} {
		if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			_, err := store.New(tx).SetAdminMemberStatus(ctx, store.SetAdminMemberStatusParams{Status: "disabled", TenantID: w.tenant, ID: id})
			return err
		}); err != nil {
			t.Fatalf("disable the membership: %v", err)
		}
	}

	archivedPerson := w.newPerson(nil)
	archived := w.record(rec{person: archivedPerson, code: "annual", from: w.day(7), to: w.day(7), born: "approved"})
	w.exec(`UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE tenant_id = $1 AND id = $2`, w.tenant, archivedPerson)

	left := w.base.AddDays(-60)
	departedPerson := w.newPerson(&left)
	departed := w.record(rec{person: departedPerson, code: "annual", from: w.day(-90), to: w.day(-90), born: "approved"})

	otherBusiness := v.record(rec{person: v.employee, code: "annual", from: v.day(7), to: v.day(7), born: "approved"})

	from, to := w.day(7), w.day(37)
	listed := w.apiListed(from, to)
	past := w.apiListed(w.day(-100), w.day(-80))

	for _, c := range []struct {
		name   string
		id     uuid.UUID
		in     map[uuid.UUID]APIEntry
		listed bool
		class  APIClass
		status APIStatus
	}{
		{"born approved", bornApproved, listed, true, APIClassPaid, APIApproved},
		{"approved by a step", byStep, listed, true, APIClassPaid, APIApproved},
		{"a planned label confirmed", confirmed, listed, true, APIClassRest, APIApproved},
		{"a planned label confirmed through Service.Confirm", confirmedByService, listed, true, APIClassRest, APIApproved},
		{"a label submitted, then approved", submittedThenApproved, listed, true, APIClassPaid, APIApproved},
		{"approved, then cancelled", approvedThenCancelled, listed, true, APIClassPaid, APICancelled},
		{"a day off, approved", dayOff, listed, true, APIClassRest, APIApproved},
		{"unpaid leave, approved", unpaid, listed, true, APIClassUnpaid, APIApproved},
		{"written and approved by memberships disabled since", goneDecider, listed, true, APIClassPaid, APIApproved},
		{"born approved by a membership disabled since", goneWriter, listed, true, APIClassPaid, APIApproved},
		{"an archived person's record", archived, listed, true, APIClassPaid, APIApproved},
		{"a departed person's record", departed, past, true, APIClassPaid, APIApproved},
		{"an unconfirmed planned label", unconfirmed, listed, false, "", ""},
		{"a pending record", pending, listed, false, "", ""},
		{"a rejected record", rejected, listed, false, "", ""},
		{"a record cancelled before any approval", cancelledPending, listed, false, "", ""},
		{"a label cancelled before its confirmation", cancelledLabel, listed, false, "", ""},
		{"another business's approved record", otherBusiness, listed, false, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := c.in[c.id]
			if ok != c.listed {
				t.Fatalf("listed %v, want %v", ok, c.listed)
			}
			if !c.listed {
				return
			}
			if got.Class != c.class || got.Status != c.status {
				t.Errorf("class %q status %q, want %q %q", got.Class, got.Status, c.class, c.status)
			}
			if (got.CancelledAt != nil) != (c.status == APICancelled) {
				t.Errorf("cancelledAt %v for status %q", got.CancelledAt, got.Status)
			}
		})
	}
	t.Run("the cancellation's instant is its step's", func(t *testing.T) {
		got := listed[approvedThenCancelled].CancelledAt
		if want := w.cancelledAt(approvedThenCancelled); got == nil || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("cancelledAt %v, want the step's %v in UTC", got, want)
		}
	})
	t.Run("the person's identifiers are the employee row's", func(t *testing.T) {
		if got := listed[archived].Employee; got.ID != archivedPerson {
			t.Errorf("the archived person's record names %v, want %v", got.ID, archivedPerson)
		}
		if got := listed[bornApproved]; got.Employee.ID != e || got.From != w.day(7) || got.Through != w.day(7) {
			t.Errorf("the born-approved record: %+v", got)
		}
	})
	t.Run("CONTROL: the other business lists its own record", func(t *testing.T) {
		if _, ok := v.apiListed(v.day(7), v.day(37))[otherBusiness]; !ok {
			t.Error("the other business's approved record is not on its own read -- its absence above proves nothing")
		}
	})
}

// TestLeaveAPIDB_TheClassIsClassOfForEveryCode (Kabul 3, D7): for every code of leaverules.Codes() an approved record's
// listed class is ClassOf's, and the statement's own CASE -- read from db/queries/leave.sql and run on its own -- gives
// ClassOf's class for each code and NULL for a code outside it.
func TestLeaveAPIDB_TheClassIsClassOfForEveryCode(t *testing.T) {
	w := newLeaveWorld(t)
	ids := map[leaverules.Code]uuid.UUID{}
	for i, c := range leaverules.Codes() {
		ids[c] = w.record(rec{person: w.employee, code: string(c), from: w.day(7 + i), to: w.day(7 + i), born: "approved"})
	}
	listed := w.apiListed(w.day(7), w.day(37))
	for _, c := range leaverules.Codes() {
		t.Run("listed/"+string(c), func(t *testing.T) {
			got, ok := listed[ids[c]]
			if !ok {
				t.Fatal("the approved record is not listed")
			}
			if want := apiClassFor(t, c); got.Class != want {
				t.Errorf("class %q, want ClassOf's %q", got.Class, want)
			}
		})
	}

	expr := approvedLeaveCase(t)
	classOf := func(code string) *string {
		t.Helper()
		var out *string
		if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT (`+expr+`)::text`, code).Scan(&out)
		}); err != nil {
			t.Fatalf("run the statement's CASE on %q: %v", code, err)
		}
		return out
	}
	for _, c := range leaverules.Codes() {
		t.Run("the CASE/"+string(c), func(t *testing.T) {
			if got, want := classOf(string(c)), apiClassFor(t, c); got == nil || *got != string(want) {
				t.Errorf("the CASE gives %v, ClassOf %q", got, want)
			}
		})
	}
	t.Run("the CASE/a code outside it", func(t *testing.T) {
		if got := classOf("not_a_code"); got != nil {
			t.Errorf("the CASE gives %q for a code outside the mapping, want NULL", *got)
		}
	})
}

// approvedLeaveCase is ListApprovedLeaveForAPI's CASE over type_code, read from the statement's source, with the column
// replaced by the query's one parameter.
func approvedLeaveCase(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "leave.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	at := strings.Index(src, "-- name: ListApprovedLeaveForAPI ")
	if at < 0 {
		t.Fatal("PREMISE: leave.sql has no ListApprovedLeaveForAPI")
	}
	stmt := src[at:]
	if next := strings.Index(stmt[1:], "-- name: "); next >= 0 {
		stmt = stmt[:next+1]
	}
	m := regexp.MustCompile(`(?s)CASE r\.type_code\s.*?\bEND\b`).FindString(stmt)
	if m == "" || strings.Count(m, "WHEN") != len(leaverules.Codes()) {
		t.Fatalf("PREMISE: the statement's CASE over type_code is %q, want one WHEN per code", m)
	}
	return strings.Replace(m, "r.type_code", "$1::text", 1)
}

// rewritingDBTX rewrites one piece of the statements it runs: the read's CASE losing a code's WHEN is a code outside it.
type rewritingDBTX struct {
	store.DBTX
	from, to string
	hit      *atomic.Bool
}

func (r rewritingDBTX) Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	if strings.Contains(sql, r.from) {
		r.hit.Store(true)
		sql = strings.Replace(sql, r.from, r.to, 1)
	}
	return r.DBTX.Query(ctx, sql, args...)
}

// TestLeaveAPIDB_AnUnknownClassFailsTheWholeRead (Kabul 3, choice 4): 00144's CHECK admits no code outside the six, so
// the unknown code is made where it would arise -- the read's CASE, with annual's WHEN cut out, meets an annual record
// as a code outside its mapping. The whole read answers ErrAPIUnknownClass and no entry: the day off beside it is not
// served alone, and the annual one is neither dropped nor read as paid. CONTROL: the shipped statement lists both.
func TestLeaveAPIDB_AnUnknownClassFailsTheWholeRead(t *testing.T) {
	w := newLeaveWorld(t)
	annual := w.record(rec{person: w.employee, code: "annual", from: w.day(7), to: w.day(7), born: "approved"})
	dayOff := w.record(rec{person: w.employee, code: "day_off", from: w.day(8), to: w.day(8), born: "approved"})
	if got := w.apiListed(w.day(7), w.day(14)); len(got) != 2 || got[annual].Class != APIClassPaid || got[dayOff].Class != APIClassRest {
		t.Fatalf("CONTROL: the shipped statement lists %+v", got)
	}
	var hit atomic.Bool
	w.svc.wrap = func(inner store.DBTX) store.DBTX {
		return rewritingDBTX{DBTX: inner, from: "WHEN 'annual' THEN 'paid'", to: "", hit: &hit}
	}
	defer func() { w.svc.wrap = nil }()
	page, err := w.svc.ApprovedForAPI(context.Background(), w.tenant, APIQuery{From: w.day(7), To: w.day(14), Limit: APIMaxLimit, Bound: apiTestBound})
	if !hit.Load() {
		t.Fatal("PREMISE: the read's statement carries no annual WHEN to cut")
	}
	if !errors.Is(err, ErrAPIUnknownClass) || len(page.Entries) != 0 || page.HasMore {
		t.Fatalf("a code outside the CASE: %v, %d entries; want ErrAPIUnknownClass and none", err, len(page.Entries))
	}
	for _, leak := range []string{"annual", w.employee.String(), annual.String(), w.day(7).String()} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("the error %q names %q", err, leak)
		}
	}
}

// TestLeaveAPIDB_ACancellationIsReadAndALockedWeekKeepsTheRecord (Kabul 4, choice 5): an approved record the panel
// cancels reads cancelled on the next read, with its step's instant; in a locked unit-week the panel's cancellation is
// refused (tenant.ErrWeekLocked) and the read still says approved.
func TestLeaveAPIDB_ACancellationIsReadAndALockedWeekKeepsTheRecord(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	open := w.record(rec{person: w.employee, code: "annual", from: w.day(8), to: w.day(8), born: "approved"})
	if got := w.apiListed(w.day(7), w.day(14))[open]; got.Status != APIApproved || got.CancelledAt != nil {
		t.Fatalf("PREMISE: before the cancellation %+v", got)
	}
	if err := w.svc.Cancel(ctx, w.as(w.owner), open); err != nil {
		t.Fatalf("cancel the approved record: %v", err)
	}
	got := w.apiListed(w.day(7), w.day(14))[open]
	if want := w.cancelledAt(open); got.Status != APICancelled || got.CancelledAt == nil || !got.CancelledAt.Equal(want) {
		t.Errorf("after the cancellation %+v, want cancelled at %v", got, want)
	}

	locked := w.record(rec{person: w.employee, code: "annual", from: w.day(2), to: w.day(2), born: "approved"})
	w.exec(`INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
	        VALUES ($1, $2, NULL, $3, 'lock', $4)`, w.tenant, w.venueA, pgDay(w.base), w.owner)
	if err := w.svc.Cancel(ctx, w.as(w.owner), locked); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Fatalf("the cancellation in a locked week: %v, want tenant.ErrWeekLocked", err)
	}
	if got := w.apiListed(w.day(0), w.day(6))[locked]; got.Status != APIApproved || got.CancelledAt != nil {
		t.Errorf("the locked week's record after the refused cancellation: %+v, want approved", got)
	}
}

// TestLeaveAPIDB_TheWindowsEdges (Kabul 5): a record that ends on the range's first day and one that starts on its last
// are listed, one that ends the day before and one that starts the day after are not, and a 366-day record ending on the
// first day -- the longest 00144 admits, starting at the read's floor -- is listed.
func TestLeaveAPIDB_TheWindowsEdges(t *testing.T) {
	w := newLeaveWorld(t)
	from, to := w.day(14), w.day(20)
	approved := func(start, end workweek.Date) uuid.UUID {
		return w.record(rec{person: w.newPerson(nil), code: "annual", from: start, to: end, born: "approved"})
	}
	endsOnFrom := approved(w.day(10), from)
	startsOnTo := approved(to, w.day(22))
	endsBefore := approved(w.day(10), w.day(13))
	startsAfter := approved(w.day(21), w.day(21))
	longest := approved(APIFloor(from), from)
	if n := (workweek.Range{From: APIFloor(from), Through: from}).Days(); n != 366 {
		t.Fatalf("PREMISE: the longest record holds %d days", n)
	}
	listed := w.apiListed(from, to)
	for _, c := range []struct {
		name   string
		id     uuid.UUID
		listed bool
	}{
		{"ends on the first day", endsOnFrom, true},
		{"starts on the last day", startsOnTo, true},
		{"ends the day before", endsBefore, false},
		{"starts the day after", startsAfter, false},
		{"366 days, starting at the floor", longest, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, ok := listed[c.id]; ok != c.listed {
				t.Errorf("listed %v, want %v", ok, c.listed)
			}
		})
	}
}

// TestLeaveAPIDB_TheCursorsWalk (Kabul 5, D5, choice 3): four approved records walked one per page. Between the second
// and the third page a pending record BEHIND the cursor is approved, a NEW approved record is inserted behind it, and
// the fourth record AHEAD of it is cancelled: the walk sees each of the four exactly once -- the fourth as cancelled --
// and neither the one approved nor the one inserted behind it; the next read of the period has both.
func TestLeaveAPIDB_TheCursorsWalk(t *testing.T) {
	w := newLeaveWorld(t)
	from, to := w.day(14), w.day(20)
	var four []uuid.UUID
	for i := range 4 {
		four = append(four, w.record(rec{person: w.newPerson(nil), code: "annual", from: w.day(14 + i), to: w.day(14 + i), born: "approved"}))
	}
	behind := w.record(rec{person: w.newPerson(nil), code: "annual", from: from, to: from, born: "pending", by: w.branchA})

	seen := map[uuid.UUID]int{}
	var order []uuid.UUID
	var status []APIStatus
	var after *APICursor
	var inserted uuid.UUID
	for page := 0; ; page++ {
		if page > 10 {
			t.Fatal("the walk does not end")
		}
		if page == 2 {
			w.step(behind, "approved", w.head)
			inserted = w.record(rec{person: w.newPerson(nil), code: "annual", from: from, to: from, born: "approved"})
			w.step(four[3], "cancelled", w.owner)
		}
		p := w.apiPage(from, to, after, 1)
		for _, e := range p.Entries {
			seen[e.ID]++
			order = append(order, e.ID)
			status = append(status, e.Status)
		}
		if p.HasMore != (p.Next != nil) {
			t.Fatalf("page %d: hasMore %v, next %v", page, p.HasMore, p.Next)
		}
		if !p.HasMore {
			break
		}
		after = p.Next
	}
	if len(order) != 4 {
		t.Fatalf("the walk listed %v, want the four records", order)
	}
	for i, id := range four {
		if order[i] != id || seen[id] != 1 {
			t.Errorf("record %d: listed %d time(s) at position %v", i, seen[id], order)
		}
	}
	if status[3] != APICancelled || status[0] != APIApproved {
		t.Errorf("the walk's statuses %v, want the fourth cancelled", status)
	}
	if seen[behind] != 0 {
		t.Error("the record approved behind the cursor is in the walk that passed it")
	}
	if inserted == uuid.Nil || seen[inserted] != 0 {
		t.Errorf("the approved record inserted behind the cursor (%v) is in the walk that passed it: %d", inserted, seen[inserted])
	}
	again := w.apiListed(from, to)
	if _, ok := again[behind]; !ok || again[four[3]].Status != APICancelled {
		t.Errorf("the period's next read: %+v, want the record approved behind the cursor and the cancelled fourth", again)
	}
	if _, ok := again[inserted]; !ok {
		t.Error("the period's next read does not list the approved record inserted behind the cursor")
	}
}

// TestLeaveAPIDB_RLSHidesAnotherBusinesssRecords (CLAUDE.md §6, §8): in one business's transaction the read's tables,
// each queried alone WITHOUT a tenant_id predicate (leave_records and leave_steps, no JOIN), show its own approved record and
// not the other business's record or its step -- RLS alone, table by table; and the
// statement handed the other business's id answers nothing. CONTROL: the other business's own transaction sees its row.
func TestLeaveAPIDB_RLSHidesAnotherBusinesssRecords(t *testing.T) {
	a, b := newLeaveWorld(t), newLeaveWorld(t)
	ownA := a.record(rec{person: a.employee, code: "annual", from: a.day(7), to: a.day(7), born: "approved"})
	ownB := b.record(rec{person: b.employee, code: "annual", from: b.day(7), to: b.day(7), born: "approved"})
	b.step(ownB, "cancelled", b.owner)
	ctx := context.Background()
	unfiltered := func(w *leaveWorld) map[uuid.UUID]bool {
		t.Helper()
		out := map[uuid.UUID]bool{}
		if err := w.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			// Each table alone, no JOIN: a JOIN to another RLS table would hide the other business's row even with
			// this table's policy off (the security audit's note). B's record carries a step, so leave_steps is read too.
			rows, err := tx.Query(ctx, `SELECT id FROM leave_records UNION ALL SELECT record_id FROM leave_steps`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id uuid.UUID
				if err := rows.Scan(&id); err != nil {
					return err
				}
				out[id] = true
			}
			return rows.Err()
		}); err != nil {
			t.Fatalf("the unfiltered read: %v", err)
		}
		return out
	}
	if got := unfiltered(a); !got[ownA] || got[ownB] {
		t.Errorf("business A's transaction, no tenant_id predicate: own %v, the other's %v", got[ownA], got[ownB])
	}
	if got := unfiltered(b); !got[ownB] {
		t.Error("CONTROL: business B's transaction does not see its own record")
	}
	var crossed int
	if err := a.data.WithTenant(ctx, a.tenant, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListApprovedLeaveForAPI(ctx, store.ListApprovedLeaveForAPIParams{TenantID: b.tenant,
			FloorDay: pgDay(APIFloor(b.day(7))), ToDay: pgDay(b.day(7)), FromDay: pgDay(b.day(7)), AfterDay: pgDay(APIFloor(b.day(7))),
			AfterID: uuid.Nil, PageSize: 10})
		crossed = len(rows)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if crossed != 0 {
		t.Errorf("the statement handed B's id in A's transaction answered %d row(s)", crossed)
	}
}
