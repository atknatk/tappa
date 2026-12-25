package worklock_test

// badge_db_test.go -- M17-47q's "Week locked" badge (worklock.LockedRecords) on real Postgres, through the wlWorld of
// worklock_db_test.go: the badge is the record's OWN read-time business-day week (never the day before's, never the local
// day's, never the stored business_day_start); one statement when nothing on the page is locked and three, whatever the
// page's size, when something is; the view is inside the statement. And tenant.RecordDays answers what RecordDay answers,
// punch by punch.
//
// The fixture moments sit two weeks back and last week, in the business's zone (Europe/Malta, the 05:00 default cutoff):
// none of them is in the future whatever weekday the suite runs on. Every record is written before any lock.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// countingDB counts the statements sent through it (Kabul 3's counter).
type countingDB struct {
	inner store.DBTX
	n     int
}

func (c *countingDB) Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	c.n++
	return c.inner.Exec(ctx, sql, args...)
}

func (c *countingDB) Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	c.n++
	return c.inner.Query(ctx, sql, args...)
}

func (c *countingDB) QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row {
	c.n++
	return c.inner.QueryRow(ctx, sql, args...)
}

// badgeWeeks are the two weeks the badge tests use: two weeks back (older) and last week (newer, older.Next()).
func (w *wlWorld) badgeWeeks() (older, newer workweek.Week) {
	newer = w.week.Prev()
	return newer.Prev(), newer
}

// localAt is day at hh:mm in the business's zone.
func (w *wlWorld) localAt(day workweek.Date, hh, mm int) time.Time {
	return workweek.StartOfDay(day, w.zone).Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute).UTC()
}

// tapStored writes a qr tap of the world's person at `at` whose STORED business_day_start is `stored` -- what the tap
// path wrote at the time, which the badge must not read.
func (w *wlWorld) tapStored(at, stored time.Time) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.ownerTx(func(tx pgx.Tx) error {
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, business_day_start)
		                           VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in', $5) RETURNING id`, w.tenant, w.person, w.venue, at, stored).Scan(&id)
	}); err != nil {
		w.t.Fatalf("a tap: %v", err)
	}
	return id
}

// badge reads LockedRecords in the business's context with view, and the statements it sent.
func (w *wlWorld) badge(view permission.View, ids ...uuid.UUID) (map[uuid.UUID]bool, int) {
	w.t.Helper()
	var out map[uuid.UUID]bool
	var sent int
	if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		c := &countingDB{inner: tx}
		got, err := worklock.LockedRecords(ctx, c, w.tenant, view, ids)
		out, sent = got, c.n
		return err
	}); err != nil {
		w.t.Fatalf("LockedRecords: %v", err)
	}
	return out, sent
}

// TestLockedRecordsDB_TheBadgeIsTheRecordsOwnBusinessDayWeek (M17-47q Kabul 2): two weeks back is locked. The badge is
// on the record whose own business day is in it (a Wednesday noon) and on the Monday-03:00 record of last week, whose
// read-time business day is the Sunday before (05:00 cutoff) although its STORED business_day_start says Monday; it is
// not on last Monday's 10:00 record, whose own week is open although the day before's (the belt's second candidate) is
// locked. CONTROL: before the lock no record carries it. Then a second business locks LAST week only: the Monday-03:00
// record -- its local day's week locked, its business day's week open -- carries no badge, and the Monday-10:00 one does.
func TestLockedRecordsDB_TheBadgeIsTheRecordsOwnBusinessDayWeek(t *testing.T) {
	w := newWLWorld(t)
	older, newer := w.badgeWeeks()
	wednesday := w.tapStored(w.localAt(older.Monday().AddDays(2), 12, 0), w.localAt(older.Monday().AddDays(2), 5, 0))
	early := w.tapStored(w.localAt(newer.Monday(), 3, 0), w.localAt(newer.Monday(), 0, 0))
	morning := w.tapStored(w.localAt(newer.Monday(), 10, 0), w.localAt(newer.Monday(), 5, 0))

	if got, _ := w.badge(permission.ViewAll(), wednesday, early, morning); len(got) != 0 {
		t.Fatalf("CONTROL: no week is locked, yet the badge is on %v", got)
	}
	w.lockAs(w.unit, older)
	got, _ := w.badge(permission.ViewAll(), wednesday, early, morning)
	if !got[wednesday] {
		t.Error("the record whose own business day is in the locked week carries no badge")
	}
	if !got[early] {
		t.Error("the Monday-03:00 record's read-time business day is the locked Sunday, yet it carries no badge (the stored business_day_start was read?)")
	}
	if got[morning] {
		t.Error("the Monday-10:00 record's own week is open, yet it carries the badge (the day before's week was read)")
	}

	v := newWLWorld(t)
	_, vNewer := v.badgeWeeks()
	vEarly := v.tapStored(v.localAt(vNewer.Monday(), 3, 0), v.localAt(vNewer.Monday(), 0, 0))
	vMorning := v.tapStored(v.localAt(vNewer.Monday(), 10, 0), v.localAt(vNewer.Monday(), 5, 0))
	v.lockAs(v.unit, vNewer)
	got, _ = v.badge(permission.ViewAll(), vEarly, vMorning)
	if got[vEarly] {
		t.Error("the Monday-03:00 record carries the badge although its business day's week is open (the local day was read)")
	}
	if !got[vMorning] {
		t.Error("CONTROL: the Monday-10:00 record's own week is locked, yet it carries no badge")
	}
}

// TestLockedRecordsDB_OneStatementOrThreeWhateverThePage (M17-47q Kabul 3, the counter): a page of one record and a page
// of four, nothing locked -- one statement each; the same pages with the week locked -- three each (the set, the zone,
// the people's cutoffs). No page sends a statement per record. CONTROL: no id sends nothing.
func TestLockedRecordsDB_OneStatementOrThreeWhateverThePage(t *testing.T) {
	w := newWLWorld(t)
	older, _ := w.badgeWeeks()
	var ids []uuid.UUID
	for i := range 4 {
		at := w.localAt(older.Monday().AddDays(1+i), 12, 0)
		ids = append(ids, w.tapStored(at, w.localAt(older.Monday().AddDays(1+i), 5, 0)))
	}
	for _, page := range [][]uuid.UUID{ids[:1], ids} {
		if _, n := w.badge(permission.ViewAll(), page...); n != 1 {
			t.Errorf("a page of %d with no locked week sent %d statements, want 1", len(page), n)
		}
	}
	w.lockAs(w.unit, older)
	for _, page := range [][]uuid.UUID{ids[:1], ids} {
		got, n := w.badge(permission.ViewAll(), page...)
		if n != 3 {
			t.Errorf("a page of %d in a locked week sent %d statements, want 3", len(page), n)
		}
		if len(got) != len(page) {
			t.Errorf("PREMISE: a page of %d in a locked week has %d badges", len(page), len(got))
		}
	}
	if _, n := w.badge(permission.ViewAll()); n != 0 {
		t.Errorf("CONTROL: an empty page sent %d statements", n)
	}
}

// TestLockedRecordsDB_TheViewIsInsideTheStatement (M17-47q Kabul 3, M17-04): a branch view of another venue gets no
// badge for this venue's record in a locked week; CONTROL: head office's view and a view of this venue get it. And the
// punch rule's second half: a person homed at the other venue taps at this one in a week their home unit has locked --
// a view of this venue alone gets no badge for it (the person's home venue is outside it); CONTROL: head office's does.
func TestLockedRecordsDB_TheViewIsInsideTheStatement(t *testing.T) {
	w := newWLWorld(t)
	older, _ := w.badgeWeeks()
	other, visitor := w.venueWithPerson()
	rec := w.tapStored(w.localAt(older.Monday().AddDays(2), 12, 0), w.localAt(older.Monday().AddDays(2), 5, 0))
	var visit uuid.UUID
	if err := w.ownerTx(func(tx pgx.Tx) error {
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                           VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in') RETURNING id`,
			w.tenant, visitor, w.venue, w.localAt(older.Monday().AddDays(3), 12, 0)).Scan(&visit)
	}); err != nil {
		t.Fatalf("the visitor's tap: %v", err)
	}
	w.lockAs(w.unit, older)
	w.lockAs(tenant.Unit{LocationID: other}, older)
	if got, _ := w.badge(permission.ViewOf(w.venue), visit); got[visit] {
		t.Error("a view of this venue was answered for a person homed outside it (the EXISTS half of the punch rule)")
	}
	if got, _ := w.badge(permission.ViewAll(), visit); !got[visit] {
		t.Error("CONTROL: head office's view gets no badge for the visitor's record in their home unit's locked week")
	}
	if got, _ := w.badge(permission.ViewOf(other), rec); len(got) != 0 {
		t.Errorf("a view of another venue was answered for this venue's record: %v", got)
	}
	if got, _ := w.badge(permission.ViewAll(), rec); !got[rec] {
		t.Error("CONTROL: head office's view gets no badge for the locked record")
	}
	if got, _ := w.badge(permission.ViewOf(w.venue), rec); !got[rec] {
		t.Error("CONTROL: the venue's own view gets no badge for the locked record")
	}
}

// TestRecordDaysDB_IsRecordDayForEveryPunch: tenant.RecordDays (one zone read, one ReadPeople statement over one window)
// answers, punch by punch, what tenant.RecordDay answers -- on both sides of the 05:00 cutoff, across weeks and months,
// for two people. CONTROL: a punch with no person answers the zero Date.
func TestRecordDaysDB_IsRecordDayForEveryPunch(t *testing.T) {
	w := newWLWorld(t)
	older, newer := w.badgeWeeks()
	_, other := w.venueWithPerson()
	punches := []tenant.Punch{
		{EmployeeID: w.person, At: w.localAt(newer.Monday(), 4, 59)},
		{EmployeeID: w.person, At: w.localAt(newer.Monday(), 5, 0)},
		{EmployeeID: other, At: w.localAt(older.Monday().AddDays(2), 12, 0)},
		{EmployeeID: other, At: w.localAt(newer.Monday().AddDays(6), 23, 30)},
		{EmployeeID: w.person, At: w.localAt(older.Monday(), 0, 30)},
		// Months before the rest: one window over the whole set still answers this punch as its own window does.
		{EmployeeID: w.person, At: w.localAt(older.Monday().AddDays(-120), 4, 0)},
	}
	if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		got, err := tenant.RecordDays(ctx, q, w.tenant, append(punches, tenant.Punch{At: w.at})...)
		if err != nil {
			return err
		}
		for i, p := range punches {
			want, err := tenant.RecordDay(ctx, q, w.tenant, p.EmployeeID, p.At)
			if err != nil {
				return err
			}
			if got[i] != want {
				t.Errorf("punch %d at %s: RecordDays %s, RecordDay %s", i, p.At, got[i], want)
			}
		}
		if got[len(punches)].Valid() {
			t.Errorf("CONTROL: a punch with no person answered %s", got[len(punches)])
		}
		if want, _ := tenant.RecordDay(ctx, q, w.tenant, w.person, punches[0].At); want != newer.Monday().AddDays(-1) {
			t.Errorf("PREMISE: Monday 04:59's business day is the Sunday before (05:00 cutoff), got %s", want)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
