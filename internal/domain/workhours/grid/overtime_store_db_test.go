package grid_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// TestOvertimeStoreDB_ThePersonReadsAreOneBusinesss (M17-38's two statements, the store-level twin of the credit's
// RLS case; CLAUDE.md §6: the isolation test and the production query want different shapes). B's person has card
// fields and a pay period.
//   - Belt: in B's transaction (RLS shows B), asked for business A by name -- only the statement's own tenant
//     predicate hides B's rows.
//   - RLS: in A's transaction, asked for business B by name -- the predicate names B, so only RLS hides them.
//   - CONTROL: in B's transaction, asked for B, each statement reads the person.
func TestOvertimeStoreDB_ThePersonReadsAreOneBusinesss(t *testing.T) {
	a, _, _ := newGridWorld(t)
	b, _, _ := newGridWorld(t)
	p := b.person(b.a)
	b.staff(p, "monthly")
	ids := []uuid.UUID{p}

	count := func(w *gridWorld, ctxTenant, asked uuid.UUID) (people, periods int) {
		t.Helper()
		if err := w.data.WithTenant(context.Background(), ctxTenant, func(ctx context.Context, tx pgx.Tx) error {
			q := store.New(tx)
			got, err := q.ListOvertimePeople(ctx, store.ListOvertimePeopleParams{TenantID: asked, EmployeeIds: ids})
			if err != nil {
				return err
			}
			pp, err := q.ListOvertimePayPeriods(ctx, store.ListOvertimePayPeriodsParams{TenantID: asked, EmployeeIds: ids})
			if err != nil {
				return err
			}
			people, periods = len(got), len(pp)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return people, periods
	}
	if people, periods := count(b, b.tenant, b.tenant); people != 1 || periods != 1 {
		t.Fatalf("CONTROL: B reads %d people and %d pay periods of its own person; want 1 and 1", people, periods)
	}
	if people, periods := count(b, b.tenant, a.tenant); people != 0 || periods != 0 {
		t.Errorf("belt: in B's transaction, asked for A, %d people and %d pay periods of B's person are read", people, periods)
	}
	if people, periods := count(a, a.tenant, b.tenant); people != 0 || periods != 0 {
		t.Errorf("RLS: in A's transaction, asked for B, %d people and %d pay periods of B's person are read", people, periods)
	}
}
