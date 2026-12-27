package tenant

// erasuresource_db_test.go -- Q13-S4 (U3; migration 00187) against real Postgres: MarkErasureSource sets the eraser's
// source only for an approved, open request of the transaction's own business, and with it -- and only with it -- the
// product's archive statement passes on a LINKED row. Every request is written inside one owner transaction that is
// rolled back (the transaction becomes tappa_app in the business's context before the setter runs), so no request is
// ever committed; the link itself is the fixture's (ownCardManager, committed on the fixture's own business).

import (
	"context"
	"errors"
	"strings"
	"testing"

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
