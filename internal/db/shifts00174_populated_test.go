package db

// shifts00174_populated_test.go -- 00174 (M17-44, Kabul 14) walked Down and Up again over a POPULATED plan: the
// coordinator's rule (2026-12-25) that a migration is proven on an empty and on a populated database. The empty half is
// CI's `make migrate`, which runs the whole chain before `make seed`. TestShifts00174_ThePeriodIndexGoesBack walks the
// index on CI's database, but the seed holds no plan row (test/fixtures/seed.sql) and that test asks for none, so the
// rows under it are whatever other packages happened to commit. This test plants a plan first and makes it a PREMISE.
// 00174 is one non-unique btree, so no row can make its build fail. What is proven is that the Down and the Up leave
// the plan's rows as they were and that the index comes back whole (valid, ready) over them.

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// planPopulatedSlices are the CONTROL plan's slices, as day offsets from the Monday of an open week. There are three
// days and five slices, and they include the plan's two night shapes: one past midnight (22:00-06:00, shiftplan's
// +1440) and one ending at 00:00 (1440).
var planPopulatedSlices = []struct {
	day        int
	start, end string
}{
	{0, "09:00", "13:00"}, {0, "14:00", "18:00"},
	{1, "08:00", "12:00"}, {1, "22:00", "06:00"},
	{2, "16:00", "00:00"},
}

// TestShifts00174_TheIndexGoesBackOverAPopulatedPlan: with planned_shifts and shift_log locked before any read, one
// replace write plants the CONTROL plan (a parent entry, five slices, each with its 'created' child). The PREMISE is
// that the business's plan holds the five rows and the whole table more than none. 00174's Down then drops the index,
// and its Up builds it again over those rows. The row counts (the business's and the whole table's) and the CONTROL's
// to_jsonb (plan and log) are byte for byte what they were after the Down and again after the Up. After the Up the
// index's definition, valid and ready flags are HEAD's.
func TestShifts00174_TheIndexGoesBackOverAPopulatedPlan(t *testing.T) {
	ctx, tx := opTx(t)
	// Before any snapshot (lockForDowns says why; CLAUDE.md §6's shared database). The Down's DROP INDEX takes
	// planned_shifts' ACCESS EXCLUSIVE lock anyway. With shift_log held too, no other package's replace-day lands
	// between the counts, so the whole-table count is a fact and not a race.
	lockForDowns(t, ctx, tx, []string{"planned_shifts", "shift_log"})

	w := planNewWorld(t, ctx, tx)
	monday := planWeek(t, 2).Monday() // an open week: the plan lock refuses none of it
	var parent uuid.UUID
	if err := tx.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner).Scan(&parent); err != nil {
		t.Fatalf("PREMISE: the CONTROL's parent entry: %v", err)
	}
	for _, s := range planPopulatedSlices {
		var shift uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
		                            VALUES ($1, $2, $3, NULL, $4::date, $5::time, $6::time, $7) RETURNING id`,
			w.tenant, w.employee, w.venue, monday.AddDays(s.day).String(), s.start, s.end, w.owner).Scan(&shift); err != nil {
			t.Fatalf("PREMISE: the CONTROL's slice %s %s-%s: %v", monday.AddDays(s.day), s.start, s.end, err)
		}
		aiExec(t, ctx, tx, planChildSQL, w.tenant, parent, "created", w.venue, nil, shift, w.owner)
	}
	// The plan's three constraint triggers are deferred to COMMIT (planned_shifts_carry_a_created_entry, 00142; the
	// week's lock on both tables, 00143), so the writes above leave trigger events pending on planned_shifts, and CREATE
	// INDEX refuses a table with pending events (55006, measured in CI on this test's first run). goose's transaction
	// starts with none, so these three are fired here, as a commit would fire them; naming them leaves every other
	// deferred check of the world's fixtures where it was. The CONTROL passes the checks it would meet at COMMIT, too.
	aiExec(t, ctx, tx, `SET CONSTRAINTS planned_shifts_carry_a_created_entry, planned_shifts_week_is_still_open,
	                    shift_log_week_is_still_open IMMEDIATE`)

	counts := func() [2]int64 {
		t.Helper()
		return [2]int64{
			opInt(t, ctx, tx, `SELECT count(*) FROM public.planned_shifts WHERE tenant_id = $1`, w.tenant),
			opInt(t, ctx, tx, `SELECT count(*) FROM public.planned_shifts`),
		}
	}
	control := func() string {
		t.Helper()
		return fvStr(t, ctx, tx, `SELECT jsonb_build_object(
			'plan', (SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM public.planned_shifts AS p WHERE p.tenant_id = $1),
			'log',  (SELECT jsonb_agg(to_jsonb(l) ORDER BY l.id) FROM public.shift_log AS l WHERE l.tenant_id = $1))::text`, w.tenant)
	}
	index := func() string {
		t.Helper()
		return fvStr(t, ctx, tx, `SELECT coalesce((SELECT pg_get_indexdef(i.indexrelid) || ' valid=' || i.indisvalid::text || ' ready=' || i.indisready::text
		                                             FROM pg_index AS i WHERE i.indexrelid = to_regclass('public.planned_shifts_tenant_date_idx')), '')`)
	}

	before := counts()
	if before[0] != int64(len(planPopulatedSlices)) || before[1] == 0 {
		t.Fatalf("PREMISE: the plan holds %d rows of the CONTROL (want %d) and %d in all (want more than none)",
			before[0], len(planPopulatedSlices), before[1])
	}
	controlBefore := control()
	if !strings.Contains(controlBefore, `"start_time": "22:00:00"`) || !strings.Contains(controlBefore, `"end_time": "00:00:00"`) {
		t.Fatalf("PREMISE: the CONTROL holds no night slice: %s", controlBefore)
	}
	head := index()
	if !strings.Contains(head, "ON public.planned_shifts USING btree (tenant_id, work_date, start_time, id) valid=true ready=true") {
		t.Fatalf("PREMISE: at HEAD the period index is %q", head)
	}

	// The lock is held, so the sections run once: a 55P03 here would be a FINDING, not something to retry.
	up, down := opMigrationSections(t, planDayIndexFile)
	opRunSection(t, ctx, tx, down, "00174 Down over the populated plan")
	if got := index(); got != "" {
		t.Errorf("after the Down the period index is %q, want none", got)
	}
	if got := counts(); got != before {
		t.Errorf("after the Down the plan holds %v rows (the CONTROL's, all), want %v", got, before)
	}
	if got := control(); got != controlBefore {
		t.Errorf("CONTROL: the Down changed the planted rows:\n %s\nwant\n %s", got, controlBefore)
	}

	opRunSection(t, ctx, tx, up, "00174 Up over the populated plan")
	if got := index(); got != head {
		t.Errorf("after the Up the period index is %q, want HEAD's %q", got, head)
	}
	if got := counts(); got != before {
		t.Errorf("after the Up the plan holds %v rows (the CONTROL's, all), want %v", got, before)
	}
	if got := control(); got != controlBefore {
		t.Errorf("CONTROL: the Up changed the planted rows:\n %s\nwant\n %s", got, controlBefore)
	}
}
