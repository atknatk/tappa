package void

// weeklock_scope_db_test.go -- M17-31 security LOW 1 on the bulk path (tenant.InScope around the void's unit-week read).

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
)

// TestVoidDB_AnOutOfScopeIdTakesNoKeyWhileALockIsInProgress: while head office's lock of venue B is in progress -- a
// locker's connection holds B's unit key EXCLUSIVE -- a branch manager of venue A voids a batch of their own record
// and another branch's (a person homed at B). The answer is the unknown id's (ErrUnknownRecord, the whole batch), at
// once: never ErrUnitBusy after Hold's 5 s bound, never ErrUnitChanged. The single void answers the same. CONTROL: head
// office's void of the same record under the same locker waits and is ErrUnitBusy; nothing is written.
func TestVoidDB_AnOutOfScopeIdTakesNoKeyWhileALockIsInProgress(t *testing.T) {
	w := newVDWorld(t)
	pa, pb := w.person(w.a, uuid.Nil), w.person(w.b, uuid.Nil)
	for _, h := range []struct{ person, venue uuid.UUID }{{pa, w.a}, {pb, w.b}} {
		w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2020-01-06', 'backfill')`,
			w.tenant, h.person, h.venue)
	}
	atA := w.record(rec{person: pa, venue: w.a, verdict: "ok"})
	atB := w.record(rec{person: pb, venue: w.b, verdict: "ok"})

	locker, err := pgx.Connect(w.ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := locker.Close(context.Background()); err != nil {
			t.Logf("close the locker: %v", err)
		}
	}()
	ltx, err := locker.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ltx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Logf("release the locker: %v", err)
		}
	}()
	key := "hr-unit:" + w.tenant.String() + ":" + tenant.Unit{LocationID: w.b}.UnitText()
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		t.Fatalf("PREMISE: the locker's exclusive key: %v", err)
	}

	branch := w.actor(w.branch)
	for _, c := range []struct {
		what string
		call func() error
	}{
		{"a batch with another branch's record", func() error {
			_, err := w.svc.VoidMany(w.ctx, branch, Request{IDs: []uuid.UUID{atA, atB}, Reason: "batch"})
			return err
		}},
		{"a batch with an id no record has", func() error {
			_, err := w.svc.VoidMany(w.ctx, branch, Request{IDs: []uuid.UUID{atA, uuid.New()}, Reason: "batch"})
			return err
		}},
		{"another branch's record alone", func() error {
			_, err := w.svc.Void(w.ctx, branch, atB, "one")
			return err
		}},
	} {
		began := time.Now()
		err := c.call()
		took := time.Since(began)
		if !errors.Is(err, ErrUnknownRecord) || errors.Is(err, tenant.ErrUnitBusy) || errors.Is(err, tenant.ErrUnitChanged) {
			t.Errorf("%s during the lock: %v, want ErrUnknownRecord", c.what, err)
		}
		if took > 2*time.Second {
			t.Errorf("%s during the lock: answered after %s -- it waited on B's unit key", c.what, took)
		}
	}
	if _, err := w.svc.VoidMany(w.ctx, w.actor(w.head), Request{IDs: []uuid.UUID{atB}, Reason: "control"}); !errors.Is(err, tenant.ErrUnitBusy) {
		t.Errorf("CONTROL: head office's void under the locker: %v, want ErrUnitBusy", err)
	}
	if n := w.voids(atA) + w.voids(atB); n != 0 {
		t.Errorf("%d voids written, want none", n)
	}
}
