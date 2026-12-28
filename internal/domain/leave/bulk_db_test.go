package leave

// bulk_db_test.go -- M17-15's copy of a week and its templates with the real label half (M17-23's hand-over, item 8),
// against real Postgres. They live here for plan_db_test.go's reason: leave imports shifts.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// bulkPlan is plan() with an audit trail (the templates need one).
func (w *leaveWorld) bulkPlan() *shifts.Service {
	w.t.Helper()
	trail, err := audit.New(w.data)
	if err != nil {
		w.t.Fatal(err)
	}
	p, err := shifts.New(w.data, shifts.WithLabels(w.svc), shifts.WithLeave(w.svc), shifts.WithLogLabels(w.svc), shifts.WithTrail(trail))
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

// labelsFrom are person's live labels on or after d, as "code@offset-from-base".
func (w *leaveWorld) labelsFrom(person uuid.UUID, d workweek.Date) map[int]liveLabel {
	w.t.Helper()
	out := map[int]liveLabel{}
	for _, l := range w.labels(person) {
		if l.day.Compare(d) >= 0 {
			for n := 0; n < 60; n++ {
				if w.day(n) == l.day {
					out[n] = l
				}
			}
		}
	}
	return out
}

// planCounts are the business's planned rows and plan log lines.
func (w *leaveWorld) planCounts() (rows, entries int) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM planned_shifts WHERE tenant_id = $1), (SELECT count(*) FROM shift_log WHERE tenant_id = $1)`,
			w.tenant).Scan(&rows, &entries)
	}); err != nil {
		w.t.Fatal(err)
	}
	return rows, entries
}

func (w *leaveWorld) week(n int) workweek.Week { return workweek.WeekOf(w.day(7 * n)) }

// TestBulkDB_ALabelIsCopiedAsALabel (M17-23 hand-over 8): a week's slices and labels are copied -- a label as the same
// label, a planned record of the unit under the copy's parent (never a 00:00-00:00 row). A second copy in check mode
// names the three days; overwrite replaces them (the slice anew; a label already there stays) and leaves one live
// label a day.
func TestBulkDB_ALabelIsCopiedAsALabel(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToFive)
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(1)))
	w.mustPress(p, w.owner, w.employee, w.venueA, "sick", one(w.day(2)))
	ctx := context.Background()
	unitA := shifts.Unit{LocationID: w.venueA}
	cmd := shifts.CopyWeek{Unit: unitA, Source: w.week(0), Target: w.week(1)}

	got, err := p.CopyWeek(ctx, w.as(w.owner), cmd)
	if err != nil {
		t.Fatalf("the copy: %v", err)
	}
	if got.Created != 3 || got.LabelsWithheld {
		t.Errorf("the copy %+v, want 3 days created and no label withheld", got)
	}
	labels := w.labelsFrom(w.employee, w.day(7))
	if len(labels) != 2 || labels[8].code != "weekly_off" || labels[9].code != "sick" || labels[8].entry != got.Entry || labels[8].venue != w.venueA {
		t.Errorf("the target's labels %+v, want Weekly Off on Tuesday and Sick on Wednesday under the copy's entry", labels)
	}
	rows, err := p.UnitWeek(ctx, w.tenant, unitA, w.week(1))
	if err != nil || len(rows) != 1 || rows[0].Day != w.day(7) || rows[0].Start.String() != "09:00" {
		t.Errorf("the target's rows %+v, %v; want Monday's 09:00 slice alone", rows, err)
	}

	_, err = p.CopyWeek(ctx, w.as(w.owner), cmd)
	var c *shifts.ConflictError
	if !errors.As(err, &c) || len(c.Conflicts) != 3 {
		t.Fatalf("a second copy in check mode: %v, want three conflicting days", err)
	}
	cmd.Mode = shifts.ModeOverwrite
	again, err := p.CopyWeek(ctx, w.as(w.owner), cmd)
	if err != nil || again.Updated != 3 || again.Created != 0 {
		t.Fatalf("overwrite: %+v, %v; want 3 days updated", again, err)
	}
	// The same label onto a day that carries it is the arm's "unchanged": the record stays the first copy's.
	if labels := w.labelsFrom(w.employee, w.day(7)); len(labels) != 2 || labels[8].entry != got.Entry || labels[9].code != "sick" {
		t.Errorf("after overwrite %+v, want the two labels once each, still the first copy's", labels)
	}
}

// TestBulkDB_ACoverPersonsLabelIsNeverRead (M17-23 hand-over 8): a branch manager of A copies A's week, where a person
// homed at B has a slice and a label of A. The slice is copied (the row is the unit's); the label is neither read nor
// written, and the result says so with the flag alone. The owner's copy carries it.
func TestBulkDB_ACoverPersonsLabelIsNeverRead(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	cover := uuid.New()
	w.person(cover, &w.venueB, "active", "full_time", nil) // Weekly Off is a full-time label
	w.unit(cover, w.venueB, w.base.AddDays(-7*60))
	w.mustPress(p, w.owner, cover, w.venueA, "", one(w.day(0)), twoToSix)
	w.mustPress(p, w.owner, cover, w.venueA, "weekly_off", one(w.day(3)))
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(1)))
	ctx := context.Background()
	unitA := shifts.Unit{LocationID: w.venueA}

	got, err := p.CopyWeek(ctx, w.as(w.branchA), shifts.CopyWeek{Unit: unitA, Source: w.week(0), Target: w.week(1)})
	if err != nil {
		t.Fatalf("the branch's copy: %v", err)
	}
	if got.Created != 2 || !got.LabelsWithheld {
		t.Errorf("the branch's copy %+v, want 2 days (the cover slice, the employee's label) and the labels withheld", got)
	}
	if l := w.labelsFrom(cover, w.day(7)); len(l) != 0 {
		t.Errorf("the cover person's labels after the branch's copy: %+v, want none", l)
	}
	if l := w.labelsFrom(w.employee, w.day(7)); len(l) != 1 || l[8].code != "weekly_off" {
		t.Errorf("the employee's labels after the branch's copy: %+v", l)
	}

	owner, err := p.CopyWeek(ctx, w.as(w.owner), shifts.CopyWeek{Unit: unitA, Source: w.week(0), Target: w.week(2)})
	if err != nil || owner.LabelsWithheld {
		t.Fatalf("the owner's copy: %+v, %v", owner, err)
	}
	if l := w.labelsFrom(cover, w.day(14)); len(l) != 1 || l[17].code != "weekly_off" {
		t.Errorf("the cover person's labels after the owner's copy: %+v, want Thursday's Weekly Off", l)
	}
}

// TestBulkDB_ATemplateKeepsTheRestLabels (M17-23 hand-over 8): a template keeps Weekly Off and Day Off only (the other
// labels are counted as skipped); applying it writes the rest labels through the label arm, and a template person no
// longer in the actor's full view has their label slice skipped with the flag.
func TestBulkDB_ATemplateKeepsTheRestLabels(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	cover := uuid.New()
	w.person(cover, &w.venueB, "active", "full_time", nil) // Weekly Off is a full-time label
	w.unit(cover, w.venueB, w.base.AddDays(-7*60))
	w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToFive)
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(1)))
	w.mustPress(p, w.owner, w.employee, w.venueA, "sick", one(w.day(2)))
	// The cover person is on A's week through a slice (the source's people are the grid's: the home staff and the
	// people with a row of the unit).
	w.mustPress(p, w.owner, cover, w.venueA, "", one(w.day(0)), twoToSix)
	w.mustPress(p, w.owner, cover, w.venueA, "weekly_off", one(w.day(3)))
	// The cover's Sick at A: the owner's save counts it skipped; the branch's save never reads it, so its count stays
	// the employee's one -- a withheld person's labels are part of no number the branch is told.
	w.mustPress(p, w.owner, cover, w.venueA, "sick", one(w.day(4)))
	ctx := context.Background()
	unitA := shifts.Unit{LocationID: w.venueA}

	saved, err := p.SaveTemplate(ctx, w.as(w.owner), shifts.SaveTemplate{Unit: unitA, Source: w.week(0), Name: "Rest days"})
	if err != nil {
		t.Fatalf("the save: %v", err)
	}
	if saved.Worked != 2 || saved.Labels != 2 || saved.LabelsSkipped != 2 || saved.LabelsWithheld {
		t.Errorf("the owner's save %+v, want 2 worked slots, 2 rest labels, 2 labels skipped (both Sicks)", saved)
	}
	branchSave, err := p.SaveTemplate(ctx, w.as(w.branchA), shifts.SaveTemplate{Unit: unitA, Source: w.week(0), Name: "Branch"})
	if err != nil || branchSave.Worked != 2 || branchSave.Labels != 1 || branchSave.LabelsSkipped != 1 || !branchSave.LabelsWithheld {
		t.Errorf("the branch's save %+v, %v; want both slots, the employee's rest label alone, the employee's Sick skipped, the cover's withheld (its Sick uncounted)", branchSave, err)
	}

	got, err := p.ApplyTemplate(ctx, w.as(w.branchA), shifts.ApplyTemplate{TemplateID: saved.ID, Target: w.week(2)})
	if err != nil {
		t.Fatalf("the branch's application: %v", err)
	}
	if got.Created != 3 || !got.LabelsWithheld {
		t.Errorf("the branch's application %+v, want 3 days (two slices, one label) and the cover's label withheld", got)
	}
	if l := w.labelsFrom(w.employee, w.day(14)); len(l) != 1 || l[15].code != "weekly_off" || l[15].entry != got.Entry {
		t.Errorf("the employee's labels after the application %+v, want Tuesday's Weekly Off alone (no Sick)", l)
	}
	if l := w.labelsFrom(cover, w.day(14)); len(l) != 0 {
		t.Errorf("the cover person's labels after the branch's application: %+v", l)
	}
	if _, err := p.ApplyTemplate(ctx, w.as(w.owner), shifts.ApplyTemplate{TemplateID: saved.ID, Target: w.week(3)}); err != nil {
		t.Fatal(err)
	}
	if l := w.labelsFrom(cover, w.day(21)); len(l) != 1 || l[24].code != "weekly_off" {
		t.Errorf("the cover person's labels after the owner's application: %+v", l)
	}
}

// TestBulkDB_AGateRefusalDropsTheWhole (HR-REF §2.12/4; M17-23 hand-over 8): a source label the label arm refuses on
// the target (Day Off for a full-time person, laid down past the arm) drops the WHOLE copy -- the earlier person-days
// already written in the transaction too -- and answers the arm's own typed refusal, naming the person and the date.
func TestBulkDB_AGateRefusalDropsTheWhole(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToFive)
	w.planned(w.employee, "day_off", w.day(2), w.owner)
	rows, entries := w.planCounts()
	_, err := p.CopyWeek(context.Background(), w.as(w.owner), shifts.CopyWeek{Unit: shifts.Unit{LocationID: w.venueA},
		Source: w.week(0), Target: w.week(1), Mode: shifts.ModeOverwrite})
	var b *shifts.BulkError
	if !errors.As(err, &b) || planGate(err) != leaverules.ReasonNoDayOffForFullTime || b.Date != w.day(9) || b.Employee != "Leave Person" {
		t.Fatalf("a refused label in the copy: %v, want the typed gate naming the person and Wednesday", err)
	}
	if r, e := w.planCounts(); r != rows || e != entries {
		t.Errorf("the refused copy wrote: rows %d -> %d, entries %d -> %d", rows, r, entries, e)
	}
	if l := w.labelsFrom(w.employee, w.day(7)); len(l) != 0 {
		t.Errorf("the refused copy left labels: %+v", l)
	}
}
