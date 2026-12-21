package shifts

// bulk_db_test.go -- M17-15's copy of a week and its templates against real Postgres (the planWorld of
// fixture_db_test.go: tappa_app writes, the owner lays down the world). The label half is internal/domain/leave's and is
// measured there (leave imports shifts): here the service has no leave half, so only slices travel.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// withTrail gives the world's service an audit trail (the templates need one), keeping its clock.
func (w *planWorld) withTrail() {
	w.t.Helper()
	rec, err := audit.New(w.data)
	if err != nil {
		w.t.Fatal(err)
	}
	svc, err := New(w.data, WithTrail(rec))
	if err != nil {
		w.t.Fatal(err)
	}
	svc.now = w.svc.now
	w.svc = svc
}

func (w *planWorld) copyWeek(actor Actor, u Unit, from, to workweek.Week, mode Mode) (BulkResult, error) {
	return w.svc.CopyWeek(context.Background(), actor, CopyWeek{Unit: u, Source: from, Target: to, Mode: mode})
}

// shape is a unit's live rows of a week as "person dayOffset start-end", sorted: two weeks are the same plan when their
// shapes are equal.
func (w *planWorld) shape(u Unit, wk workweek.Week) []string {
	w.t.Helper()
	var out []string
	for _, r := range w.live(u, wk) {
		out = append(out, fmt.Sprintf("%s %d %s-%s", r.EmployeeID, offsetIn(wk, r.Day), r.Start, r.End))
	}
	slices.Sort(out)
	return out
}

// entryOf is a parent entry's kind, unit, source Monday and template.
func (w *planWorld) entryOf(id uuid.UUID) (kind string, venue uuid.UUID, source *time.Time, template *uuid.UUID) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT kind, location_id, source_monday::timestamp, template_id FROM shift_log WHERE tenant_id = $1 AND id = $2`,
			w.tenant, id).Scan(&kind, &venue, &source, &template)
	}); err != nil {
		w.t.Fatalf("read the entry: %v", err)
	}
	return kind, venue, source, template
}

// TestCopyWeekDB_TheTargetIsTheSource: a week with a split shift, a night shift and a cover person's row is copied; the
// target week is the source slice by slice (the card's first acceptance criterion), under ONE copy_week parent naming
// the source Monday, with a 'created' child per row; another unit's rows are untouched. A copy of an empty week is 400.
func TestCopyWeekDB_TheTargetIsTheSource(t *testing.T) {
	w := newPlanWorld(t)
	src, dst := w.planWeek(2), w.planWeek(3)
	cover := uuid.New()
	w.person(cover, w.venueB, "active", "", "")
	d := src.Days()
	w.mustWrite(w.unitA(), []workweek.Date{d[0], d[2]}, slice(t, "08:00", "12:00"), slice(t, "16:00", "20:00"))
	w.mustWrite(w.unitA(), []workweek.Date{d[4]}, slice(t, "22:00", "06:00"))
	if _, err := w.writeFor(cover, w.ownerActor(), w.unitA(), []workweek.Date{d[1]}, slice(t, "10:00", "18:00")); err != nil {
		t.Fatalf("PREMISE: the cover row: %v", err)
	}
	w.mustWrite(w.unitB(), []workweek.Date{dst.Days()[3]}, slice(t, "09:00", "10:00"))
	otherBefore := w.shape(w.unitB(), dst)

	got, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, ModeCheck)
	if err != nil {
		t.Fatalf("the copy: %v", err)
	}
	if want := w.shape(w.unitA(), src); !slices.Equal(w.shape(w.unitA(), dst), want) {
		t.Errorf("the target week %v, want the source's %v", w.shape(w.unitA(), dst), want)
	}
	if got.Created != 4 || got.Updated != 0 || got.Skipped != 0 || len(got.Conflicts) != 0 || got.LabelsWithheld {
		t.Errorf("the result %+v, want 4 days created (two split days, the night, the cover day)", got)
	}
	kind, venue, source, template := w.entryOf(got.Entry)
	if kind != LogCopyWeek || venue != w.venueA || source == nil || workweek.DateIn(*source, time.UTC) != src.Monday() || template != nil {
		t.Errorf("the parent is %s at %s from %v (template %v), want copy_week at A from %s", kind, venue, source, template, src.Monday())
	}
	if created, removed := w.children(got.Entry); created != 6 || removed != 0 {
		t.Errorf("the parent has %d created and %d removed children, want 6 and 0", created, removed)
	}
	if !slices.Equal(w.shape(w.unitB(), dst), otherBefore) {
		t.Error("the copy changed another unit's rows")
	}

	rows, entries := w.counts()
	_, err = w.copyWeek(w.ownerActor(), w.unitA(), w.planWeek(5), w.planWeek(6), ModeOverwrite)
	wantErr(t, err, ErrEmptySource, "an empty week")
	w.unchanged(rows, entries, "the empty copy")
	_, err = w.copyWeek(w.ownerActor(), w.unitA(), src, src, ModeCheck)
	wantErr(t, err, ErrInvalid, "a week onto itself")
}

// TestCopyWeekDB_TheModes: the target already holds this unit's row of the person on Tuesday, and another unit's row on
// Wednesday that does not clash. check writes nothing and names Tuesday and the person; skip writes every other day
// (Tuesday's row stays as it was); overwrite replaces Tuesday. The three numbers are right in each, and the other
// unit's row never changes.
func TestCopyWeekDB_TheModes(t *testing.T) {
	for _, mode := range []Mode{ModeCheck, ModeSkip, ModeOverwrite} {
		t.Run(string(mode), func(t *testing.T) {
			w := newPlanWorld(t)
			src, dst := w.planWeek(2), w.planWeek(3)
			s, d := src.Days(), dst.Days()
			w.mustWrite(w.unitA(), []workweek.Date{s[0], s[1], s[2]}, slice(t, "09:00", "13:00"))
			held := w.mustWrite(w.unitA(), []workweek.Date{d[1]}, slice(t, "14:00", "15:00"))
			other := w.mustWrite(w.unitB(), []workweek.Date{d[2]}, slice(t, "18:00", "20:00"))
			rows, entries := w.counts()

			got, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, mode)
			switch mode {
			case ModeCheck:
				var c *ConflictError
				if !errors.As(err, &c) || !errors.Is(err, ErrConflicts) {
					t.Fatalf("check: %v, want ErrConflicts", err)
				}
				if len(c.Conflicts) != 1 || c.Conflicts[0].Date != d[1] || !slices.Equal(c.Conflicts[0].People, []string{"Plan Person"}) {
					t.Errorf("check named %+v, want Tuesday and the person", c.Conflicts)
				}
				w.unchanged(rows, entries, "check's conflict")
				return
			case ModeSkip:
				if err != nil {
					t.Fatalf("skip: %v", err)
				}
				if got.Created != 2 || got.Updated != 0 || got.Skipped != 1 || len(got.Conflicts) != 1 {
					t.Errorf("skip: %+v, want 2 created, 1 skipped, Tuesday reported", got)
				}
				live := w.live(w.unitA(), dst)
				if len(live) != 3 || !slices.ContainsFunc(live, func(r Row) bool { return r.ID == held.Created[0] }) {
					t.Errorf("skip left %+v, want Tuesday's own row and the two copied days", live)
				}
			case ModeOverwrite:
				if err != nil {
					t.Fatalf("overwrite: %v", err)
				}
				if got.Created != 2 || got.Updated != 1 || got.Skipped != 0 {
					t.Errorf("overwrite: %+v, want 2 created, 1 updated", got)
				}
				if !slices.Equal(w.shape(w.unitA(), dst), w.shape(w.unitA(), src)) {
					t.Errorf("overwrite left %v, want the source", w.shape(w.unitA(), dst))
				}
				if _, removed := w.children(got.Entry); removed != 1 {
					t.Errorf("overwrite removed %d rows, want Tuesday's one", removed)
				}
			}
			if b := w.live(w.unitB(), dst); len(b) != 1 || b[0].ID != other.Created[0] {
				t.Errorf("another unit's row after %s: %+v", mode, b)
			}
		})
	}
}

// TestCopyWeekDB_OneViolationDropsTheWhole: a copied slice that clashes with the person's row at another unit (SH-12)
// drops the WHOLE copy in every mode -- no row, no parent, no child -- and names the person and the date (HR-REF
// §2.12/4: no half-written week). A source whose slices overlap each other is refused the same way (SH-14).
func TestCopyWeekDB_OneViolationDropsTheWhole(t *testing.T) {
	w := newPlanWorld(t)
	src, dst := w.planWeek(2), w.planWeek(3)
	s, d := src.Days(), dst.Days()
	w.mustWrite(w.unitA(), []workweek.Date{s[0], s[3]}, slice(t, "09:00", "17:00"))
	w.mustWrite(w.unitB(), []workweek.Date{d[3]}, slice(t, "16:00", "20:00"))
	rows, entries := w.counts()
	for _, mode := range []Mode{ModeCheck, ModeSkip, ModeOverwrite} {
		_, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, mode)
		var b *BulkError
		var clash *ClashError
		if !errors.As(err, &b) || !errors.As(err, &clash) || b.Date != d[3] || b.Employee != "Plan Person" || clash.Venue != "Venue B" {
			t.Errorf("%s: %v, want the person's clash on %s at Venue B", mode, err, d[3])
		}
		w.unchanged(rows, entries, "the refused copy ("+string(mode)+")")
	}

	// SH-14 in the source: an owner's two overlapping rows of one day (laid down outside the editor).
	w2 := newPlanWorld(t)
	src2 := w2.planWeek(2)
	w2.mustWrite(w2.unitA(), []workweek.Date{src2.Monday()}, slice(t, "09:00", "13:00"))
	w2.ownerRow(w2.employee, w2.venueA, src2.Monday(), "12:00", "14:00")
	rows, entries = w2.counts()
	_, err := w2.copyWeek(w2.ownerActor(), w2.unitA(), src2, w2.planWeek(3), ModeOverwrite)
	var b *BulkError
	if !errors.As(err, &b) || !errors.Is(err, ErrSelfOverlap) || b.Date != w2.planWeek(3).Monday() {
		t.Errorf("an overlapping source: %v, want ErrSelfOverlap naming the target Monday", err)
	}
	w2.unchanged(rows, entries, "the overlapping source's copy")
}

// ownerRow lays down one planned row with its parent and 'created' child through the owner connection (00142's actor
// and lock belts bind tappa_app alone): a source the editor would not write.
func (w *planWorld) ownerRow(person, venue uuid.UUID, d workweek.Date, start, end string) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		var parent, row uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, created_by) VALUES ($1, 'replace_days', $2, $3) RETURNING id`,
			w.tenant, venue, w.owner).Scan(&parent); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, work_date, start_time, end_time, created_by)
		                            VALUES ($1, $2, $3, $4, $5::time, $6::time, $7) RETURNING id`,
			w.tenant, person, venue, pgDay(d), start, end, w.owner).Scan(&row); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, shift_id, created_by) VALUES ($1, $2, 'created', $3, $4, $5)`,
			w.tenant, parent, venue, row, w.owner)
		return err
	}); err != nil {
		w.t.Fatalf("fixture row: %v", err)
	}
}

// TestCopyWeekDB_TheLocks: a locked TARGET is 403 (the Go gate, measured with the service's clock) and nothing is
// written; Copy to next measures the next week's lock, so a LOCKED SOURCE copies (reading a locked week is free --
// HR-REF §2.5). The source is moved into the past by the service's clock alone: the database's belts read their own.
func TestCopyWeekDB_TheLocks(t *testing.T) {
	w := newPlanWorld(t)
	src, dst := w.planWeek(2), w.planWeek(3)
	w.mustWrite(w.unitA(), []workweek.Date{src.Monday()}, slice(t, "09:00", "17:00"))
	rows, entries := w.counts()

	w.svc.now = func() time.Time { return dst.LockInstant(w.zone) }
	_, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, ModeOverwrite)
	wantErr(t, err, ErrWeekLocked, "a locked target")
	w.unchanged(rows, entries, "the locked target")

	w.svc.now = func() time.Time { return src.LockInstant(w.zone).Add(time.Hour) }
	if _, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, ModeCheck); err != nil {
		t.Errorf("a locked source onto an open week: %v, want it copied", err)
	}
	w.svc.now = time.Now
}

// TestCopyWeekDB_ThePeople: the source's membership is its own week's (a person moved to another unit after it is still
// copied -- the rows are the unit's), and a person who cannot be planned on a target date has that date SKIPPED, not
// refused: an archived person's days, and a person whose employment ends mid-week, after the end.
func TestCopyWeekDB_ThePeople(t *testing.T) {
	w := newPlanWorld(t)
	src, dst := w.planWeek(2), w.planWeek(3)
	s, d := src.Days(), dst.Days()
	moved, leaving, archived := uuid.New(), uuid.New(), uuid.New()
	w.person(moved, w.venueA, "active", "", "")
	w.home(moved, w.unitA(), src.Monday().AddDays(-70))
	w.home(moved, w.unitB(), dst.Monday())
	w.person(leaving, w.venueA, "active", "", d[1].String())
	w.person(archived, w.venueA, "active", "", "")
	for _, p := range []uuid.UUID{moved, leaving, archived} {
		if _, err := w.writeFor(p, w.ownerActor(), w.unitA(), []workweek.Date{s[0], s[1], s[2]}, slice(t, "09:00", "17:00")); err != nil {
			t.Fatalf("PREMISE: %v", err)
		}
	}
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE tenant_id = $1 AND id = $2`, w.tenant, archived)
		return err
	}); err != nil {
		t.Fatalf("archive: %v", err)
	}

	got, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, ModeCheck)
	if err != nil {
		t.Fatalf("the copy: %v", err)
	}
	if got.Created != 5 || got.Skipped != 4 {
		t.Errorf("the result %+v, want 5 created (moved x3, leaving x2) and 4 skipped (archived x3, leaving's Wednesday)", got)
	}
	perPerson := map[uuid.UUID]int{}
	for _, r := range w.live(w.unitA(), dst) {
		perPerson[r.EmployeeID]++
	}
	if perPerson[moved] != 3 || perPerson[leaving] != 2 || perPerson[archived] != 0 {
		t.Errorf("the target's rows per person %v, want moved 3, leaving 2, archived 0", perPerson)
	}
}

// TestCopyWeekDB_TheScope: a branch manager of B copies A's week -- the same answer as a unit that does not exist; of
// A's own, the copy is theirs (the write is the unit's, not the person's: a cover person's row is copied too).
func TestCopyWeekDB_TheScope(t *testing.T) {
	w := newPlanWorld(t)
	src, dst := w.planWeek(2), w.planWeek(3)
	branchA, branchB := uuid.New(), uuid.New()
	w.admin(branchA, "manager", "locations", w.venueA)
	w.admin(branchB, "manager", "locations", w.venueB)
	cover := uuid.New()
	w.person(cover, w.venueB, "active", "", "")
	w.mustWrite(w.unitA(), []workweek.Date{src.Monday()}, slice(t, "09:00", "17:00"))
	if _, err := w.writeFor(cover, w.ownerActor(), w.unitA(), []workweek.Date{src.Monday().AddDays(1)}, slice(t, "09:00", "17:00")); err != nil {
		t.Fatal(err)
	}
	rows, entries := w.counts()
	_, err := w.copyWeek(testActor{tenant: w.tenant, admin: branchB}, w.unitA(), src, dst, ModeCheck)
	wantErr(t, err, ErrUnknownUnit, "another branch's unit")
	_, err2 := w.copyWeek(testActor{tenant: w.tenant, admin: branchB}, Unit{LocationID: uuid.New()}, src, dst, ModeCheck)
	if err == nil || err2 == nil || err.Error() != err2.Error() {
		t.Errorf("out of scope %v and absent %v are not one answer", err, err2)
	}
	w.unchanged(rows, entries, "the out-of-scope copy")
	got, err := w.copyWeek(testActor{tenant: w.tenant, admin: branchA}, w.unitA(), src, dst, ModeCheck)
	if err != nil || got.Created != 2 {
		t.Errorf("A's manager copying A: %+v, %v; want both rows (the cover person's too)", got, err)
	}
}

// TestTemplateDB_SaveListApplyDelete: a week is saved (the name trimmed), listed with its slot counts and week, applied
// onto another week (the target is the source slice by slice, under an apply_template parent naming THIS template and
// ITS unit), then deleted. The name is unique among the unit's live templates whatever its case (409), a deleted
// template's name is free again, and each save and deletion is one audit row that does not carry the name.
func TestTemplateDB_SaveListApplyDelete(t *testing.T) {
	w := newPlanWorld(t)
	w.withTrail()
	src, dst := w.planWeek(2), w.planWeek(4)
	d := src.Days()
	w.mustWrite(w.unitA(), []workweek.Date{d[0], d[5]}, slice(t, "08:00", "12:00"), slice(t, "17:00", "23:00"))
	ctx := context.Background()

	saved, err := w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: "  Weekend Peak  "})
	if err != nil {
		t.Fatalf("the save: %v", err)
	}
	if saved.Worked != 4 || saved.Labels != 0 || saved.LabelsSkipped != 0 || saved.LabelsWithheld {
		t.Errorf("the save %+v, want 4 worked slots", saved)
	}
	_, err = w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: "weekend PEAK"})
	wantErr(t, err, ErrTemplateNameTaken, "the same name in another case")
	if _, err := w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitB(), Source: src, Name: "Weekend Peak"}); !errors.Is(err, ErrEmptySource) {
		t.Errorf("B's empty week: %v, want ErrEmptySource (the name is free at another unit, the week is not)", err)
	}
	for _, bad := range []string{"", "   ", strings.Repeat("x", MaxTemplateName+1), "tab\there"} {
		_, err := w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: bad})
		wantErr(t, err, ErrTemplateName, fmt.Sprintf("the name %q", bad))
	}

	list, err := w.svc.Templates(ctx, w.tenant, permission.ViewAll(), w.unitA())
	if err != nil || len(list) != 1 || list[0].ID != saved.ID || list[0].Name != "Weekend Peak" || list[0].Worked != 4 ||
		list[0].Source.Monday() != src.Monday() {
		t.Fatalf("the list %+v, %v; want the one template, trimmed, 4 worked slots, from %s", list, err, src.Monday())
	}

	got, err := w.svc.ApplyTemplate(ctx, w.ownerActor(), ApplyTemplate{TemplateID: saved.ID, Target: dst})
	if err != nil || got.Created != 2 {
		t.Fatalf("the application: %+v, %v; want 2 days created", got, err)
	}
	if !slices.Equal(w.shape(w.unitA(), dst), w.shape(w.unitA(), src)) {
		t.Errorf("the applied week %v, want the source's %v", w.shape(w.unitA(), dst), w.shape(w.unitA(), src))
	}
	kind, venue, _, template := w.entryOf(got.Entry)
	if kind != LogApplyTemplate || venue != w.venueA || template == nil || *template != saved.ID {
		t.Errorf("the parent is %s at %s naming %v, want apply_template at A naming the template", kind, venue, template)
	}

	if err := w.svc.DeleteTemplate(ctx, w.ownerActor(), saved.ID); err != nil {
		t.Fatalf("the deletion: %v", err)
	}
	wantErr(t, w.svc.DeleteTemplate(ctx, w.ownerActor(), saved.ID), ErrUnknownTemplate, "a second deletion")
	if _, err := w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: "WEEKEND PEAK"}); err != nil {
		t.Errorf("a deleted template's name again: %v", err)
	}

	var details []string
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT action || ' ' || detail::text FROM audit_log WHERE tenant_id = $1 AND action LIKE 'shift_template.%' ORDER BY at, id`, w.tenant)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				return err
			}
			details = append(details, s)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if len(details) != 3 || !strings.HasPrefix(details[0], ActionTemplateSaved) || !strings.HasPrefix(details[1], ActionTemplateDeleted) {
		t.Errorf("the trail %q, want saved, deleted, saved", details)
	}
	for _, d := range details {
		if strings.Contains(strings.ToLower(d), "weekend") {
			t.Errorf("an audit row carries the template's name: %s", d)
		}
	}
}

// TestTemplateDB_ADeletedTemplateIsNotApplied (the D5 hand-over, its second item): a deleted template is not applied --
// the same answer as one that never existed -- writes no row, no parent and no slot; and a template of a unit outside
// the actor's scope answers the same.
func TestTemplateDB_ADeletedTemplateIsNotApplied(t *testing.T) {
	w := newPlanWorld(t)
	w.withTrail()
	src := w.planWeek(2)
	w.mustWrite(w.unitA(), []workweek.Date{src.Monday()}, slice(t, "09:00", "17:00"))
	ctx := context.Background()
	saved, err := w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: "Gone"})
	if err != nil {
		t.Fatal(err)
	}
	branchB := uuid.New()
	w.admin(branchB, "manager", "locations", w.venueB)
	_, err = w.svc.ApplyTemplate(ctx, testActor{tenant: w.tenant, admin: branchB}, ApplyTemplate{TemplateID: saved.ID, Target: w.planWeek(3)})
	wantErr(t, err, ErrUnknownTemplate, "another branch's template")
	wantErr(t, w.svc.DeleteTemplate(ctx, testActor{tenant: w.tenant, admin: branchB}, saved.ID), ErrUnknownTemplate, "another branch deletes")

	if err := w.svc.DeleteTemplate(ctx, w.ownerActor(), saved.ID); err != nil {
		t.Fatal(err)
	}
	rows, entries := w.counts()
	slotsBefore := w.slotCount(saved.ID)
	_, err = w.svc.ApplyTemplate(ctx, w.ownerActor(), ApplyTemplate{TemplateID: saved.ID, Target: w.planWeek(3), Mode: ModeOverwrite})
	wantErr(t, err, ErrUnknownTemplate, "a deleted template")
	_, err = w.svc.ApplyTemplate(ctx, w.ownerActor(), ApplyTemplate{TemplateID: uuid.New(), Target: w.planWeek(3)})
	wantErr(t, err, ErrUnknownTemplate, "a template that never was")
	w.unchanged(rows, entries, "the deleted template's application")
	if n := w.slotCount(saved.ID); n != slotsBefore {
		t.Errorf("the deleted template has %d slots, had %d", n, slotsBefore)
	}
}

func (w *planWorld) slotCount(template uuid.UUID) int {
	w.t.Helper()
	var n int
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM shift_template_slots WHERE tenant_id = $1 AND template_id = $2`, w.tenant, template).Scan(&n)
	}); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// TestTemplateDB_TheEntryNamesTheTemplatesUnit (the D5 hand-over, its third item): InsertApplyTemplateEntry reads the
// unit from the template in the statement -- whatever the caller would name -- and writes no row for a deleted template.
func TestTemplateDB_TheEntryNamesTheTemplatesUnit(t *testing.T) {
	w := newPlanWorld(t)
	w.withTrail()
	src := w.planWeek(2)
	w.mustWrite(w.unitB(), []workweek.Date{src.Monday()}, slice(t, "09:00", "17:00"))
	saved, err := w.svc.SaveTemplate(context.Background(), w.ownerActor(), SaveTemplate{Unit: w.unitB(), Source: src, Name: "B's"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := w.svc.ApplyTemplate(context.Background(), w.ownerActor(), ApplyTemplate{TemplateID: saved.ID, Target: w.planWeek(3)})
	if err != nil {
		t.Fatal(err)
	}
	if _, venue, _, template := w.entryOf(got.Entry); venue != w.venueB || template == nil || *template != saved.ID {
		t.Errorf("the entry is at %s naming %v, want B naming the template", venue, template)
	}
}

// TestTemplateSlots_HaveOneWriter (the D5 hand-over, its first item): a template's slots are written only by the
// transaction that writes the template -- the product calls InsertShiftTemplateSlot once, in SaveTemplate.
func TestTemplateSlots_HaveOneWriter(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var places []string
	for _, dir := range []string{"cmd", "internal"} {
		if err := filepath.WalkDir(filepath.Join(root, dir), func(path string, de os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if de.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "internal/store/") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if n := strings.Count(string(b), ".InsertShiftTemplateSlot("); n > 0 {
				places = append(places, fmt.Sprintf("%s x%d", filepath.ToSlash(path), n))
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(places) != 1 || !strings.HasSuffix(strings.TrimSuffix(places[0], " x1"), "internal/domain/shifts/templates.go") {
		t.Errorf("InsertShiftTemplateSlot is called at %v, want once, in templates.go (SaveTemplate)", places)
	}
	b, err := os.ReadFile("templates.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	save := strings.Index(src, "func (s *Service) SaveTemplate(")
	call := strings.Index(src, ".InsertShiftTemplateSlot(")
	next := strings.Index(src[save+1:], "\nfunc ")
	if save < 0 || call < save || (next >= 0 && call > save+1+next) {
		t.Error("the slot writer is not inside SaveTemplate")
	}
}

// TestCopyWeekDB_ThreeHundredPeople (the card's size): one copy of a 300-person unit's week (five days each, one with a
// split shift) is one transaction. It must finish inside the bound below under -race on the CI runner; the time is
// logged for the card.
func TestCopyWeekDB_ThreeHundredPeople(t *testing.T) {
	if testing.Short() {
		t.Skip("the size measurement is not a short test")
	}
	w := newPlanWorld(t)
	src, dst := w.planWeek(2), w.planWeek(3)
	people := make([]uuid.UUID, 300)
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		for i := range people {
			people[i] = uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, activated_at)
			                           VALUES ($1, $2, $3, $4, 'active', now(), now())`, people[i], w.tenant, w.venueA, fmt.Sprintf("Size %03d", i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d := src.Days()
	for _, p := range people {
		if _, err := w.writeFor(p, w.ownerActor(), w.unitA(), []workweek.Date{d[0], d[1], d[2], d[3]}, slice(t, "09:00", "17:00")); err != nil {
			t.Fatal(err)
		}
		if _, err := w.writeFor(p, w.ownerActor(), w.unitA(), []workweek.Date{d[4]}, slice(t, "08:00", "12:00"), slice(t, "16:00", "20:00")); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	got, err := w.copyWeek(w.ownerActor(), w.unitA(), src, dst, ModeCheck)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("the copy: %v", err)
	}
	t.Logf("M17-15 size: one copy of 300 people x 5 days (1800 rows) took %s", took)
	ciSummary(t, fmt.Sprintf("M17-15 size (shifts, no leave half): one copy of 300 people x 5 days (1800 rows) took %s", took.Round(time.Millisecond)))
	if got.Created != 1500 {
		t.Errorf("the copy created %d days, want 1500", got.Created)
	}
	if bound := 60 * time.Second; took > bound {
		t.Errorf("one copy of 300 people took %s, over %s", took, bound)
	}
}
