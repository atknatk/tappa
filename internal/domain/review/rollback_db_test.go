package review

// rollback_db_test.go -- M17-37's rollback rehearsal (ADR 0053 §2.6; deploy/README.md "M17-37 — Faz D"), on real
// Postgres through the domain: the parity switch is turned off for a business only after its locked weeks are
// unlocked. With the order kept, a pending flag of a once-locked week is decided after the switch is off. With the
// order skipped, the unlock is ErrNotAvailable and the same decision is tenant.ErrWeekLocked (the named behaviour: the
// writers' lock step and the DB belt keep refusing); the recovery order (back on the list, unlock, count 0, off again)
// lets the decision through. The count is deploy/README.md's statement, run as the document writes it.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/test/dbenv"
)

// rbRunbookCount is deploy/README.md's open-lock count: the statement holding "AS locked_unit_weeks", from its SELECT
// to its semicolon, with psql's :'tenant_id' as the query's one parameter. The marker must be in the document once.
func rbRunbookCount(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc, marker := string(b), "AS locked_unit_weeks"
	if n := strings.Count(doc, marker); n != 1 {
		t.Fatalf("PREMISE: deploy/README.md holds %q %d times, want 1", marker, n)
	}
	at := strings.Index(doc, marker)
	from := strings.LastIndex(doc[:at], "SELECT ")
	end := strings.Index(doc[at:], ";\n")
	if from < 0 || end < 0 {
		t.Fatalf("PREMISE: %q is not inside a SELECT ... ; statement", marker)
	}
	stmt := doc[from : at+end]
	if n := strings.Count(stmt, ":'tenant_id'"); n != 1 {
		t.Fatalf("PREMISE: the count names the business %d times, want once (:'tenant_id')", n)
	}
	return strings.Replace(stmt, ":'tenant_id'", "$1", 1)
}

// rbRunbookBlock is deploy/README.md's whole read-only block around the count -- from its BEGIN READ ONLY to its
// ROLLBACK, the guards included -- with psql's :'tenant_id' written as the literal id, as psql would send it.
func rbRunbookBlock(t *testing.T, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	at := strings.Index(doc, "AS locked_unit_weeks")
	from := strings.LastIndex(doc[:at], "BEGIN READ ONLY;")
	end := strings.Index(doc[at:], "ROLLBACK;")
	if at < 0 || from < 0 || end < 0 {
		t.Fatal("PREMISE: the count is not inside a BEGIN READ ONLY; ... ROLLBACK; block")
	}
	block := doc[from : at+end+len("ROLLBACK;")]
	if n := strings.Count(block, ":'tenant_id'"); n != 2 {
		t.Fatalf("PREMISE: the block names the business %d times, want twice (the id guard and the count)", n)
	}
	return strings.ReplaceAll(block, ":'tenant_id'", "'"+id+"'")
}

// runBlock sends the block in one simple-protocol message on a fresh connection (psql's way: one statement after the
// other, the first error stops the rest) and returns the first error's SQLSTATE, "" when the block ran.
func runBlock(t *testing.T, dsn, block string) (code, msg string) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.PgConn().Exec(context.Background(), block).ReadAll()
	if err == nil {
		return "", ""
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Fatalf("the block: %v, want a server error or none", err)
	}
	return pg.Code, pg.Message
}

// TestRollbackDB_TheCountRefusesToReadAFalseZero (third eye MEDIUM-1): the count is the one go-ahead for changing
// the list, so it must not read 0 where a lock may remain -- a role that RLS still filters, a malformed id, an
// upper-case id and an id no business has each stop the block before the count; none of the errors repeats the id.
// CONTROL: the owner role with the business's own id runs it.
func TestRollbackDB_TheCountRefusesToReadAFalseZero(t *testing.T) {
	w := newRVWorld(t)
	app, owner := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	unknown := uuid.NewString()
	for _, c := range []struct {
		name, dsn, id, want string
	}{
		{"CONTROL: the owner role, the business's id", owner, w.tenant.String(), ""},
		{"a role under RLS", app, w.tenant.String(), "42501"},
		{"a malformed id", owner, "Not-A-Business-Id", "22P02"},
		{"an upper-case id", owner, strings.ToUpper(w.tenant.String()), "22P02"},
		{"an id no business has", owner, unknown, "22P02"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, msg := runBlock(t, c.dsn, rbRunbookBlock(t, c.id))
			if code != c.want {
				t.Fatalf("SQLSTATE %q (%s), want %q", code, msg, c.want)
			}
			// The id guard's error is its own sentence, not a cast of the id (22P02 is also what casting a bad id gives).
			if c.want == "22P02" && !strings.Contains(msg, "0 businesses have the id this run names") {
				t.Errorf("the error is %q, want the id guard's sentence", msg)
			}
			if c.want != "" && strings.Contains(strings.ToLower(msg), strings.ToLower(c.id)) {
				t.Errorf("the error repeats the id: %s", msg)
			}
		})
	}
}

// openLocks runs the runbook's count for the world's business as the runbook does: tappa_owner, explicit tenant_id.
func (w *rvWorld) openLocks(stmt string) int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, stmt, w.tenant).Scan(&n); err != nil {
		w.t.Fatalf("the runbook's count: %v", err)
	}
	return n
}

// switchedLocks is the world's lock service with a parity switch the test turns off and on again.
func (w *rvWorld) switchedLocks(on *atomic.Bool) *worklock.Service {
	w.t.Helper()
	trail, err := audit.New(w.data)
	if err != nil {
		w.t.Fatal(err)
	}
	svc, err := worklock.New(w.data, trail, func(id uuid.UUID) bool { return id == w.tenant && on.Load() }, wlFreezer{}, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

// rbLockWait runs a lock or unlock of the rollback drill through dbenv.RetryLockWait (T336): a parallel package's
// Down test can hold admin_users past the lock's 5 s bound. The drill asserts the unlocks' own success (the runbook's
// order), so a retry is said out loud, not only absorbed. The unlock refused with the switch off stays bare.
func rbLockWait(t *testing.T, what string, call func() error) {
	t.Helper()
	if n := dbenv.RetryLockWait(t, what, worklock.ErrUnitBusy, call); n > 0 {
		t.Logf("NOTE: %s was retried %d time(s) past a lock timeout", what, n)
	}
}

// TestRollbackDB_TheUnlockComesBeforeTheList (M17-37 acceptance, "geri dönüş provası"): a locked unit-week with a
// pending flag. Kept order: unlock while the switch is on, the runbook's count reads 0 (1 while locked -- the count's
// positive control), switch off, the flag is decided. Skipped order: switch off with the week locked -- the unlock is
// ErrNotAvailable, the decision is ErrWeekLocked and writes nothing, the count still reads 1; recovery (on, unlock,
// count 0, off) and the decision is written.
func TestRollbackDB_TheUnlockComesBeforeTheList(t *testing.T) {
	w := newRVWorld(t)
	head := w.admin("manager", "all", "active")
	person := w.person(uuid.Nil)
	w.homeUnit(person, w.venue)
	week, noon := w.lastWeek()
	unit := tenant.Unit{LocationID: w.venue}
	actor := wlActor{w.tenant, head}
	count := rbRunbookCount(t)
	var on atomic.Bool
	on.Store(true)
	locks := w.switchedLocks(&on)

	if n := w.openLocks(count); n != 0 {
		t.Fatalf("PREMISE: the new business has %d locked unit-weeks", n)
	}

	t.Run("kept order", func(t *testing.T) {
		on.Store(true)
		kept := w.flaggedAt(person, w.venue, uuid.Nil, noon)
		rbLockWait(t, "PREMISE: head office locks the week", func() error {
			_, err := locks.Lock(w.ctx, actor, unit, week)
			return err
		})
		if n := w.openLocks(count); n != 1 {
			t.Fatalf("the count while the week is locked: %d, want 1", n)
		}
		rbLockWait(t, "the unlock with the switch on", func() error {
			_, err := locks.Unlock(w.ctx, actor, unit, week)
			return err
		})
		if n := w.openLocks(count); n != 0 {
			t.Fatalf("the count after the unlock: %d, want 0", n)
		}
		on.Store(false)
		if err := w.decide(kept, head, Approved, false); err != nil {
			t.Errorf("the decision after the switch is off: %v, want it written", err)
		}
		if d := w.decisions(kept); d != 1 {
			t.Errorf("%d decisions, want 1", d)
		}
	})

	// Two units at one venue (third eye LOW-1): a unit is (location, department), so the venue's own unit and its
	// department's unit are two unit-weeks. The venue unit's unlock, newest at the venue, leaves the department's lock.
	t.Run("two units at one venue", func(t *testing.T) {
		on.Store(true)
		var dept uuid.UUID
		if err := w.owner.QueryRow(w.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'm17-37 dept') RETURNING id`,
			w.tenant, w.venue).Scan(&dept); err != nil {
			t.Fatal(err)
		}
		deptUnit := tenant.Unit{LocationID: w.venue, DepartmentID: &dept}
		rbLockWait(t, "PREMISE: the venue unit locks", func() error {
			_, err := locks.Lock(w.ctx, actor, unit, week)
			return err
		})
		rbLockWait(t, "PREMISE: the department unit locks", func() error {
			_, err := locks.Lock(w.ctx, actor, deptUnit, week)
			return err
		})
		if n := w.openLocks(count); n != 2 {
			t.Fatalf("the count with both units locked: %d, want 2", n)
		}
		rbLockWait(t, "the venue unit's unlock", func() error {
			_, err := locks.Unlock(w.ctx, actor, unit, week)
			return err
		})
		if n := w.openLocks(count); n != 1 {
			t.Fatalf("the count after the venue unit's unlock: %d, want 1 (the department's)", n)
		}
		rbLockWait(t, "the department unit's unlock", func() error {
			_, err := locks.Unlock(w.ctx, actor, deptUnit, week)
			return err
		})
		if n := w.openLocks(count); n != 0 {
			t.Fatalf("the count after both unlocks: %d, want 0", n)
		}
	})

	t.Run("skipped order and the recovery", func(t *testing.T) {
		on.Store(true)
		skipped := w.flaggedAt(person, w.venue, uuid.Nil, noon.Add(2*time.Hour))
		rbLockWait(t, "PREMISE: head office locks the week again", func() error {
			_, err := locks.Lock(w.ctx, actor, unit, week)
			return err
		})
		on.Store(false)
		if _, err := locks.Unlock(w.ctx, actor, unit, week); !errors.Is(err, worklock.ErrNotAvailable) {
			t.Errorf("the unlock with the switch off: %v, want ErrNotAvailable", err)
		}
		if err := w.decide(skipped, head, Approved, false); !errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("the decision with the week still locked: %v, want ErrWeekLocked", err)
		}
		if d := w.decisions(skipped); d != 0 {
			t.Errorf("the refused decision wrote %d decisions, want 0", d)
		}
		if n := w.openLocks(count); n != 1 {
			t.Errorf("the count with the switch off and the week locked: %d, want 1", n)
		}

		on.Store(true)
		rbLockWait(t, "the recovery's unlock", func() error {
			_, err := locks.Unlock(w.ctx, actor, unit, week)
			return err
		})
		if n := w.openLocks(count); n != 0 {
			t.Fatalf("the count after the recovery's unlock: %d, want 0", n)
		}
		on.Store(false)
		if err := w.decide(skipped, head, Approved, false); err != nil {
			t.Errorf("the decision after the recovery: %v, want it written", err)
		}
		if d := w.decisions(skipped); d != 1 {
			t.Errorf("%d decisions after the recovery, want 1", d)
		}
	})
}
