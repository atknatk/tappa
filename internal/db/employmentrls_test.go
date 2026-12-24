package db

// employmentrls_test.go -- M17-43's five new queries under RLS (CLAUDE.md §4.5, §6; card §4.5). Each runs as tappa_app in
// A's context with B's tenant id and B's ids in its parameters: the query's WHERE says B, so only the policy can answer
// "nothing" -- a query test with A's id in the WHERE would be green with RLS off (§6's two shapes). B's context running
// the same calls is answered (CONTROL), and a count with no tenant filter at all sees A's row only.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/store"
)

func TestRLS_TheEmploymentQueries_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := unitNewWorld(t, ctx, tx), unitNewWorld(t, ctx, tx)
	ref := "m1743-rls-" + uuid.NewString()[:8]
	for _, w := range []unitWorld{a, b} {
		aiExec(t, ctx, tx, `UPDATE locations SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, w.venue2, ref)
	}
	monday := planWeek(t, 1).Monday()
	from := pgtype.Date{Time: time.Date(monday.Year, monday.Month, monday.Day, 0, 0, 0, 0, time.UTC), Valid: true}

	// calls are the five queries on B's ids; each reports whether it was answered with a row.
	calls := []struct {
		name string
		run  func(ctx context.Context, q *store.Queries) error
	}{
		{"GetLocationIDByExternalRef", func(ctx context.Context, q *store.Queries) error {
			_, err := q.GetLocationIDByExternalRef(ctx, store.GetLocationIDByExternalRefParams{TenantID: b.tenant, ExternalRef: &ref})
			return err
		}},
		{"GetEmployeeEmploymentAPI", func(ctx context.Context, q *store.Queries) error {
			_, err := q.GetEmployeeEmploymentAPI(ctx, store.GetEmployeeEmploymentAPIParams{TenantID: b.tenant, ID: b.employee})
			return err
		}},
		{"SetEmployeeLocationFromAPI", func(ctx context.Context, q *store.Queries) error {
			_, err := q.SetEmployeeLocationFromAPI(ctx, store.SetEmployeeLocationFromAPIParams{TenantID: b.tenant, ID: b.employee, LocationID: b.venue2})
			return err
		}},
		{"GetTenantRMSConnected", func(ctx context.Context, q *store.Queries) error {
			_, err := q.GetTenantRMSConnected(ctx, b.tenant)
			return err
		}},
		{"InsertEmployeeUnitAssignmentAPI", func(ctx context.Context, q *store.Queries) error {
			_, err := q.InsertEmployeeUnitAssignmentAPI(ctx, store.InsertEmployeeUnitAssignmentAPIParams{EffectiveFrom: from, TenantID: b.tenant, EmployeeID: b.employee})
			return err
		}},
	}
	// in runs one call as tappa_app in tenant's context, inside the /v1 runner's source marker (the unit row's DEFAULT).
	in := func(tenant uuid.UUID, run func(ctx context.Context, q *store.Queries) error) error {
		return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
				return err
			}
			return run(ctx, store.New(app))
		})
	}

	for _, c := range calls {
		if err := in(a.tenant, c.run); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s in A's context with B's ids: %v, want no row (RLS)", c.name, err)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND location_id = $3`, b.tenant, b.employee, b.venue); n != 1 {
		t.Error("A's context moved B's employee")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, b.tenant, b.employee); n != 0 {
		t.Errorf("A's context wrote %d unit rows of B's employee", n)
	}
	var seen int64
	if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM locations WHERE external_ref = $1`, ref).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("A's connection sees %d venues under the ref with no tenant filter, want 1 (its own)", seen)
	}
	var businesses int64
	if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id IN ($1, $2)`, a.tenant, b.tenant).Scan(&businesses)
	}); err != nil {
		t.Fatal(err)
	}
	if businesses != 1 {
		t.Errorf("A's connection sees %d of the two businesses with no tenant filter, want 1 (its own)", businesses)
	}

	// CONTROL: B's own context is answered by every call, in order (the move before the unit row it needs).
	for _, c := range calls {
		if err := in(b.tenant, c.run); err != nil {
			t.Errorf("CONTROL: %s in B's own context: %v", c.name, err)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND source = 'api'`, b.tenant, b.employee); n != 1 {
		t.Errorf("CONTROL: %d api unit rows of B's employee, want 1", n)
	}
}
