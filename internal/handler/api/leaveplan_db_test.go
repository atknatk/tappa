package api

// leaveplan_db_test.go -- GET /v1/leave's statement under the planner (M17-45 choice 8, migration 00175's index): the
// window's start_date range is an index condition on equality-led columns, printed for CI's log as M17-44's plan test
// prints the shift plan's (TestShiftsAPI_TheRangeIsAnIndexCondition, whose helpers -- planNodes, shiftsEquality -- this
// file reuses).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// leaveSQL is the sqlc text of one statement of internal/store/leave.sql.go -- the shipped statement, not a copy.
func leaveSQL(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "store", "leave.sql.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	head := "const " + name + " = `"
	i := strings.Index(src, head)
	if i < 0 {
		t.Fatalf("no %s in internal/store/leave.sql.go", name)
	}
	rest := src[i+len(head):]
	return rest[:strings.Index(rest, "`")]
}

// leavePlanSeed writes n approved one-day records of b in tx, shared in turn among forty people of b's venue -- every
// second day from Monday 2027-01-04 on for each person, so no two of a person's records touch -- as b's owner: months of
// a business's leave.
func (w *punchWorld) leavePlanSeed(tx pgx.Tx, b punchBiz, n int) {
	w.r.t.Helper()
	if err := func() error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
			b.id.String(), b.admin.String()); err != nil {
			return err
		}
		people, err := tx.Query(w.ctx, `INSERT INTO employees (tenant_id, location_id, full_name)
		                                SELECT $1::uuid, $2::uuid, 'Leave person ' || g FROM generate_series(1, 40) AS g RETURNING id`, b.id, b.venue)
		if err != nil {
			return err
		}
		staff, err := pgx.CollectRows(people, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		if _, err := tx.Exec(w.ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		        SELECT $1::uuid, ($2::uuid[])[1 + g % 40], 'annual', date '2027-01-04' + (g / 40) * 2, date '2027-01-04' + (g / 40) * 2,
		               'approved', 'work_hours', $3::uuid
		          FROM generate_series(0, $4::int - 1) AS g`, b.id, staff, b.admin, n); err != nil {
			return fmt.Errorf("seed the leave of %s: %w", b.code, err)
		}
		return nil
	}(); err != nil {
		w.r.t.Fatal(err)
	}
}

// leavePlanVerdict is what one EXPLAIN says of leave_records' scan, by choice 8's measure: the start_date range an index
// condition on an index whose columns before start_date are each matched by equality (a range after an unconstrained
// employee_id does not count), the cursor's row comparison in that index condition, and the range in no filter.
type leavePlanVerdict struct {
	Index         string
	RangeIndexed  bool
	CursorIndexed bool
	RangeFiltered bool
}

var (
	leaveCursorCond = regexp.MustCompile(`ROW\((?:[a-z_]+\.)?start_date, (?:[a-z_]+\.)?id\) >`)
	leaveRangeText  = regexp.MustCompile(`start_date (?:>=|<=|>|<|BETWEEN) `)
)

func leaveVerdictOf(doc any, columns map[string][]string) leavePlanVerdict {
	var v leavePlanVerdict
	planNodes(doc, func(node map[string]any) {
		// A bitmap heap scan's Recheck Cond repeats its index condition; it is no filter.
		for _, key := range []string{"Filter", "Join Filter"} {
			if text, _ := node[key].(string); leaveRangeText.MatchString(text) {
				v.RangeFiltered = true
			}
		}
		name, _ := node["Index Name"].(string)
		cols, ok := columns[name]
		if !ok {
			return
		}
		cond, _ := node["Index Cond"].(string)
		at := slices.Index(cols, "start_date")
		leading := at >= 0
		for _, c := range cols[:max(at, 0)] {
			leading = leading && shiftsEquality(c).MatchString(cond)
		}
		if leading && strings.Contains(cond, "start_date >= ") && strings.Contains(cond, "start_date <= ") {
			v.Index = name
			v.RangeIndexed = true
			v.CursorIndexed = v.CursorIndexed || leaveCursorCond.MatchString(cond)
		}
	})
	return v
}

// TestLeaveAPI_TheWindowIsAnIndexCondition (choice 8; migration 00175): over a business's months of approved leave --
// 2 400 one-day records of forty people from 2027-01-04 -- beside another business's as many, ANALYZEd, with every scan
// the planner has left on, the shipped statement (ListApprovedLeaveForAPI) is EXPLAINed (ANALYZE, BUFFERS) in a custom
// and a generic plan, for a period's first page and for a page from a cursor in the middle of it. Every plan is logged
// with its verdict and its time, so CI's log carries the measurement (CI's step "The seed's query plans, printed" runs it
// with -v: a passing test's t.Log reaches no log otherwise).
//
// THE INDEX WAS CHOSEN BEFORE THIS MEASUREMENT, on reasoning (00174's way): 00144's only index with start_date puts an
// unconstrained employee_id between tenant_id and it. The choice's 50 ms criterion is NOT asserted: the plans' times are
// logged, CI's machine is no production database, and the card's criterion is read from the log.
//
// NOTHING IS LEFT BEHIND: the seed, the ANALYZE and every EXPLAIN run in ONE owner transaction that is rolled back --
// leave_records is append-only, so committed seed rows would stay in a lasting database for good. The EXPLAINs run as
// tappa_app in the business's context (SET LOCAL ROLE, the RLS policies applying), as the product's read does. ANALYZE's
// pg_class.reltuples outlives the rollback -- an estimate, not a row.
//
// The pin: in each of the four plans the start_date range is an index condition on an index whose leading columns are
// matched by equality -- leave_records_tenant_start_idx (00175) offers it, which no index of 00144 could -- and never a
// filter; and the statement's window and cursor bounds are bare parameters (CLAUDE.md §6). NOT PINNED, A NAMED COST: the
// cursor's row comparison as an index condition -- which index carries a page is the planner's pick for the data, so each
// plan's cursor is logged, not asserted.
func TestLeaveAPI_TheWindowIsAnIndexCondition(t *testing.T) {
	w := newPunchWorld(t)
	kf := w.kf
	tx, err := w.r.owner.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tx.Rollback(context.Background()); err != nil {
			t.Errorf("roll the seed back: %v", err)
		}
	})
	w.leavePlanSeed(tx, kf, 2400)
	w.leavePlanSeed(tx, w.km, 2400)
	for _, table := range []string{"leave_records", "leave_steps"} {
		if _, err := tx.Exec(w.ctx, `ANALYZE `+table); err != nil {
			t.Fatalf("ANALYZE %s: %v", table, err)
		}
	}
	columns := map[string][]string{}
	rows, err := tx.Query(w.ctx, `SELECT c.relname::text, array_agg(a.attname::text ORDER BY k.ord)
	                                       FROM pg_catalog.pg_index AS i
	                                       JOIN pg_catalog.pg_class AS c ON c.oid = i.indexrelid
	                                       CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
	                                       JOIN pg_catalog.pg_attribute AS a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
	                                      WHERE i.indrelid = 'public.leave_records'::regclass
	                                      GROUP BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		var cols []string
		if err := rows.Scan(&name, &cols); err != nil {
			t.Fatal(err)
		}
		columns[name] = cols
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(columns["leave_records_tenant_start_idx"], []string{"tenant_id", "start_date", "id"}) {
		t.Fatalf("PREMISE: leave_records' indexes %v hold no (tenant_id, start_date, id) -- 00175 not applied", columns)
	}

	sql := leaveSQL(t, "listApprovedLeaveForAPI")
	for _, line := range []string{
		"  AND r.start_date >= $2::date\n",
		"  AND r.start_date <= $3::date\n",
		"  AND r.end_date >= $4::date\n",
		"  AND (r.start_date, r.id) > ($5::date, $6::uuid)\n",
	} {
		if strings.Count(sql, line) != 1 {
			t.Fatalf("PREMISE: the shipped statement has no single %q -- the window and the cursor bare (§6):\n%s", line, sql)
		}
	}
	// The period 2027-03-01..2027-03-31; its floor is 365 days before (leave.APIFloor). Page size 501: the handler's
	// default 500 and the one row past it that says hasMore.
	const types = "uuid, date, date, date, date, uuid, integer"
	type read struct{ name, args string }
	reads := []read{
		{"first page", fmt.Sprintf("'%s', '2026-03-01', '2027-03-31', '2027-03-01', '2026-03-01', '00000000-0000-0000-0000-000000000000', 501", kf.id)},
		{"from a cursor", fmt.Sprintf("'%s', '2026-03-01', '2027-03-31', '2027-03-01', '2027-03-15', '80000000-0000-0000-0000-000000000000', 501", kf.id)},
	}

	// From here on the transaction is tappa_app's in KF's context, as WithTenant's is.
	for _, s := range []string{`SELECT set_config('app.tenant_id', '` + kf.id.String() + `', true)`, `SET LOCAL ROLE tappa_app`, `SET LOCAL jit = off`} {
		if _, err := tx.Exec(w.ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	explain := func(t *testing.T, r read, mode string) (string, any) {
		t.Helper()
		var text strings.Builder
		var plan []byte
		ctx := w.ctx
		// Each measurement in a savepoint of its own: a failed one is rolled back alone and the next still runs.
		sp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := func(tx pgx.Tx) error {
			for _, s := range []string{`SET LOCAL plan_cache_mode = ` + mode, `PREPARE m1745_plan(` + types + `) AS ` + sql} {
				if _, err := tx.Exec(ctx, s); err != nil {
					return fmt.Errorf("%s: %w", s, err)
				}
			}
			lines, err := tx.Query(ctx, `EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) EXECUTE m1745_plan(`+r.args+`)`)
			if err != nil {
				return err
			}
			got, err := pgx.CollectRows(lines, pgx.RowTo[string])
			if err != nil {
				return err
			}
			text.WriteString(strings.Join(got, "\n"))
			if err := tx.QueryRow(ctx, `EXPLAIN (FORMAT JSON) EXECUTE m1745_plan(`+r.args+`)`).Scan(&plan); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `DEALLOCATE m1745_plan`)
			return err
		}(sp); err != nil {
			if rerr := sp.Rollback(ctx); rerr != nil {
				t.Errorf("roll the measurement back: %v", rerr)
			}
			t.Fatal(err)
		}
		if err := sp.Commit(ctx); err != nil { // RELEASE: the savepoint ends, the outer transaction goes on
			t.Fatal(err)
		}
		var doc any
		if err := json.Unmarshal(plan, &doc); err != nil {
			t.Fatal(err)
		}
		return text.String(), doc
	}

	for _, r := range reads {
		for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
			t.Run(r.name+"/"+mode, func(t *testing.T) {
				text, doc := explain(t, r, mode)
				v := leaveVerdictOf(doc, columns)
				t.Logf("choice 8 -- the shipped statement, the %s read, %s: %+v\n%s", r.name, mode, v, text)
				if !v.RangeIndexed || v.RangeFiltered {
					t.Errorf("the shipped %s read, %s: the start_date range is no index condition on equality-led columns (or is a filter): %+v\n%s", r.name, mode, v, text)
				}
				if !v.CursorIndexed {
					t.Logf("choice 8 -- named cost: the %s read's %s carries the cursor as a filter (index %s)", r.name, mode, v.Index)
				}
			})
		}
	}
}
