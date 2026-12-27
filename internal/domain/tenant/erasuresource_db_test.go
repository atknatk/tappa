package tenant

// erasuresource_db_test.go -- Q13-S4 (U3; migration 00187) against real Postgres: MarkErasureSource sets the eraser's
// source only for an approved, open request of the transaction's own business, and with it -- and only with it -- the
// product's archive statement passes on a LINKED row. The first test writes every request inside one owner transaction
// that is rolled back (the transaction becomes tappa_app in the business's context before the setter runs); the link
// itself is the fixture's (ownCardManager, committed on the fixture's own business). The race test needs two
// connections to see a request, so it commits its requests -- on its own fresh fixture business (newStaffFixture, never
// cleaned up), each ending cancelled.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

// esRequest writes one deletion request of tenant as the owner role and walks it to state ("requested", "approved",
// "cancelled", "completed"); the one-way trigger stamps every time with the transaction's now().
func esRequest(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, owner uuid.UUID, state string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to)
	                            VALUES ($1, $2, 'erasure-owner@example.test') RETURNING id`, tenant, owner).Scan(&id); err != nil {
		t.Fatalf("PREMISE: a deletion request: %v", err)
	}
	steps := map[string][]string{
		"requested": nil,
		"approved":  {`UPDATE business_deletion_requests SET approved_at = now() WHERE id = $1`},
		"cancelled": {`UPDATE business_deletion_requests SET approved_at = now() WHERE id = $1`, `UPDATE business_deletion_requests SET cancelled_at = now() WHERE id = $1`},
		"completed": {`UPDATE business_deletion_requests SET approved_at = now() WHERE id = $1`, `UPDATE business_deletion_requests SET completed_at = now() WHERE id = $1`},
	}
	s, ok := steps[state]
	if !ok {
		t.Fatalf("PREMISE: unknown request state %q", state)
	}
	for _, sql := range s {
		if _, err := tx.Exec(ctx, sql, id); err != nil {
			t.Fatalf("PREMISE: walk the request to %s: %v", state, err)
		}
	}
	return id
}

// esAsApp turns the owner transaction into tappa_app in tenant's context (the product's connection, CLAUDE.md §6).
func esAsApp(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID) {
	t.Helper()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL SESSION AUTHORIZATION tappa_app`); err != nil {
		t.Fatalf("become tappa_app: %v", err)
	}
}

func esSource(t *testing.T, ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) string {
	t.Helper()
	var s string
	if err := q.QueryRow(ctx, `SELECT coalesce(current_setting('tappa.admin_actor_source', true), '')`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestMarkErasureSourceDB_OnlyAnApprovedOpenRequestOfThisBusinessSetsIt: for KM's own approved request the setter
// sets the source and the product's archive (store.DeactivateEmployee) of the linked row passes, dated. For a request
// not yet approved, cancelled or completed, another business's approved request, an unknown id and the zero id it is
// ErrNoOpenErasure, sets nothing, and the same archive is refused by 00137 (42501, no marker). CONTROL: the marker is
// transaction-local -- after the rollback the connection carries none.
func TestMarkErasureSourceDB_OnlyAnApprovedOpenRequestOfThisBusinessSetsIt(t *testing.T) {
	f := newStaffFixture(t)
	ownCardManager(t, f, f.tenantID, f.employeeID)
	ctx := context.Background()
	conn := f.moveOwnerConn(t)
	defer func() { _ = conn.Close(context.Background()) }()
	for _, c := range []struct {
		what  string
		state string // "" = no request of this business
		other bool   // the request is the foreign business's
		id    func(written uuid.UUID) uuid.UUID
		want  error
	}{
		{"this business's approved request", "approved", false, nil, nil},
		{"a request not yet approved", "requested", false, nil, ErrNoOpenErasure},
		{"a cancelled request", "cancelled", false, nil, ErrNoOpenErasure},
		{"a completed request", "completed", false, nil, ErrNoOpenErasure},
		{"another business's approved request", "approved", true, nil, ErrNoOpenErasure},
		{"an unknown id beside an approved request", "approved", false, func(uuid.UUID) uuid.UUID { return uuid.New() }, ErrNoOpenErasure},
		{"the zero id", "", false, func(uuid.UUID) uuid.UUID { return uuid.Nil }, ErrNoOpenErasure},
	} {
		t.Run(c.what, func(t *testing.T) {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '10s'`); err != nil {
				t.Fatal(err)
			}
			var written uuid.UUID
			if c.state != "" {
				tenant, owner := f.tenantID, f.actorID
				if c.other {
					tenant, owner = f.foreignTenant, f.foreignActorID
				}
				written = esRequest(t, ctx, tx, tenant, owner, c.state)
			}
			id := written
			if c.id != nil {
				id = c.id(written)
			}
			esAsApp(t, ctx, tx, f.tenantID)
			err = MarkErasureSource(ctx, tx, id)
			if !errors.Is(err, c.want) {
				t.Fatalf("MarkErasureSource: %v, want %v", err, c.want)
			}
			wantSource := ""
			if c.want == nil {
				wantSource = "erasure"
			}
			if got := esSource(t, ctx, tx); got != wantSource {
				t.Errorf("the source after the setter is %q, want %q", got, wantSource)
			}
			archived, err := store.New(tx).DeactivateEmployee(ctx, store.DeactivateEmployeeParams{TenantID: f.tenantID, ID: f.employeeID})
			if c.want == nil {
				if err != nil || archived.Status != "deactivated" || !archived.TerminationDate.Valid {
					t.Errorf("the linked row's archive under the source: %+v, %v -- want deactivated and dated", archived, err)
				}
				return
			}
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "42501" || !strings.Contains(pg.Message, "needs a panel actor or a system source") {
				t.Errorf("the linked row's archive with no source: %v, want 00137's 42501", err)
			}
		})
	}
	if got := esSource(t, ctx, conn); got != "" {
		t.Errorf("CONTROL: after the rollbacks the connection carries the source %q, want none", got)
	}
}

// esCommittedRequest writes one approved, open request of the fixture's business and commits it: the race needs two
// connections to see it. The fixture's business is the test's own (newStaffFixture: fresh ids, never cleaned up), and
// each race ends with the request cancelled.
func esCommittedRequest(t *testing.T, ctx context.Context, f *staffFixture, c *pgx.Conn) uuid.UUID {
	t.Helper()
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	id := esRequest(t, ctx, tx, f.tenantID, f.actorID, "approved")
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("PREMISE: commit the request: %v", err)
	}
	return id
}

// esLockTimeout gives the waiting side of a race a lock_timeout past the test's own bound, whatever the role's default.
func esLockTimeout(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '30s'`); err != nil {
		t.Fatal(err)
	}
}

// esAwaitLockWait waits, bounded by a deadline, until backend pid waits on a lock (pg_locks: an ungranted lock -- the
// view every role reads). It reports whether it did.
func esAwaitLockWait(t *testing.T, ctx context.Context, watcher *pgx.Conn, pid uint32, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		var waiting bool
		if err := watcher.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid = $1 AND NOT granted)`, int32(pid)).Scan(&waiting); err != nil {
			t.Fatalf("read pg_locks: %v", err)
		}
		if waiting {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestMarkErasureSourceDB_TheLockOrdersItWithACancellation: the setter's FOR UPDATE orders it with the operator's
// cancellation, on two connections (bounded waits on pg_locks, no fixed sleep decides anything).
//
// (a) A holds the request FOR UPDATE; B's setter waits on it; A cancels and commits -- B's re-check drops the row:
// ErrNoOpenErasure, no source in B's transaction. MUTANT, the same race with the setter's FOR UPDATE taken out: B does
// not wait and sets the source on a request A is cancelling -- the probe bites.
//
// (b) The reverse: B's setter holds the lock; A's cancellation waits on it until B commits, then lands.
func TestMarkErasureSourceDB_TheLockOrdersItWithACancellation(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	conns := make([]*pgx.Conn, 4)
	for i := range conns {
		conns[i] = f.moveOwnerConn(t)
		c := conns[i]
		t.Cleanup(func() { _ = c.Close(context.Background()) })
	}
	setup, connA, connB, watcher := conns[0], conns[1], conns[2], conns[3]
	pidOf := func(c *pgx.Conn) uint32 { return c.PgConn().PID() }
	const within = 10 * time.Second
	type result struct {
		err    error
		source string
	}

	raceA := func(t *testing.T, set func(tx pgx.Tx, id uuid.UUID) error, wantWait bool) {
		id := esCommittedRequest(t, ctx, f, setup)
		txA, err := connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		if _, err := txA.Exec(ctx, `SELECT 1 FROM business_deletion_requests WHERE id = $1 FOR UPDATE`, id); err != nil {
			t.Fatalf("A locks the request: %v", err)
		}
		txB, err := connB.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txB.Rollback(context.Background()) }()
		esLockTimeout(t, ctx, txB)
		esAsApp(t, ctx, txB, f.tenantID)
		done := make(chan result, 1)
		go func() {
			err := set(txB, id)
			var s string
			if rerr := txB.QueryRow(ctx, `SELECT coalesce(current_setting('tappa.admin_actor_source', true), '')`).Scan(&s); rerr != nil {
				s = "unread: " + rerr.Error()
			}
			done <- result{err, s}
		}()
		if !wantWait {
			select {
			case r := <-done:
				if r.err != nil || r.source != "erasure" {
					t.Fatalf("MUTANT: B's setter %v, source %q -- want it through, unordered, with the source set", r.err, r.source)
				}
			case <-time.After(within):
				t.Fatal("MUTANT: B's setter waited although its FOR UPDATE is taken out")
			}
			if _, err := txA.Exec(ctx, `UPDATE business_deletion_requests SET cancelled_at = now() WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			if err := txA.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			return
		}
		if !esAwaitLockWait(t, ctx, watcher, pidOf(connB), within) {
			t.Fatal("B's setter did not wait on A's lock of the request")
		}
		if _, err := txA.Exec(ctx, `UPDATE business_deletion_requests SET cancelled_at = now() WHERE id = $1`, id); err != nil {
			t.Fatalf("A cancels: %v", err)
		}
		if err := txA.Commit(ctx); err != nil {
			t.Fatalf("A commits the cancellation: %v", err)
		}
		select {
		case r := <-done:
			if !errors.Is(r.err, ErrNoOpenErasure) || r.source != "" {
				t.Errorf("B's setter after A's committed cancellation: %v, source %q -- want ErrNoOpenErasure and no source", r.err, r.source)
			}
		case <-time.After(within):
			t.Fatal("B's setter did not return after A committed")
		}
	}

	t.Run("a cancellation committed while the setter waits leaves no source", func(t *testing.T) {
		raceA(t, func(tx pgx.Tx, id uuid.UUID) error { return MarkErasureSource(ctx, tx, id) }, true)
	})
	t.Run("MUTANT: without FOR UPDATE the setter does not wait", func(t *testing.T) {
		mutant := strings.Replace(markErasureSourceSQL, "\n       FOR UPDATE OF r)", ")", 1)
		if mutant == markErasureSourceSQL {
			t.Fatal("PREMISE: the mutation's text is not in the setter's statement")
		}
		raceA(t, func(tx pgx.Tx, id uuid.UUID) error {
			var s string
			err := tx.QueryRow(ctx, mutant, id).Scan(&s)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNoOpenErasure
			}
			return err
		}, false)
	})
	t.Run("a cancellation waits for the setter's commit", func(t *testing.T) {
		id := esCommittedRequest(t, ctx, f, setup)
		txB, err := connB.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txB.Rollback(context.Background()) }()
		esAsApp(t, ctx, txB, f.tenantID)
		if err := MarkErasureSource(ctx, txB, id); err != nil {
			t.Fatalf("B's setter on an approved, open request: %v", err)
		}
		txA, err := connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		esLockTimeout(t, ctx, txA)
		done := make(chan error, 1)
		go func() {
			_, err := txA.Exec(ctx, `UPDATE business_deletion_requests SET cancelled_at = now() WHERE id = $1`, id)
			done <- err
		}()
		if !esAwaitLockWait(t, ctx, watcher, pidOf(connA), within) {
			t.Fatal("A's cancellation did not wait on B's lock of the request")
		}
		select {
		case err := <-done:
			t.Fatalf("A's cancellation landed before B committed: %v", err)
		default:
		}
		if err := txB.Commit(ctx); err != nil {
			t.Fatalf("B commits: %v", err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("A's cancellation after B's commit: %v", err)
			}
		case <-time.After(within):
			t.Fatal("A's cancellation did not land after B committed")
		}
		if err := txA.Commit(ctx); err != nil {
			t.Fatalf("A commits the cancellation: %v", err)
		}
		var cancelled bool
		if err := setup.QueryRow(ctx, `SELECT cancelled_at IS NOT NULL FROM business_deletion_requests WHERE id = $1`, id).Scan(&cancelled); err != nil || !cancelled {
			t.Errorf("the request after both commits: cancelled %v, %v -- want cancelled", cancelled, err)
		}
	})
}
