package checkin

// weeklock_db_test.go -- M17-47 Kabul 10 (ADR 0054 D6, K1): the tap engine's step after the verdict on the real checkin
// path, real Postgres. The read is the employer's (its connection, its switch, the person's home unit); a lock on the
// site tenant's venue is not read. The read sits in a savepoint: a REAL SQL error inside it (SELECT 1/0, not a Go
// error -- only a statement's error aborts a transaction) leaves the engine's verdict and the record written, and the
// log names the class only. CONTROL: the same statement outside a savepoint aborts its transaction (25P02).
//
// The mutant to measure (no local tests): the savepoint removed -- the failing read then aborts the decision's
// transaction and the record is not written, which TestCheckinDB_AFailedWeekReadKeepsTheVerdictAndTheRecord sees.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/tap"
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

	// CONTROL: the same statement outside a savepoint aborts its transaction -- a following statement is 25P02.
	err = w.data.WithTenant(w.ctx, w.kf, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT 1/0`); e == nil {
			return errors.New("SELECT 1/0 did not fail")
		}
		_, e := tx.Exec(ctx, `SELECT 1`)
		return e
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "25P02" {
		t.Fatalf("CONTROL: the statement after a failed one outside a savepoint: %v, want 25P02", err)
	}
}
