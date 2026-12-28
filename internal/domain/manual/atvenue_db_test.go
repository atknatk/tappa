package manual

// atvenue_db_test.go -- M17-30's located record on real Postgres: the day modal's dialog files a manual record at the
// venue the manager chose (choice 3; InsertManualTransactionAtVenue), reads its instant back into the work day under
// the person's lock (choice 5), and writes the verdict Preview foretold (choice 4, acceptance 2).

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// atVenueClock hands each record its own minute, so no record meets an earlier one of the same author (ErrAlreadyRecorded).
type atVenueClock struct{ next time.Time }

func (c *atVenueClock) at() time.Time {
	c.next = c.next.Add(-time.Minute)
	return c.next
}

func newAtVenueClock() *atVenueClock {
	return &atVenueClock{next: time.Now().Add(-5 * time.Hour).Truncate(time.Minute)}
}

// TestManualAtVenueDB_TheChosenVenueIsTheRecords: head office files a person of the home venue at ANOTHER venue --
// the row's location is the chosen one and its department the person's own (the tap path's pair at another branch).
// A branch manager's venue outside their scope, a venue that does not exist, another business's and an archived one
// all answer ErrVenue, with the same text, and write no record and no audit row; the branch manager's own venue is
// written 'flag'. A located entry that also names a partner venue or an anchor is refused before any transaction.
func TestManualAtVenueDB_TheChosenVenueIsTheRecords(t *testing.T) {
	w := newManualWorld(t)
	clock := newAtVenueClock()
	var home, elsewhere, archived uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `SELECT location_id FROM employees WHERE id = $1`, w.employee).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-30 elsewhere') RETURNING id`, w.km).Scan(&elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name, active) VALUES ($1, 'm17-30 archived', false) RETURNING id`, w.km).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	person := w.person(uuid.Nil)
	located := func(by, venue uuid.UUID) Entry {
		return Entry{TenantID: w.km, EmployeeID: person, EnteredBy: by, Direction: In, At: clock.at(), LocationID: venue, AtVenue: true}
	}

	rec, err := w.rec.Record(w.ctx, located(w.kmAdmin, elsewhere))
	if err != nil || rec.Verdict != "ok" {
		t.Fatalf("head office at another venue: %+v %v, want an 'ok' record", rec, err)
	}
	var filedAt uuid.UUID
	var sameDepartment bool
	if err := w.owner.QueryRow(w.ctx, `SELECT t.location_id, t.department_id IS NOT DISTINCT FROM e.department_id
	        FROM transactions t JOIN employees e ON e.id = t.employee_id WHERE t.id = $1`, rec.ID).Scan(&filedAt, &sameDepartment); err != nil {
		t.Fatal(err)
	}
	if filedAt != elsewhere || !sameDepartment {
		t.Errorf("the record is filed at %v (want the chosen %v) with the person's department %v", filedAt, elsewhere, sameDepartment)
	}

	branch := w.admin("manager", "locations", "active") // scoped to the person's home venue
	records := func() int64 { return w.manualRowsOf(person) }
	trail := func(by uuid.UUID) int64 {
		return w.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND actor_id = $2`, w.km, by)
	}
	var unknownText string
	for _, tc := range []struct {
		name      string
		by, venue uuid.UUID
	}{
		{"a venue that does not exist", w.kmAdmin, uuid.New()},
		{"a branch manager's venue outside their scope", branch, elsewhere},
		{"another business's venue", w.kmAdmin, w.kfVenue},
		{"an archived venue", w.kmAdmin, archived},
		{"a branch manager's archived venue", branch, archived},
	} {
		n, a := records(), trail(tc.by)
		_, err := w.rec.Record(w.ctx, located(tc.by, tc.venue))
		if !errors.Is(err, ErrVenue) {
			t.Errorf("%s: %v, want ErrVenue", tc.name, err)
			continue
		}
		if unknownText == "" {
			unknownText = err.Error()
		} else if err.Error() != unknownText {
			t.Errorf("%s: %q, not the unknown venue's %q", tc.name, err.Error(), unknownText)
		}
		if records() != n || trail(tc.by) != a {
			t.Errorf("%s wrote %d records and %d audit rows", tc.name, records()-n, trail(tc.by)-a)
		}
	}

	rec, err = w.rec.Record(w.ctx, located(branch, home))
	if err != nil || rec.Verdict != "flag" {
		t.Errorf("CONTROL: the branch manager at their own venue: %+v %v, want a 'flag' record", rec, err)
	}

	n := records()
	mixed := located(w.kmAdmin, elsewhere)
	mixed.AnchorID = uuid.New()
	if _, err := w.rec.Record(w.ctx, mixed); err == nil || errors.Is(err, ErrVenue) {
		t.Errorf("a located entry naming an anchor: %v, want the mix refused", err)
	}
	noVenue := located(w.kmAdmin, uuid.Nil)
	if _, err := w.rec.Record(w.ctx, noVenue); !errors.Is(err, ErrVenue) {
		t.Errorf("a located entry with no venue: %v, want ErrVenue", err)
	}
	if records() != n {
		t.Errorf("the refused entries wrote %d records", records()-n)
	}
}

// TestManualAtVenueDB_TheInstantIsReadBackIntoTheWorkDay (choice 5): WorkDayInstant builds the instant with the
// person's day start as M17-28's resolver reads it, and Record with that WorkDay writes it; the same instant claimed
// for the NEXT work day is ErrNotInWorkDay under the lock, nothing written. No day start is assumed here: the
// construction and the readback read the same resolver, so a record agrees with itself and disagrees with any
// other day.
func TestManualAtVenueDB_TheInstantIsReadBackIntoTheWorkDay(t *testing.T) {
	w := newManualWorld(t)
	var home uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `SELECT location_id FROM employees WHERE id = $1`, w.employee).Scan(&home); err != nil {
		t.Fatal(err)
	}
	person := w.person(uuid.Nil)
	var zoneName string
	if err := w.owner.QueryRow(w.ctx, `SELECT timezone FROM tenants WHERE id = $1`, w.km).Scan(&zoneName); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(zoneName)
	if err != nil {
		t.Fatal(err)
	}
	// Last week's Wednesday: 02:30 of its work day is Thursday's wall clock, and no daylight-saving change falls on a
	// Thursday (EU: Sundays). "Three days ago" put 02:30 on the spring-forward Sunday each year, a wall clock that does
	// not exist (ErrNoSuchWallClock).
	day := workweek.WeekOf(workweek.DateIn(time.Now(), zone)).Monday().AddDays(-5)
	for _, clock := range []string{"10:00", "02:30"} {
		at, err := w.rec.WorkDayInstant(w.ctx, w.km, person, day, clock)
		if err != nil {
			t.Fatalf("%s on %v: %v", clock, day, err)
		}
		if got := at.In(zone).Format("15:04"); got != clock {
			t.Errorf("%s on %v is %s local", clock, day, got)
		}
		e := Entry{TenantID: w.km, EmployeeID: person, EnteredBy: w.kmAdmin, Direction: In, At: at, LocationID: home, AtVenue: true}
		wrong := e
		wrong.WorkDay = day.AddDays(1)
		n := w.manualRowsOf(person)
		if _, err := w.rec.Record(w.ctx, wrong); !errors.Is(err, ErrNotInWorkDay) {
			t.Errorf("%s claimed for %v: %v, want ErrNotInWorkDay", clock, wrong.WorkDay, err)
		}
		if w.manualRowsOf(person) != n {
			t.Errorf("the refused instant wrote a record")
		}
		e.WorkDay = day
		if rec, err := w.rec.Record(w.ctx, e); err != nil || !rec.At.Equal(at) {
			t.Errorf("CONTROL: %s in its own work day: %+v %v", clock, rec, err)
		}
	}
}

// TestManualAtVenueDB_PreviewForetellsTheWrittenVerdict is acceptance 2: for all six writers the dialog serves --
// role × mode × link: the owner, a head-office manager and a branch manager, each writing a plain person and their
// own linked person -- with "send it for review" off and on, Preview's verdict is the verdict Record writes at a
// located entry, and both are the table's: the owner and head office write 'ok' by default; the box, a branch manager
// and a linked manager's own record write 'flag'; a linked OWNER's own record is 'ok', stamped self-decided (ADR 0037
// §4 -- VerdictFor: the owner passes). When either refuses, both refuse with the same error. The run sees 'ok' and
// 'flag' both.
func TestManualAtVenueDB_PreviewForetellsTheWrittenVerdict(t *testing.T) {
	w := newManualWorld(t)
	clock := newAtVenueClock()
	var home uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `SELECT location_id FROM employees WHERE id = $1`, w.employee).Scan(&home); err != nil {
		t.Fatal(err)
	}
	linkedOwner := w.admin("owner", "all", "active")
	headOffice := w.admin("manager", "all", "active")
	linkedHead := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	linkedBranch := w.admin("manager", "locations", "active")
	plain := w.person(uuid.Nil)
	const ok, flag = "ok", "flag"
	seen := map[string]bool{}
	for _, tc := range []struct {
		name       string
		by, person uuid.UUID
		want, held string // the verdict without and with "send it for review"
		self       bool   // the 'ok' is an owner's own, stamped
	}{
		{"the owner", w.kmAdmin, plain, ok, flag, false},
		{"the owner's own linked person", linkedOwner, w.person(linkedOwner), ok, flag, true},
		{"a head-office manager", headOffice, plain, ok, flag, false},
		{"a head-office manager's own linked person", linkedHead, w.person(linkedHead), flag, flag, false},
		{"a branch manager", branch, plain, flag, flag, false},
		{"a branch manager's own linked person", linkedBranch, w.person(linkedBranch), flag, flag, false},
	} {
		for _, hold := range []bool{false, true} {
			want := tc.want
			if hold {
				want = tc.held
			}
			e := Entry{TenantID: w.km, EmployeeID: tc.person, EnteredBy: tc.by, Direction: In, At: clock.at(),
				LocationID: home, AtVenue: true, HoldForReview: hold}
			v, pErr := w.rec.Preview(w.ctx, e)
			rec, rErr := w.rec.Record(w.ctx, e)
			if pErr != nil || rErr != nil {
				if pErr == nil || rErr == nil || pErr.Error() != rErr.Error() {
					t.Errorf("%s (hold %v): Preview answered %v, Record %v -- a refusal must be both's, the same", tc.name, hold, pErr, rErr)
				} else {
					t.Errorf("%s (hold %v): both refused (%v), want %q", tc.name, hold, pErr, want)
				}
				continue
			}
			if v.Value != want || rec.Verdict != want {
				t.Errorf("%s (hold %v): Preview %q, Record %q, want %q", tc.name, hold, v.Value, rec.Verdict, want)
			}
			if wantSelf := tc.self && want == ok; v.SelfDecided != wantSelf || rec.SelfDecided != wantSelf {
				t.Errorf("%s (hold %v): self-decided Preview %v, Record %v, want %v", tc.name, hold, v.SelfDecided, rec.SelfDecided, wantSelf)
			}
			seen[rec.Verdict] = true
		}
	}
	if !seen[ok] || !seen[flag] {
		t.Errorf("the run saw %v: want both 'ok' and 'flag'", seen)
	}
}
