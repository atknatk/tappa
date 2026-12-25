package billing

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

// M17-07 -- a person brought back from the archive (00138-00141; user decisions 2026-12-17, option 1, and
// 2026-12-19, "visible to the operator" and "Kalıcı işaret"). The unarchive keeps both billing stamps, so the row
// still describes its first period and is billed over it; the new working period is not billed (the named cost)
// until a lifecycle events table exists (T328). The unarchive also writes a permanent mark (returned_at, 00139; the
// way out of the archive cannot skip it, 00141), and the row STAYS in unstamped_employees -- by its disagreeing
// status and, after a second archive, by the mark alone: that count is how the operator sees the lever (an owner can
// stop billing for staff by archive -> unarchive). The archive is a row
// inserted as it stands after a March archive -- the stamps are COALESCE(..., now()) and a test cannot be in March --
// and the way back is the product's own statement (store.UnarchiveEmployee) and then the activation's shape
// (ConsumeInviteAndActivate: status 'active', activated_at = COALESCE(activated_at, now())). The unarchive's own
// moment writes no stamp, so "unarchived in June" and "unarchived today" are the same row; June through December are
// asserted unbilled.

// rtMonths previews each month and returns its count and unstamped count, keyed "2006-01".
func rtMonths(t *testing.T, f *fixture, months ...Month) map[string][2]int {
	t.Helper()
	out := map[string][2]int{}
	for _, m := range months {
		d, err := f.book.Preview(context.Background(), f.tenantID, m)
		if err != nil {
			t.Fatalf("Preview %v: %v", m, err)
		}
		out[time.Date(m.Year, m.Month, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")] = [2]int{d.EmployeeCount, d.UnstampedEmployees}
	}
	return out
}

func rtExec(t *testing.T, f *fixture, fn func(ctx context.Context, tx pgx.Tx) error) {
	t.Helper()
	if err := f.data.WithTenant(context.Background(), f.tenantID, fn); err != nil {
		t.Fatal(err)
	}
}

// rtUnarchive runs the product's statement and asserts it brought the row back.
func rtUnarchive(t *testing.T, f *fixture, id uuid.UUID) {
	t.Helper()
	rtExec(t, f, func(ctx context.Context, tx pgx.Tx) error {
		row, err := store.New(tx).UnarchiveEmployee(ctx, store.UnarchiveEmployeeParams{TenantID: f.tenantID, ID: id})
		if err == nil && row.Status != "invited" {
			t.Fatalf("UnarchiveEmployee answered %q", row.Status)
		}
		return err
	})
}

// rtActivate is the activation's shape: ConsumeInviteAndActivate's two assignments.
func rtActivate(t *testing.T, f *fixture, id uuid.UUID) {
	t.Helper()
	rtExec(t, f, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE employees SET status = 'active', activated_at = COALESCE(activated_at, now())
		                        WHERE tenant_id = $1 AND id = $2 AND status = 'invited'`, f.tenantID, id)
		return err
	})
}

var rtWorked = []Month{{2026, time.January}, {2026, time.February}, {2026, time.March}}
var rtAfter = []Month{{2026, time.June}, {2026, time.July}, {2026, time.October}, {2026, time.December}}

// TestBillingDB_AReturnedPersonKeepsTheMonthsTheyWorked: worked January to March, archived in March, brought back.
// January, February and March still count them -- before and after the new activation. Once back they are counted
// as unstamped in every month (the operator's signal, user decision 2026-12-19); archived, they are not. June onwards
// does not bill them: the named cost (the new period is not billed).
//
// MUTANTS (measured): 00138's agreement conjunct dropped from tappa_employee_is_billable -> the worked months count
// 0; an exclusion of the returned shape added to the preview's unstamped count -> unstamped 0; UnarchiveEmployee
// clearing the stamps again -> the worked months count 0.
func TestBillingDB_AReturnedPersonKeepsTheMonthsTheyWorked(t *testing.T) {
	f := newFixture(t, *at("2020-01-01T00:00:00Z"), maltaZone, "standard")
	id := f.hire(t, "returned", "deactivated", at("2026-01-10T09:00:00Z"), at("2026-03-20T17:00:00Z"))

	check := func(when string, unstamped int) {
		t.Helper()
		for k, v := range rtMonths(t, f, rtWorked...) {
			if v != [2]int{1, unstamped} {
				t.Errorf("%s, %s: counts %d (unstamped %d), want 1 (%d) -- a month they worked must not move, and "+
					"a returned person stays visible as unstamped", when, k, v[0], v[1], unstamped)
			}
		}
		for k, v := range rtMonths(t, f, rtAfter...) {
			if v != [2]int{0, unstamped} {
				t.Errorf("%s, %s: counts %d (unstamped %d), want 0 (%d) -- the new period is not billed (the named cost)",
					when, k, v[0], v[1], unstamped)
			}
		}
	}
	check("archived (the control)", 0)
	rtUnarchive(t, f, id)
	check("brought back, invited", 1)
	rtActivate(t, f, id)
	check("activated again", 1)
}

// TestBillingDB_AClosedMonthFreezesAReturnedPerson: the CLOSE's own copy of the two counts (B2 of the M17-07 third
// eye). January 2026 is closed with a returned, re-activated person on the roster: the frozen row counts them once
// and carries unstamped_employees = 1 -- the operator's signal survives the freeze.
//
// MUTANTS (measured): an exclusion of the returned shape added to CloseBillingPeriod's unstamped count -> 0; 00138's
// agreement conjunct dropped -> employee_count 0.
func TestBillingDB_AClosedMonthFreezesAReturnedPerson(t *testing.T) {
	f := newFixture(t, *at("2020-01-01T00:00:00Z"), maltaZone, "standard")
	id := f.hire(t, "returned", "deactivated", at("2026-01-10T09:00:00Z"), at("2026-03-20T17:00:00Z"))
	rtUnarchive(t, f, id)
	rtActivate(t, f, id)
	jan := Month{2026, time.January}
	frozen, err := f.book.Close(context.Background(), f.tenantID, jan, f.adminID)
	if err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !frozen.Frozen || frozen.EmployeeCount != 1 || frozen.UnstampedEmployees != 1 {
		t.Errorf("the frozen January: frozen %v, counts %d (unstamped %d), want true, 1 (1)",
			frozen.Frozen, frozen.EmployeeCount, frozen.UnstampedEmployees)
	}
	again, err := f.book.Period(context.Background(), f.tenantID, jan)
	if err != nil {
		t.Fatalf("Period: %v", err)
	}
	if !again.Frozen || again.EmployeeCount != 1 || again.UnstampedEmployees != 1 {
		t.Errorf("January read back: frozen %v, counts %d (unstamped %d), want true, 1 (1)",
			again.Frozen, again.EmployeeCount, again.UnstampedEmployees)
	}
}

// TestBillingDB_AReturnedPersonWhoNeverActivatedIsNeverBilledButIsVisible: archived before ever activating (only
// deactivated_at), brought back -- 'invited' with a leaving stamp -- and activated: never billable; unstamped once
// back. The control beside it, "marked invited but carrying an activation date", is excluded and unstamped as before.
func TestBillingDB_AReturnedPersonWhoNeverActivatedIsNeverBilledButIsVisible(t *testing.T) {
	f := newFixture(t, *at("2020-01-01T00:00:00Z"), maltaZone, "standard")
	id := f.hire(t, "never activated", "deactivated", nil, at("2026-03-20T17:00:00Z"))
	all := append(append([]Month{}, rtWorked...), rtAfter...)
	for _, step := range []struct {
		name      string
		do        func()
		unstamped int
	}{
		{"archived", func() {}, 0},
		{"brought back", func() { rtUnarchive(t, f, id) }, 1},
		{"activated again", func() { rtActivate(t, f, id) }, 1},
	} {
		step.do()
		for k, v := range rtMonths(t, f, all...) {
			if v != [2]int{0, step.unstamped} {
				t.Errorf("%s, %s: counts %d (unstamped %d), want 0 (%d)", step.name, k, v[0], v[1], step.unstamped)
			}
		}
	}
	f.hire(t, "invited with an activation date", "invited", at("2026-02-01T09:00:00Z"), nil)
	for k, v := range rtMonths(t, f, rtWorked...) {
		if v != [2]int{0, 2} {
			t.Errorf("CONTROL, %s: counts %d (unstamped %d), want 0 (2) -- the third disagreeing case is still excluded", k, v[0], v[1])
		}
	}
}

// rtArchive is the product's archive statement (store.DeactivateEmployee) with a last working day.
func rtArchive(t *testing.T, f *fixture, id uuid.UUID, lastDay time.Time) {
	t.Helper()
	rtExec(t, f, func(ctx context.Context, tx pgx.Tx) error {
		_, err := store.New(tx).DeactivateEmployee(ctx, store.DeactivateEmployeeParams{
			TerminationDate: pgtype.Date{Time: lastDay, Valid: true}, TenantID: f.tenantID, ID: id})
		return err
	})
}

func rtMark(t *testing.T, f *fixture, id uuid.UUID) *time.Time {
	t.Helper()
	var mark *time.Time
	rtExec(t, f, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT returned_at FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, id).Scan(&mark)
	})
	return mark
}

// TestBillingDB_ASecondArchiveKeepsAReturnedPersonVisible is the M17-07 security round 2 finding (ORTA), as the
// auditor measured it, and the user's decision of 2026-12-19 ("Kalıcı işaret"): activated in January, archived on 1
// February, brought back, activated again, worked March to May, archived again on 1 June. Both stamps are
// COALESCE'd, so after the second archive the row AGREES with them again -- without 00139's mark it would leave
// unstamped_employees, and March to May (never billed: the named cost) would be closed with no trace. With the mark:
// each frozen month carries unstamped_employees 1, and the open month's preview counts them too
// (TestOpReadTenantBilling_EveryMonthIsTheTenantsOwnFigure holds the operator's read to the preview).
//
// MUTANTS this test is written to catch (not run locally -- user rule 2026-12-19): the preview's or the close's
// "OR e.returned_at IS NOT NULL" dropped -> the open month or the frozen months answer 0; the unarchive's mark not
// written -> both 0.
func TestBillingDB_ASecondArchiveKeepsAReturnedPersonVisible(t *testing.T) {
	f := newFixture(t, *at("2020-01-01T00:00:00Z"), maltaZone, "standard")
	id := f.hire(t, "came back and left again", "deactivated", at("2026-01-10T09:00:00Z"), at("2026-02-01T09:00:00Z"))
	rtUnarchive(t, f, id)
	rtActivate(t, f, id)
	rtArchive(t, f, id, time.Date(2026, time.May, 31, 0, 0, 0, 0, time.UTC))
	var status string
	rtExec(t, f, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT status FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, id).Scan(&status)
	})
	if status != "deactivated" || rtMark(t, f, id) == nil {
		t.Fatalf("PREMISE: after the second archive the row is %q with mark %v, want deactivated and marked", status, rtMark(t, f, id))
	}
	// PREMISE (third eye B1): the row AGREES with its stamps again -- so the mark alone keeps it counted below.
	var agrees bool
	rtExec(t, f, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tappa_employee_lifecycle_status(activated_at, deactivated_at) = status
		                           FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, id).Scan(&agrees)
	})
	if !agrees {
		t.Fatal("PREMISE: after the second archive the row still disagrees with its stamps; the test would not isolate the mark")
	}
	for _, m := range []Month{{2026, time.March}, {2026, time.April}, {2026, time.May}} {
		frozen, err := f.book.Close(context.Background(), f.tenantID, m, f.adminID)
		if err != nil {
			t.Fatalf("Close %v: %v", m, err)
		}
		if !frozen.Frozen || frozen.UnstampedEmployees != 1 || frozen.EmployeeCount != 0 {
			t.Errorf("%v frozen: counts %d (unstamped %d), want 0 (1) -- the second period is not billed, so the "+
				"operator must see the person", m, frozen.EmployeeCount, frozen.UnstampedEmployees)
		}
	}
	now := time.Now().UTC()
	open, err := f.book.Preview(context.Background(), f.tenantID, Month{now.Year(), now.Month()})
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if open.UnstampedEmployees != 1 {
		t.Errorf("the open month: unstamped %d, want 1 -- the mark keeps a re-archived returned person visible", open.UnstampedEmployees)
	}
}

// TestBillingDB_TheReturnedMarkIsWrittenOnceAndKept: the first unarchive writes the mark; a second archive and a
// second unarchive (a later transaction, a later now()) keep the FIRST instant (UnarchiveEmployee's COALESCE).
func TestBillingDB_TheReturnedMarkIsWrittenOnceAndKept(t *testing.T) {
	f := newFixture(t, *at("2020-01-01T00:00:00Z"), maltaZone, "standard")
	id := f.hire(t, "twice back", "deactivated", at("2026-01-10T09:00:00Z"), at("2026-02-01T09:00:00Z"))
	if m := rtMark(t, f, id); m != nil {
		t.Fatalf("PREMISE: an archived row carries a mark before any unarchive: %v", m)
	}
	rtUnarchive(t, f, id)
	first := rtMark(t, f, id)
	if first == nil {
		t.Fatal("the unarchive wrote no mark")
	}
	rtActivate(t, f, id)
	rtArchive(t, f, id, time.Date(2026, time.May, 31, 0, 0, 0, 0, time.UTC))
	if m := rtMark(t, f, id); m == nil || !m.Equal(*first) {
		t.Errorf("after the second archive the mark is %v, want the first %v", m, first)
	}
	rtUnarchive(t, f, id)
	if m := rtMark(t, f, id); m == nil || !m.Equal(*first) {
		t.Errorf("after the second unarchive the mark is %v, want the first %v -- it is never overwritten", m, first)
	}
}

// TestBillingDB_TheReturnedMarkCannotBeClearedOrForged: 00139's and 00141's guards, as tappa_app (the fixture's
// connection) and as the table's owner (a hand-written repair): clearing or changing a mark, writing one outside the
// unarchive's transition (an active row's `SET status = 'invited', returned_at = now()` among them -- third eye B2) or
// at another instant, inserting a marked row, and leaving the archive WITHOUT the mark (`SET status = 'invited'`
// alone, deploy/README.md's old maintenance shape -- security round 3) are 23514 under their constraint names.
func TestBillingDB_TheReturnedMarkCannotBeClearedOrForged(t *testing.T) {
	f := newFixture(t, *at("2020-01-01T00:00:00Z"), maltaZone, "standard")
	marked := f.hire(t, "marked", "deactivated", at("2026-01-10T09:00:00Z"), at("2026-02-01T09:00:00Z"))
	rtUnarchive(t, f, marked)
	plain := f.hire(t, "never archived", "active", at("2026-01-10T09:00:00Z"), nil)
	archived := f.hire(t, "archived", "deactivated", at("2026-01-10T09:00:00Z"), at("2026-02-01T09:00:00Z"))
	cases := []struct {
		name, sql string
		args      []any
		want      string
	}{
		{"clear a mark", `UPDATE employees SET returned_at = NULL WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, marked}, "employees_returned_at_is_permanent"},
		{"move a mark", `UPDATE employees SET returned_at = now() WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, marked}, "employees_returned_at_is_permanent"},
		{"mark a person never archived", `UPDATE employees SET returned_at = now() WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, plain}, "employees_returned_at_is_written_by_the_unarchive"},
		{"mark an archived person without bringing them back", `UPDATE employees SET returned_at = now() WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, archived}, "employees_returned_at_is_written_by_the_unarchive"},
		{"backdate the mark of an unarchive", `UPDATE employees SET status = 'invited', returned_at = now() - interval '1 day' WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, archived}, "employees_returned_at_is_written_by_the_unarchive"},
		{"forge a return on an active row", `UPDATE employees SET status = 'invited', returned_at = now() WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, plain}, "employees_returned_at_is_written_by_the_unarchive"},
		{"leave the archive without the mark", `UPDATE employees SET status = 'invited' WHERE tenant_id = $1 AND id = $2`, []any{f.tenantID, archived}, "employees_leaving_the_archive_needs_the_returned_mark"},
		{"insert a marked row", `INSERT INTO employees (tenant_id, location_id, full_name, returned_at) VALUES ($1, $2, 'x', now())`, []any{f.tenantID, f.locationID}, "employees_returned_at_is_written_by_the_unarchive"},
	}
	check := func(who string, err error, want string) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != want {
			t.Errorf("%s: %v, want 23514 %s", who, err, want)
		}
	}
	for _, c := range cases {
		err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, e := tx.Exec(ctx, c.sql, c.args...)
			return e
		})
		check("tappa_app, "+c.name, err, c.want)
	}
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the owner half needs the table owner's connection")
	}
	conn, err := pgx.Connect(context.Background(), ownerDSN)
	if err != nil {
		t.Fatalf("owner connect: %v", err)
	}
	defer conn.Close(context.Background())
	for _, c := range cases {
		tx, err := conn.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		_, e := tx.Exec(context.Background(), c.sql, c.args...)
		if rb := tx.Rollback(context.Background()); rb != nil {
			t.Fatal(rb)
		}
		check("the owner, "+c.name, e, c.want)
	}
	if m := rtMark(t, f, marked); m == nil {
		t.Error("CONTROL: the honest mark is gone")
	}
}
