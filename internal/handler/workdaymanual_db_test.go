package handler

// workdaymanual_db_test.go -- M17-30's day-modal writes on real Postgres, through the panel's own router: the real
// manual Recorder and review Reviewer, the real day reader (internal/domain/workhours/grid) and unit list
// (internal/domain/shifts), the real week lock. Only the session is a stand-in (a fake authenticator naming a real
// admin_users row of the world's business).

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// wdmActor is a verified actor of its own business for the real week lock (a _test.go may set the marker -- R5d).
type wdmActor struct{ tenant, admin uuid.UUID }

func (a wdmActor) TenantID() uuid.UUID    { return a.tenant }
func (a wdmActor) AdminUserID() uuid.UUID { return a.admin }
func (a wdmActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

type wdmWorld struct {
	t                  *testing.T
	ctx                context.Context
	data               *db.DB
	owner              *pgx.Conn
	tenant             uuid.UUID
	a, b, inactive     uuid.UUID
	foreign            uuid.UUID
	ownerID            uuid.UUID
	zone               *time.Location
	trail              *audit.Recorder
	rec                *manual.Recorder
	rv                 *review.Reviewer
	day                *grid.Service
	units              *shifts.Service
	locks              *worklock.Service
	lastWeek, lockable workweek.Week
	// lie clears the day reader's lock flag, so a press reaches the domain's own lock refusal.
	lie bool
}

// wdmDay is the real day reader, its lock flag cleared while the world lies.
type wdmDay struct{ w *wdmWorld }

func (d wdmDay) Day(ctx context.Context, q workhours.DayQuery) (workhours.Day, error) {
	day, err := d.w.day.Day(ctx, q)
	if d.w.lie {
		day.Locked = false
	}
	return day, err
}

func newWDMWorld(t *testing.T, withHeadOffice bool) (*wdmWorld, uuid.UUID) {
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
	w := &wdmWorld{t: t, ctx: ctx, data: data, owner: owner, tenant: uuid.New(), trail: trail}
	if w.zone, err = time.LoadLocation("Europe/Malta"); err != nil {
		t.Fatal(err)
	}
	w.lastWeek = workweek.WeekAt(time.Now(), w.zone).Prev()
	w.lockable = w.lastWeek.Prev()
	quiet := slog.New(slog.DiscardHandler)
	if w.rec, err = manual.NewRecorder(data, trail, quiet); err != nil {
		t.Fatal(err)
	}
	if w.rv, err = review.NewReviewer(data, trail, quiet); err != nil {
		t.Fatal(err)
	}
	if w.day, err = grid.New(data, nil, quiet); err != nil {
		t.Fatal(err)
	}
	if w.units, err = shifts.New(data); err != nil {
		t.Fatal(err)
	}
	if w.locks, err = worklock.New(data, trail, func(id uuid.UUID) bool { return id == w.tenant }, w.day, quiet); err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-30 day modal', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		w.tenant, "VAT-M1730-"+w.tenant.String())
	w.a, w.b, w.inactive = w.venue("M1730 A", true), w.venue("M1730 B", true), w.venue("M1730 C closed", false)
	foreignTenant := uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'm17-30 other', $2, 'restaurant', 'single')`,
		foreignTenant, "VAT-M1730F-"+foreignTenant.String())
	if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'M1730 theirs') RETURNING id`, foreignTenant).Scan(&w.foreign); err != nil {
		t.Fatal(err)
	}
	w.ownerID = w.admin("owner", "all")
	head := uuid.Nil
	if withHeadOffice {
		head = w.admin("manager", "all")
	}
	return w, head
}

func (w *wdmWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *wdmWorld) venue(name string, active bool) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name, active) VALUES ($1, $2, $3) RETURNING id`, w.tenant, name, active).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// admin adds an active login; a 'locations' manager is given venue A as its scope by the owner.
func (w *wdmWorld) admin(role, mode string) uuid.UUID {
	return w.adminOf(role, mode, w.a)
}

// adminOf adds an active login; a 'locations' manager is given venue as its scope by the owner.
func (w *wdmWorld) adminOf(role, mode string, venue uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	release := holdPanelTablesLock(w.t)
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-30', $3, $4, $5, 'active', $6)`,
		id, w.tenant, "wdm-"+id.String()[:12]+"@example.test", fixtures.UnusablePasswordHash, role, mode)
	release()
	if mode == "locations" {
		tx, err := w.owner.Begin(w.ctx)
		if err != nil {
			w.t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(w.ctx) }()
		if _, err := tx.Exec(w.ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.ownerID.String()); err != nil {
			w.t.Fatal(err)
		}
		if err := fixtures.GiveScope(w.ctx, tx, w.tenant, id, w.ownerID, venue); err != nil {
			w.t.Fatal(err)
		}
		if err := tx.Commit(w.ctx); err != nil {
			w.t.Fatal(err)
		}
	}
	return id
}

// person adds a person homed at venue A (profile and dated unit since 2020), linked to linkTo when it is not Nil --
// born under the owner's mark (00135).
func (w *wdmWorld) person(linkTo uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	var link *uuid.UUID
	if linkTo != uuid.Nil {
		link = &linkTo
	}
	w.ownerTx(func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, admin_user_id) VALUES ($1, $2, $3, 'M1730 Person', 'active', now(), $4)`,
			id, w.tenant, w.a, link); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2020-01-06', 'backfill')`,
			w.tenant, id, w.a)
		return err
	})
	return id
}

// ownerTx runs fn in an owner transaction in the business's context under the owner's mark, committed.
func (w *wdmWorld) ownerTx(fn func(tx pgx.Tx) error) {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		w.tenant.String(), w.ownerID.String()); err != nil {
		w.t.Fatal(err)
	}
	if err := fn(tx); err != nil {
		w.t.Fatal(err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// at is the wall clock hh:mm on day d in the business's zone.
func (w *wdmWorld) at(d workweek.Date, hh, mm int) time.Time {
	return workweek.StartOfDay(d, w.zone).Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

// punch writes a record of person at venue A: a tap (qr) when by is Nil, else a manual one entered by by.
func (w *wdmWorld) punch(person, by uuid.UUID, at time.Time, dir, verdict string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	w.ownerTx(func(tx pgx.Tx) error {
		if by == uuid.Nil {
			return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
			                           VALUES ($1, $2, $3, $4, $5, 'qr', $6) RETURNING id`, w.tenant, person, w.a, at, verdict, dir).Scan(&id)
		}
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		                           VALUES ($1, $2, $3, $4, $5, 'manual', $6, $7, 20) RETURNING id`, w.tenant, person, w.a, at, verdict, dir, by).Scan(&id)
	})
	return id
}

// plan writes one live slice of person at venue A on day d under one replace entry (grid's day_db_test planAt).
func (w *wdmWorld) plan(person uuid.UUID, d workweek.Date, start, end string) {
	w.t.Helper()
	w.ownerTx(func(tx pgx.Tx) error {
		var parent, shift uuid.UUID
		if err := tx.QueryRow(w.ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
		                              VALUES ($1, 'replace_days', $2, NULL, $3) RETURNING id`, w.tenant, w.a, w.ownerID).Scan(&parent); err != nil {
			return err
		}
		if err := tx.QueryRow(w.ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
		                              VALUES ($1, $2, $3, NULL, $4::date, $5::time, $6::time, $7) RETURNING id`,
			w.tenant, person, w.a, d.String(), start, end, w.ownerID).Scan(&shift); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
		                          VALUES ($1, $2, 'created', $3, NULL, $4, $5)`, w.tenant, parent, w.a, shift, w.ownerID)
		return err
	})
}

// manualRows are person's manual records, newest first: (verdict, type, occurred_at).
type wdmRow struct {
	id      uuid.UUID
	verdict string
	dir     string
	at      time.Time
	venue   uuid.UUID
}

func (w *wdmWorld) manualRows(person uuid.UUID) []wdmRow {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT id, verdict, type, occurred_at, location_id FROM transactions
	                                   WHERE tenant_id = $1 AND employee_id = $2 AND channel = 'manual' ORDER BY created_at DESC, id`, w.tenant, person)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []wdmRow
	for rows.Next() {
		var r wdmRow
		if err := rows.Scan(&r.id, &r.verdict, &r.dir, &r.at, &r.venue); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// as is the panel's router signed in as admin (its role and scope), logging to log.
func (w *wdmWorld) as(admin uuid.UUID, role string, scope permission.Scope, log *slog.Logger) *wdWorld {
	w.t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: w.tenant, AdminUserID: admin, Role: role, FullName: "M17-30", Scope: scope}, nil
	}}
	deps := WorkHoursDeps{Grid: w.day, Units: w.units, On: func(id uuid.UUID) bool { return id == w.tenant },
		Day: wdmDay{w}, UnknownPerson: grid.ErrUnknownPerson, Manual: w.rec, Reviews: w.rv}
	records := newFakeLedger()
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), log, WorkHours(deps))
	if err != nil {
		w.t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	out := &wdWorld{b: newBrowser(w.t, r)}
	out.b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return out
}

func (w *wdmWorld) asOwner() *wdWorld {
	return w.as(w.ownerID, "owner", permission.Scope{Mode: permission.ModeAll}, slog.New(slog.DiscardHandler))
}

// query is the modal's fields for person's day d at venue A's unit.
func (w *wdmWorld) query(person uuid.UUID, d workweek.Date) url.Values {
	return url.Values{"employee": {person.String()}, "day": {d.String()}, "unit": {w.a.String()}, "mode": {"unit"}}
}

func (w *wdmWorld) form(person uuid.UUID, d workweek.Date, dir, clock string, venue uuid.UUID) url.Values {
	f := w.query(person, d)
	f.Set("type", dir)
	f.Set("time", clock)
	f.Set("location", venue.String())
	return f
}

// TestWorkDayManualDB_TheButtonSaysTheVerdictTheDialogWrites (choice 4; the dialog-path twin of
// TestManualVerdictDB_HeadOfficeWritesOkTheRestWaits): for each writer the dialog's button promises what Preview
// answers -- "Save" for an approver, "Save for review" otherwise, and "Save for review" when the approver ticks the
// box -- and the record the dialog then writes carries exactly that verdict: head office ok, the rest flag, a linked
// manager's own record flag, a linked owner's own record ok.
func TestWorkDayManualDB_TheButtonSaysTheVerdictTheDialogWrites(t *testing.T) {
	w, head := newWDMWorld(t, true)
	branch := w.admin("manager", "locations")
	day := w.lastWeek.Monday().AddDays(2)
	all := permission.Scope{Mode: permission.ModeAll}
	tests := []struct {
		name    string
		by      uuid.UUID
		role    string
		scope   permission.Scope
		person  uuid.UUID
		hold    bool
		verdict string
	}{
		{"an owner", w.ownerID, "owner", all, w.person(uuid.Nil), false, "ok"},
		{"a head-office manager", head, "manager", all, w.person(uuid.Nil), false, "ok"},
		{"a branch manager", branch, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{w.a}}, w.person(uuid.Nil), false, "flag"},
		{"an owner sends it for review", w.ownerID, "owner", all, w.person(uuid.Nil), true, "flag"},
		{"a head-office manager sends it for review", head, "manager", all, w.person(uuid.Nil), true, "flag"},
		{"a linked head-office manager's own record", head, "manager", all, w.person(head), false, "flag"},
		{"a linked branch manager's own record", branch, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{w.a}}, w.person(branch), false, "flag"},
		{"a linked owner's own record", w.ownerID, "owner", all, w.person(w.ownerID), false, "ok"},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			panel := w.as(tc.by, tc.role, tc.scope, slog.New(slog.DiscardHandler))
			dialog := panel.hx(http.MethodGet, workDayManualHref+"?"+w.query(tc.person, day).Encode(), nil, nil)
			if dialog.Code != http.StatusOK {
				t.Fatalf("the dialog: %d", dialog.Code)
			}
			body := dialog.Body.String()
			approver := strings.Contains(body, `class="wh-manual-save-now"`)
			// The held words are the real Preview's answer with HoldForReview (N7): a held record waits.
			if approver && !strings.Contains(body, `<span class="wh-manual-save-held">Save for review</span>`) {
				t.Error("the approver's held words are not \"Save for review\"")
			}
			if approver != strings.Contains(body, `name="hold"`) || approver == strings.Contains(body, workDayManualInfo) {
				t.Errorf("the button, the review box and the info box disagree (approver %v)", approver)
			}
			promised := "flag"
			if approver && !tc.hold {
				promised = "ok"
			}
			f := w.form(tc.person, day, "in", "09:"+[]string{"00", "05", "10", "15", "20", "25", "30", "35"}[i], w.a)
			if tc.hold {
				if !approver {
					t.Fatal("PREMISE: a box to tick")
				}
				f.Set("hold", "1")
			}
			res := panel.hx(http.MethodPost, workDayManualHref, f, nil)
			if res.Code != http.StatusOK || res.Header().Get("HX-Trigger") != workDayChanged {
				t.Fatalf("the write: %d, trigger %q", res.Code, res.Header().Get("HX-Trigger"))
			}
			rows := w.manualRows(tc.person)
			if len(rows) != 1 {
				t.Fatalf("%d manual records, want 1", len(rows))
			}
			if rows[0].verdict != promised || rows[0].verdict != tc.verdict {
				t.Errorf("written %s, the button promised %s, the domain's table says %s", rows[0].verdict, promised, tc.verdict)
			}
			if rows[0].venue != w.a || rows[0].dir != "in" || !rows[0].at.Equal(w.at(day, 9, []int{0, 5, 10, 15, 20, 25, 30, 35}[i])) {
				t.Errorf("the record %+v, want an in at A on the day's 09:%02d", rows[0], []int{0, 5, 10, 15, 20, 25, 30, 35}[i])
			}
		})
	}
}

// TestWorkDayManualDB_AVenueOutOfReachIsOne404AndNoRow (choice 3): a venue of the business outside the branch's scope,
// another business's venue and an inactive venue of the scope answer the modal's one 404 bytes and write no row, and
// the dialog does not offer the inactive venue (ListActiveVenuesAmong).
func TestWorkDayManualDB_AVenueOutOfReachIsOne404AndNoRow(t *testing.T) {
	w, _ := newWDMWorld(t, false)
	branch := w.admin("manager", "locations")
	p := w.person(uuid.Nil)
	day := w.lastWeek.Monday().AddDays(2)
	owner := w.asOwner()
	bp := w.as(branch, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{w.a}}, slog.New(slog.DiscardHandler))
	unknown := owner.hx(http.MethodGet, workDayHref+"?"+w.query(uuid.New(), day).Encode(), nil, nil)
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("PREMISE: the modal's 404: %d", unknown.Code)
	}
	for name, res := range map[string]*wdWorld{"another branch": bp, "another business's venue": owner, "an inactive venue": owner} {
		venue := map[string]uuid.UUID{"another branch": w.b, "another business's venue": w.foreign, "an inactive venue": w.inactive}[name]
		got := res.hx(http.MethodPost, workDayManualHref, w.form(p, day, "in", "09:00", venue), nil)
		if got.Code != http.StatusNotFound || got.Body.String() != unknown.Body.String() || got.Header().Get("HX-Trigger") != "" {
			t.Errorf("%s: %d, the same 404 bytes %v", name, got.Code, got.Body.String() == unknown.Body.String())
		}
	}
	if n := len(w.manualRows(p)); n != 0 {
		t.Errorf("%d record(s) written at a venue out of reach", n)
	}
	// The inactive venue is in the owner's scope (ListShiftUnitsInView lists it), yet the dialog does not offer it; the
	// two active ones are offered.
	dialog := owner.hx(http.MethodGet, workDayManualHref+"?"+w.query(p, day).Encode(), nil, nil).Body.String()
	if strings.Contains(dialog, `value="`+w.inactive.String()+`"`) || !strings.Contains(dialog, `value="`+w.a.String()+`"`) ||
		!strings.Contains(dialog, `value="`+w.b.String()+`"`) {
		t.Error("the dialog offered the inactive venue, or dropped an active one")
	}
	// CONTROL: the scope's active venue is written.
	if res := bp.hx(http.MethodPost, workDayManualHref, w.form(p, day, "in", "09:00", w.a), nil); res.Code != http.StatusOK || len(w.manualRows(p)) != 1 {
		t.Errorf("CONTROL: the branch's own venue: %d", res.Code)
	}
}

// TestWorkDayManualDB_TheLockedWeeksMondayNight (choice 6, the card's trap): with the 05:00 start and the week before
// last locked on the person's home unit, a check-out at Monday 03:00 typed in that week's Sunday modal belongs to the
// locked week -- no Add, Approve, Reject or Accept is drawn there, and the press is refused by the handler and, with the
// handler's flag cleared, by the domain itself; Monday 06:00 is the next, open week's and is written.
func TestWorkDayManualDB_TheLockedWeeksMondayNight(t *testing.T) {
	w, head := newWDMWorld(t, true)
	p := w.person(uuid.Nil)
	sunday := w.lockable.Monday().AddDays(6)
	monday := w.lastWeek.Monday()
	// A pending check-out with no check-in and a planned night slice in the Sunday (so a suggestion), written before
	// the lock.
	w.plan(p, sunday, "18:00", "02:00")
	w.punch(p, uuid.Nil, w.at(monday, 1, 30), "out", "flag")
	dbenv.RetryLockWait(t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		_, err := w.locks.Lock(w.ctx, wdmActor{w.tenant, head}, tenant.Unit{LocationID: w.a}, w.lockable)
		return err
	})
	owner := w.asOwner()
	// PREMISE: with the handler's flag cleared the Sunday draws Add and the Accept (so their absence below is the lock's),
	// and still no decision -- the decision's own gate answers the locked week.
	w.lie = true
	lied := owner.hx(http.MethodGet, workDayHref+"?"+w.query(p, sunday).Encode(), nil, nil).Body.String()
	w.lie = false
	if !strings.Contains(lied, "data-work-day-add") || !strings.Contains(lied, "data-work-day-accept") || !strings.Contains(lied, "wh-day-side--pending") {
		t.Fatal("PREMISE: the Sunday's Add, Accept and pending record are not there with the flag cleared")
	}
	if strings.Contains(lied, "data-work-day-approve") {
		t.Error("the locked week's record drew Approve: the decision's gate did not answer the lock")
	}
	modal := owner.hx(http.MethodGet, workDayHref+"?"+w.query(p, sunday).Encode(), nil, nil).Body.String()
	for _, refused := range []string{"data-work-day-add", "data-work-day-approve", "data-work-day-reject", "data-work-day-accept"} {
		if strings.Contains(modal, refused) {
			t.Errorf("the locked Sunday drew %q", refused)
		}
	}
	sentence := htmlText("This week is locked. " + weekHintHeadOffice)
	for _, lie := range []bool{false, true} {
		w.lie = lie
		res := owner.hx(http.MethodPost, workDayManualHref, w.form(p, sunday, "out", "03:00", w.a), nil)
		if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), sentence) || res.Header().Get("HX-Trigger") != "" {
			t.Errorf("Monday 03:00 in the locked Sunday (handler flag cleared %v): %d", lie, res.Code)
		}
	}
	w.lie = false
	if n := len(w.manualRows(p)); n != 0 {
		t.Fatalf("%d record(s) written in the locked week", n)
	}
	res := owner.hx(http.MethodPost, workDayManualHref, w.form(p, monday, "in", "06:00", w.a), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("Monday 06:00 in the open week: %d", res.Code)
	}
	if rows := w.manualRows(p); len(rows) != 1 || !rows[0].at.Equal(w.at(monday, 6, 0)) {
		t.Errorf("the open week's records %+v, want one at Monday 06:00", rows)
	}
}

// TestWorkDayManualDB_TheDrawnDecisionIsTheWrittenOne (choice 7): for each pending row class the modal draws Approve and
// Reject exactly where the decision then writes -- for the owner beside a head-office manager (a tap flag and head
// office's manual flag decided; the owner's own manual flag not, four eyes) and for a branch manager (the tap flag
// decided; a manual flag not, head office's) -- and a sole owner's own manual flag is drawn and decided, stamped
// self_reviewed_own_entry.
func TestWorkDayManualDB_TheDrawnDecisionIsTheWrittenOne(t *testing.T) {
	w, head := newWDMWorld(t, true)
	branch := w.admin("manager", "locations")
	day := w.lastWeek.Monday().AddDays(2)
	check := func(t *testing.T, panel *wdWorld, person uuid.UUID, records map[string]uuid.UUID, want map[string]bool) {
		t.Helper()
		modal := panel.hx(http.MethodGet, workDayHref+"?"+w.query(person, day).Encode(), nil, nil).Body.String()
		for class, id := range records {
			drawn := strings.Contains(modal, `id="work-day-note-`+id.String()+`"`)
			if drawn != want[class] {
				t.Errorf("%s: Reject drawn %v, want %v", class, drawn, want[class])
			}
			f := w.query(person, day)
			f.Set("id", id.String())
			f.Set("outcome", "approved")
			res := panel.hx(http.MethodPost, workDayDecideHref, f, nil)
			if written := res.Code == http.StatusOK; written != drawn {
				t.Errorf("%s: drawn %v, the decision answered %d", class, drawn, res.Code)
			}
		}
	}
	t.Run("the owner beside head office", func(t *testing.T) {
		p := w.person(uuid.Nil)
		records := map[string]uuid.UUID{
			"a tap flag":                  w.punch(p, uuid.Nil, w.at(day, 9, 0), "in", "flag"),
			"head office's manual flag":   w.punch(p, head, w.at(day, 17, 0), "out", "flag"),
			"the owner's own manual flag": w.punch(p, w.ownerID, w.at(day, 18, 0), "in", "flag"),
		}
		check(t, w.asOwner(), p, records, map[string]bool{"a tap flag": true, "head office's manual flag": true})
	})
	t.Run("a branch manager", func(t *testing.T) {
		p := w.person(uuid.Nil)
		records := map[string]uuid.UUID{
			"a tap flag":                w.punch(p, uuid.Nil, w.at(day, 9, 0), "in", "flag"),
			"head office's manual flag": w.punch(p, head, w.at(day, 17, 0), "out", "flag"),
		}
		bp := w.as(branch, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{w.a}}, slog.New(slog.DiscardHandler))
		check(t, bp, p, records, map[string]bool{"a tap flag": true})
	})
	t.Run("a sole owner's own manual flag", func(t *testing.T) {
		solo, _ := newWDMWorld(t, false)
		p := solo.person(uuid.Nil)
		id := solo.punch(p, solo.ownerID, solo.at(day, 9, 0), "in", "flag")
		modal := solo.asOwner().hx(http.MethodGet, workDayHref+"?"+solo.query(p, day).Encode(), nil, nil).Body.String()
		if !strings.Contains(modal, `id="work-day-note-`+id.String()+`"`) || !strings.Contains(modal, "data-work-day-approve") {
			t.Fatal("a sole owner's own manual flag drew no decision")
		}
		f := solo.query(p, day)
		f.Set("id", id.String())
		f.Set("outcome", "approved")
		if res := solo.asOwner().hx(http.MethodPost, workDayDecideHref, f, nil); res.Code != http.StatusOK {
			t.Fatalf("the sole owner's approval: %d", res.Code)
		}
		var stamped bool
		if err := solo.owner.QueryRow(solo.ctx, `SELECT coalesce((detail->>'self_reviewed_own_entry')::boolean, false) FROM audit_log
		                                         WHERE tenant_id = $1 AND action = $2 AND target = $3`, solo.tenant, review.Action, id.String()).Scan(&stamped); err != nil {
			t.Fatal(err)
		}
		if !stamped {
			t.Error("the sole owner's own decision is not stamped self_reviewed_own_entry")
		}
	})
}

// TestWorkDayManualDB_TheRejectNoteIsKeptAndNeverLeaks (choice 5, the CLAUDE.md §7 proposal): the reject's note is the
// decision's (transaction_reviews.note), and it is in no log line and in no audit_log detail of the business.
func TestWorkDayManualDB_TheRejectNoteIsKeptAndNeverLeaks(t *testing.T) {
	w, _ := newWDMWorld(t, true)
	p := w.person(uuid.Nil)
	day := w.lastWeek.Monday().AddDays(2)
	id := w.punch(p, uuid.Nil, w.at(day, 9, 0), "in", "flag")
	// The handler's log and the domain Reviewer's log into ONE buffer (the third eye's N2).
	var buf bytes.Buffer
	logged := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var err error
	if w.rv, err = review.NewReviewer(w.data, w.trail, logged); err != nil {
		t.Fatal(err)
	}
	panel := w.as(w.ownerID, "owner", permission.Scope{Mode: permission.ModeAll}, logged)
	const note = "NOTE-M1730-DB a private reason"
	f := w.query(p, day)
	f.Set("id", id.String())
	f.Set("outcome", "rejected")
	f.Set("note", note)
	res := panel.hx(http.MethodPost, workDayDecideHref, f, nil)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), workDayRejected) {
		t.Fatalf("the reject: %d", res.Code)
	}
	var kept string
	if err := w.owner.QueryRow(w.ctx, `SELECT coalesce(note, '') FROM transaction_reviews WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, id).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != note {
		t.Errorf("the decision's note %q, want the posted one", kept)
	}
	var leaked int
	if err := w.owner.QueryRow(w.ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND detail::text LIKE '%NOTE-M1730%'`, w.tenant).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 || strings.Contains(buf.String(), "NOTE-M1730") {
		t.Errorf("the note leaked: %d audit row(s), in the log %v", leaked, strings.Contains(buf.String(), "NOTE-M1730"))
	}
	if !strings.Contains(buf.String(), "panel: decided a record") || !strings.Contains(buf.String(), "flagged record decided") {
		t.Error("the capture did not see both the handler's and the Reviewer's line")
	}
}

// TestWorkDayManualDB_AcceptTheNightShift (choice 8, the card's trap): an 18:00-02:00 slice and an 01:30 check-out with
// no check-in -- the check-out is in the work day, so the modal suggests 18:00 at the check-out's venue; Accept writes a
// check-in at the day's 18:00 there, ok for an approver and flag for a branch manager.
func TestWorkDayManualDB_AcceptTheNightShift(t *testing.T) {
	w, _ := newWDMWorld(t, false)
	branch := w.admin("manager", "locations")
	day := w.lastWeek.Monday().AddDays(2)
	for _, c := range []struct {
		who     string
		panel   *wdWorld
		verdict string
	}{
		{"an approver", w.asOwner(), "ok"},
		{"a branch manager", w.as(branch, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{w.a}}, slog.New(slog.DiscardHandler)), "flag"},
	} {
		t.Run(c.who, func(t *testing.T) {
			p := w.person(uuid.Nil)
			w.plan(p, day, "18:00", "02:00")
			w.punch(p, uuid.Nil, w.at(day.AddDays(1), 1, 30), "out", "ok")
			modal := c.panel.hx(http.MethodGet, workDayHref+"?"+w.query(p, day).Encode(), nil, nil).Body.String()
			for _, want := range []string{"data-work-day-accept", `name="time" value="18:00"`, `name="location" value="` + w.a.String() + `"`} {
				if !strings.Contains(modal, want) {
					t.Fatalf("the modal lacks %q", want)
				}
			}
			f := w.form(p, day, "in", "18:00", w.a)
			f.Set("from", "suggestion")
			res := c.panel.hx(http.MethodPost, workDayManualHref, f, nil)
			if res.Code != http.StatusOK || res.Header().Get("HX-Trigger") != workDayChanged {
				t.Fatalf("the Accept: %d", res.Code)
			}
			rows := w.manualRows(p)
			if len(rows) != 1 || rows[0].verdict != c.verdict || rows[0].dir != "in" || !rows[0].at.Equal(w.at(day, 18, 0)) || rows[0].venue != w.a {
				t.Errorf("the Accept wrote %+v, want one %s check-in at the day's 18:00 at A", rows, c.verdict)
			}
		})
	}
}

// TestWorkDayManualDB_AcceptNeverMovesTheSuggestion (B1, measured): with the 05:00 start, a 04:00-12:00 slice and an
// 11:00 check-out, the slice starts before the work day's window -- the dialog's rebuild of "04:00" is the NEXT
// calendar day's 04:00. So no suggestion line and no Accept is drawn (the window rule of SuggestCheckIns), and a
// crafted Accept posting that clock writes no record, no trail row and no event: the next calendar day's 04:00 is never
// written. CONTROL (the night shift test): a drawn Accept's rebuilt instant is the suggestion's.
func TestWorkDayManualDB_AcceptNeverMovesTheSuggestion(t *testing.T) {
	w, _ := newWDMWorld(t, false)
	day := w.lastWeek.Monday().AddDays(2)
	p := w.person(uuid.Nil)
	w.plan(p, day, "04:00", "12:00")
	w.punch(p, uuid.Nil, w.at(day, 11, 0), "out", "ok")
	owner := w.asOwner()
	modal := owner.hx(http.MethodGet, workDayHref+"?"+w.query(p, day).Encode(), nil, nil).Body.String()
	if !strings.Contains(modal, ">11:00<") || !strings.Contains(modal, "04:00") {
		t.Fatal("PREMISE: the modal lists the 11:00 check-out and the 04:00-12:00 plan")
	}
	// The 04:00 is before the work day's window, so it is no suggestion at all (M17-30's review): neither the line
	// nor the Accept is drawn.
	if strings.Contains(modal, "Suggested check-in") {
		t.Error("a suggestion was shown that cannot be accepted (its clock is the next calendar day's)")
	}
	if strings.Contains(modal, "data-work-day-accept") {
		t.Error("an Accept was drawn whose clock the rebuild moves to the next calendar day")
	}
	trail := func() int {
		t.Helper()
		var n int
		if err := w.owner.QueryRow(w.ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1`, w.tenant).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := trail()
	f := w.form(p, day, "in", "04:00", w.a)
	f.Set("from", "suggestion")
	res := owner.hx(http.MethodPost, workDayManualHref, f, nil)
	if res.Code != http.StatusConflict || res.Header().Get("HX-Trigger") != "" || !alertSays(res.Body.String(), workDayManualStale) {
		t.Errorf("the crafted Accept: %d, trigger %q", res.Code, res.Header().Get("HX-Trigger"))
	}
	var next int
	if err := w.owner.QueryRow(w.ctx, `SELECT count(*) FROM transactions WHERE tenant_id = $1 AND employee_id = $2 AND occurred_at = $3`,
		w.tenant, p, w.at(day.AddDays(1), 4, 0)).Scan(&next); err != nil {
		t.Fatal(err)
	}
	if n := len(w.manualRows(p)); n != 0 || next != 0 {
		t.Errorf("the crafted Accept wrote %d manual record(s), %d at the next day's 04:00", n, next)
	}
	if after := trail(); after != before {
		t.Errorf("the crafted Accept wrote %d audit_log row(s)", after-before)
	}
}

// move gives person the dated unit venue from the Monday from (a unit move, as the owner).
func (w *wdmWorld) move(person, venue uuid.UUID, from workweek.Date) {
	w.t.Helper()
	w.ownerTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by)
		                          VALUES ($1, $2, $3, $4::date, $5)`, w.tenant, person, venue, from.String(), w.ownerID)
		return err
	})
}

// TestWorkDayManualDB_TheScopeReadsTheWorkDaysWeek (security LOW-1): a person moved from A to B on a Monday; a record
// at Monday 03:00 typed into the previous Sunday's work day (05:00 start) belongs to Sunday's week, whose unit is A --
// the scope's person half reads that week, as the week lock does, not the calendar day's.
//   - A's branch manager files it through the Sunday modal: written (flag). On the calendar day the person is B's,
//     which answered 404.
//   - B's branch manager (the domain's own call: B's manager cannot open A's modal) is refused as a person out of
//     scope (ErrUnknownEmployee, the 404) even with Sunday's week locked on A -- not tenant.ErrWeekLocked (409), the
//     answer the calendar day's B let through to the lock.
func TestWorkDayManualDB_TheScopeReadsTheWorkDaysWeek(t *testing.T) {
	w, head := newWDMWorld(t, true)
	branchA := w.admin("manager", "locations")
	branchB := w.adminOf("manager", "locations", w.b)
	sunday := w.lockable.Monday().AddDays(6)
	monday := w.lastWeek.Monday()

	p := w.person(uuid.Nil)
	w.move(p, w.b, monday)
	panel := w.as(branchA, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{w.a}}, slog.New(slog.DiscardHandler))
	res := panel.hx(http.MethodPost, workDayManualHref, w.form(p, sunday, "out", "03:00", w.a), nil)
	if res.Code != http.StatusOK {
		t.Errorf("A's manager in Sunday's modal: %d, want the record written", res.Code)
	}
	if rows := w.manualRows(p); len(rows) != 1 || rows[0].verdict != "flag" || !rows[0].at.Equal(w.at(monday, 3, 0)) {
		t.Errorf("A's manager wrote %+v, want one flag at Monday 03:00", rows)
	}

	q := w.person(uuid.Nil)
	w.move(q, w.b, monday)
	dbenv.RetryLockWait(t, "PREMISE: head office locks Sunday's week on A", worklock.ErrUnitBusy, func() error {
		_, err := w.locks.Lock(w.ctx, wdmActor{w.tenant, head}, tenant.Unit{LocationID: w.a}, w.lockable)
		return err
	})
	at, err := w.rec.WorkDayInstant(w.ctx, w.tenant, q, sunday, "03:00")
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.rec.Record(w.ctx, manual.Entry{TenantID: w.tenant, EmployeeID: q, EnteredBy: branchB, Direction: manual.Out, At: at,
		LocationID: w.b, AtVenue: true, WorkDay: sunday})
	if !errors.Is(err, manual.ErrUnknownEmployee) {
		t.Errorf("B's manager on Sunday's work day: %v, want manual.ErrUnknownEmployee (the person is A's that week)", err)
	}
	if n := len(w.manualRows(q)); n != 0 {
		t.Errorf("%d record(s) written", n)
	}
}

// TestWorkDayManualDB_TheSaveRefreshesTheFooter (M17-30's review, N1, measured on the real grid): a person with an ok
// 17:00 check-out and no check-in; the owner's 09:00 check-in closes the pair, and the save's answer carries the grid's
// footer read again -- that day's total and the week's total are 8h 0m, where the footer before the save had none.
func TestWorkDayManualDB_TheSaveRefreshesTheFooter(t *testing.T) {
	w, _ := newWDMWorld(t, false)
	day := w.lastWeek.Monday().AddDays(2)
	p := w.person(uuid.Nil)
	w.punch(p, uuid.Nil, w.at(day, 17, 0), "out", "ok")
	cells := regexp.MustCompile(`<td class="shift-num">(?:<span class="wh-total">)?([^<]*)`)
	footOf := func(body string) []string {
		t.Helper()
		m := regexp.MustCompile(`(?s)<tfoot id="work-hours-foot" hx-swap-oob="true">(.*?)</tfoot>`).FindStringSubmatch(body)
		if m == nil {
			return nil
		}
		var got []string
		for _, c := range cells.FindAllStringSubmatch(m[1], -1) {
			got = append(got, c[1])
		}
		return got
	}
	owner := w.asOwner()
	before := footOf(owner.hx(http.MethodGet, workDayHref+"?"+w.query(p, day).Encode()+"&refresh=1", nil, nil).Body.String())
	if len(before) != 8 || before[2] != "0h 0m" {
		t.Fatalf("PREMISE: the footer before the save is %q", before)
	}
	res := owner.hx(http.MethodPost, workDayManualHref, w.form(p, day, "in", "09:00", w.a), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("the save: %d", res.Code)
	}
	after := footOf(res.Body.String())
	if len(after) != 8 || after[2] != "8h 0m" || after[7] != "8h 0m" {
		t.Errorf("the save's footer is %q, want Wednesday and the week at 8h 0m", after)
	}
}
