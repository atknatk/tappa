package dayread

// dayread_db_test.go -- the DATED business day's one read (M17-28; ADR 0052 K2; migration 00160) against REAL Postgres,
// as tappa_app (db.WithTenant): the narrowed statement loses nothing the resolver would choose, the seed's people resolve
// to what the old coalesce said, the move week is the named deviation (choice 4, Q100 (a)), and Cutoff's four shapes.
//
// 🔴 EVERY TEST BUILDS ITS OWN BUSINESS (fresh ids), written as the owner in committed transactions: the dated tables
// are append-only for every role, so nothing here is cleaned up, and nothing here writes a seed row -- the seed's
// people are only READ.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// drData is the application's pool (tappa_app), or a skip when there is no database.
func drData(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping the business day read's database tests (real Postgres required)")
	}
	if os.Getenv("DATABASE_MIGRATE_URL") == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL is required: the dated rows are written as the owner")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	return data
}

// fixtureOwner is the owner connection test/fixtures dates a value on (fixtures.Owner; a fixture opens none --
// internal/db's connect wire): one pool on DATABASE_MIGRATE_URL, closed when the test ends. Call it once per test.
func fixtureOwner(t *testing.T) fixtures.Owner {
	t.Helper()
	dsn := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL is required: the dated rows are written as the owner")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("owner pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// drOwner runs fn as the owner in tenant's context, in its own committed transaction (each call: a later created_at
// than every earlier call's rows -- the resolver's tie-break is measured on it).
func drOwner(t *testing.T, tenant uuid.UUID, fn func(ctx context.Context, tx pgx.Tx) error) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
			return err
		}
		return fn(ctx, tx)
	}); err != nil {
		t.Fatalf("owner fixture: %v", err)
	}
}

func drExec(t *testing.T, tenant uuid.UUID, sql string, args ...any) {
	t.Helper()
	drOwner(t, tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
}

// drWorld is one fresh business and its owner login.
type drWorld struct {
	t      *testing.T
	data   *db.DB
	tenant uuid.UUID
	owner  uuid.UUID
	zone   *time.Location
}

func drNewWorld(t *testing.T) drWorld {
	t.Helper()
	data := drData(t)
	loc, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	w := drWorld{t: t, data: data, tenant: uuid.New(), owner: uuid.New(), zone: loc}
	drExec(t, w.tenant, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone)
	                     VALUES ($1, 'M17-28 Dayread Ltd', $2, 'restaurant', 'multi', 'Europe/Malta')`, w.tenant, "VAT-DR-"+w.tenant.String())
	drExec(t, w.tenant, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
	                     VALUES ($1, $2, 'M17-28 Owner', $3, $4, 'owner', 'active', 'all')`,
		w.owner, w.tenant, "dayread-"+w.owner.String()+"@iso.example", fixtures.UnusablePasswordHash)
	return w
}

func (w drWorld) venue() uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	drExec(w.t, w.tenant, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-28 Venue')`, id, w.tenant)
	return id
}

func (w drWorld) department(venue uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	drExec(w.t, w.tenant, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-28 Dept')`, id, w.tenant, venue)
	return id
}

// person adds an active person with venue as the profile (uuid.Nil: none -- an API-managed person, K-14).
func (w drWorld) person(venue uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	var loc, ref any
	if venue != uuid.Nil {
		loc = venue
	} else {
		ref = "dr-" + id.String()
	}
	drExec(w.t, w.tenant, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, external_ref)
	                       VALUES ($1, $2, $3, 'M17-28 Person', 'active', now(), $4)`, id, w.tenant, loc, ref)
	return id
}

// tier dates a tier value (level 'tenant' -- subject ignored --, 'location' or 'department'); cutoff "" = inherit.
func (w drWorld) tier(level string, subject uuid.UUID, from, cutoff string) {
	w.t.Helper()
	var loc, dep, cut any
	switch level {
	case "location":
		loc = subject
	case "department":
		dep = subject
	}
	if cutoff != "" {
		cut = cutoff
	}
	drExec(w.t, w.tenant, `INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, department_id, effective_from, day_cutoff, source)
	                       VALUES ($1, $2, $3, $4, $5::date, $6::time, 'backfill')`, w.tenant, level, loc, dep, from, cut)
}

// history dates the person's own value; cutoff "" = back to the cascade.
func (w drWorld) history(person uuid.UUID, from, cutoff string) {
	w.t.Helper()
	var cut any
	if cutoff != "" {
		cut = cutoff
	}
	drExec(w.t, w.tenant, `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
	                       VALUES ($1, $2, $3::date, $4::time, 'backfill')`, w.tenant, person, from, cut)
}

// exception writes one day's exception (written by the owner: an exception names its writer); cutoff "" = withdrawn.
func (w drWorld) exception(person uuid.UUID, day, cutoff string) {
	w.t.Helper()
	var cut any
	if cutoff != "" {
		cut = cutoff
	}
	drExec(w.t, w.tenant, `INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by)
	                       VALUES ($1, $2, $3::date, $4::time, $5)`, w.tenant, person, day, cut, w.owner)
}

// unit dates the person's unit from monday: the first row is the backfill's shape (one per person, 00127's unique
// index), a later one a panel row by the owner, the owner's transaction marked with the writer (00127's belt binds
// the owner too).
func (w drWorld) unit(person, venue uuid.UUID, dep *uuid.UUID, monday string, first bool) {
	w.t.Helper()
	if first {
		drExec(w.t, w.tenant, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, source)
		                       VALUES ($1, $2, $3, $4, $5::date, 'backfill')`, w.tenant, person, venue, dep, monday)
		return
	}
	drOwner(w.t, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.owner.String()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, created_by)
		                        VALUES ($1, $2, $3, $4, $5::date, $6)`, w.tenant, person, venue, dep, monday, w.owner)
		return err
	})
}

// in runs fn in one tappa_app transaction of the business.
func (w drWorld) in(fn func(ctx context.Context, q *store.Queries) error) {
	w.t.Helper()
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, store.New(tx))
	}); err != nil {
		w.t.Fatal(err)
	}
}

func drDay(t *testing.T, s string) workweek.Date {
	t.Helper()
	d, err := workweek.ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func drHM(h, m int) time.Duration { return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute }

// drEverything is the window that covers every row a fixture writes.
var drFrom, drThrough = workweek.Date{Year: 2000, Month: time.January, Day: 1}, workweek.Date{Year: 2100, Month: time.January, Day: 1}

// drTapCutoff is the old coalesce: GetEmployeeForTap's effective_day_cutoff (person › department › PROFILE branch ›
// business), the value the tap read before M17-28.
func drTapCutoff(ctx context.Context, q *store.Queries, tenant, person uuid.UUID) (time.Duration, error) {
	row, err := q.GetEmployeeForTap(ctx, store.GetEmployeeForTapParams{TenantID: tenant, EmployeeID: person})
	if err != nil {
		return 0, err
	}
	if !row.EffectiveDayCutoff.Valid {
		return 0, errors.New("the old coalesce answered NULL")
	}
	return time.Duration(row.EffectiveDayCutoff.Microseconds) * time.Microsecond, nil
}

// TestDayReadDB_TheNarrowingIsExact: a person with three history rows (one back to the cascade), four exception rows
// (one withdrawn by a newer tombstone of its day), two rows of the business on one start (the newer wins), two venues'
// and a department's tier rows (one inheriting) and three unit rows (a move into a department, then out of it) -- the
// resolver's answer over the whole span (2000-01-01 .. 2100-01-01) is pinned on the days that tell each rule apart, and
// for every day d of three months and every window shape around d, Read over the short window resolves EVERY day of
// it to the whole span's answer: the narrowing drops nothing the resolver would choose.
func TestDayReadDB_TheNarrowingIsExact(t *testing.T) {
	w := drNewWorld(t)
	a, b := w.venue(), w.venue()
	d := w.department(b)
	p := w.person(a)
	move := workweek.WeekOf(drDay(t, "2026-02-18")).Monday()
	out := move.AddDays(14)
	if move.Weekday() != time.Monday || move.String() != "2026-02-16" {
		t.Fatalf("PREMISE: the move's Monday is %s (%s)", move, move.Weekday())
	}

	w.tier("tenant", uuid.Nil, "2000-01-01", "05:00")
	w.tier("tenant", uuid.Nil, "2026-02-01", "06:00")
	w.tier("tenant", uuid.Nil, "2026-02-01", "07:00") // the same start, newer: wins
	w.tier("location", a, "2026-01-15", "04:00")
	w.tier("location", a, "2026-02-08", "") // A inherits from here
	w.tier("location", b, "2026-02-10", "03:00")
	w.tier("department", d, "2026-02-20", "08:00")
	w.history(p, "2026-01-20", "02:00")
	w.history(p, "2026-02-05", "") // back to the cascade
	w.history(p, "2026-03-10", "01:30")
	w.exception(p, "2026-01-25", "23:00")
	w.exception(p, "2026-02-14", "22:00")
	w.exception(p, "2026-02-14", "") // withdrawn
	w.exception(p, "2026-03-05", "21:00")
	w.unit(p, a, nil, "2000-01-03", true)
	w.unit(p, b, &d, move.String(), false)
	w.unit(p, b, nil, out.String(), false)

	w.in(func(ctx context.Context, q *store.Queries) error {
		whole, err := Read(ctx, q, w.tenant, p, drFrom, drThrough)
		if err != nil {
			return err
		}
		for _, c := range []struct {
			day    string
			cutoff time.Duration
			source businessday.Source
		}{
			{"2026-01-10", drHM(5, 0), businessday.SourceBusiness},
			{"2026-01-16", drHM(4, 0), businessday.SourceBranch},
			{"2026-01-21", drHM(2, 0), businessday.SourcePerson},
			{"2026-01-25", drHM(23, 0), businessday.SourceException},
			{"2026-02-06", drHM(4, 0), businessday.SourceBranch},
			{"2026-02-09", drHM(7, 0), businessday.SourceBusiness},
			{"2026-02-14", drHM(7, 0), businessday.SourceBusiness},
			{"2026-02-17", drHM(3, 0), businessday.SourceBranch},
			{"2026-02-21", drHM(8, 0), businessday.SourceDepartment},
			{"2026-03-03", drHM(3, 0), businessday.SourceBranch},
			{"2026-03-05", drHM(21, 0), businessday.SourceException},
			{"2026-03-11", drHM(1, 30), businessday.SourcePerson},
		} {
			r, ok := whole.On(drDay(t, c.day))
			if !ok || r.Cutoff != c.cutoff || r.Source != c.source {
				t.Errorf("%s: the whole span resolves %v from %s (ok %v), want %v from %s", c.day, r.Cutoff, r.Source, ok, c.cutoff, c.source)
			}
		}
		shapes := []Span{{0, 0}, {1, 1}, {0, 3}, {3, 0}, Tap, {Before: 7, After: 7}}
		first, last := drDay(t, "2025-12-15"), drDay(t, "2026-04-15")
		for day := first; !day.After(last); day = day.AddDays(1) {
			for _, s := range shapes {
				short, err := Read(ctx, q, w.tenant, p, day.AddDays(-s.Before), day.AddDays(s.After))
				if err != nil {
					return err
				}
				for e := day.AddDays(-s.Before); !e.After(day.AddDays(s.After)); e = e.AddDays(1) {
					got, okGot := short.On(e)
					want, okWant := whole.On(e)
					if got != want || okGot != okWant {
						t.Errorf("day %s, window %+v: %s resolves %+v (ok %v) narrowed, %+v (ok %v) over the whole span", day, s, e, got, okGot, want, okWant)
					}
				}
			}
		}
		return nil
	})
}

// drSeedPeople are seed.sql's people (test/fixtures/ids.go), READ ONLY.
var drSeedPeople = []struct{ tenant, person uuid.UUID }{
	{fixtures.TenantKF, fixtures.EmpKFMariaBorg}, {fixtures.TenantKF, fixtures.EmpKFJosephCamilleri},
	{fixtures.TenantKF, fixtures.EmpKFAntoineVella}, {fixtures.TenantKF, fixtures.EmpKFRitaZammit},
	{fixtures.TenantKF, fixtures.EmpKFDavidGrech}, {fixtures.TenantKF, fixtures.EmpKFSofiaRossi},
	{fixtures.TenantKF, fixtures.EmpKFAhmedHassan}, {fixtures.TenantKF, fixtures.EmpKFElenaPetrova},
	{fixtures.TenantKF, fixtures.EmpKFMarcoBugeja}, {fixtures.TenantKF, fixtures.EmpKFNadiaFarrugia},
	{fixtures.TenantKF, fixtures.EmpKFLiamOBrien}, {fixtures.TenantKF, fixtures.EmpKFPriyaSharma},
	{fixtures.TenantKF, fixtures.EmpKFCarlosMendez}, {fixtures.TenantKF, fixtures.EmpKFGraceAttard},
	{fixtures.TenantKF, fixtures.EmpKFPaulSpiteri}, {fixtures.TenantKF, fixtures.EmpKFAndreaMicallef},
	{fixtures.TenantKF, fixtures.EmpKFRobertaFenech}, {fixtures.TenantKF, fixtures.EmpKFIvanPetrov},
	{fixtures.TenantKF, fixtures.EmpKFEmmaCaruana}, {fixtures.TenantKF, fixtures.EmpKFJuliaSciberras},
	{fixtures.TenantKF, fixtures.EmpKFOmarAziz}, {fixtures.TenantKF, fixtures.EmpKFGeorgeMuscat},
	{fixtures.TenantKF, fixtures.EmpKFKevinBorg}, {fixtures.TenantKF, fixtures.EmpKFRyanGauci},
	{fixtures.TenantKF, fixtures.EmpKFStephaniePace},
	{fixtures.TenantKM, fixtures.EmpKMAntoniaGrima}, {fixtures.TenantKM, fixtures.EmpKMFrankDebono},
	{fixtures.TenantKM, fixtures.EmpKMSaviourBonnici}, {fixtures.TenantKM, fixtures.EmpKMDraganNikolic},
	{fixtures.TenantKM, fixtures.EmpKMCharleneVella}, {fixtures.TenantKM, fixtures.EmpKMPeterFalzon},
	{fixtures.TenantKM, fixtures.EmpKMRosariaSchembri}, {fixtures.TenantKM, fixtures.EmpKMYusufDemir},
	{fixtures.TenantKM, fixtures.EmpKMDorisMicallef}, {fixtures.TenantKM, fixtures.EmpKMAnaSilva},
	{fixtures.TenantKM, fixtures.EmpKMJosephButtigieg},
}

// TestDayReadDB_TheSeedPeopleResolveAsTheOldCoalesce is the card's backfill criterion ("migration'dan önce ve sonra
// seed kişilerinin son 8 haftalık dokunuşlarının çözülmüş kesimi aynı"): for every seed person and every day of the
// last 8 weeks (the business's zone), the tap's window read (Tap's span around the day) resolves the day to the same
// value as the whole span's read, AND that value is GetEmployeeForTap's effective_day_cutoff -- the coalesce the tap
// read before 00160 (the seed has no move, so choice 4's deviation does not arise; the seed's starting rows are
// seed.sql's 00160 block).
func TestDayReadDB_TheSeedPeopleResolveAsTheOldCoalesce(t *testing.T) {
	data := drData(t)
	ctx := context.Background()
	now := time.Now()
	for _, s := range drSeedPeople {
		missing := false
		err := data.WithTenant(ctx, s.tenant, func(ctx context.Context, tx pgx.Tx) error {
			q := store.New(tx)
			emp, err := q.GetEmployeeForTap(ctx, store.GetEmployeeForTapParams{TenantID: s.tenant, EmployeeID: s.person})
			if errors.Is(err, pgx.ErrNoRows) {
				missing = true
				return nil
			}
			if err != nil {
				return err
			}
			old, err := drTapCutoff(ctx, q, s.tenant, s.person)
			if err != nil {
				return err
			}
			loc, err := time.LoadLocation(emp.TenantTimezone)
			if err != nil {
				return err
			}
			whole, err := Read(ctx, q, s.tenant, s.person, drFrom, drThrough)
			if err != nil {
				return err
			}
			today := workweek.DateIn(now, loc)
			for day := today.AddDays(-55); !day.After(today); day = day.AddDays(1) {
				short, err := Read(ctx, q, s.tenant, s.person, day.AddDays(-Tap.Before), day.AddDays(Tap.After))
				if err != nil {
					return err
				}
				got, okGot := short.On(day)
				want, okWant := whole.On(day)
				if !okGot || !okWant || got != want {
					t.Errorf("%s on %s: the window resolves %+v (ok %v), the whole span %+v (ok %v)", s.person, day, got, okGot, want, okWant)
					continue
				}
				if got.Cutoff != old {
					t.Errorf("%s on %s: the dated read resolves %v from %s, the old coalesce said %v", s.person, day, got.Cutoff, got.Source, old)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", s.person, err)
		}
		if missing {
			t.Skipf("the seed is not loaded (%s is not there): make seed", s.person)
		}
	}
}

// TestDayReadDB_TheMoveWeekReadsTheOldUnit is choice 4's named deviation (Q100 (a)), measured: venue A's cutoff 06:00,
// venue B's 04:00; a person in A from the start is moved to B -- the profile at once, the dated unit from the next
// Monday M. On the Thursday and the Sunday before M the dated read says 06:00 (the OLD unit's branch) while
// GetEmployeeForTap (the profile) already says 04:00 -- the deviation; from M the dated read says 04:00. The tap path
// (Cutoff) buckets Thursday's punch from Thursday 06:00 and M's from M 04:00. A person who stays in A reads 06:00 both
// ways (the profile and the unit agree: no deviation).
func TestDayReadDB_TheMoveWeekReadsTheOldUnit(t *testing.T) {
	w := drNewWorld(t)
	ctx := context.Background()
	owner := fixtureOwner(t)
	a, b := w.venue(), w.venue()
	for _, c := range []struct {
		level   string
		subject uuid.UUID
		cutoff  time.Duration
	}{{"tenant", w.tenant, drHM(5, 0)}, {"location", a, drHM(6, 0)}, {"location", b, drHM(4, 0)}} {
		v := c.cutoff
		if err := fixtures.DateTierCutoff(ctx, owner, w.tenant, c.level, c.subject, &v); err != nil {
			t.Fatal(err)
		}
	}
	mover, stayer := w.person(a), w.person(a)
	for _, p := range []uuid.UUID{mover, stayer} {
		if err := fixtures.DateProfileUnit(ctx, owner, w.tenant, p); err != nil {
			t.Fatal(err)
		}
	}
	m := drDay(t, "2026-11-30")
	if m.Weekday() != time.Monday {
		t.Fatalf("PREMISE: %s is a %s", m, m.Weekday())
	}
	thursday, sunday := m.AddDays(-4), m.AddDays(-1)
	w.unit(mover, b, nil, m.String(), false)
	drExec(t, w.tenant, `UPDATE employees SET location_id = $2 WHERE tenant_id = $1 AND id = $3`, w.tenant, b, mover)

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := time.Now()
	w.in(func(ctx context.Context, q *store.Queries) error {
		f, err := Read(ctx, q, w.tenant, mover, thursday.AddDays(-4), m.AddDays(4))
		if err != nil {
			return err
		}
		for _, c := range []struct {
			day     workweek.Date
			cutoff  time.Duration
			subject uuid.UUID
		}{{thursday, drHM(6, 0), a}, {sunday, drHM(6, 0), a}, {m, drHM(4, 0), b}, {m.AddDays(3), drHM(4, 0), b}} {
			r, ok := f.On(c.day)
			if !ok || r.Cutoff != c.cutoff || r.Source != businessday.SourceBranch || r.Subject != businessday.Key(c.subject) {
				t.Errorf("the mover on %s (%s): %v from %s %x (ok %v), want %v from the branch %s", c.day, c.day.Weekday(), r.Cutoff, r.Source, r.Subject, ok, c.cutoff, c.subject)
			}
		}
		old, err := drTapCutoff(ctx, q, w.tenant, mover)
		if err != nil {
			return err
		}
		if old != drHM(4, 0) {
			t.Errorf("PREMISE: GetEmployeeForTap reads the mover's profile at %v, want B's 04:00 (the profile moved at once)", old)
		}
		if r, _ := f.On(thursday); r.Cutoff == old {
			t.Errorf("the deviation vanished: Thursday %s reads %v, the profile's coalesce too", thursday, old)
		}

		for _, c := range []struct {
			day   workweek.Date
			start time.Duration
		}{{thursday, drHM(6, 0)}, {m, drHM(4, 0)}} {
			at := time.Date(c.day.Year, c.day.Month, c.day.Day, 12, 0, 0, 0, w.zone)
			cut, err := Cutoff(ctx, q, w.tenant, mover, "Europe/Malta", &from, now, at, Tap)
			if err != nil {
				return err
			}
			if cut == nil || cut.Days == nil {
				return fmt.Errorf("the tap's cutoff at %s: %+v, want per-day values (the window holds both units)", at, cut)
			}
			start, ok := tap.BusinessDayStart(at, *cut)
			want := time.Date(c.day.Year, c.day.Month, c.day.Day, 0, 0, 0, 0, w.zone).Add(c.start)
			if !ok || !start.Equal(want) {
				t.Errorf("a punch at %s starts its business day at %s (ok %v), want %s", at, start, ok, want)
			}
		}

		stay, err := Read(ctx, q, w.tenant, stayer, thursday.AddDays(-4), m.AddDays(4))
		if err != nil {
			return err
		}
		stayOld, err := drTapCutoff(ctx, q, w.tenant, stayer)
		if err != nil {
			return err
		}
		for day := thursday.AddDays(-4); !day.After(m.AddDays(4)); day = day.AddDays(1) {
			if r, ok := stay.On(day); !ok || r.Cutoff != drHM(6, 0) || r.Cutoff != stayOld {
				t.Errorf("the stayer on %s: %v (ok %v), the coalesce %v, want 06:00 both", day, r.Cutoff, ok, stayOld)
			}
		}
		return nil
	})
}

// drNoReads is a store.DBTX that fails every statement and counts them: Cutoff's "nothing is read" cases run on it.
type drNoReads struct{ calls int }

var errDrRead = errors.New("dayread test: no statement was expected")

func (f *drNoReads) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	f.calls++
	return pgconn.CommandTag{}, errDrRead
}

func (f *drNoReads) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	f.calls++
	return nil, errDrRead
}

func (f *drNoReads) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	f.calls++
	return drErrRow{}
}

type drErrRow struct{}

func (drErrRow) Scan(...any) error { return errDrRead }

// TestDayReadDB_TheCutoffsShapes: Cutoff's four answers.
//   - The switch off (unset, or later than the server's now): nil, and NOTHING is read (the gate first).
//   - An unloadable or empty zone: the gate's cutoff with no value and no Days -- which the engine reads as "no business
//     day" (tap.BusinessDayStart is not ok) -- and nothing is read.
//   - A person with no dated row at all (a business born after 00160 that never changed its cutoff; no unit): the
//     system default 05:00, Days nil (the constant algorithm).
//   - A person whose window holds one exception: Days set and Cutoff the asked day's value; the exception moves its
//     own day's start only -- the day after, and the night before it, are the cascade's 05:00; a window that misses the
//     exception is the constant 05:00 again.
func TestDayReadDB_TheCutoffsShapes(t *testing.T) {
	ctx := context.Background()
	past := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := time.Now()
	future := now.Add(24 * time.Hour)
	someone, business := uuid.New(), uuid.New()

	t.Run("the switch off reads nothing", func(t *testing.T) {
		for name, from := range map[string]*time.Time{"unset": nil, "later than now": &future} {
			f := &drNoReads{}
			c, err := Cutoff(ctx, store.New(f), business, someone, "Europe/Malta", from, now, now, Tap)
			if c != nil || err != nil || f.calls != 0 {
				t.Errorf("%s: Cutoff = %+v, %v after %d statements, want nil, nil and none", name, c, err, f.calls)
			}
		}
	})
	t.Run("an unloadable zone is no business day", func(t *testing.T) {
		for _, zone := range []string{"Mars/Olympus_Mons", ""} {
			f := &drNoReads{}
			c, err := Cutoff(ctx, store.New(f), business, someone, zone, &past, now, now, Tap)
			if err != nil || c == nil || c.Days != nil || c.Cutoff != 0 || c.Timezone != zone || f.calls != 0 {
				t.Errorf("zone %q: Cutoff = %+v, %v after %d statements, want the gate's empty cutoff and none", zone, c, err, f.calls)
				continue
			}
			if _, ok := tap.BusinessDayStart(now, *c); ok {
				t.Errorf("zone %q: the engine found a business day", zone)
			}
		}
	})

	t.Run("no dated row is the system default", func(t *testing.T) {
		w := drNewWorld(t)
		p := w.person(uuid.Nil)
		w.in(func(ctx context.Context, q *store.Queries) error {
			c, err := Cutoff(ctx, q, w.tenant, p, "Europe/Malta", &past, now, now, Tap)
			if err != nil {
				return err
			}
			if c == nil || c.Days != nil || c.Cutoff != businessday.SystemDefault || c.Cutoff != drHM(5, 0) || c.Timezone != "Europe/Malta" {
				t.Errorf("Cutoff = %+v, want the constant 05:00 in Europe/Malta", c)
			}
			return nil
		})
	})
	t.Run("one exception in the window", func(t *testing.T) {
		w := drNewWorld(t)
		owner := fixtureOwner(t)
		v := drHM(5, 0)
		if err := fixtures.DateTierCutoff(ctx, owner, w.tenant, "tenant", uuid.Nil, &v); err != nil {
			t.Fatal(err)
		}
		venue := w.venue()
		p := w.person(venue)
		if err := fixtures.DateProfileUnit(ctx, owner, w.tenant, p); err != nil {
			t.Fatal(err)
		}
		x := drDay(t, "2026-10-14")
		w.exception(p, x.String(), "03:00")
		local := func(d workweek.Date, h, m int) time.Time {
			return time.Date(d.Year, d.Month, d.Day, h, m, 0, 0, w.zone)
		}
		w.in(func(ctx context.Context, q *store.Queries) error {
			at := local(x, 12, 0)
			c, err := Cutoff(ctx, q, w.tenant, p, "Europe/Malta", &past, now, at, Tap)
			if err != nil {
				return err
			}
			if c == nil || c.Days == nil || c.Cutoff != drHM(3, 0) {
				return fmt.Errorf("Cutoff at %s = %+v, want per-day values and the exception's 03:00", at, c)
			}
			for _, k := range []struct {
				at, start time.Time
			}{
				{local(x, 12, 0), local(x, 3, 0)},                         // the exception's day starts at 03:00
				{local(x, 2, 30), local(x.AddDays(-1), 5, 0)},             // before it: still the eve's business day
				{local(x.AddDays(1), 4, 0), local(x, 3, 0)},               // the next day's 04:00 is x's (its own cutoff is 05:00)
				{local(x.AddDays(1), 12, 0), local(x.AddDays(1), 5, 0)},   // the next day: the cascade's 05:00
				{local(x.AddDays(-1), 12, 0), local(x.AddDays(-1), 5, 0)}, // the day before: the cascade's 05:00
			} {
				start, ok := tap.BusinessDayStart(k.at, *c)
				if !ok || !start.Equal(k.start) {
					t.Errorf("a punch at %s starts at %s (ok %v), want %s", k.at, start, ok, k.start)
				}
			}
			away := local(x.AddDays(10), 12, 0)
			c2, err := Cutoff(ctx, q, w.tenant, p, "Europe/Malta", &past, now, away, Tap)
			if err != nil {
				return err
			}
			if c2 == nil || c2.Days != nil || c2.Cutoff != drHM(5, 0) {
				t.Errorf("Cutoff at %s (the exception outside the window) = %+v, want the constant 05:00", away, c2)
			}
			return nil
		})
	})
}

// TestDayReadDB_AHireNextMondayReadsItsBranchThisWeek is the M17-28 review's B5 (the security lens's MED 1, option (b)):
// a person whose first unit starts next Monday -- Staff.Add with a future hire date -- taps this week. The day resolves
// no unit, so the earliest row is applied to it: the tap reads the hire unit's BRANCH (03:00), what the profile gave
// before M17-28, not the business's 05:00. The days of the history read as before: next Monday the same unit.
func TestDayReadDB_AHireNextMondayReadsItsBranchThisWeek(t *testing.T) {
	w := drNewWorld(t)
	a := w.venue()
	p := w.person(a)
	now := time.Now()
	today := workweek.DateIn(now, w.zone)
	hire := workweek.WeekOf(today).Monday().AddDays(7)
	w.tier("tenant", uuid.Nil, "2000-01-01", "05:00")
	w.tier("location", a, "2000-01-01", "03:00")
	w.unit(p, a, nil, hire.String(), true)
	switchFrom := now.Add(-48 * time.Hour)

	w.in(func(ctx context.Context, q *store.Queries) error {
		got, err := Cutoff(ctx, q, w.tenant, p, "Europe/Malta", &switchFrom, now, now, Tap)
		if err != nil {
			return err
		}
		if got == nil || got.Cutoff != drHM(3, 0) {
			t.Fatalf("a tap this week (hire %s) read %+v; want the hire unit's branch, 03:00", hire, got)
		}
		f, err := Read(ctx, q, w.tenant, p, today, today)
		if err != nil {
			return err
		}
		if on, ok := f.On(today); !ok || on.Source != businessday.SourceBranch || on.Subject != businessday.Key(a) {
			t.Fatalf("today's source %+v (%v); want the hire unit's branch", on, ok)
		}
		g, err := Read(ctx, q, w.tenant, p, hire, hire)
		if err != nil {
			return err
		}
		if on, ok := g.On(hire); !ok || on.Cutoff != drHM(3, 0) || on.Source != businessday.SourceBranch {
			t.Fatalf("the hire Monday reads %+v (%v); want the same branch", on, ok)
		}
		return nil
	})
}

// TestDayReadDB_AMoveBeforeAFutureHireKeepsTheTrialDaysOnTheHire (the M17-28 re-review's security LOW): hired three
// weeks out at branch A (written first); a move on this week writes branch B from next Monday -- before the hire date.
// A day before every start reads the FIRST-WRITTEN row, so this week's taps still read A's 03:00 (not B's 04:00, which
// the earliest-starting row would give) and the narrowed read agrees with the tap; next Monday reads B.
func TestDayReadDB_AMoveBeforeAFutureHireKeepsTheTrialDaysOnTheHire(t *testing.T) {
	w := drNewWorld(t)
	a, b := w.venue(), w.venue()
	p := w.person(a)
	now := time.Now()
	today := workweek.DateIn(now, w.zone)
	next := workweek.WeekOf(today).Monday().AddDays(7)
	hire := next.AddDays(14)
	w.tier("tenant", uuid.Nil, "2000-01-01", "05:00")
	w.tier("location", a, "2000-01-01", "03:00")
	w.tier("location", b, "2000-01-01", "04:00")
	w.unit(p, a, nil, hire.String(), true)
	w.unit(p, b, nil, next.String(), false)
	switchFrom := now.Add(-48 * time.Hour)

	w.in(func(ctx context.Context, q *store.Queries) error {
		got, err := Cutoff(ctx, q, w.tenant, p, "Europe/Malta", &switchFrom, now, now, Tap)
		if err != nil {
			return err
		}
		if got == nil || got.Cutoff != drHM(3, 0) {
			t.Fatalf("a trial tap this week (hire %s, move %s) read %+v; want the hire's branch A, 03:00", hire, next, got)
		}
		f, err := Read(ctx, q, w.tenant, p, today, today)
		if err != nil {
			return err
		}
		if on, ok := f.On(today); !ok || on.Subject != businessday.Key(a) {
			t.Fatalf("today's source %+v (%v); want branch A", on, ok)
		}
		g, err := Read(ctx, q, w.tenant, p, next, next)
		if err != nil {
			return err
		}
		if on, ok := g.On(next); !ok || on.Cutoff != drHM(4, 0) || on.Subject != businessday.Key(b) {
			t.Fatalf("next Monday reads %+v (%v); want the move's branch B, 04:00", on, ok)
		}
		return nil
	})
}
