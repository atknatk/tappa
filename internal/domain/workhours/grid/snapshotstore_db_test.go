package grid_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/store"
)

// TestLockedWeeksStoreDB_AreOneBusinesss (T7 (a)'s read, the security audit's case; CLAUDE.md §6: the isolation test and
// the production query want different shapes). B locks its person's home week.
//   - Belt: in B's transaction (RLS shows B), asked for business A by name -- only the statement's own tenant
//     predicates hide B's lock and its snapshot row.
//   - RLS: in A's transaction, asked for business B by name -- the predicates name B, so only RLS hides them.
//   - CONTROL: in B's transaction, asked for B, the week is read.
func TestLockedWeeksStoreDB_AreOneBusinesss(t *testing.T) {
	a, _, _ := newGridWorld(t)
	b, _, locks := newGridWorld(t)
	p := b.person(b.a)
	b.staff(p, "monthly")
	b.workDays(p, 0, 1)
	gridLockWait(t, "PREMISE: B's head office locks the week", func() error {
		_, err := locks.Lock(b.ctx, gridActor{b.tenant, b.head}, tenant.Unit{LocationID: b.a}, b.week)
		return err
	})
	m := b.week.Monday()
	monday := pgtype.Date{Time: time.Date(m.Year, m.Month, m.Day, 0, 0, 0, 0, time.UTC), Valid: true}

	count := func(w *gridWorld, ctxTenant, asked uuid.UUID) int {
		t.Helper()
		var n int
		if err := w.data.WithTenant(context.Background(), ctxTenant, func(ctx context.Context, tx pgx.Tx) error {
			got, err := store.New(tx).ListLockedHomeWeeks(ctx, store.ListLockedHomeWeeksParams{TenantID: asked,
				FromWeek: monday, ThroughWeek: monday, EmployeeIds: []uuid.UUID{p}})
			n = len(got)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(b, b.tenant, b.tenant); n != 1 {
		t.Fatalf("CONTROL: B reads %d locked weeks of its own person; want 1", n)
	}
	if n := count(b, b.tenant, a.tenant); n != 0 {
		t.Errorf("belt: in B's transaction, asked for A, %d locked weeks of B's person are read", n)
	}
	if n := count(a, a.tenant, b.tenant); n != 0 {
		t.Errorf("RLS: in A's transaction, asked for B, %d locked weeks of B's person are read", n)
	}
}
