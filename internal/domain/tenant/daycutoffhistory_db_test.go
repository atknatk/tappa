package tenant

// daycutoffhistory_db_test.go -- M17-28's dated writers (daycutoffhistory.go; DayCutoffs.Set's dated row) against REAL
// Postgres, as the product runs them (tappa_app, the actor marked by the test's CardActor): SDH-06's no-write rule, the
// person's history ending today, the mirror equal to today's dated value after every write, the exception and its
// tombstone, the own-row rule (ADR 0037) and the trail; and the three readers of the business day -- the tap's span,
// the claim's span and the tap screen's prediction -- answering one business day.
//
// 🔴 EVERY TEST BUILDS ITS OWN BUSINESS (fresh ids). The dated tables are append-only for every role and audit_log
// refuses DELETE, so nothing is cleaned up; no seed row is written. The fixture is this file's own (newCutoffFixture's
// is shared with M15-07's tests and changes with them).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// dchFixture is one fresh business (Europe/Malta): two venues, a department under the second, and an owner login
// (a real admin_users row: the dated rows' writer key and the own-row rule read it).
type dchFixture struct {
	t                         *testing.T
	data                      *db.DB
	cutoffs                   *DayCutoffs
	switchFrom                time.Time
	zone                      *time.Location
	tenant, owner             uuid.UUID
	venue, venue2, department uuid.UUID
}

// dchClearOfMidnight is how far from Malta's midnight a test of this file starts (fixtures.StayClearOf).
const dchClearOfMidnight = 2 * time.Minute

func newDchFixture(t *testing.T) *dchFixture {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping the dated business day writers' tests (real Postgres required)")
	}
	if os.Getenv("DATABASE_MIGRATE_URL") == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL is required: the fixture's people are dated into their units as the owner")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Now().Add(-48 * time.Hour)
	dir, err := NewDirectory(data, &from)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewDayCutoffs(data, trail, dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	// The tests read today (f.today) and the writers read their own: a test that ran across Malta's midnight would
	// compare two days. Each is a fixture and a few writes and reads, far below the bound.
	if waited := fixtures.StayClearOf(fixtures.Midnight, dchClearOfMidnight, zone); waited > 0 {
		t.Logf("waited %v past Malta's midnight", waited)
	}
	f := &dchFixture{t: t, data: data, cutoffs: c, switchFrom: from, zone: zone, tenant: uuid.New(), owner: uuid.New(),
		venue: uuid.New(), venue2: uuid.New(), department: uuid.New()}
	f.owned(func(ctx context.Context, tx pgx.Tx) error {
		for _, s := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'M17-28 Writers Ltd', $2, 'restaurant', 'multi')`,
				[]any{f.tenant, "VAT-DCH-" + f.tenant.String()}},
			{`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-28 One'), ($3, $2, 'M17-28 Two')`, []any{f.venue, f.tenant, f.venue2}},
			{`INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-28 Kitchen')`, []any{f.department, f.tenant, f.venue2}},
			{`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
			  VALUES ($1, $2, 'M17-28 Owner', $3, $4, 'owner', 'active', 'all')`,
				[]any{f.owner, f.tenant, "dch-" + f.owner.String() + "@iso.example", fixtures.UnusablePasswordHash}},
		} {
			if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
				return err
			}
		}
		return nil
	})
	return f
}

// owned runs fn as the owner in the business's context, committed.
func (f *dchFixture) owned(fn func(ctx context.Context, tx pgx.Tx) error) {
	f.t.Helper()
	if err := ownerTenantTx(f.t, f.tenant, fn); err != nil {
		f.t.Fatalf("owner fixture: %v", err)
	}
}

// person adds an active person at venue (department optional), dated into that unit (00127's starting row).
func (f *dchFixture) person(venue uuid.UUID, department *uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	f.owned(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, department_id, full_name, status, invited_at)
		                        VALUES ($1, $2, $3, $4, 'M17-28 Person', 'active', now())`, id, f.tenant, venue, department)
		return err
	})
	if err := fixtures.DateProfileUnit(context.Background(), fixtureOwner(f.t), f.tenant, id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// link links person to admin (the owner's act since 00135: the owner marked first).
func (f *dchFixture) link(person, admin uuid.UUID) {
	f.t.Helper()
	f.owned(func(ctx context.Context, tx pgx.Tx) error {
		if err := newTestCardActor(f.tenant, f.owner).Mark(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE employees SET admin_user_id = $3 WHERE tenant_id = $1 AND id = $2`, f.tenant, person, admin)
		return err
	})
}

// manager adds an active head-office manager login and links person to it.
func (f *dchFixture) manager(person uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	f.owned(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
		                        VALUES ($1, $2, 'M17-28 Manager', $3, $4, 'manager', 'active', 'all')`,
			id, f.tenant, "dch-"+id.String()+"@iso.example", fixtures.UnusablePasswordHash)
		return err
	})
	if person != uuid.Nil {
		f.link(person, id)
	}
	return id
}

// in runs fn in one tappa_app transaction of the business.
func (f *dchFixture) in(fn func(ctx context.Context, q *store.Queries) error) {
	f.t.Helper()
	if err := f.data.WithTenant(context.Background(), f.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, store.New(tx))
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *dchFixture) count(sql string, args ...any) int64 {
	f.t.Helper()
	var n int64
	if err := f.data.WithTenant(context.Background(), f.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&n)
	}); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *dchFixture) historyRows(person uuid.UUID) int64 {
	return f.count(`SELECT count(*) FROM employee_day_cutoff_history WHERE tenant_id = $1 AND employee_id = $2`, f.tenant, person)
}

func (f *dchFixture) exceptionRows(person uuid.UUID) int64 {
	return f.count(`SELECT count(*) FROM employee_day_cutoff_exceptions WHERE tenant_id = $1 AND employee_id = $2`, f.tenant, person)
}

func (f *dchFixture) trailRows(action string, target uuid.UUID) int64 {
	return f.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`, f.tenant, action, target.String())
}

// column is a level's 00064 column -- the mirror -- (nil = NULL).
func (f *dchFixture) column(level CutoffLevel, subject uuid.UUID) *time.Duration {
	f.t.Helper()
	var sql string
	args := []any{f.tenant}
	switch level {
	case CutoffBusiness:
		sql = `SELECT day_cutoff FROM tenants WHERE id = $1`
	case CutoffBranch:
		sql, args = `SELECT day_cutoff FROM locations WHERE tenant_id = $1 AND id = $2`, append(args, subject)
	case CutoffDepartment:
		sql, args = `SELECT day_cutoff FROM departments WHERE tenant_id = $1 AND id = $2`, append(args, subject)
	case CutoffPerson:
		sql, args = `SELECT day_cutoff FROM employees WHERE tenant_id = $1 AND id = $2`, append(args, subject)
	}
	var v pgtype.Time
	if err := f.data.WithTenant(context.Background(), f.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&v)
	}); err != nil {
		f.t.Fatal(err)
	}
	return durationOf(v)
}

// dated is a level's whole dated history, the resolver's rows, and its value today (the resolver's rule over them).
func (f *dchFixture) dated(level CutoffLevel, subject uuid.UUID) ([]businessday.Row, []store.ListDayCutoffTierHistoryRow, *time.Duration) {
	f.t.Helper()
	var rows []businessday.Row
	var raw []store.ListDayCutoffTierHistoryRow
	f.in(func(ctx context.Context, q *store.Queries) error {
		var err error
		switch level {
		case CutoffPerson:
			rows, err = personRows(ctx, q, f.tenant, subject)
			if err != nil {
				return err
			}
			hist, err := q.ListEmployeeDayCutoffHistory(ctx, store.ListEmployeeDayCutoffHistoryParams{TenantID: f.tenant, EmployeeID: subject})
			for _, h := range hist {
				raw = append(raw, store.ListDayCutoffTierHistoryRow(h))
			}
			return err
		case CutoffBusiness:
			raw, err = q.ListDayCutoffTierHistory(ctx, store.ListDayCutoffTierHistoryParams{TenantID: f.tenant, Level: "tenant"})
			if err != nil {
				return err
			}
			rows, err = tierRows(ctx, q, f.tenant, "tenant", nil, nil)
		case CutoffBranch:
			raw, err = q.ListDayCutoffTierHistory(ctx, store.ListDayCutoffTierHistoryParams{TenantID: f.tenant, Level: "location", LocationID: &subject})
			if err != nil {
				return err
			}
			rows, err = tierRows(ctx, q, f.tenant, "location", &subject, nil)
		case CutoffDepartment:
			raw, err = q.ListDayCutoffTierHistory(ctx, store.ListDayCutoffTierHistoryParams{TenantID: f.tenant, Level: "department", DepartmentID: &subject})
			if err != nil {
				return err
			}
			rows, err = tierRows(ctx, q, f.tenant, "department", nil, &subject)
		}
		return err
	})
	return rows, raw, businessday.PersonOwn(rows, f.today())
}

func (f *dchFixture) today() workweek.Date { return workweek.DateIn(time.Now(), f.zone) }

// trail is the business's trail rows of action for target, as decoded details.
func (f *dchFixture) trail(action string, target uuid.UUID) []map[string]any {
	f.t.Helper()
	var out []map[string]any
	if err := f.data.WithTenant(context.Background(), f.tenant, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
			f.tenant, action, target.String())
		if err != nil {
			return err
		}
		texts, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, s := range texts {
			var m map[string]any
			if err := json.Unmarshal([]byte(s), &m); err != nil {
				return err
			}
			out = append(out, m)
		}
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// person and exception commands, by actor.
func (f *dchFixture) setFrom(actor, person uuid.UUID, from workweek.Date, v *time.Duration) (DatedCutoffChange, error) {
	return f.cutoffs.SetPersonFrom(context.Background(), PersonCutoffCommand{TenantID: f.tenant, ActorID: actor,
		Actor: newTestCardActor(f.tenant, actor), EmployeeID: person, From: from, Value: v})
}

func (f *dchFixture) setException(actor, person uuid.UUID, day workweek.Date, v *time.Duration) (DatedCutoffChange, error) {
	return f.cutoffs.SetException(context.Background(), ExceptionCutoffCommand{TenantID: f.tenant, ActorID: actor,
		Actor: newTestCardActor(f.tenant, actor), EmployeeID: person, Day: day, Value: v})
}

// set is DayCutoffs.Set as the panel sends it: against the version on file right now.
func (f *dchFixture) set(actor uuid.UUID, level CutoffLevel, subject uuid.UUID, v *time.Duration) (CutoffChange, error) {
	ver, err := f.cutoffs.Version(context.Background(), f.tenant, level, subject)
	if err != nil {
		return CutoffChange{}, err
	}
	return f.cutoffs.Set(context.Background(), SetCutoffCommand{TenantID: f.tenant, ActorID: actor, Actor: newTestCardActor(f.tenant, actor),
		Level: level, SubjectID: subject, Value: v, ExpectedVersion: ver})
}

func dchAt(h, m int) *time.Duration {
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	return &d
}

// dchDatedKeys are the only keys a dated write's trail row may carry (ADR 0052 K6: clock times and ids, no personal
// data); the trail rows of DayCutoffs.Set carry the same set.
var dchDatedKeys = []string{"effective_from", "from", "level", "self_decided", "subject_id", "to"}

// dchWantDetail fails unless d carries exactly want's keys (and nothing outside dchDatedKeys) with want's values.
func dchWantDetail(t *testing.T, what string, d map[string]any, want map[string]any) {
	t.Helper()
	for k := range d {
		if !slices.Contains(dchDatedKeys, k) {
			t.Errorf("%s: the trail row carries %q (%v): only %v may be there", what, k, d[k], dchDatedKeys)
		}
	}
	for _, k := range []string{"level", "subject_id", "effective_from", "from", "to"} {
		if _, ok := d[k]; !ok {
			t.Errorf("%s: the trail row lacks %q: %v", what, k, d)
		}
	}
	for k, v := range want {
		if got, ok := d[k]; !ok || got != v {
			t.Errorf("%s: the trail row's %s is %v (present %v), want %v; the row: %v", what, k, got, ok, v, d)
		}
	}
	if _, ok := want["self_decided"]; !ok {
		if _, ok := d["self_decided"]; ok {
			t.Errorf("%s: the trail row carries self_decided: %v", what, d)
		}
	}
}

// dchFindDetail fails unless one of rows matches want on every key (and the keys rule holds for that row).
func dchFindDetail(t *testing.T, what string, rows []map[string]any, want map[string]any) {
	t.Helper()
	for _, d := range rows {
		match := true
		for k, v := range want {
			if d[k] != v {
				match = false
				break
			}
		}
		if match {
			dchWantDetail(t, what, d, want)
			return
		}
	}
	t.Errorf("%s: no trail row carries %v; the rows: %v", what, want, rows)
}

// TestDayCutoffHistoryDB_TheSameOwnValueWritesNothing is SDH-06 in the database (choice 2): a history write whose
// value is already the person's OWN value on its day is ErrSameDayCutoff and leaves the row count and the trail as
// they were -- today's and a past day's. The comparison is the person's own layer, not the resolved value: choosing
// 05:00 while inheriting 05:00 is a write (only the chosen value stays when the tier moves), and going back to the
// cascade twice writes once.
func TestDayCutoffHistoryDB_TheSameOwnValueWritesNothing(t *testing.T) {
	f := newDchFixture(t)
	p := f.person(f.venue, nil)
	today := f.today()
	for _, c := range []struct {
		from workweek.Date
		v    *time.Duration
	}{{today, dchAt(6, 0)}, {today.AddDays(-10), dchAt(7, 0)}} {
		if _, err := f.setFrom(f.owner, p, c.from, c.v); err != nil {
			t.Fatalf("the first write from %s: %v", c.from, err)
		}
		rows, trail := f.historyRows(p), f.trailRows(ActionEmployeeDayCutoffUpdated, p)
		if _, err := f.setFrom(f.owner, p, c.from, c.v); !errors.Is(err, ErrSameDayCutoff) {
			t.Errorf("the same %s from %s again: %v, want ErrSameDayCutoff", ClockText(c.v), c.from, err)
		}
		if got := f.historyRows(p); got != rows {
			t.Errorf("the refused write from %s left %d history rows, want %d", c.from, got, rows)
		}
		if got := f.trailRows(ActionEmployeeDayCutoffUpdated, p); got != trail {
			t.Errorf("the refused write from %s left %d trail rows, want %d", c.from, got, trail)
		}
	}

	// Inheriting 05:00 (the system default: this business has no dated tier) is not choosing it.
	q := f.person(f.venue, nil)
	if _, err := f.setFrom(f.owner, q, today, dchAt(5, 0)); err != nil {
		t.Fatalf("choosing the 05:00 the person inherits: %v, want a write (choice 2)", err)
	}
	if _, err := f.setFrom(f.owner, q, today, nil); err != nil {
		t.Fatalf("back to the cascade: %v", err)
	}
	rows := f.historyRows(q)
	if rows != 2 {
		t.Errorf("%d history rows after two writes, want 2", rows)
	}
	if _, err := f.setFrom(f.owner, q, today, nil); !errors.Is(err, ErrSameDayCutoff) {
		t.Errorf("back to the cascade again: %v, want ErrSameDayCutoff", err)
	}
	if got := f.historyRows(q); got != rows {
		t.Errorf("the refused write left %d history rows, want %d", got, rows)
	}
}

// TestDayCutoffHistoryDB_AHistoryStartsTodayAtTheLatestAndMirrorsToday (choice 8): a history row from tomorrow is
// ErrCutoffFromFuture and writes nothing; today and a past day are written. The mirror (employees.day_cutoff) is the
// person's own value TODAY after every write: a past-dated row cut short by a later break (its reach ends before
// today) leaves the column as it was, one with no later break reaches today and sets it. The reach returned is
// SDH-09's.
func TestDayCutoffHistoryDB_AHistoryStartsTodayAtTheLatestAndMirrorsToday(t *testing.T) {
	f := newDchFixture(t)
	p := f.person(f.venue, nil)
	today := f.today()
	mirror := func(what string, want *time.Duration) {
		t.Helper()
		_, _, own := f.dated(CutoffPerson, p)
		col := f.column(CutoffPerson, p)
		if !sameCutoff(col, own) || !sameCutoff(col, want) {
			t.Errorf("%s: the column is %q, the dated value today %q, want both %q", what, ClockText(col), ClockText(own), ClockText(want))
		}
	}

	if _, err := f.setFrom(f.owner, p, today.AddDays(1), dchAt(6, 0)); !errors.Is(err, ErrCutoffFromFuture) {
		t.Fatalf("a history from tomorrow: %v, want ErrCutoffFromFuture", err)
	}
	if n := f.historyRows(p); n != 0 {
		t.Errorf("the refused future write left %d history rows, want 0", n)
	}
	mirror("after the refused future write", nil)

	ch, err := f.setFrom(f.owner, p, today, dchAt(6, 0))
	if err != nil {
		t.Fatalf("a history from today: %v", err)
	}
	if ch.Reach != (businessday.Reach{From: today, Open: true}) || ch.From != nil || !sameCutoff(ch.To, dchAt(6, 0)) {
		t.Errorf("from today: %+v, want the open reach from today and nil -> 06:00", ch)
	}
	mirror("from today", dchAt(6, 0))

	ch, err = f.setFrom(f.owner, p, today.AddDays(-10), dchAt(7, 0))
	if err != nil {
		t.Fatalf("a history from ten days ago: %v", err)
	}
	if ch.Reach != (businessday.Reach{From: today.AddDays(-10), Through: today.AddDays(-1)}) {
		t.Errorf("from ten days ago: reach %+v, want up to yesterday (today's row is the next break)", ch.Reach)
	}
	mirror("a past row cut short by today's", dchAt(6, 0))

	if _, err := f.setFrom(f.owner, p, today.AddDays(-5), nil); err != nil {
		t.Fatalf("back to the cascade from five days ago: %v", err)
	}
	mirror("a past NULL row cut short by today's", dchAt(6, 0))
	if n := f.historyRows(p); n != 3 {
		t.Errorf("%d history rows, want 3", n)
	}

	q := f.person(f.venue, nil)
	if _, err := f.setFrom(f.owner, q, today.AddDays(-10), dchAt(7, 0)); err != nil {
		t.Fatalf("a past row with no later break: %v", err)
	}
	if got := f.column(CutoffPerson, q); !sameCutoff(got, dchAt(7, 0)) {
		t.Errorf("a past row with no later break reaches today: the column is %q, want 07:00", ClockText(got))
	}
	for _, d := range f.trail(ActionEmployeeDayCutoffUpdated, p) {
		dchWantDetail(t, "a history row's trail", d, map[string]any{"level": "person", "subject_id": p.String()})
	}
	dchFindDetail(t, "the trail of the row from ten days ago", f.trail(ActionEmployeeDayCutoffUpdated, p),
		map[string]any{"level": "person", "subject_id": p.String(), "effective_from": today.AddDays(-10).String(), "from": "", "to": "07:00"})
	dchFindDetail(t, "the trail of the row back to the cascade", f.trail(ActionEmployeeDayCutoffUpdated, p),
		map[string]any{"level": "person", "subject_id": p.String(), "effective_from": today.AddDays(-5).String(), "from": "07:00", "to": ""})
}

// TestDayCutoffHistoryDB_SetDatesEveryLevelFromTodayAndMirrorsIt (choice 8): DayCutoffs.Set at each of the four levels
// writes exactly ONE dated row, from today in the business's zone, a panel row naming the actor, carrying the value;
// the level's column then equals the dated value in force today (the resolver's rule over the level's whole history);
// a branch set back to "inherit" dates a NULL and the column is NULL again; the trail row carries the day.
func TestDayCutoffHistoryDB_SetDatesEveryLevelFromTodayAndMirrorsIt(t *testing.T) {
	f := newDchFixture(t)
	p := f.person(f.venue2, &f.department)
	today := f.today()
	for _, c := range []struct {
		level   CutoffLevel
		subject uuid.UUID
		v       *time.Duration
		action  string
	}{
		{CutoffBusiness, f.tenant, dchAt(6, 0), ActionTenantDayCutoffUpdated},
		{CutoffBranch, f.venue2, dchAt(4, 30), ActionLocationDayCutoffUpdated},
		{CutoffDepartment, f.department, dchAt(7, 15), ActionDepartmentDayCutoffUpdated},
		{CutoffPerson, p, dchAt(3, 0), ActionEmployeeDayCutoffUpdated},
		{CutoffBranch, f.venue2, nil, ActionLocationDayCutoffUpdated},
	} {
		what := string(c.level) + " -> " + ClockText(c.v)
		_, before, _ := f.dated(c.level, c.subject)
		if _, err := f.set(f.owner, c.level, c.subject, c.v); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		_, after, own := f.dated(c.level, c.subject)
		if len(after) != len(before)+1 {
			t.Fatalf("%s: %d dated rows after the write, %d before, want exactly one more", what, len(after), len(before))
		}
		var added *store.ListDayCutoffTierHistoryRow
		for i := range after {
			if !slices.ContainsFunc(before, func(r store.ListDayCutoffTierHistoryRow) bool { return r.ID == after[i].ID }) {
				added = &after[i]
			}
		}
		if added == nil {
			t.Fatalf("%s: no new dated row", what)
		}
		if got := workweek.DateIn(added.EffectiveFrom.Time, time.UTC); got != today || added.Source != "panel" ||
			added.CreatedBy == nil || *added.CreatedBy != f.owner || !sameCutoff(durationOf(added.DayCutoff), c.v) {
			t.Errorf("%s: the dated row is from %s, source %s, by %v, value %q; want from today %s, panel, the actor, %q",
				what, got, added.Source, added.CreatedBy, ClockText(durationOf(added.DayCutoff)), today, ClockText(c.v))
		}
		col := f.column(c.level, c.subject)
		if !sameCutoff(col, own) || !sameCutoff(col, c.v) {
			t.Errorf("%s: the column (the mirror) is %q, the dated value today %q, want both %q", what, ClockText(col), ClockText(own), ClockText(c.v))
		}
		dchFindDetail(t, what+"'s trail", f.trail(c.action, c.subject),
			map[string]any{"level": string(c.level), "subject_id": c.subject.String(), "effective_from": today.String(), "to": ClockText(c.v)})
	}
	// The person's history row is the person's dated value: the tap's read resolves it today.
	f.in(func(ctx context.Context, q *store.Queries) error {
		facts, err := dayread.Read(ctx, q, f.tenant, p, today, today)
		if err != nil {
			return err
		}
		r, ok := facts.On(today)
		if !ok || r.Cutoff != *dchAt(3, 0) || r.Source != businessday.SourcePerson {
			t.Errorf("the tap's read today: %v from %s (ok %v), want the person's 03:00", r.Cutoff, r.Source, ok)
		}
		if tier := facts.Tier(today); tier.Cutoff != *dchAt(7, 15) || tier.Source != businessday.SourceDepartment {
			t.Errorf("the person's cascade today: %v from %s, want the department's 07:15", tier.Cutoff, tier.Source)
		}
		return nil
	})
}

// TestDayCutoffHistoryDB_AnExceptionAndItsWithdrawal: an exception writes one row for its day (a future day is
// allowed); the same value again is ErrSameDayCutoff and writes nothing; a withdrawal writes a NULL row (the
// tombstone) and the day's exception is gone; withdrawing with none in force is ErrSameDayCutoff. The person's column
// is never touched by an exception (the old binary knows none -- a named cost). The trail rows name the day.
func TestDayCutoffHistoryDB_AnExceptionAndItsWithdrawal(t *testing.T) {
	f := newDchFixture(t)
	p := f.person(f.venue, nil)
	today := f.today()
	if _, err := f.setFrom(f.owner, p, today, dchAt(6, 0)); err != nil {
		t.Fatal(err)
	}
	column := func(what string) {
		t.Helper()
		if got := f.column(CutoffPerson, p); !sameCutoff(got, dchAt(6, 0)) {
			t.Errorf("%s: the person's column is %q, want the history's 06:00 untouched", what, ClockText(got))
		}
	}
	day := today.AddDays(3)
	ch, err := f.setException(f.owner, p, day, dchAt(22, 0))
	if err != nil {
		t.Fatalf("an exception on %s: %v", day, err)
	}
	if ch.Reach != (businessday.Reach{From: day, Through: day}) || ch.From != nil || !sameCutoff(ch.To, dchAt(22, 0)) {
		t.Errorf("the exception: %+v, want its day alone and nil -> 22:00", ch)
	}
	if n := f.exceptionRows(p); n != 1 {
		t.Errorf("%d exception rows, want 1", n)
	}
	column("after the exception")
	if _, err := f.setException(f.owner, p, day, dchAt(22, 0)); !errors.Is(err, ErrSameDayCutoff) {
		t.Errorf("the same exception again: %v, want ErrSameDayCutoff", err)
	}
	if n := f.exceptionRows(p); n != 1 {
		t.Errorf("the refused exception left %d rows, want 1", n)
	}
	if _, err := f.setException(f.owner, p, day, nil); err != nil {
		t.Fatalf("the withdrawal: %v", err)
	}
	if n := f.exceptionRows(p); n != 2 {
		t.Errorf("%d exception rows after the withdrawal, want 2 (the tombstone)", n)
	}
	f.in(func(ctx context.Context, q *store.Queries) error {
		rows, err := q.ListEmployeeDayCutoffExceptionsOn(ctx, store.ListEmployeeDayCutoffExceptionsOnParams{TenantID: f.tenant, EmployeeID: p, Day: pgDay(day)})
		if err != nil {
			return err
		}
		if len(rows) != 2 || rows[1].DayCutoff.Valid || rows[1].CreatedBy != f.owner {
			t.Errorf("the day's rows %+v, want the exception then a NULL tombstone by the actor", rows)
		}
		facts, err := dayread.Read(ctx, q, f.tenant, p, day, day)
		if err != nil {
			return err
		}
		if r, ok := facts.On(day); !ok || r.Source != businessday.SourcePerson || r.Cutoff != *dchAt(6, 0) {
			t.Errorf("the withdrawn day resolves %v from %s (ok %v), want the person's 06:00", r.Cutoff, r.Source, ok)
		}
		return nil
	})
	column("after the withdrawal")
	if _, err := f.setException(f.owner, p, day, nil); !errors.Is(err, ErrSameDayCutoff) {
		t.Errorf("withdrawing again: %v, want ErrSameDayCutoff", err)
	}
	if _, err := f.setException(f.owner, p, today.AddDays(-2), nil); !errors.Is(err, ErrSameDayCutoff) {
		t.Errorf("withdrawing on a day with none: %v, want ErrSameDayCutoff", err)
	}
	if n := f.exceptionRows(p); n != 2 {
		t.Errorf("the refused withdrawals left %d rows, want 2", n)
	}
	column("after the refused withdrawals")
	trail := f.trail(ActionEmployeeDayCutoffExceptionUpdated, p)
	if len(trail) != 2 {
		t.Errorf("%d exception trail rows, want 2", len(trail))
	}
	dchFindDetail(t, "the exception's trail", trail,
		map[string]any{"level": "exception", "subject_id": p.String(), "effective_from": day.String(), "from": "", "to": "22:00"})
	dchFindDetail(t, "the withdrawal's trail", trail,
		map[string]any{"level": "exception", "subject_id": p.String(), "effective_from": day.String(), "from": "22:00", "to": ""})
}

// TestDayCutoffHistoryDB_TheOwnRow (choice 10's Go layer; ADR 0037 §4): a manager login linked to the person changes
// none of the person's business day -- SetPersonFrom, SetException and Set at the person level are ErrOwnCardField,
// and nothing is written (no row, no column change, no trail); the same manager writes another person's. An OWNER
// linked to their own row writes it, and each trail row says "self_decided":true; a write of another's row says
// nothing of it.
func TestDayCutoffHistoryDB_TheOwnRow(t *testing.T) {
	f := newDchFixture(t)
	today := f.today()
	p := f.person(f.venue, nil)
	m := f.manager(p)
	if _, err := f.setFrom(m, p, today, dchAt(6, 0)); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's history of their own row: %v, want ErrOwnCardField", err)
	}
	if _, err := f.setException(m, p, today.AddDays(1), dchAt(6, 0)); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's exception of their own row: %v, want ErrOwnCardField", err)
	}
	if _, err := f.set(m, CutoffPerson, p, dchAt(6, 0)); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's Set of their own row: %v, want ErrOwnCardField", err)
	}
	if h, e := f.historyRows(p), f.exceptionRows(p); h != 0 || e != 0 {
		t.Errorf("the refused own-row writes left %d history and %d exception rows, want none", h, e)
	}
	if got := f.column(CutoffPerson, p); got != nil {
		t.Errorf("the refused own-row writes set the column to %q", ClockText(got))
	}
	for _, action := range []string{ActionEmployeeDayCutoffUpdated, ActionEmployeeDayCutoffExceptionUpdated} {
		if n := f.trailRows(action, p); n != 0 {
			t.Errorf("the refused own-row writes left %d %s trail rows", n, action)
		}
	}

	other := f.person(f.venue, nil)
	if _, err := f.setFrom(m, other, today, dchAt(6, 0)); err != nil {
		t.Errorf("CONTROL: the manager's history of another person: %v", err)
	}
	if _, err := f.setException(m, other, today.AddDays(1), dchAt(4, 0)); err != nil {
		t.Errorf("CONTROL: the manager's exception of another person: %v", err)
	}
	for _, d := range f.trail(ActionEmployeeDayCutoffUpdated, other) {
		dchWantDetail(t, "another's history", d, map[string]any{"subject_id": other.String()})
	}

	eo := f.person(f.venue, nil)
	f.link(eo, f.owner)
	ch, err := f.setFrom(f.owner, eo, today, dchAt(6, 0))
	if err != nil || !ch.SelfDecided {
		t.Errorf("the owner's history of their own row: %+v, %v, want written and self-decided", ch, err)
	}
	ch, err = f.setException(f.owner, eo, today.AddDays(1), dchAt(4, 0))
	if err != nil || !ch.SelfDecided {
		t.Errorf("the owner's exception of their own row: %+v, %v, want written and self-decided", ch, err)
	}
	if _, err := f.set(f.owner, CutoffPerson, eo, dchAt(3, 30)); err != nil {
		t.Errorf("the owner's Set of their own row: %v", err)
	}
	dchFindDetail(t, "the owner's own history", f.trail(ActionEmployeeDayCutoffUpdated, eo),
		map[string]any{"level": "person", "subject_id": eo.String(), "effective_from": today.String(), "to": "06:00", "self_decided": true})
	dchFindDetail(t, "the owner's own Set", f.trail(ActionEmployeeDayCutoffUpdated, eo),
		map[string]any{"level": "person", "subject_id": eo.String(), "effective_from": today.String(), "to": "03:30", "self_decided": true})
	dchFindDetail(t, "the owner's own exception", f.trail(ActionEmployeeDayCutoffExceptionUpdated, eo),
		map[string]any{"level": "exception", "subject_id": eo.String(), "effective_from": today.AddDays(1).String(), "to": "04:00", "self_decided": true})
	for _, d := range f.trail(ActionEmployeeDayCutoffUpdated, eo) {
		if !strings.Contains(mustJSON(t, d), `"self_decided":true`) {
			t.Errorf("an owner's own-row trail row without self_decided: %v", d)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestDayCutoffHistoryDB_TheThreeReadersAgree is the card's "Tahmin ve talep aynı çözümü okuyor": for one person with
// an exception TODAY (00:00 -- a start no other rule gives, so it proves the exception is read), at one server instant,
// the tap path's cutoff (dayread.Tap), the claim's (dayread.Claim) and the tap screen's prediction (Directory.TapPage)
// start the business day at the same instant -- today 00:00 in the business's zone.
func TestDayCutoffHistoryDB_TheThreeReadersAgree(t *testing.T) {
	f := newDchFixture(t)
	p := f.person(f.venue, nil)
	now := time.Now()
	today := workweek.DateIn(now, f.zone)
	if _, err := f.setException(f.owner, p, today, dchAt(0, 0)); err != nil {
		t.Fatalf("the exception today: %v", err)
	}
	want := time.Date(today.Year, today.Month, today.Day, 0, 0, 0, 0, f.zone)
	starts := map[string]time.Time{}
	f.in(func(ctx context.Context, q *store.Queries) error {
		for name, span := range map[string]dayread.Span{"the tap": dayread.Tap, "the claim": dayread.Claim} {
			c, err := dayread.Cutoff(ctx, q, f.tenant, p, "Europe/Malta", &f.switchFrom, now, now, span)
			if err != nil {
				return err
			}
			if c == nil || c.Days == nil {
				t.Errorf("%s's cutoff: %+v, want per-day values (today's exception)", name, c)
				continue
			}
			s, ok := tap.BusinessDayStart(now, *c)
			if !ok {
				t.Errorf("%s: no business day at %s", name, now)
				continue
			}
			starts[name] = s
		}
		return nil
	})
	dir, err := NewDirectory(f.data, &f.switchFrom)
	if err != nil {
		t.Fatal(err)
	}
	dir.clock = func() time.Time { return now }
	page, err := dir.TapPage(context.Background(), f.tenant, p, f.venue, true)
	if err != nil {
		t.Fatalf("the tap page: %v", err)
	}
	if page.PredictionErr != nil || page.Prediction == nil || page.Prediction.BusinessDayStart == nil {
		t.Fatalf("the tap page's prediction: %+v (%v), want one with a business day", page.Prediction, page.PredictionErr)
	}
	starts["the prediction"] = *page.Prediction.BusinessDayStart
	if len(starts) != 3 {
		t.Fatalf("the readers answered %v, want three", starts)
	}
	for name, s := range starts {
		if !s.Equal(want) {
			t.Errorf("%s starts the business day at %s, want today 00:00 (%s) -- the exception's start", name, s, want)
		}
	}
	if page.Prediction.Direction != tap.TypeIn {
		t.Errorf("the prediction with no open check-in is %q, want in", page.Prediction.Direction)
	}
}

// dchAsks records the week lock's asks (LockCheck) in order; take returns the last and forgets them.
type dchAsks struct {
	t    *testing.T
	seen []LockAsk
}

func (r *dchAsks) check(_ context.Context, _ pgx.Tx, a LockAsk) error {
	r.seen = append(r.seen, a)
	return nil
}

func (r *dchAsks) take() LockAsk {
	r.t.Helper()
	if len(r.seen) == 0 {
		r.t.Fatal("the write did not ask the week lock")
	}
	a := r.seen[len(r.seen)-1]
	r.seen = nil
	return a
}

// dchMove dates person into (venue, department) from monday on, as the panel's move does (a panel row naming the owner,
// the actor marked in the owner's transaction -- a _test.go is R5d's exception) and moves the profile now.
func (f *dchFixture) dchMove(person, venue uuid.UUID, department *uuid.UUID, monday workweek.Date) {
	f.t.Helper()
	f.owned(func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, f.owner.String()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, created_by)
		                           VALUES ($1, $2, $3, $4, $5::date, $6)`, f.tenant, person, venue, department, monday.String(), f.owner); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE employees SET location_id = $3, department_id = $4 WHERE tenant_id = $1 AND id = $2`,
			f.tenant, person, venue, department)
		return err
	})
}

// TestDayCutoffHistoryDB_TheLockIsAskedTheWritesShape is the M17-28 review's B1: every dated write hands the week lock
// its kind, level, subject, person, day, reach and heirs -- a person's history that RISES reaches the day before (D−1:
// D's early punches move into it), one that falls does not, an exception reaches its day alone, and a tier arrives with
// its level, its subject and its venue, its reach from today (D−1 added when it rises) and its heirs on today.
func TestDayCutoffHistoryDB_TheLockIsAskedTheWritesShape(t *testing.T) {
	f := newDchFixture(t)
	asks := &dchAsks{t: t}
	f.cutoffs.lockCheck = asks.check
	p := f.person(f.venue, nil)
	cook := f.person(f.venue2, &f.department)
	today := f.today()
	open := func(from workweek.Date) businessday.Reach { return businessday.Reach{From: from, Open: true} }

	sameIDs := func(what string, got []uuid.UUID, want ...uuid.UUID) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: heirs %v, want %v", what, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: heirs %v, want %v", what, got, want)
			}
		}
	}
	person := func(what string, a LockAsk, kind LockKind, day workweek.Date, reach businessday.Reach) {
		t.Helper()
		if a.Kind != kind || a.Level != CutoffPerson || a.Subject != p || a.EmployeeID == nil || *a.EmployeeID != p ||
			a.Venue != nil || a.Day != day || a.Reach != reach || a.TenantID != f.tenant {
			t.Fatalf("%s: asked %+v; want kind %s, the person, day %s, reach %+v", what, a, kind, day, reach)
		}
		sameIDs(what, a.Heirs, p)
	}

	// The business is 05:00 (the system default: no tier row); the person's own 07:00 from today RISES.
	if _, err := f.setFrom(f.owner, p, today, dchAt(7, 0)); err != nil {
		t.Fatal(err)
	}
	person("a rising history", asks.take(), LockPerson, today, open(today.AddDays(-1)))
	// 07:00 -> 06:00 from today: it falls, nothing of today moves into yesterday.
	if _, err := f.setFrom(f.owner, p, today, dchAt(6, 0)); err != nil {
		t.Fatal(err)
	}
	person("a falling history", asks.take(), LockPerson, today, open(today))
	// An exception that rises (06:00 -> 09:00) on a later day still reaches that day alone (the card's choice 9).
	later := today.AddDays(2)
	if _, err := f.setException(f.owner, p, later, dchAt(9, 0)); err != nil {
		t.Fatal(err)
	}
	person("an exception", asks.take(), LockException, later, businessday.Reach{From: later, Through: later})

	// A department's 08:00 (it inherited 05:00): a tier, with its venue; it rises; the cook reads it today.
	if _, err := f.set(f.owner, CutoffDepartment, f.department, dchAt(8, 0)); err != nil {
		t.Fatal(err)
	}
	a := asks.take()
	if a.Kind != LockTier || a.Level != CutoffDepartment || a.Subject != f.department || a.Venue == nil || *a.Venue != f.venue2 ||
		a.EmployeeID != nil || a.Day != today || a.Reach != open(today.AddDays(-1)) {
		t.Fatalf("a department tier asked %+v; want the department, its venue, from yesterday", a)
	}
	sameIDs("the department", a.Heirs, cook)
	// The first venue's 04:00: it falls; its one person has an own value today, so nobody reads the branch.
	if _, err := f.set(f.owner, CutoffBranch, f.venue, dchAt(4, 0)); err != nil {
		t.Fatal(err)
	}
	a = asks.take()
	if a.Kind != LockTier || a.Level != CutoffBranch || a.Subject != f.venue || a.Venue == nil || *a.Venue != f.venue ||
		a.EmployeeID != nil || a.Reach != open(today) {
		t.Fatalf("a branch tier asked %+v; want the branch, from today", a)
	}
	sameIDs("the branch", a.Heirs)
	// The business: no venue, no person.
	if _, err := f.set(f.owner, CutoffBusiness, f.tenant, dchAt(6, 0)); err != nil {
		t.Fatal(err)
	}
	a = asks.take()
	if a.Kind != LockTier || a.Level != CutoffBusiness || a.Subject != f.tenant || a.Venue != nil || a.EmployeeID != nil ||
		a.Reach != open(today.AddDays(-1)) {
		t.Fatalf("the business tier asked %+v; want the business, from yesterday (05:00 -> 06:00 rises)", a)
	}
}

// TestDayCutoffHistoryDB_TheReviewsPeopleAreTheTiersHeirs is the M17-28 review's B2: the review's People and the heirs a
// tier write hands the week lock are ONE set, the resolver's on today -- with a move week in it. Mia's profile moved to
// the second venue today, her unit moves next Monday: today she reads the first venue, so she is its heir. Ned is placed
// there too but keeps his own value: not an heir. Ray's unit is the second venue until next Monday, when he moves in: not
// an heir today.
func TestDayCutoffHistoryDB_TheReviewsPeopleAreTheTiersHeirs(t *testing.T) {
	f := newDchFixture(t)
	asks := &dchAsks{t: t}
	f.cutoffs.lockCheck = asks.check
	today := f.today()
	next := workweek.WeekOf(today).Monday().AddDays(7)
	mia := f.person(f.venue, nil)
	ned := f.person(f.venue, nil)
	ray := f.person(f.venue2, nil)
	f.dchMove(mia, f.venue2, nil, next)
	f.dchMove(ray, f.venue, nil, next)
	if _, err := f.setFrom(f.owner, ned, today, dchAt(7, 0)); err != nil {
		t.Fatal(err)
	}
	asks.seen = nil

	r, err := f.cutoffs.Review(context.Background(), CutoffReviewCommand{TenantID: f.tenant, Level: CutoffBranch,
		SubjectID: f.venue, Value: dchAt(4, 0), Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.set(f.owner, CutoffBranch, f.venue, dchAt(4, 0)); err != nil {
		t.Fatal(err)
	}
	a := asks.take()
	if r.People != len(a.Heirs) || len(a.Heirs) != 1 || a.Heirs[0] != mia {
		t.Fatalf("the review counted %d, the write's heirs are %v; want one set, Mia's (%s) -- not Ned (%s, own value) nor Ray (%s, moves in next Monday)",
			r.People, a.Heirs, mia, ned, ray)
	}
}

// TestDayCutoffHistoryDB_ADriftedColumnSavedBackWritesItsRow is the M17-28 review's B4: Set compares with the level's
// DATED value today, not its column. A branch dated 06:00 whose column drifted to 07:00 (by hand, or an older binary):
// the review shows 06:00; saving 06:00 writes nothing (the value is already that); saving the column's 07:00 writes its
// dated row, and the tap reads 07:00 from today.
func TestDayCutoffHistoryDB_ADriftedColumnSavedBackWritesItsRow(t *testing.T) {
	f := newDchFixture(t)
	if _, err := f.set(f.owner, CutoffBranch, f.venue, dchAt(6, 0)); err != nil {
		t.Fatal(err)
	}
	f.owned(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE locations SET day_cutoff = '07:00' WHERE tenant_id = $1 AND id = $2`, f.tenant, f.venue)
		return err
	})
	rows := func() int64 {
		return f.count(`SELECT count(*) FROM day_cutoff_tier_history WHERE tenant_id = $1 AND level = 'location' AND location_id = $2`,
			f.tenant, f.venue)
	}
	before := rows()
	r, err := f.cutoffs.Review(context.Background(), CutoffReviewCommand{TenantID: f.tenant, Level: CutoffBranch,
		SubjectID: f.venue, Unchanged: true, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if !sameCutoff(r.Stored, dchAt(6, 0)) {
		t.Fatalf("the review shows %s; want the dated 06:00, not the drifted column", ClockText(r.Stored))
	}
	if _, err := f.set(f.owner, CutoffBranch, f.venue, dchAt(6, 0)); !errors.Is(err, ErrSameDayCutoff) {
		t.Fatalf("saving the dated value: %v; want ErrSameDayCutoff", err)
	}
	if _, err := f.set(f.owner, CutoffBranch, f.venue, dchAt(7, 0)); err != nil {
		t.Fatalf("saving the drifted column's value: %v; want a write", err)
	}
	if got := rows(); got != before+1 {
		t.Fatalf("%d dated row(s) after the save, want %d", got, before+1)
	}
	if _, _, now := f.dated(CutoffBranch, f.venue); !sameCutoff(now, dchAt(7, 0)) {
		t.Fatalf("the branch reads %s today; want 07:00", ClockText(now))
	}
}
