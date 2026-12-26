package workhours_test

// rows_db_test.go -- M17-31 choice 4 and choice 5 on real Postgres: who workhours.Rows puts in a unit's week (and with
// which Home flag and how many raw rows), and the late counter the lock's snapshot is compared with
// (worklock.Service.StateOf → worklock.LateCount over workhours.Rows).
//
// WHY AN EXTERNAL TEST PACKAGE: internal/domain/worklock imports this package, so an in-package test that imports
// worklock is an import cycle. The late counter is worklock's; the row set is this package's; both are measured here
// from the outside, through their exported API.
//
// NOT TESTED HERE -- M17-34's: the card's "aynı fonksiyon grid'e ve görüntüye aynı kümeyi veriyor (bir DB testi ikisini
// aynı fikstürde karşılaştırır)". The grid (M17-34) does not exist yet; the comparison of the grid's rows with the
// snapshot's rows on one fixture is that card's test. This file pins the one function both will read.
//
// THE WEEK is last week in the business's zone: every instant of it is past, so no row is in the future and no row's
// business day depends on when the test runs. Every person's business day is the system default (05:00): the business
// writes no tier, person or exception row unless a case says so.

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

// rhActor is a verified actor of its own business: it marks the transaction the way adminauth.Actor does (a _test.go
// may set the marker -- redline R5d).
type rhActor struct{ tenant, admin uuid.UUID }

func (a rhActor) TenantID() uuid.UUID    { return a.tenant }
func (a rhActor) AdminUserID() uuid.UUID { return a.admin }
func (a rhActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// rhFreezer is the M17-32 seam's stand-in (worklock_db_test.go's countFreezer): every person of the membership with
// their raw rows seen and no minutes. during, when set, runs inside the lock transaction after workhours.Rows has read
// the snapshot's membership and before the lock event is written -- the race's window.
type rhFreezer struct {
	during func(ctx context.Context) error
}

func (f rhFreezer) Freeze(ctx context.Context, _ *store.Queries, _ uuid.UUID, _ tenant.Unit, _ workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	if f.during != nil {
		if err := f.during(ctx); err != nil {
			return worklock.Snapshot{}, err
		}
	}
	var s worklock.Snapshot
	for _, p := range people {
		s.People = append(s.People, worklock.SnapshotPerson{EmployeeID: p.EmployeeID, RowsSeen: int32(p.RowsSeen()), Home: p.Home})
	}
	return s, nil
}

// rhWorld is one fresh business: two venues (venue, other), a department under each, an owner and a head-office
// manager.
type rhWorld struct {
	t             *testing.T
	ctx           context.Context
	data          *db.DB
	owner         *pgx.Conn
	ownerDSN      string
	trail         *audit.Recorder
	tenant        uuid.UUID
	venue, other  uuid.UUID
	dep, otherDep uuid.UUID
	own, head     uuid.UUID
	zone          *time.Location
	week          workweek.Week
}

func newRHWorld(t *testing.T) *rhWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	w := &rhWorld{t: t, ctx: ctx, data: data, owner: owner, ownerDSN: ownerDSN, trail: trail, tenant: uuid.New()}
	if w.zone, err = time.LoadLocation("Europe/Malta"); err != nil {
		t.Fatal(err)
	}
	w.week = workweek.WeekAt(time.Now(), w.zone).Prev()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-31 rows', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		w.tenant, "VAT-M1731R-"+w.tenant.String())
	w.venue, w.other = w.location("m17-31 venue"), w.location("m17-31 other venue")
	w.dep, w.otherDep = w.department(w.venue), w.department(w.other)
	w.own, w.head = w.admin("owner"), w.admin("manager")
	return w
}

func (w *rhWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *rhWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// ownerTx runs fn in one owner transaction in the business's context (app.tenant_id: punch_feed's rule) and marked with
// the owner (tappa.admin_actor: a panel-sourced row's rule), then commits.
func (w *rhWorld) ownerTx(fn func(tx pgx.Tx) error) {
	w.t.Helper()
	if err := pgx.BeginFunc(w.ctx, w.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
			w.tenant.String(), w.own.String()); err != nil {
			return err
		}
		return fn(tx)
	}); err != nil {
		w.t.Fatalf("owner fixture: %v", err)
	}
}

func (w *rhWorld) location(name string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, $2) RETURNING id`, w.tenant, name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *rhWorld) department(venue uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'm17-31 dept') RETURNING id`,
		w.tenant, venue).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *rhWorld) admin(role string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-31 Admin', $3, $4, $5, 'active', 'all')`,
		id, w.tenant, "rh-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role)
	return id
}

// who is a person's fixture: home nil writes no unit row at all (a unit-less person; the profile still names the
// venue); hire and termination nil are unrecorded.
type who struct {
	home       *tenant.Unit
	hire, term *workweek.Date
	archived   bool
	profileAt  uuid.UUID // the profile's venue when home is nil (default: the venue)
}

func pgDay(d *workweek.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

func day(d workweek.Date) *workweek.Date { return &d }

// person writes an employee and, with a home, the backfill unit row from eight weeks before the week (00127's first
// row shape).
func (w *rhWorld) person(p who) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	profile, dep := w.venue, (*uuid.UUID)(nil)
	if p.profileAt != uuid.Nil {
		profile = p.profileAt
	}
	if p.home != nil {
		profile, dep = p.home.LocationID, p.home.DepartmentID
	}
	status := "active"
	if p.archived {
		status = "deactivated"
	}
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, department_id, full_name, status, invited_at, activated_at, deactivated_at, hire_date, termination_date)
	        VALUES ($1, $2, $3, $4, 'M17-31 Row Person', $5::text, now(), now(), CASE WHEN $5::text = 'deactivated' THEN now() END, $6, $7)`,
		id, w.tenant, profile, dep, status, pgDay(p.hire), pgDay(p.term))
	if p.home != nil {
		w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, source)
		        VALUES ($1, $2, $3, $4, $5::date, 'backfill')`,
			w.tenant, id, p.home.LocationID, p.home.DepartmentID, w.week.Monday().AddDays(-56).String())
	}
	return id
}

// at is the wall clock h:m in the business's zone on the week's Monday + d.
func (w *rhWorld) at(d, h, m int) time.Time {
	on := w.week.Monday().AddDays(d)
	return time.Date(on.Year, time.Month(on.Month), on.Day, h, m, 0, 0, w.zone).UTC()
}

// punch writes one tap row (channel qr) as the owner, in its own committed transaction. A reject or an ignored row has
// no direction (00014).
func (w *rhWorld) punch(person, venue uuid.UUID, at time.Time, verdict string, practice bool) uuid.UUID {
	w.t.Helper()
	var typ any = "in"
	if verdict == "reject" || verdict == "ignored" {
		typ = nil
	}
	var id uuid.UUID
	w.ownerTx(func(tx pgx.Tx) error {
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, practice)
		                           VALUES ($1, $2, $3, $4, $5, 'qr', $6::text, $7) RETURNING id`,
			w.tenant, person, venue, at, verdict, typ, practice).Scan(&id)
	})
	return id
}

func (w *rhWorld) tap(person, venue uuid.UUID, at time.Time) uuid.UUID {
	return w.punch(person, venue, at, "ok", false)
}

// rows reads the unit's week through workhours.Rows in one tappa_app transaction of the business.
func (w *rhWorld) rows(unit tenant.Unit, week workweek.Week) []workhours.Person {
	w.t.Helper()
	var got []workhours.Person
	if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		got, err = workhours.Rows(ctx, store.New(tx), w.tenant, unit, week)
		return err
	}); err != nil {
		w.t.Fatalf("workhours.Rows: %v", err)
	}
	return got
}

// member is what a case expects of one person in a unit's week.
type member struct {
	home bool
	seen int
}

// expect checks the unit's week holds exactly want -- nobody else -- with each person's Home flag and rows seen, in the
// employees' byte order.
func (w *rhWorld) expect(label string, got []workhours.Person, want map[uuid.UUID]member, names map[uuid.UUID]string) {
	w.t.Helper()
	name := func(id uuid.UUID) string {
		if n, ok := names[id]; ok {
			return n
		}
		return id.String()
	}
	seen := map[uuid.UUID]bool{}
	for i, p := range got {
		if i > 0 && bytes.Compare(got[i-1].EmployeeID[:], p.EmployeeID[:]) >= 0 {
			w.t.Errorf("%s: the people are not in the employees' byte order at %d", label, i)
		}
		seen[p.EmployeeID] = true
		m, ok := want[p.EmployeeID]
		if !ok {
			w.t.Errorf("%s: %s is in the unit's week (home=%v, %d rows); want them out", label, name(p.EmployeeID), p.Home, p.RowsSeen())
			continue
		}
		if p.Home != m.home || p.RowsSeen() != m.seen {
			w.t.Errorf("%s: %s is home=%v with %d rows seen; want home=%v with %d", label, name(p.EmployeeID), p.Home, p.RowsSeen(), m.home, m.seen)
		}
	}
	for id := range want {
		if !seen[id] {
			w.t.Errorf("%s: %s is not in the unit's week; want them in", label, name(id))
		}
	}
}

// rhCheck is one Rows call of a case and what it must hold.
type rhCheck struct {
	label string
	unit  tenant.Unit
	week  workweek.Week
	want  map[uuid.UUID]member
}

// TestWorkHoursRowsDB_TheRowSetIsTheCardsDefinition is M17-31 choice 4, one case per item of the row set the card
// enumerates (each case its own business, so the exact set is the case's own people).
func TestWorkHoursRowsDB_TheRowSetIsTheCardsDefinition(t *testing.T) {
	tests := []struct {
		name string
		// card is the line of docs/plan/m17-ik.md (M17-31) the case pins.
		card  string
		build func(w *rhWorld, names map[uuid.UUID]string) []rhCheck
	}{
		{
			name: "home staff is the dated unit on Monday, with or without a row",
			card: `"Satır kümesi: U'nun Pazartesi itibarıyla ev kadrosu ∩ istihdam penceresi (M17-09) ∪ ..."`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u := tenant.Unit{LocationID: w.venue}
				quiet := w.person(who{home: &u})
				busy := w.person(who{home: &u})
				w.tap(busy, w.venue, w.at(2, 9, 0))
				// Homed at the other venue, no row here: not this unit's.
				elsewhere := w.person(who{home: &tenant.Unit{LocationID: w.other}})
				names[quiet], names[busy], names[elsewhere] = "the home person with no row", "the home person with a row", "the other venue's person"
				return []rhCheck{{"the venue unit", u, w.week, map[uuid.UUID]member{quiet: {true, 0}, busy: {true, 1}}}}
			},
		},
		{
			name: "the employment window: a mid-week hire and a mid-week leaver are home; a leaver before Monday and a hire after Sunday are not",
			card: `"ev kadrosu ∩ istihdam penceresi (M17-09)" -- workweek.Employment.Employed: any day of the week inside the window`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u := tenant.Unit{LocationID: w.venue}
				mon := w.week.Monday()
				hiredWed := w.person(who{home: &u, hire: day(mon.AddDays(2))})
				leftWed := w.person(who{home: &u, term: day(mon.AddDays(2))})
				leftOnMonday := w.person(who{home: &u, term: day(mon)}) // the termination date is the last day employed
				hiredSunday := w.person(who{home: &u, hire: day(mon.AddDays(6))})
				// Archived (status) with its leaving dated mid-week: the window decides, not the status.
				archivedWed := w.person(who{home: &u, term: day(mon.AddDays(2)), archived: true})
				leftBefore := w.person(who{home: &u, term: day(mon.AddDays(-1))})
				hiredAfter := w.person(who{home: &u, hire: day(mon.AddDays(7))})
				names[hiredWed], names[leftWed], names[leftOnMonday], names[hiredSunday] = "hired Wednesday", "left Wednesday", "left on Monday", "hired on Sunday"
				names[archivedWed], names[leftBefore], names[hiredAfter] = "archived, left Wednesday", "left the Sunday before", "hired the Monday after"
				return []rhCheck{{"the venue unit", u, w.week, map[uuid.UUID]member{
					hiredWed: {true, 0}, leftWed: {true, 0}, leftOnMonday: {true, 0}, hiredSunday: {true, 0}, archivedWed: {true, 0},
				}}}
			},
		},
		{
			name: "outside the window with a raw row in the unit: the union's second arm, not home",
			card: `"∪ haftada U'ya düşen ham satırı olan kişiler (ziyaretçi, home=false)" -- the union is literal; a row is never dropped (§4.6)`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u := tenant.Unit{LocationID: w.venue}
				leftBefore := w.person(who{home: &u, term: day(w.week.Monday().AddDays(-1))})
				w.tap(leftBefore, w.venue, w.at(3, 9, 0))
				names[leftBefore] = "the leaver with a row"
				return []rhCheck{{"the venue unit", u, w.week, map[uuid.UUID]member{leftBefore: {false, 1}}}}
			},
		},
		{
			name: "a visitor is in the venue unit, home false, with only the rows that fall to it; a home person's rows elsewhere are seen",
			card: `"rows_seen ... (ev kişisi: haftanın bütün ham satırları, her alan — elsewhere dahil; ziyaretçi: U'ya düşen ham satırları)"`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u, o := tenant.Unit{LocationID: w.venue}, tenant.Unit{LocationID: w.other}
				home := w.person(who{home: &u})
				w.tap(home, w.venue, w.at(0, 9, 0))
				w.tap(home, w.other, w.at(1, 9, 0)) // elsewhere: still the home person's row
				visitor := w.person(who{home: &o})
				w.tap(visitor, w.venue, w.at(2, 9, 0))
				w.tap(visitor, w.other, w.at(3, 9, 0)) // the visitor's own unit's: not this unit's
				names[home], names[visitor] = "the home person", "the visitor"
				return []rhCheck{
					{"the venue unit", u, w.week, map[uuid.UUID]member{home: {true, 2}, visitor: {false, 1}}},
					{"the other venue's unit (the mirror)", o, w.week, map[uuid.UUID]member{home: {false, 1}, visitor: {true, 2}}},
				}
			},
		},
		{
			name: "a unit-less person's row falls to the venue's own unit",
			card: `"Kişinin o Pazartesi'deki ev birimi bu lokasyonda değilse (ya da kişi birimsizse) punch lokasyonun kendi birimine (department_id NULL) düşer."`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u := tenant.Unit{LocationID: w.venue}
				// The profile names the venue; with no unit row the person is no one's home staff.
				unitless := w.person(who{profileAt: w.venue})
				quiet := w.person(who{profileAt: w.venue})
				w.tap(unitless, w.venue, w.at(4, 9, 0))
				names[unitless], names[quiet] = "the unit-less person with a row", "the unit-less person with no row"
				return []rhCheck{
					{"the venue unit", u, w.week, map[uuid.UUID]member{unitless: {false, 1}}},
					{"the venue's department unit", tenant.Unit{LocationID: w.venue, DepartmentID: &w.dep}, w.week, map[uuid.UUID]member{}},
				}
			},
		},
		{
			name: "no visitor in a department unit; another department's person at this venue is a visitor of the venue unit",
			card: `"departman biriminde ziyaretçi satırı yok; başka departmanın kişisinin o lokasyondaki punch'ı lokasyon biriminde ziyaretçi"`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				venueUnit := tenant.Unit{LocationID: w.venue}
				depUnit := tenant.Unit{LocationID: w.venue, DepartmentID: &w.dep}
				otherDepUnit := tenant.Unit{LocationID: w.other, DepartmentID: &w.otherDep}
				depPerson := w.person(who{home: &depUnit})
				w.tap(depPerson, w.venue, w.at(0, 9, 0)) // at their own venue: their department unit's
				venuePerson := w.person(who{home: &venueUnit})
				w.tap(venuePerson, w.venue, w.at(1, 9, 0))
				otherDepPerson := w.person(who{home: &otherDepUnit})
				w.tap(otherDepPerson, w.venue, w.at(2, 9, 0))
				names[depPerson], names[venuePerson], names[otherDepPerson] = "the department's person", "the venue unit's person", "another venue's department person"
				return []rhCheck{
					{"the department unit", depUnit, w.week, map[uuid.UUID]member{depPerson: {true, 1}}},
					{"the venue unit", venueUnit, w.week, map[uuid.UUID]member{venuePerson: {true, 1}, otherDepPerson: {false, 1}}},
				}
			},
		},
		{
			name: "in the move week a punch is the Monday's unit's, not the profile's or next Monday's row's",
			card: `"taşıma haftasında punch Pazartesi'deki birimin" -- "Punch'ın department_id damgası okunmaz (profilden gelir, M17-08 tuzağı)"`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u, o := tenant.Unit{LocationID: w.venue}, tenant.Unit{LocationID: w.other}
				mover := w.person(who{home: &u})
				// Staff.Move's two writes: the profile at once, the dated row from next Monday (TransferWeek).
				w.ownerTx(func(tx pgx.Tx) error {
					if _, err := tx.Exec(w.ctx, `UPDATE employees SET location_id = $3, department_id = NULL WHERE tenant_id = $1 AND id = $2`,
						w.tenant, mover, w.other); err != nil {
						return err
					}
					_, err := tx.Exec(w.ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by)
					                          VALUES ($1, $2, $3, $4::date, $5)`, w.tenant, mover, w.other, w.week.Next().Monday().String(), w.own)
					return err
				})
				w.tap(mover, w.other, w.at(3, 9, 0))
				names[mover] = "the mover"
				return []rhCheck{
					{"the old unit, the move week", u, w.week, map[uuid.UUID]member{mover: {true, 1}}},
					{"the new venue, the move week", o, w.week, map[uuid.UUID]member{mover: {false, 1}}},
					{"the new venue, the week after", o, w.week.Next(), map[uuid.UUID]member{mover: {true, 0}}},
					{"the old unit, the week after", u, w.week.Next(), map[uuid.UUID]member{}},
				}
			},
		},
		{
			name: "the raw set: reject, ignored, practice and voided rows are neither membership nor count; a pending and a rejected flag are both",
			card: `"Ham küme FD-10'undur: reject, ignored, practice ve iptal edilmiş satır ne üyeliğe ne sayıma girer; bekleyen ve reddedilmiş flag girer."`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u, o := tenant.Unit{LocationID: w.venue}, tenant.Unit{LocationID: w.other}
				home := w.person(who{home: &u})
				visitor := w.person(who{home: &o})
				for i, p := range []uuid.UUID{home, visitor} {
					w.punch(p, w.venue, w.at(i, 8, 0), "reject", false)
					w.punch(p, w.venue, w.at(i, 8, 10), "ignored", false)
					w.punch(p, w.venue, w.at(i, 8, 20), "ok", true)
					voided := w.tap(p, w.venue, w.at(i, 8, 30))
					w.ownerTx(func(tx pgx.Tx) error {
						_, err := tx.Exec(w.ctx, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'typed twice', $3)`,
							w.tenant, voided, w.own)
						return err
					})
				}
				w.tap(home, w.venue, w.at(0, 9, 0))
				w.punch(home, w.venue, w.at(0, 17, 0), "flag", false) // pending
				refused := w.punch(home, w.venue, w.at(1, 9, 0), "flag", false)
				w.ownerTx(func(tx pgx.Tx) error {
					_, err := tx.Exec(w.ctx, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'rejected')`,
						w.tenant, refused, w.own)
					return err
				})
				names[home], names[visitor] = "the home person", "the visitor with only non-raw rows"
				return []rhCheck{{"the venue unit", u, w.week, map[uuid.UUID]member{home: {true, 3}}}}
			},
		},
		{
			name: "a punch's week is its read-time business day's (the 05:00 default), not its calendar day's",
			card: `rows.go: "A PUNCH'S WEEK is its read-time business day's (M17-28's resolver)"; the card's dependency "M17-28 (okuma anı iş günü ...)"`,
			build: func(w *rhWorld, names map[uuid.UUID]string) []rhCheck {
				u, o := tenant.Unit{LocationID: w.venue}, tenant.Unit{LocationID: w.other}
				home := w.person(who{home: &u})
				w.tap(home, w.venue, w.at(0, 3, 0)) // Monday 03:00: the Sunday before's business day
				w.tap(home, w.venue, w.at(7, 3, 0)) // next Monday 03:00: this Sunday's business day
				visitor := w.person(who{home: &o})
				w.tap(visitor, w.venue, w.at(0, 4, 59)) // the visitor's only row here: last week's business day
				names[home], names[visitor] = "the home person", "the visitor with a row of the week before"
				return []rhCheck{
					{"the venue unit", u, w.week, map[uuid.UUID]member{home: {true, 1}}},
					{"the venue unit, the week before", u, w.week.Prev(), map[uuid.UUID]member{home: {true, 1}, visitor: {false, 1}}},
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newRHWorld(t)
			names := map[uuid.UUID]string{}
			for _, c := range tc.build(w, names) {
				w.expect(c.label, w.rows(c.unit, c.week), c.want, names)
			}
		})
	}
}

// service is the week lock with the given freezer, the switch on for this business.
func (w *rhWorld) service(f rhFreezer) *worklock.Service {
	w.t.Helper()
	svc, err := worklock.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, f, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

func (w *rhWorld) lock(svc *worklock.Service, unit tenant.Unit) worklock.State {
	w.t.Helper()
	var st worklock.State
	retries := dbenv.RetryLockWait(w.t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		var err error
		st, err = svc.Lock(w.ctx, rhActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	if retries > 0 {
		// Callers read this lock's own snapshot (rows seen): a lock timeout inside Lock itself would be absorbed by the
		// retry, so it is said out loud (T336).
		w.t.Logf("NOTE: head office's lock of the week was retried %d time(s) past a lock timeout", retries)
	}
	return st
}

func (w *rhWorld) late(svc *worklock.Service, unit tenant.Unit) int {
	w.t.Helper()
	st, err := svc.StateOf(w.ctx, w.tenant, unit, w.week)
	if err != nil {
		w.t.Fatalf("StateOf: %v", err)
	}
	if !st.Locked {
		w.t.Fatalf("PREMISE: the week is locked; StateOf says %+v", st)
	}
	return st.Late
}

func (w *rhWorld) rowsSeen(lockID, person uuid.UUID) int {
	w.t.Helper()
	return w.count(`SELECT coalesce((SELECT rows_seen FROM work_week_lock_people WHERE tenant_id = $1 AND lock_id = $2 AND employee_id = $3), -1)`,
		w.tenant, lockID, person)
}

// TestWorkHoursRowsDB_LateCounter_ATapThatStartsInTheLockAndCommitsAfterIsLate is the card's race ("görüntü okuması
// sırasında başlayıp sonra commit eden dokunuş da sayılır (yarış testi; created_at ölçütünün kaçırdığı vaka)").
//
// HOW THE RACE IS DRIVEN: worklock's afterKey hook is unexported and this package cannot reach it, so the window is the
// Freezer seam -- Lock calls Freeze inside its transaction after workhours.Rows has read the membership and before it
// writes the lock event. There, a second (owner) connection opens a transaction and INSERTs a tap of the home person in
// the week, and does not commit; Lock then writes its event and snapshot and commits; only then does the tap commit.
// The tap's created_at (its transaction's start, now()) is therefore BEFORE the lock event's created_at
// (clock_timestamp() at its INSERT): a "created_at > the lock" counter would not count it. rows_seen does.
func TestWorkHoursRowsDB_LateCounter_ATapThatStartsInTheLockAndCommitsAfterIsLate(t *testing.T) {
	w := newRHWorld(t)
	u := tenant.Unit{LocationID: w.venue}
	home := w.person(who{home: &u})
	w.tap(home, w.venue, w.at(1, 9, 0))

	racer, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = racer.Close(context.Background()) }()
	var raceTx pgx.Tx
	var raced uuid.UUID
	svc := w.service(rhFreezer{during: func(context.Context) error {
		ctx, cancel := context.WithTimeout(w.ctx, 15*time.Second) // a tap waits on no unit key; never hang on one
		defer cancel()
		tx, err := racer.Begin(ctx)
		if err != nil {
			return err
		}
		raceTx = tx
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                         VALUES ($1, $2, $3, $4, 'ok', 'qr', 'out') RETURNING id`, w.tenant, home, w.venue, w.at(1, 17, 0)).Scan(&raced)
	}})
	st := w.lock(svc, u)
	if raceTx == nil || raced == uuid.Nil {
		t.Fatal("PREMISE: the racing tap was written inside the lock's window")
	}
	defer func() { _ = raceTx.Rollback(context.Background()) }()
	if err := raceTx.Commit(w.ctx); err != nil {
		t.Fatalf("the racing tap's commit after the lock: %v", err)
	}

	if n := w.rowsSeen(st.LockID, home); n != 1 {
		t.Errorf("the snapshot saw %d rows of the home person, want 1 (the racing tap was not committed when it read)", n)
	}
	if n := w.count(`SELECT count(*) FROM transactions t, work_week_locks l
	                  WHERE t.tenant_id = $1 AND t.id = $2 AND l.tenant_id = $1 AND l.id = $3 AND t.created_at < l.created_at`,
		w.tenant, raced, st.LockID); n != 1 {
		t.Fatal("PREMISE: the racing tap's created_at is before the lock event's (the case a created_at counter misses)")
	}
	if got := w.late(svc, u); got != 1 {
		t.Errorf("the late counter is %d after a tap that started inside the lock and committed after it, want 1", got)
	}
}

// TestWorkHoursRowsDB_LateCounter_ThePerPersonLowerBound is choice 5's Σ max(0, live(p) − rows_seen(p)): a visitor's
// row leaves the locked week (their OWN, unlocked unit's business-day write -- the card's named visitor edge) and then a
// home person gets a late row: the counter is 1, not the net 0 ("bir kişinin satırı haftadan çıkıp başka bir kişiye geç
// satır gelince sayaç 1'dir, 0 değil (kişi başına alt sınır)").
//
// The row leaves by a one-day business-day exception of the visitor (employee_day_cutoff_exceptions, written as the
// owner): their Monday 06:00 row at the venue is Monday's under the 05:00 default and the Sunday before's under a
// Monday cutoff of 07:00. 00161's exceptions belt asks the visitor's home unit (the other venue), which is open.
func TestWorkHoursRowsDB_LateCounter_ThePerPersonLowerBound(t *testing.T) {
	w := newRHWorld(t)
	u := tenant.Unit{LocationID: w.venue}
	home := w.person(who{home: &u})
	visitor := w.person(who{home: &tenant.Unit{LocationID: w.other}})
	w.tap(visitor, w.venue, w.at(0, 6, 0))
	svc := w.service(rhFreezer{})
	st := w.lock(svc, u)
	if a, b := w.rowsSeen(st.LockID, home), w.rowsSeen(st.LockID, visitor); a != 0 || b != 1 {
		t.Fatalf("PREMISE: the snapshot holds the home person with 0 rows and the visitor with 1; got %d and %d", a, b)
	}

	w.ownerTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by)
		                          VALUES ($1, $2, $3::date, '07:00'::time, $4)`, w.tenant, visitor, w.week.Monday().String(), w.own)
		return err
	})
	for _, p := range w.rows(u, w.week) {
		if p.EmployeeID == visitor {
			t.Fatalf("PREMISE: the visitor's row left the week; the live read still holds them with %d rows", p.RowsSeen())
		}
	}
	if got := w.late(svc, u); got != 0 {
		t.Errorf("the late counter is %d after a visitor's row left the week, want 0 (never below zero)", got)
	}

	w.tap(home, w.venue, w.at(2, 9, 0))
	if got := w.late(svc, u); got != 1 {
		t.Errorf("the late counter is %d after the home person's late row, want 1 -- not the net 0 (the per-person lower bound)", got)
	}
}

// TestWorkHoursRowsDB_LateCounter_APersonNotInTheSnapshotCountsEveryRow: "görüntüde olmayan bir kişinin U'ya düşen bütün
// ham satırları geçtir" -- a visitor with no row at lock time (so not in the snapshot) taps twice in the unit after it;
// both count. Their row at their own venue does not (it does not fall to this unit).
func TestWorkHoursRowsDB_LateCounter_APersonNotInTheSnapshotCountsEveryRow(t *testing.T) {
	w := newRHWorld(t)
	u := tenant.Unit{LocationID: w.venue}
	w.person(who{home: &u})
	visitor := w.person(who{home: &tenant.Unit{LocationID: w.other}})
	svc := w.service(rhFreezer{})
	st := w.lock(svc, u)
	if n := w.rowsSeen(st.LockID, visitor); n != -1 {
		t.Fatalf("PREMISE: the visitor is not in the snapshot; rows_seen %d", n)
	}
	w.tap(visitor, w.venue, w.at(3, 9, 0))
	w.punch(visitor, w.venue, w.at(3, 17, 0), "flag", false)
	w.tap(visitor, w.other, w.at(4, 9, 0))
	if got := w.late(svc, u); got != 2 {
		t.Errorf("the late counter is %d after two late rows of a person the snapshot does not hold, want 2", got)
	}
}

// TestWorkHoursRowsDB_LateCounter_ARejectRowIsNotLate: "reject/ignored satırlar ham kümede olmadığı için sayılmaz" --
// after the lock a reject and an ignored row of the home person (and a reject of a stranger at the venue) leave the
// counter at 0; CONTROL: an ok tap then counts 1.
func TestWorkHoursRowsDB_LateCounter_ARejectRowIsNotLate(t *testing.T) {
	w := newRHWorld(t)
	u := tenant.Unit{LocationID: w.venue}
	home := w.person(who{home: &u})
	w.tap(home, w.venue, w.at(0, 9, 0))
	stranger := w.person(who{home: &tenant.Unit{LocationID: w.other}})
	svc := w.service(rhFreezer{})
	w.lock(svc, u)
	w.punch(home, w.venue, w.at(2, 9, 0), "reject", false)
	w.punch(home, w.venue, w.at(2, 9, 5), "ignored", false)
	w.punch(stranger, w.venue, w.at(2, 9, 10), "reject", false)
	if n := w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND verdict IN ('reject', 'ignored')`, w.tenant); n != 3 {
		t.Fatalf("PREMISE: the three refused rows are written in the locked week (§4.6); %d are", n)
	}
	if got := w.late(svc, u); got != 0 {
		t.Errorf("the late counter is %d after reject and ignored rows, want 0", got)
	}
	w.tap(home, w.venue, w.at(2, 17, 0))
	if got := w.late(svc, u); got != 1 {
		t.Errorf("CONTROL: the late counter is %d after an ok tap, want 1", got)
	}
}
