package retention

// count_db_test.go -- the M16-63 card's DB half, on real Postgres: [H63-b] readOnlyTenant's transaction refuses a write
// with 25006 (CONTROL: the same INSERT in a plain WithTenant passes, rolled back) and [H63-c] the definition's fixtures
// -- the cutoff's two sides, the undated archive, filled and value-less personal rows, leave records and their steps,
// active and invited people not counted, the cutoff day in the business's zone, and a second business's rows unseen.
// The clock is the test database's now(), read once and handed to Count.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

// rtWorld is the app's pool (tappa_app), an owner connection for the fixtures and the counter.
type rtWorld struct {
	t       *testing.T
	ctx     context.Context
	data    *db.DB
	owner   *pgx.Conn
	counter *Counter
}

func newRTWorld(t *testing.T) *rtWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	counter, err := NewCounter(data, listSwitch(nil), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return &rtWorld{t: t, ctx: ctx, data: data, owner: owner, counter: counter}
}

func (w *rtWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// rtBusiness is one business (Europe/Malta) with a venue and an owner login, the writer of its leave rows.
type rtBusiness struct {
	w                    *rtWorld
	tenant, venue, admin uuid.UUID
	day                  int // the next leave record's day offset, so a person's records never overlap
}

func (w *rtWorld) business() *rtBusiness {
	w.t.Helper()
	b := &rtBusiness{w: w, tenant: uuid.New(), venue: uuid.New(), admin: uuid.New()}
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone)
	        VALUES ($1, 'm16-63 retention', $2, 'restaurant', 'single', 'Europe/Malta')`, b.tenant, "VAT-M1663-"+b.tenant.String())
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'm16-63 venue')`, b.venue, b.tenant)
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
	        VALUES ($1, $2, 'M16-63', $3, $4, 'owner', 'active', 'all')`,
		b.admin, b.tenant, "rt-"+b.admin.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	return b
}

// person writes one person with status and termination ("" = none) and returns the id.
func (b *rtBusiness) person(status, termination string) uuid.UUID {
	b.w.t.Helper()
	id := uuid.New()
	var term any
	if termination != "" {
		term = termination
	}
	b.w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, activated_at, deactivated_at, termination_date)
	          VALUES ($1, $2, $3, 'M16-63 Person', $4::text, now(),
	                  CASE WHEN $4::text <> 'invited' THEN now() END,
	                  CASE WHEN $4::text = 'deactivated' THEN now() END, $5::date)`,
		id, b.tenant, b.venue, status, term)
	return id
}

// personal writes the person's personal row with one value column filled ("" = none; greetings off then, which is no
// value).
func (b *rtBusiness) personal(person uuid.UUID, column string) {
	b.w.t.Helper()
	values := map[string]string{
		"nickname": "'Retention Nick'", "gender": "'female'", "birth_date": "DATE '1990-01-01'", "nationality": "'MLT'",
		"id_card_number": "'RT-0001'", "passport_number": "'RT-P-0001'", "address": "'1 Test Street'",
		"phone_primary": "'+356 0000 0000'", "phone_secondary": "'+356 1111 1111'", "greeting_language": "'mt'",
	}
	if column == "" {
		b.w.exec(`INSERT INTO employee_personal_details (employee_id, tenant_id, greetings_enabled) VALUES ($1, $2, false)`, person, b.tenant)
		return
	}
	v, ok := values[column]
	if !ok {
		b.w.t.Fatalf("PREMISE: %q is not one of the ten value columns", column)
	}
	b.w.exec(fmt.Sprintf(`INSERT INTO employee_personal_details (employee_id, tenant_id, %s) VALUES ($1, $2, %s)`, column, v), person, b.tenant)
}

// leave writes n Work Hours records of the person, each born pending on its own day and approved; the first cancelled
// of them also cancelled. It returns the steps written.
func (b *rtBusiness) leave(person uuid.UUID, n, cancelled int) int {
	b.w.t.Helper()
	steps := 0
	for i := range n {
		day := time.Date(2025, 1, 6, 0, 0, 0, 0, time.UTC).AddDate(0, 0, b.day).Format(time.DateOnly)
		b.day++
		var record uuid.UUID
		if err := b.w.owner.QueryRow(b.w.ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		                                       VALUES ($1, $2, 'annual', $3::date, $3::date, 'pending', 'work_hours', $4) RETURNING id`,
			b.tenant, person, day, b.admin).Scan(&record); err != nil {
			b.w.t.Fatalf("PREMISE: a leave record: %v", err)
		}
		b.w.exec(`INSERT INTO leave_steps (tenant_id, record_id, step, created_by) VALUES ($1, $2, 'approved', $3)`, b.tenant, record, b.admin)
		steps++
		if i < cancelled {
			b.w.exec(`INSERT INTO leave_steps (tenant_id, record_id, step, created_by) VALUES ($1, $2, 'cancelled', $3)`, b.tenant, record, b.admin)
			steps++
		}
	}
	return steps
}

// dbClock is the test database's now() and the date afterDays before it in Europe/Malta (the businesses' zone).
func (w *rtWorld) dbClock(afterDays int) (time.Time, time.Time) {
	w.t.Helper()
	var now, cutoff time.Time
	if err := w.owner.QueryRow(w.ctx, `SELECT now(), ((now() AT TIME ZONE 'Europe/Malta')::date - $1::int)::timestamp`, afterDays).Scan(&now, &cutoff); err != nil {
		w.t.Fatal(err)
	}
	return now, cutoff
}

func day(t time.Time, d int) string { return t.AddDate(0, 0, d).Format(time.DateOnly) }

// rtColumns are the ten value columns, in the order the fixture fills them.
var rtColumns = []string{"nickname", "gender", "birth_date", "nationality", "greeting_language", "id_card_number",
	"passport_number", "address", "phone_primary", "phone_secondary"}

// distinctive builds a business that reaches 7+p left people, 3+p undated archives, 5+p filled personal rows, 11+p
// leave records and 13+p steps -- five different figures, so the dry-run block and Count cannot agree by accident, and
// a different p gives each test its own five -- and, on each side of every rule, rows that are not reached. Every date
// is at least five days from the cutoff (the clock is read once; a midnight between two reads moves nothing).
func (w *rtWorld) distinctive(cutoff time.Time, p int) (*rtBusiness, Counts) {
	w.t.Helper()
	b := w.business()
	var left []uuid.UUID
	for i := range 7 + p {
		left = append(left, b.person("deactivated", day(cutoff, -5-60*i)))
	}
	for i := range 5 + p {
		b.personal(left[i], rtColumns[i%len(rtColumns)])
	}
	b.personal(left[5+p], "") // a row with no value: not counted
	steps := b.leave(left[0], 6+p, 2) + b.leave(left[1], 5, 0)

	// Not reached: the undated archive (counted apart), the left-after-the-cutoff, an active and an invited person
	// with an old termination date -- each with a filled personal row and a leave record.
	for range 3 + p {
		u := b.person("deactivated", "")
		b.personal(u, "phone_primary")
		b.leave(u, 1, 0)
	}
	for _, p := range []uuid.UUID{
		b.person("deactivated", day(cutoff, 5)),
		b.person("active", day(cutoff, -30)),
		b.person("invited", day(cutoff, -30)),
	} {
		b.personal(p, "address")
		b.leave(p, 1, 0)
	}
	if steps != 13+p {
		w.t.Fatalf("PREMISE: the fixture wrote %d reached steps, want %d", steps, 13+p)
	}
	n := int64(p)
	return b, Counts{LeftPeople: 7 + n, UndatedArchived: 3 + n, PersonalRows: 5 + n, LeaveRecords: 11 + n, LeaveSteps: 13 + n}
}

// TestCountDB_TheDefinitionCountsWhatItSays [H63-c]: the distinctive business's five figures (7 / 3 / 5 / 11 / 13); a
// second business's rows are not in them and its own count is its own; a business id nothing has is ErrNoBusiness,
// not zeros.
func TestCountDB_TheDefinitionCountsWhatItSays(t *testing.T) {
	w := newRTWorld(t)
	now, cutoff := w.dbClock(30)
	a, want := w.distinctive(cutoff, 0)

	other := w.business()
	for range 2 {
		p := other.person("deactivated", day(cutoff, -40))
		other.personal(p, "nickname")
		other.leave(p, 1, 0)
	}

	if got, err := w.counter.Count(w.ctx, a.tenant, now, 30); err != nil || got != want {
		t.Errorf("Count(the distinctive business) = %+v, %v; want %+v", got, err, want)
	}
	wantOther := Counts{LeftPeople: 2, PersonalRows: 2, LeaveRecords: 2, LeaveSteps: 2}
	if got, err := w.counter.Count(w.ctx, other.tenant, now, 30); err != nil || got != wantOther {
		t.Errorf("Count(the second business) = %+v, %v; want %+v", got, err, wantOther)
	}
	if _, err := w.counter.Count(w.ctx, uuid.New(), now, 30); !errors.Is(err, ErrNoBusiness) {
		t.Errorf("Count(an id no business has) = %v, want ErrNoBusiness", err)
	}
}

// TestCountDB_AnotherBusinessIsNotSeenUnderRLS [H63-c]: the count's statement, run as tappa_app in business A's
// context with business B's id, gives no row -- RLS hides B's tenants row, and nothing in the statement's WHERE
// excludes it (it names B). CONTROL: the same call in B's own context gives B's figures.
func TestCountDB_AnotherBusinessIsNotSeenUnderRLS(t *testing.T) {
	w := newRTWorld(t)
	now, cutoff := w.dbClock(30)
	a := w.business()
	b := w.business()
	p := b.person("deactivated", day(cutoff, -10))
	b.personal(p, "nickname")
	b.leave(p, 1, 0)
	count := func(in uuid.UUID) (store.CountRetentionReachRow, error) {
		var row store.CountRetentionReachRow
		err := w.data.WithTenant(w.ctx, in, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			row, err = store.New(tx).CountRetentionReach(ctx, store.CountRetentionReachParams{TenantID: b.tenant, Now: now, AfterDays: 30})
			return err
		})
		return row, err
	}
	if _, err := count(a.tenant); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("B's count in A's context: %v, want no row (RLS)", err)
	}
	want := store.CountRetentionReachRow{LeftPeople: 1, PersonalRows: 1, LeaveRecords: 1, LeaveSteps: 1}
	if got, err := count(b.tenant); err != nil || got != want {
		t.Errorf("CONTROL: B's count in B's context = %+v, %v; want %+v", got, err, want)
	}
}

// TestCountDB_TheCutoffIsTheBusinessesDay [H63-c]: the cutoff is the clock's date in the business's zone minus the
// day count, and "before" is strict. Europe/Malta is UTC+2 on 30 June: at 22:30 UTC it is 1 July there.
func TestCountDB_TheCutoffIsTheBusinessesDay(t *testing.T) {
	w := newRTWorld(t)
	b := w.business()
	p := b.person("deactivated", "2026-06-30")
	b.personal(p, "nickname")
	b.leave(p, 1, 0)
	reached := Counts{LeftPeople: 1, PersonalRows: 1, LeaveRecords: 1, LeaveSteps: 1}
	for _, c := range []struct {
		name string
		now  time.Time
		days int
		want Counts
	}{
		{"1 July in Malta, 30 June in UTC: the termination is before the cutoff", time.Date(2026, 6, 30, 22, 30, 0, 0, time.UTC), 0, reached},
		{"30 June in Malta: the termination is the cutoff day, not before it", time.Date(2026, 6, 30, 21, 30, 0, 0, time.UTC), 0, Counts{}},
		{"1 July in Malta, one day's period: the cutoff is 30 June", time.Date(2026, 6, 30, 22, 30, 0, 0, time.UTC), 1, Counts{}},
		{"the same instant in another zone's notation", time.Date(2026, 7, 1, 0, 30, 0, 0, time.FixedZone("UTC+2", 2*3600)), 0, reached},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, err := w.counter.Count(w.ctx, b.tenant, c.now, c.days); err != nil || got != c.want {
				t.Errorf("Count = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

// TestCountDB_TheTransactionIsReadOnly [H63-b]: a write handed to readOnlyTenant is refused with 25006 -- the mark
// came first. CONTROL: the same INSERT in a plain WithTenant lands (and is rolled back).
func TestCountDB_TheTransactionIsReadOnly(t *testing.T) {
	w := newRTWorld(t)
	b := w.business()
	const write = `INSERT INTO audit_log (tenant_id, action) VALUES ($1, 'm16-63.read-only-control')`
	err := readOnlyTenant(w.ctx, w.data, b.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, write, b.tenant)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "25006" {
		t.Errorf("a write in readOnlyTenant: %v, want 25006 (read_only_sql_transaction)", err)
	}

	landed := errors.New("the control's write landed; roll it back")
	err = w.data.WithTenant(w.ctx, b.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, write, b.tenant); err != nil {
			return err
		}
		return landed
	})
	if !errors.Is(err, landed) {
		t.Errorf("CONTROL: the same write in a plain WithTenant: %v, want it to land", err)
	}
}

// TestCountDB_RunLogsFiguresAndNoPerson: Run's line for a business is its id, the day count and the five figures; no
// person's id is in the log.
func TestCountDB_RunLogsFiguresAndNoPerson(t *testing.T) {
	w := newRTWorld(t)
	now, cutoff := w.dbClock(30)
	b := w.business()
	p := b.person("deactivated", day(cutoff, -10))
	b.personal(p, "nickname")
	var buf bytes.Buffer
	counter, err := NewCounter(w.data, listSwitch{b.tenant}, slog.New(slog.NewJSONHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := counter.Run(w.ctx, now, 30); err != nil {
		t.Fatalf("Run: %v", err)
	}
	out := buf.String()
	for _, want := range []string{b.tenant.String(), `"after_days":30`, `"left_people":1`, `"undated_archived":0`,
		`"personal_rows":1`, `"leave_records":0`, `"leave_steps":0`} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %s: %s", want, out)
		}
	}
	if strings.Count(out, "\n") != 1 {
		t.Errorf("the log has %d lines, want one: %s", strings.Count(out, "\n"), out)
	}
	if strings.Contains(out, p.String()) || strings.Contains(out, "Retention Nick") {
		t.Errorf("the log names the person: %s", out)
	}
}
