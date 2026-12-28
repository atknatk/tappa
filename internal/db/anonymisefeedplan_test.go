package db

// anonymisefeedplan_test.go -- a MEASUREMENT, not a check (Q13 triage #16, coordinator decision 2026-12-28): the plans
// of the two in_feed arms over punch_events -- GetPersonAnonymiseCosts' (db/queries/anonymise.sql, the person's
// confirmation page) and CountRetentionEligible's (the retention page, a join to the eligible people) -- printed with
// t.Log so the CI log carries them. punch_events' only index today is punch_events_tenant_time_idx (tenant_id,
// punch_time, seq; 00048), neither arm names a time, and whether an index is wanted is decided after reading these
// plans. Nothing here asserts on a plan, and no index or migration comes with it.
//
// The shape is a modest business set: four businesses, six people each, half of them archived past the cutoff, 240 feed
// events per business spread over the six, a third carrying a reference, a third a staff code, a third neither. The
// rows are written as the owner with the triggers and keys set aside (acReplica: the reads are measured, not the
// writers), punch_events and employees are ANALYZEd inside the transaction (auditindex_test.go's way; ANALYZE leaves
// reltuples counted with these uncommitted rows, as it does there), and each statement is the shipped text
// (shippedStoreSQL), prepared and EXPLAINed as tappa_app in the first business's context, once with
// force_custom_plan and once with force_generic_plan (pgx caches statements, so both reach production). The
// whole fixture is rolled back with the owner's transaction.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestAnonymiseFeedPlan_TheInFeedArmsPlans logs the plans; grep the CI log for "in_feed plan".
func TestAnonymiseFeedPlan_TheInFeedArmsPlans(t *testing.T) {
	ctx, tx := opTx(t)
	const people, events = 6, 240
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		var first, archived uuid.UUID
		for b := 0; b < 4; b++ {
			tenant, person, _ := sfStandalone(t, ctx, sp)
			var venue uuid.UUID
			if err := sp.QueryRow(ctx, `SELECT location_id FROM employees WHERE id = $1`, person).Scan(&venue); err != nil {
				t.Fatalf("PREMISE: the person's venue: %v", err)
			}
			ids := []uuid.UUID{person}
			for len(ids) < people {
				ids = append(ids, mlEmployee(t, ctx, sp, tenant, venue))
			}
			// Half of them archived well before any cutoff the query is asked with.
			acReplica(t, ctx, sp, `UPDATE employees SET status = 'deactivated', termination_date = current_date - 400
			                        WHERE tenant_id = $1 AND id = ANY($2::uuid[])`, tenant, ids[:people/2])
			acReplica(t, ctx, sp, `INSERT INTO punch_events (tenant_id, seq, punch_id, punch_tenant_id, roles, punch_time,
			                                                 recorded_at, channel, direction, employee_id, employee_ref, employee_code)
			                       SELECT $1, g, gen_random_uuid(), $1, '{employer}', now() - g * interval '1 hour',
			                              now() - g * interval '1 hour', 'qr', CASE WHEN g % 2 = 0 THEN 'in' ELSE 'out' END,
			                              ($2::uuid[])[1 + g % cardinality($2::uuid[])],
			                              CASE WHEN g % 3 = 0 THEN 'HR-' || g END, CASE WHEN g % 3 = 1 THEN 'E-' || g END
			                         FROM generate_series(1, $3::int) g`, tenant, ids, events)
			if b == 0 {
				first, archived = tenant, ids[0]
			}
		}
		aiExec(t, ctx, sp, `ANALYZE punch_events`)
		aiExec(t, ctx, sp, `ANALYZE employees`)
		var total int
		if err := sp.QueryRow(ctx, `SELECT count(*) FROM punch_events`).Scan(&total); err != nil {
			t.Fatalf("count punch_events: %v", err)
		}
		t.Logf("in_feed plan: punch_events holds %d rows in this transaction (%d of them this fixture's)", total, 4*events)

		for _, q := range []struct {
			name, file, constName, args string
		}{
			{"GetPersonAnonymiseCosts", "anonymise.sql.go", "getPersonAnonymiseCosts",
				fmt.Sprintf("'%s', '%s'", first, archived)},
			{"CountRetentionEligible", "anonymise.sql.go", "countRetentionEligible",
				fmt.Sprintf("'%s', current_date - 30", first)},
		} {
			stmt := shippedStoreSQL(t, q.file, q.constName)
			if !strings.Contains(stmt, "FROM punch_events f") {
				t.Fatalf("PREMISE: %s reads no punch_events", q.name)
			}
			for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
				name := "q13_in_feed_" + strings.ToLower(q.name)
				var plan []string
				if err := aiApp(t, ctx, sp, first, func(app pgx.Tx) error {
					for _, s := range []string{`SET LOCAL plan_cache_mode = ` + mode, `PREPARE ` + name + ` AS ` + stmt} {
						if _, err := app.Exec(ctx, s); err != nil {
							return fmt.Errorf("%s: %w", strings.SplitN(s, "\n", 2)[0], err)
						}
					}
					rows, err := app.Query(ctx, `EXPLAIN (FORMAT TEXT) EXECUTE `+name+`(`+q.args+`)`)
					if err != nil {
						return err
					}
					if plan, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
						return err
					}
					_, err = app.Exec(ctx, `DEALLOCATE `+name)
					return err
				}); err != nil {
					t.Fatalf("%s/%s: %v", q.name, mode, err)
				}
				t.Logf("in_feed plan: %s, %s, as tappa_app:\n%s", q.name, mode, strings.Join(plan, "\n"))
			}
		}
	})
}
