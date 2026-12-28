package checkin

// weeklock_db_test.go -- M17-47 Kabul 10 (ADR 0054 D6, K1): the tap engine's step after the verdict on the real checkin
// path, real Postgres. The read is the employer's (its connection, its switch, the person's home unit); a lock on the
// site tenant's venue is not read. The read sits in a savepoint: a REAL SQL error inside it (SELECT 1/0, not a Go
// error -- only a statement's error aborts a transaction) leaves the engine's verdict and the record written, and the
// log names the class only. CONTROL: the savepoint's mutant on the real path -- the opener seam (weekSavepoint) hands
// back the decision's own transaction, the same failing read aborts it, Record fails and the row count is unchanged.
//
// Kabul 11, the race (TestCheckinDB_ALockCommittedAfterTheWeekReadIsTheLateCounters): the reader seam lets the tap read
// its week first, then another connection commits the connected system's venue lock (worklock.SetLocationTx, the /v1
// path, with its snapshot); the tap is recorded ok and the lock's late counter holds it. CONTROL: the lock committed
// before the tap -- flag. The late counter counts every raw row the snapshot did not see, whatever its verdict, so in
// both arms the premise is Late 0 right after the lock and the tap makes it 1; what the race changes is the verdict.

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// homeAt gives the person a home unit at venue (the venue's own unit) from long before this week -- an owner row,
// source 'backfill' (no panel writer to name).
func (w *holdingWorld) homeAt(tenant, employee, venue uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source)
	        VALUES ($1, $2, $3, '2000-01-03', 'backfill')`, tenant, employee, venue)
}

// lockThisWeek writes a panel lock event on the venue's own unit for the tenant's current week (the owner's row: the
// belt is tappa_app's).
func (w *holdingWorld) lockThisWeek(tenant, venue uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO work_week_locks (tenant_id, location_id, week_start, action, actor_id)
	        SELECT t.id, $2, date_trunc('week', now() AT TIME ZONE t.timezone)::date, 'lock', $3 FROM tenants AS t WHERE t.id = $1`,
		tenant, venue, w.admin(tenant))
}

// connect marks the tenants connected to their RMS, and clears the mark at the end.
func (w *holdingWorld) connect(tenants ...uuid.UUID) {
	w.t.Helper()
	w.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = ANY($1)`, tenants)
	w.t.Cleanup(func() {
		if _, err := w.owner.Exec(context.Background(), `UPDATE tenants SET rms_connected_at = NULL WHERE id = ANY($1)`, tenants); err != nil {
			w.t.Errorf("cleanup the RMS marks: %v", err)
		}
	})
}

// noteOf is the written record's note.
func (w *holdingWorld) noteOf(id uuid.UUID) string {
	w.t.Helper()
	var note *string
	if err := w.owner.QueryRow(w.ctx, `SELECT note FROM transactions WHERE id = $1`, id).Scan(&note); err != nil {
		w.t.Fatal(err)
	}
	return str(note)
}

func TestCheckinDB_TheWeekLockStepReadsTheEmployersWeek(t *testing.T) {
	w := newHoldingWorld(t)
	w.svc.parity = func(uuid.UUID) bool { return true }
	w.connect(w.kf, w.km)
	ctr := uint32(w.lastCtr(w.kfTag))
	tapKF := func(employee uuid.UUID, session uuid.UUID) Result {
		t.Helper()
		ctr++
		req := w.nfc(session, employee, w.kfTag, w.kf, ctr, w.kfOnNet)
		req.GPS = &w.kfPoint
		res, err := w.svc.Record(w.ctx, req)
		if err != nil || res.Outcome != OutcomeRecorded {
			t.Fatalf("Record: %v (outcome %s)", err, res.Outcome)
		}
		return res
	}
	homed, unhomed, homed2 := w.employee(w.kf, "active"), w.employee(w.kf, "active"), w.employee(w.kf, "active")
	w.homeAt(w.kf, homed, w.kfVenue)
	w.homeAt(w.kf, homed2, w.kfVenue)

	// CONTROL: the open week is ok.
	if res := tapKF(homed, w.kf); res.Decision.Verdict != tap.VerdictOK {
		t.Fatalf("CONTROL: an open week: %s via %s, want ok", res.Decision.Verdict, res.Decision.MatchedSid)
	}
	w.lockThisWeek(w.kf, w.kfVenue)
	res := tapKF(homed2, w.kf)
	if res.Decision.Verdict != tap.VerdictFlag || res.Decision.MatchedSid != "base:ip-or-gps-ok" {
		t.Fatalf("a locked home week: %s via %s, want flag via the allow rule", res.Decision.Verdict, res.Decision.MatchedSid)
	}
	if r := w.record(res.TransactionID); r.verdict != "flag" || str(r.sid) != "base:ip-or-gps-ok" || !strings.Contains(w.noteOf(res.TransactionID), tap.WeekLockedNote) {
		t.Errorf("the written record: %s via %s note %q, want flag via the allow rule with the lock's sentence", r.verdict, str(r.sid), w.noteOf(res.TransactionID))
	}
	// A week with no home unit is not locked.
	if res := tapKF(unhomed, w.kf); res.Decision.Verdict != tap.VerdictOK {
		t.Errorf("no home unit: %s, want ok", res.Decision.Verdict)
	}
	// The switch off reads nothing: the same locked week is ok.
	w.svc.parity = func(uuid.UUID) bool { return false }
	other := w.employee(w.kf, "active")
	w.homeAt(w.kf, other, w.kfVenue)
	if res := tapKF(other, w.kf); res.Decision.Verdict != tap.VerdictOK {
		t.Errorf("the switch off: %s, want ok", res.Decision.Verdict)
	}
	w.svc.parity = func(uuid.UUID) bool { return true }

	// THE HOLDING TAP: KM's person on KF's plaque. KF's venue is locked (above) and is the site's, not read: ok. Once KM
	// locks the person's own home unit the record -- KM's -- is flag.
	kmA, kmB := w.employee(w.km, "active"), w.employee(w.km, "active")
	w.homeAt(w.km, kmA, w.kmVenue)
	w.homeAt(w.km, kmB, w.kmVenue)
	if res := tapKF(kmA, w.km); res.Decision.Verdict != tap.VerdictOK {
		t.Fatalf("CONTROL: a holding tap with the site's venue locked and the employer's week open: %s, want ok", res.Decision.Verdict)
	}
	w.lockThisWeek(w.km, w.kmVenue)
	if res := tapKF(kmB, w.km); res.Decision.Verdict != tap.VerdictFlag || w.record(res.TransactionID).tenant != w.km {
		t.Errorf("a holding tap in the employer's locked week: %s, want flag at the employer", res.Decision.Verdict)
	}
}

func TestCheckinDB_AFailedWeekReadKeepsTheVerdictAndTheRecord(t *testing.T) {
	w := newHoldingWorld(t)
	var logged bytes.Buffer
	w.svc.log = slog.New(slog.NewTextHandler(&logged, nil))
	w.svc.parity = func(uuid.UUID) bool { return true }
	// A real SQL error inside the savepoint: division by zero (22012).
	w.svc.weekRead = func(ctx context.Context, q pgx.Tx, _ store.ReadPersonWeekLockedForTapParams) ([]store.ReadPersonWeekLockedForTapRow, error) {
		_, err := q.Exec(ctx, `SELECT 1/0`)
		return nil, err
	}
	w.connect(w.kf)
	person := w.employee(w.kf, "active")
	w.homeAt(w.kf, person, w.kfVenue)
	w.lockThisWeek(w.kf, w.kfVenue)
	before := w.rows(w.kf)
	req := w.nfc(w.kf, person, w.kfTag, w.kf, uint32(w.lastCtr(w.kfTag))+1, w.kfOnNet)
	req.GPS = &w.kfPoint
	res, err := w.svc.Record(w.ctx, req)
	if err != nil || res.Outcome != OutcomeRecorded {
		t.Fatalf("Record over a failed read: %v (outcome %s), want the record written", err, res.Outcome)
	}
	if res.Decision.Verdict != tap.VerdictOK || w.rows(w.kf) != before+1 {
		t.Errorf("over a failed read: %s, %d row(s) written; want the engine's ok and one record", res.Decision.Verdict, w.rows(w.kf)-before)
	}
	if line := logged.String(); !strings.Contains(line, "sqlstate=22012") || strings.Contains(line, "division by zero") {
		t.Errorf("the log %q: want the class (sqlstate=22012), never the message", line)
	}

	// CONTROL, on the real path: the same failing read with the savepoint taken away -- the opener hands back the
	// decision's own transaction, whose Commit and Rollback do nothing here -- aborts the decision's transaction: Record
	// fails and no record is written. Another person, so the debounce (row 5) cannot be what answers.
	w.svc.weekSavepoint = func(_ context.Context, tx pgx.Tx) (pgx.Tx, error) { return noSavepoint{tx}, nil }
	other := w.employee(w.kf, "active")
	w.homeAt(w.kf, other, w.kfVenue)
	before = w.rows(w.kf)
	req = w.nfc(w.kf, other, w.kfTag, w.kf, uint32(w.lastCtr(w.kfTag))+1, w.kfOnNet)
	req.GPS = &w.kfPoint
	if res, err := w.svc.Record(w.ctx, req); err == nil {
		t.Fatalf("CONTROL: Record over a failed read with no savepoint: outcome %s with no error, want the aborted transaction's", res.Outcome)
	}
	if n := w.rows(w.kf); n != before {
		t.Errorf("CONTROL: %d row(s) written over a failed read with no savepoint, want none", n-before)
	}
}

// noSavepoint is the decision's transaction handed out as the week read's "savepoint": its Commit and Rollback do
// nothing, so a failed statement inside it aborts the decision's transaction -- the savepoint's mutant on the real path.
type noSavepoint struct{ pgx.Tx }

func (noSavepoint) Commit(context.Context) error   { return nil }
func (noSavepoint) Rollback(context.Context) error { return nil }

// lateFreezer is worklock's countFreezer (the M17-32 seam's stand-in): every person of the membership with the raw rows
// the lock read and no minutes -- the late counter's input.
type lateFreezer struct{}

func (lateFreezer) Freeze(_ context.Context, _ *store.Queries, _ uuid.UUID, _ tenant.Unit, _ workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	var s worklock.Snapshot
	for _, p := range people {
		s.People = append(s.People, worklock.SnapshotPerson{EmployeeID: p.EmployeeID, RowsSeen: int32(p.RowsSeen()), Home: p.Home})
	}
	return s, nil
}

// lockRaceRef is the ref the race gives KF's venue (PUT /v1/locations' key).
const lockRaceRef = "M1747-RACE"

// venueLocker is the connected system's lock of KF's venue on its own connection: worklock.SetLocationTx the way /v1's
// runner calls it (a tappa_app transaction in the business's context, marked as the API's -- a _test.go may set the
// marker, redline R5d). It locks the business's current week AND the week before in one transaction: the late counter
// files a row by its business day, which for the world's far cutoff is often the calendar day before -- on a Monday,
// last week -- so the two weeks together hold the tap whatever its business day is.
type venueLocker struct {
	w     *holdingWorld
	svc   *worklock.Service
	weeks []workweek.Week
	cred  uuid.UUID
}

func (w *holdingWorld) venueLocker() *venueLocker {
	w.t.Helper()
	trail, err := audit.New(w.data)
	if err != nil {
		w.t.Fatal(err)
	}
	svc, err := worklock.New(w.data, trail, func(id uuid.UUID) bool { return id == w.kf }, lateFreezer{}, quietLogger())
	if err != nil {
		w.t.Fatal(err)
	}
	w.exec(`UPDATE locations SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, w.kf, w.kfVenue, lockRaceRef)
	// The week before must be in the venue lock's range (from the business's first week).
	w.exec(`UPDATE tenants SET created_at = now() - interval '14 days' WHERE id = $1`, w.kf)
	var zone string
	if err := w.owner.QueryRow(w.ctx, `SELECT timezone FROM tenants WHERE id = $1`, w.kf).Scan(&zone); err != nil {
		w.t.Fatal(err)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		w.t.Fatal(err)
	}
	this := workweek.WeekAt(time.Now(), loc)
	return &venueLocker{w: w, svc: svc, weeks: []workweek.Week{this.Prev(), this}, cred: uuid.New()}
}

func (l *venueLocker) lock() error {
	return l.w.data.WithTenant(l.w.ctx, l.w.kf, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
			return err
		}
		for _, wk := range l.weeks {
			if _, err := l.svc.SetLocationTx(ctx, tx, worklock.LocationCommand{TenantID: l.w.kf, CredentialID: l.cred, Via: "api",
				ClientID: "app_" + l.cred.String(), LocationRef: lockRaceRef, Week: wk, Locked: true, Now: time.Now()}); err != nil {
				return err
			}
		}
		return nil
	})
}

// state is whether both weeks of the venue's own unit are locked, and their late counters summed.
func (l *venueLocker) state() (locked bool, late int) {
	l.w.t.Helper()
	locked = true
	for _, wk := range l.weeks {
		st, err := l.svc.StateOf(l.w.ctx, l.w.kf, tenant.Unit{LocationID: l.w.kfVenue}, wk)
		if err != nil {
			l.w.t.Fatal(err)
		}
		locked = locked && st.Locked
		late += st.Late
	}
	return locked, late
}

// TestCheckinDB_ALockCommittedAfterTheWeekReadIsTheLateCounters (M17-47 Kabul 11): the reader seam lets the tap read its
// week first; then another connection commits the connected system's venue lock (with its snapshot, which cannot see
// the tap's uncommitted row). The tap is recorded ok and the lock's late counter holds it: Late 0 right after the lock,
// 1 once the tap commits. CONTROL: the lock committed before the tap -- the same tap is flag, with the lock's sentence.
// The late counter counts every raw row the snapshot did not see, whatever its verdict, so the CONTROL's tap is late
// too (Late 1): what the race changes is the verdict, never whether the row is seen.
func TestCheckinDB_ALockCommittedAfterTheWeekReadIsTheLateCounters(t *testing.T) {
	for _, c := range []struct {
		name      string
		lockFirst bool
		want      tap.Verdict
	}{
		{"the lock commits after the tap's week read", false, tap.VerdictOK},
		{"CONTROL: the lock commits before the tap", true, tap.VerdictFlag},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHoldingWorld(t)
			w.svc.parity = func(uuid.UUID) bool { return true }
			w.connect(w.kf)
			l := w.venueLocker()
			person := w.employee(w.kf, "active")
			w.homeAt(w.kf, person, w.kfVenue)
			lockNow := func() {
				t.Helper()
				if err := l.lock(); err != nil {
					t.Fatalf("the connected system's venue lock: %v", err)
				}
				if locked, late := l.state(); !locked || late != 0 {
					t.Fatalf("PREMISE: right after the lock the weeks are locked %v with %d late, want locked with none", locked, late)
				}
			}
			reads := 0
			read := w.svc.weekRead
			w.svc.weekRead = func(ctx context.Context, q pgx.Tx, arg store.ReadPersonWeekLockedForTapParams) ([]store.ReadPersonWeekLockedForTapRow, error) {
				reads++
				rows, err := read(ctx, q, arg)
				if err == nil && !c.lockFirst {
					lockNow()
				}
				return rows, err
			}
			if c.lockFirst {
				lockNow()
			}
			req := w.nfc(w.kf, person, w.kfTag, w.kf, uint32(w.lastCtr(w.kfTag))+1, w.kfOnNet)
			req.GPS = &w.kfPoint
			res, err := w.svc.Record(w.ctx, req)
			if err != nil || res.Outcome != OutcomeRecorded {
				t.Fatalf("Record: %v (outcome %s)", err, res.Outcome)
			}
			if reads != 1 {
				t.Fatalf("the week was read %d time(s), want once", reads)
			}
			if r := w.record(res.TransactionID); res.Decision.Verdict != c.want || r.verdict != string(c.want) {
				t.Errorf("the tap: %s, recorded %s; want %s", res.Decision.Verdict, r.verdict, c.want)
			}
			if has := strings.Contains(w.noteOf(res.TransactionID), tap.WeekLockedNote); has != (c.want == tap.VerdictFlag) {
				t.Errorf("the lock's sentence in the record's note: %v, want %v", has, c.want == tap.VerdictFlag)
			}
			if locked, late := l.state(); !locked || late != 1 {
				t.Errorf("after the tap the weeks are locked %v with %d late, want locked with the tap late (1)", locked, late)
			}
		})
	}
}
