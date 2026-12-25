package db_test

// countblocks_external_test.go -- the two read-only counts deploy/README.md hands to ops before the M17 deploy: M17-02's
// baseline ("M17-02 taban sayımı") and the deploy window's taps per hour ("Deploy penceresi — saatlik dokunuş sayımı").
// The text is read from the README, never copied here; the precedent is worklock's T22 count test.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/dbenv"
)

const (
	cbBaselineMarker = "AS m17_02_admin_users"
	cbTapHoursMarker = "AS taps_mon_fri"
)

// cbBlock is deploy/README.md's whole read-only block around marker, from its BEGIN READ ONLY to its ROLLBACK, the role
// guard included, exactly as psql would send it (neither block takes a parameter).
func cbBlock(t *testing.T, marker string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	if n := strings.Count(doc, marker); n != 1 {
		t.Fatalf("PREMISE: deploy/README.md holds %q %d times, want 1", marker, n)
	}
	at := strings.Index(doc, marker)
	from := strings.LastIndex(doc[:at], "BEGIN READ ONLY")
	end := strings.Index(doc[at:], "ROLLBACK;")
	if from < 0 || end < 0 {
		t.Fatalf("PREMISE: %q is not inside a BEGIN READ ONLY ... ROLLBACK; block", marker)
	}
	return doc[from : at+end+len("ROLLBACK;")]
}

// cbStatement is the block's statement carrying marker alone, from its SELECT to its semicolon: the baseline read.
func cbStatement(t *testing.T, block, marker string) string {
	t.Helper()
	at := strings.Index(block, marker)
	from := strings.LastIndex(block[:at], "SELECT ")
	end := strings.Index(block[at:], ";")
	if from < 0 || end < 0 {
		t.Fatalf("PREMISE: %q is not inside a SELECT ... ; statement", marker)
	}
	return block[from : at+end]
}

// cbRun sends sql in one simple-protocol message on conn (psql's way: statement after statement, the first error stops
// the rest) and returns every result it got and the first error's SQLSTATE ("" when it ran).
func cbRun(t *testing.T, conn *pgx.Conn, sql string) (results []*pgconn.Result, code string) {
	t.Helper()
	results, code, _ = cbRunMessage(t, conn, sql)
	return results, code
}

// cbRunMessage is cbRun with the first error's message as well ("" when it ran).
func cbRunMessage(t *testing.T, conn *pgx.Conn, sql string) (results []*pgconn.Result, code, message string) {
	t.Helper()
	results, err := conn.PgConn().Exec(context.Background(), sql).ReadAll()
	if err == nil {
		return results, "", ""
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Fatalf("the block: %v, want a server error or none", err)
	}
	return results, pg.Code, pg.Message
}

// cbUnguarded is block with its DO $$ ... $$; role guard cut out: the CONTROL that the belt is the guard's.
func cbUnguarded(t *testing.T, block string) string {
	t.Helper()
	from := strings.Index(block, "DO $$")
	if from < 0 {
		t.Fatal("PREMISE: the block has no DO $$ guard")
	}
	end := strings.Index(block[from:], "\n$$;\n")
	if end < 0 {
		t.Fatal("PREMISE: the guard's DO $$ is not closed by a $$; line")
	}
	return block[:from] + block[from+end+len("\n$$;\n"):]
}

func cbConnect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// cbTable is one result of a block: its column names and its rows as text.
type cbTable struct {
	columns []string
	rows    [][]string
}

// cbFind is the result among results whose columns carry column; found false when none does.
func cbFind(results []*pgconn.Result, column string) (table cbTable, found bool) {
	for _, r := range results {
		var tb cbTable
		for _, f := range r.FieldDescriptions {
			tb.columns = append(tb.columns, f.Name)
		}
		if !slices.Contains(tb.columns, column) {
			continue
		}
		for _, row := range r.Rows {
			values := make([]string, 0, len(row))
			for _, v := range row {
				values = append(values, string(v))
			}
			tb.rows = append(tb.rows, values)
		}
		return tb, true
	}
	return cbTable{}, false
}

// cbOf is the rows of table whose first column (the business ordinal) is business.
func cbOf(table cbTable, business string) [][]string {
	var rows [][]string
	for _, r := range table.rows {
		if len(r) > 0 && r[0] == business {
			rows = append(rows, r)
		}
	}
	return rows
}

var cbIDShape = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-`)

// cbNamesNothing fails unless every column of table is in want, in that order, and every value is a whole number or,
// in a column vocab names, one of its closed words: so no name, no e-mail, no code, no title and no id can be printed.
func cbNamesNothing(t *testing.T, what string, table cbTable, want []string, vocab map[string][]string) {
	t.Helper()
	if !slices.Equal(table.columns, want) {
		t.Errorf("%s: the columns %v, want %v", what, table.columns, want)
		return
	}
	for _, row := range table.rows {
		for i, v := range row {
			if cbIDShape.MatchString(v) || strings.Contains(v, "@") {
				t.Errorf("%s: a value %q looks like an id or an address", what, v)
			}
			if words, closed := vocab[table.columns[i]]; closed {
				if !slices.Contains(words, v) {
					t.Errorf("%s: %s = %q, not one of its closed words %v", what, table.columns[i], v, words)
				}
				continue
			}
			if n, err := strconv.ParseInt(v, 10, 64); err != nil || n < 0 {
				t.Errorf("%s: %s = %q, want a whole number", what, table.columns[i], v)
			}
		}
	}
}

// cbBelts is what both blocks owe before they count: the role belt and the read-only transaction.
//
//   - THE ROLE BELT: under tappa_app (RLS, FORCE) the block stops at its guard -- 42501 with the guard's own message
//     -- and prints no count: a role RLS filters would read a false 0. CONTROLS: the owner runs it and gets the
//     count's result; and the block with its guard cut out does not pass the belt under tappa_app (a column-limited
//     table's "permission denied" is 42501 too, so the code alone would not tell the guard from its absence).
//   - IT WRITES NOTHING: the block's first line is begin, its next two are the lock and statement timeouts, it ends
//     with ROLLBACK and carries no other transaction statement to lift the mode, and the mode holds -- the same block
//     with a write spliced before its ROLLBACK is refused with 25006.
func cbBelts(t *testing.T, appDSN, ownerDSN, block, column, begin, guard string) {
	t.Run("the role belt", func(t *testing.T) {
		stopped := func(sql string) (bool, string, string, bool) {
			results, code, message := cbRunMessage(t, cbConnect(t, appDSN), sql)
			_, counted := cbFind(results, column)
			return code == "42501" && strings.HasPrefix(message, guard), code, message, counted
		}
		ok, code, message, counted := stopped(block)
		if !ok {
			t.Fatalf("under tappa_app: SQLSTATE %q %q, want 42501 from the guard (%q)", code, message, guard)
		}
		if counted {
			t.Error("under tappa_app the block printed a count")
		}
		if ok, code, message, _ := stopped(cbUnguarded(t, block)); ok {
			t.Errorf("CONTROL: with the guard cut out the belt still passes under tappa_app (SQLSTATE %q %q)", code, message)
		}
		results, code := cbRun(t, cbConnect(t, ownerDSN), block)
		if code != "" {
			t.Fatalf("CONTROL: under the owner: SQLSTATE %q, want none", code)
		}
		if _, found := cbFind(results, column); !found {
			t.Error("CONTROL: under the owner the block printed no count")
		}
	})

	t.Run("it writes nothing", func(t *testing.T) {
		lines := strings.Split(block, "\n")
		if len(lines) < 4 || lines[0] != begin || lines[len(lines)-1] != "ROLLBACK;" {
			t.Fatalf("the block is not one %q ... ROLLBACK; transaction:\n%s", begin, block)
		}
		if !strings.HasPrefix(lines[1], "SET LOCAL lock_timeout = '") || !strings.HasPrefix(lines[2], "SET LOCAL statement_timeout = '") {
			t.Errorf("the block's second and third lines %q, %q, want its lock and statement timeouts", lines[1], lines[2])
		}
		upper := strings.ToUpper(block)
		for _, verb := range []string{"COMMIT", "START TRANSACTION", "SET TRANSACTION", "SET SESSION", "SAVEPOINT", "ABORT", "BEGIN READ WRITE"} {
			if strings.Contains(upper, verb) {
				t.Errorf("the block carries %q, which can end or change its read-only transaction", verb)
			}
		}
		if n := strings.Count(upper, "BEGIN READ ONLY"); n != 1 {
			t.Errorf("the block opens %d read-only transactions, want 1", n)
		}
		probe := strings.TrimSuffix(block, "ROLLBACK;") + "CREATE TABLE zz_countblocks_read_only_probe ();\nROLLBACK;"
		if _, code := cbRun(t, cbConnect(t, ownerDSN), probe); code != "25006" {
			t.Errorf("CONTROL: a write spliced before the ROLLBACK: SQLSTATE %q, want 25006 (read-only transaction)", code)
		}
	})
}

// cbFixture is an owner connection inside one REPEATABLE READ transaction, rolled back at cleanup: the block runs in it
// and sees the same snapshot as the fixture's own reads.
type cbFixture struct {
	t    *testing.T
	conn *pgx.Conn
}

func cbBegin(t *testing.T, ownerDSN string) *cbFixture {
	t.Helper()
	f := &cbFixture{t: t, conn: cbConnect(t, ownerDSN)}
	f.exec(`BEGIN ISOLATION LEVEL REPEATABLE READ`)
	t.Cleanup(func() { _, _ = f.conn.Exec(context.Background(), `ROLLBACK`) })
	return f
}

func (f *cbFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.conn.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *cbFixture) id(sql string, args ...any) uuid.UUID {
	f.t.Helper()
	var id uuid.UUID
	if err := f.conn.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (f *cbFixture) business(label, zone string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, $2, $3, 'restaurant', 'multi', $4)`,
		id, "cb "+label, "VAT-CB-"+id.String(), zone)
	return id
}

func (f *cbFixture) admin(tenantID uuid.UUID, role string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'CB Admin', $3, $4, $5, 'active', 'all')`,
		id, tenantID, "cb-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role)
	return id
}

// ordinal is the block's business number for tenantID, read in the same snapshot the block reads.
func (f *cbFixture) ordinal(tenantID uuid.UUID) string {
	f.t.Helper()
	var n int64
	if err := f.conn.QueryRow(context.Background(),
		`SELECT business FROM (SELECT id, row_number() OVER (ORDER BY created_at, id) AS business FROM tenants) AS b WHERE b.id = $1`,
		tenantID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return strconv.FormatInt(n, 10)
}

// TestM1702CountDB_TheBlockCountsPerBusinessAndNamesNoBusiness (M17-02 measurements 1-5, ops list O3): the README's
// block, whole, past cbBelts.
//
//   - THE COUNTS: two businesses written in one REPEATABLE READ owner transaction; the block runs whole in it (its BEGIN
//     is a warning there, its ROLLBACK takes the fixture away). A: an owner and two managers; four staff (three active,
//     one invited) -- one without a home venue (an integrator's row), one with a department, one with a person-level
//     cutoff, one without a code, two sharing a code, two distinct titles; two employee.moved audit rows beside another
//     action; one of two venues and the one department with a cutoff; three QR records (an anchor, a waiting flag, a
//     reviewed flag) and one manual record; three claims (one waiting, one approved by that manual record, one
//     rejected). Every one of A's lines carries exactly these numbers.
//   - CONTROL -- PER BUSINESS: B has an owner and nothing else, and its line is all zeros: none of A's rows is counted
//     under B's number.
//   - NO NAME, NO ID: every result's columns are the expected ones and every value is a whole number or a closed word.
func TestM1702CountDB_TheBlockCountsPerBusinessAndNamesNoBusiness(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	block := cbBlock(t, cbBaselineMarker)
	cbBelts(t, appDSN, ownerDSN, block, "m17_02_admin_users", "BEGIN READ ONLY ISOLATION LEVEL REPEATABLE READ;", "M17-02 count:")

	t.Run("the counts", func(t *testing.T) {
		f := cbBegin(t, ownerDSN)
		a, b := f.business("baseline a", "Europe/Malta"), f.business("baseline b", "Europe/Malta")
		owner := f.admin(a, "owner")
		f.admin(a, "manager")
		f.admin(a, "manager")
		f.admin(b, "owner")

		venue := f.id(`INSERT INTO locations (tenant_id, name, day_cutoff) VALUES ($1, 'cb venue 1', '04:00') RETURNING id`, a)
		f.id(`INSERT INTO locations (tenant_id, name) VALUES ($1, 'cb venue 2') RETURNING id`, a)
		dept := f.id(`INSERT INTO departments (tenant_id, location_id, name, day_cutoff) VALUES ($1, $2, 'cb kitchen', '06:00') RETURNING id`, a, venue)

		cook, waiter, joiner, porter := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		f.exec(`INSERT INTO employees (id, tenant_id, location_id, department_id, full_name, status, employee_code, role, day_cutoff)
		        VALUES ($1, $2, $3, $4, 'CB Cook', 'active', 'CB-1', 'Chef', '04:30')`, cook, a, venue, dept)
		f.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, employee_code, role)
		        VALUES ($1, $2, $3, 'CB Waiter', 'active', 'CB-1', 'Waiter')`, waiter, a, venue)
		f.exec(`INSERT INTO employees (id, tenant_id, external_ref, full_name, status, invited_at)
		        VALUES ($1, $2, 'cb-ext-1', 'CB Joiner', 'invited', now())`, joiner, a)
		f.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, employee_code, role)
		        VALUES ($1, $2, $3, 'CB Porter', 'active', 'CB-2', 'Chef')`, porter, a, venue)

		for _, action := range []string{"employee.moved", "employee.moved", "employee.created"} {
			f.exec(`INSERT INTO audit_log (tenant_id, actor_id, action, target) VALUES ($1, $2, $3, 'employee')`, a, owner, action)
		}

		// The records and claims are A's alone: one business's punch events per transaction (the feed's counter rule).
		f.exec(`SELECT set_config('app.tenant_id', $1, true)`, a.String())
		day := time.Date(2026, 10, 19, 3, 0, 0, 0, time.UTC)
		inAt := time.Date(2026, 10, 19, 9, 12, 0, 0, time.UTC)
		const qr = `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, business_day_start)
		            VALUES ($1, $2, $3, $4, $5, 'qr', 'in', $6) RETURNING id`
		anchor := f.id(qr, a, cook, venue, inAt, "ok", day)
		waiting := f.id(qr, a, waiter, venue, inAt, "flag", day)
		reviewed := f.id(qr, a, cook, venue, inAt.Add(time.Minute), "flag", day)
		f.exec(`INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'approved')`, a, reviewed, owner)

		const claim = `INSERT INTO punch_claims (tenant_id, employee_id, anchor_transaction_id, kind, claimed_at, prefilled_at)
		               VALUES ($1, $2, $3, 'out', $4, NULL) RETURNING id`
		f.id(claim, a, cook, anchor, inAt.Add(8*time.Hour))
		approved := f.id(claim, a, waiter, waiting, inAt.Add(8*time.Hour))
		rejected := f.id(claim, a, cook, reviewed, inAt.Add(9*time.Hour))
		// The approval's manual record is written after its claim (the decision trigger's order).
		manual := f.id(`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		                VALUES ($1, $2, $3, $4, 'ok', 'manual', 'out', $5, 0) RETURNING id`, a, waiter, venue, inAt.Add(8*time.Hour), owner)
		f.exec(`INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by, approved_at, transaction_id, note)
		        VALUES ($1, $2, 'approved', $3, $4, $5, NULL)`, a, approved, owner, inAt.Add(8*time.Hour), manual)
		f.exec(`INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by, approved_at, transaction_id, note)
		        VALUES ($1, $2, 'rejected', $3, NULL, NULL, NULL)`, a, rejected, owner)

		aN, bN := f.ordinal(a), f.ordinal(b)
		results, code := cbRun(t, f.conn, block)
		if code != "" {
			t.Fatalf("the block in the fixture's transaction: SQLSTATE %q", code)
		}
		vocab := map[string][]string{
			"role":    {"owner", "manager"},
			"status":  {"active", "disabled", "invited", "deactivated"},
			"channel": {"nfc", "qr", "qr_live", "manual"},
		}
		wide := []string{"business", "m17_02_no_home_location", "m17_02_with_department", "m17_02_own_day_cutoff", "m17_02_code_null",
			"m17_02_code_shared_rows", "m17_02_role_values", "m17_02_moved_audit_rows", "m17_02_location_cutoffs",
			"m17_02_department_cutoffs", "m17_02_manual_records", "m17_02_pending_flags", "m17_02_claims",
			"m17_02_claims_approved", "m17_02_claims_rejected", "m17_02_claims_undecided"}
		checks := []struct {
			name, column string
			columns      []string
			a, b         [][]string
		}{
			{"(1) panel accounts", "m17_02_admin_users", []string{"business", "role", "status", "m17_02_admin_users"},
				[][]string{{aN, "manager", "active", "2"}, {aN, "owner", "active", "1"}}, [][]string{{bN, "owner", "active", "1"}}},
			{"(2) staff by status", "m17_02_employees", []string{"business", "status", "m17_02_employees"},
				[][]string{{aN, "active", "3"}, {aN, "invited", "1"}}, nil},
			{"(5) records by channel", "m17_02_transactions", []string{"business", "channel", "m17_02_transactions"},
				[][]string{{aN, "manual", "1"}, {aN, "qr", "3"}}, nil},
			{"the per-business line", "m17_02_no_home_location", wide,
				[][]string{{aN, "1", "1", "1", "1", "2", "2", "2", "1", "1", "1", "1", "3", "1", "1", "1"}},
				[][]string{{bN, "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0", "0"}}},
		}
		for _, c := range checks {
			table, found := cbFind(results, c.column)
			if !found {
				t.Errorf("%s: the block printed no result with %s", c.name, c.column)
				continue
			}
			cbNamesNothing(t, c.name, table, c.columns, vocab)
			if got := cbOf(table, aN); !slices.EqualFunc(got, c.a, slices.Equal[[]string]) {
				t.Errorf("%s: business A's lines %v, want %v", c.name, got, c.a)
			}
			if got := cbOf(table, bN); !slices.EqualFunc(got, c.b, slices.Equal[[]string]) {
				t.Errorf("CONTROL: %s: business B's lines %v, want %v (A's rows counted under B's number?)", c.name, got, c.b)
			}
		}
	})
}

// TestTapHoursCountDB_TheBlockCountsTapsPerLocalHourAndNamesNoBusiness (ops list O6, canli-plan.md §6): the README's
// block, whole, past cbBelts.
//
//   - THE COUNT: the block's own statement runs first in one REPEATABLE READ owner transaction (the baseline: every
//     business's committed records, the other tests' included); one business in Malta then writes, inside the last 28
//     days, two QR taps at 10:15 and 10:40 and a refused one at 11:05 on a Tuesday, and one tap at 22:30 on a Saturday,
//     all Malta wall clock; and, as CONTROLS, a manual record at 10:20 on that Tuesday and a tap 40 days ago at 10:15.
//     A second business in New York writes one flagged tap at 10:15 on a Tuesday, New York wall clock (a flag writes no
//     punch event, so one transaction still writes one business's events: the feed's counter rule). The block, run
//     whole in that transaction, adds exactly three weekday taps at hour 10 (two in Malta, one in New York), one at hour
//     11 and one weekend tap at hour 22 to the baseline: the manual record and the old tap add nothing, and the hour is
//     each business's own wall clock -- not UTC's (New York's tap would be at 15) and not one zone written into the
//     block (Malta's clock would put it at 16).
//   - NO NAME, NO ID: 24 lines, hours 0-23 in order, three columns of whole numbers.
func TestTapHoursCountDB_TheBlockCountsTapsPerLocalHourAndNamesNoBusiness(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	block := cbBlock(t, cbTapHoursMarker)
	cbBelts(t, appDSN, ownerDSN, block, "taps_mon_fri", "BEGIN READ ONLY;", "tap hours count:")

	t.Run("the count", func(t *testing.T) {
		f := cbBegin(t, ownerDSN)
		// The first statement fixes the snapshot: every row the block counts below that is not the fixture's is here.
		baseline, code := cbRun(t, f.conn, cbStatement(t, block, cbTapHoursMarker))
		if code != "" {
			t.Fatalf("the baseline count: SQLSTATE %q", code)
		}
		before, found := cbFind(baseline, "taps_mon_fri")
		if !found {
			t.Fatal("PREMISE: the baseline count printed no result")
		}

		zone := func(name string) *time.Location {
			t.Helper()
			loc, err := time.LoadLocation(name)
			if err != nil {
				t.Fatal(err)
			}
			return loc
		}
		malta, newYork := zone("Europe/Malta"), zone("America/New_York")
		// at is the last given weekday at least a week ago, at hh:mm wall clock in loc: inside the 28 days.
		at := func(loc *time.Location, day time.Weekday, hh, mm int) time.Time {
			d := time.Now().In(loc).AddDate(0, 0, -7)
			for d.Weekday() != day {
				d = d.AddDate(0, 0, -1)
			}
			return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, loc)
		}
		on := func(day time.Weekday, hh, mm int) time.Time { return at(malta, day, hh, mm) }
		c := f.business("tap hours", "Europe/Malta")
		owner := f.admin(c, "owner")
		venue := f.id(`INSERT INTO locations (tenant_id, name) VALUES ($1, 'cb venue') RETURNING id`, c)
		person := uuid.New()
		f.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, 'CB Person', 'active')`, person, c, venue)
		f.exec(`SELECT set_config('app.tenant_id', $1, true)`, c.String())
		tap := func(when time.Time, verdict string, typ *string) {
			t.Helper()
			f.exec(`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
			        VALUES ($1, $2, $3, $4, $5, 'qr', $6)`, c, person, venue, when, verdict, typ)
		}
		in, out := "in", "out"
		tap(on(time.Tuesday, 10, 15), "ok", &in)
		tap(on(time.Tuesday, 10, 40), "ok", &out)
		tap(on(time.Tuesday, 11, 5), "reject", nil)
		tap(on(time.Saturday, 22, 30), "ok", &in)
		old := on(time.Tuesday, 10, 15).AddDate(0, 0, -40)
		tap(old, "ok", &in) // CONTROL: outside the 28 days
		f.exec(`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		        VALUES ($1, $2, $3, $4, 'ok', 'manual', 'in', $5, 0)`, c, person, venue, on(time.Tuesday, 10, 20), owner) // CONTROL: not a tap

		// The second zone: a flagged tap writes no punch event (punch_feed: an ok, directed tap only).
		ny := f.business("tap hours ny", "America/New_York")
		nyVenue := f.id(`INSERT INTO locations (tenant_id, name) VALUES ($1, 'cb ny venue') RETURNING id`, ny)
		nyPerson := uuid.New()
		f.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, 'CB NY Person', 'active')`, nyPerson, ny, nyVenue)
		f.exec(`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		        VALUES ($1, $2, $3, $4, 'flag', 'qr', 'in')`, ny, nyPerson, nyVenue, at(newYork, time.Tuesday, 10, 15))

		results, code := cbRun(t, f.conn, block)
		if code != "" {
			t.Fatalf("the block in the fixture's transaction: SQLSTATE %q", code)
		}
		after, found := cbFind(results, "taps_mon_fri")
		if !found {
			t.Fatal("the block printed no count")
		}
		cbNamesNothing(t, "taps per hour", after, []string{"local_hour", "taps_mon_fri", "taps_sat_sun"}, nil)
		if len(after.rows) != 24 || len(before.rows) != 24 {
			t.Fatalf("the block printed %d lines (baseline %d), want 24: one per hour of the day", len(after.rows), len(before.rows))
		}
		want := map[int][2]int64{10: {3, 0}, 11: {1, 0}, 22: {0, 1}}
		for h := range 24 {
			if after.rows[h][0] != strconv.Itoa(h) || before.rows[h][0] != strconv.Itoa(h) {
				t.Fatalf("line %d is hour %q (baseline %q), want %d: the hours in order", h, after.rows[h][0], before.rows[h][0], h)
			}
			var added [2]int64
			for k := range 2 {
				x, errX := strconv.ParseInt(after.rows[h][k+1], 10, 64)
				y, errY := strconv.ParseInt(before.rows[h][k+1], 10, 64)
				if errX != nil || errY != nil {
					t.Fatalf("hour %d: the counts %q and %q (baseline) are not whole numbers", h, after.rows[h][k+1], before.rows[h][k+1])
				}
				added[k] = x - y
			}
			if added != want[h] {
				t.Errorf("hour %d: the fixture added %v (weekday, weekend), want %v", h, added, want[h])
			}
		}
	})
}
