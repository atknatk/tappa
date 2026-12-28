package shifts

// editor_db_test.go -- the cell editor's read and the cover search (M17-17) against REAL Postgres, as tappa_app: the
// cell's own slices and the person's rows at other units, who the editor opens for, and what the search finds -- the
// grid's people left out, the deactivated left out, at most twenty, the LIKE wildcards literal.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// name renames a fixture person.
func (w *planWorld) name(id uuid.UUID, fullName string) {
	w.t.Helper()
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE employees SET full_name = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, id, fullName)
		return err
	}); err != nil {
		w.t.Fatalf("fixture name: %v", err)
	}
}

func (w *planWorld) editor(u Unit, wk workweek.Week, who uuid.UUID, view permission.View) (Editor, error) {
	return w.svc.Editor(context.Background(), EditorQuery{TenantID: w.tenant, Unit: u, Week: wk, EmployeeID: who, View: view}, w.gridUnit(u))
}

// TestEditorDB_TheCellAndTheOtherUnits: the editor carries this unit's slices by day and the person's rows at the
// other units of the week, named by venue. Q85 (a)'s boundary: rows at either unit on the previous week's Sunday and
// the next week's Monday are not the week's.
func TestEditorDB_TheCellAndTheOtherUnits(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(3)
	mon := wk.Monday()
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	w.mustWrite(w.unitA(), []workweek.Date{mon}, slice(t, "09:00", "12:00"), slice(t, "13:00", "17:00"))
	w.mustWrite(w.unitB(), []workweek.Date{mon.AddDays(1)}, slice(t, "10:00", "14:00"))
	for _, d := range []workweek.Date{mon.AddDays(-1), mon.AddDays(7)} {
		w.mustWrite(w.unitA(), []workweek.Date{d}, slice(t, "06:00", "07:00"))
		w.mustWrite(w.unitB(), []workweek.Date{d}, slice(t, "20:00", "22:00"))
	}

	got, err := w.editor(w.unitA(), wk, w.employee, permission.ViewAll())
	if err != nil {
		t.Fatalf("the editor: %v", err)
	}
	if got.Name != "Plan Person" || got.Limited || got.Days[0] != mon {
		t.Errorf("the editor's person: %+v", got)
	}
	if len(got.Shifts[0]) != 2 || got.Shifts[0][0].Start.String() != "09:00" || got.Shifts[0][1].End.String() != "17:00" {
		t.Errorf("Monday's slices: %v", got.Shifts[0])
	}
	if len(got.Shifts[1]) != 0 {
		t.Errorf("Tuesday at A: %v, want none (the row is B's)", got.Shifts[1])
	}
	if len(got.Others) != 1 || got.Others[0].Venue != "Venue B" || got.Others[0].Day != mon.AddDays(1) || got.Others[0].Start.String() != "10:00" {
		t.Errorf("the other units: %+v, want B's Tuesday row", got.Others)
	}
}

// TestEditorDB_APersonOffTheGridIsUnknown: the editor opens for the grid's people only -- the unit's home staff and
// the people with a row in it. Someone homed elsewhere with no row here, and an id that is no one, are one answer.
func TestEditorDB_APersonOffTheGridIsUnknown(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	elsewhere := uuid.New()
	w.person(elsewhere, w.venueB, "active", "", "")
	w.home(elsewhere, w.unitB(), wk.Prev().Monday())
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	if _, err := w.editor(w.unitA(), wk, w.employee, permission.ViewAll()); err != nil {
		t.Fatalf("CONTROL: the home person: %v", err)
	}
	for name, who := range map[string]uuid.UUID{"homed elsewhere": elsewhere, "no one": uuid.New()} {
		if _, err := w.editor(w.unitA(), wk, who, permission.ViewAll()); !errors.Is(err, ErrUnknownPerson) {
			t.Errorf("%s: %v, want ErrUnknownPerson", name, err)
		}
	}
	if _, err := w.editor(w.unitA(), wk, w.employee, permission.ViewOf(w.venueB)); !errors.Is(err, ErrInvalid) {
		t.Errorf("a unit outside the view: %v, want ErrInvalid", err)
	}
}

func (w *planWorld) search(u Unit, wk workweek.Week, q string) []CoverPerson {
	w.t.Helper()
	got, err := w.svc.CoverSearch(context.Background(), w.tenant, u, wk, q)
	if err != nil {
		w.t.Fatalf("search %q: %v", q, err)
	}
	return got
}

func coverIDs(people []CoverPerson) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for _, p := range people {
		out[p.ID] = true
	}
	return out
}

// TestCoverSearchDB_TheGridsPeopleAreLeftOut: the unit's home staff and its visitors are not offered; someone homed
// elsewhere is, with the three fields; a deactivated person is not.
func TestCoverSearchDB_TheGridsPeopleAreLeftOut(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := wk.Monday()
	cover, visitor, gone := uuid.New(), uuid.New(), uuid.New()
	w.person(cover, w.venueB, "active", "", "")
	w.person(visitor, w.venueB, "active", "", "")
	w.person(gone, w.venueB, "deactivated", "", "")
	for _, p := range []uuid.UUID{cover, visitor, gone} {
		w.home(p, w.unitB(), wk.Prev().Monday())
	}
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	w.exec(`UPDATE employees SET employee_code = 'C-7', department_id = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, cover, w.depB)
	if _, err := w.writeFor(visitor, w.ownerActor(), w.unitA(), []workweek.Date{mon}, slice(t, "10:00", "18:00")); err != nil {
		t.Fatalf("PREMISE: the visitor's row: %v", err)
	}

	got := w.search(w.unitA(), wk, "plan person")
	ids := coverIDs(got)
	if !ids[cover] || ids[w.employee] || ids[visitor] || ids[gone] || len(got) != 1 {
		t.Fatalf("search at A: %+v; want only the person homed at B with no row at A", got)
	}
	if p := got[0]; p.Name != "Plan Person" || p.Code != "C-7" || p.Department != "Kitchen B" {
		t.Errorf("the result's three fields: %+v", p)
	}
	if !coverIDs(w.search(w.unitA(), wk, "c-7"))[cover] || !coverIDs(w.search(w.unitA(), wk, "KITCHEN b"))[cover] {
		t.Error("the code and the department do not find the person")
	}
	// CONTROL: at B the same people are B's grid, and A's home person is the cover.
	if at := coverIDs(w.search(w.unitB(), wk, "plan person")); !at[w.employee] || at[cover] {
		t.Errorf("search at B: %v, want A's home person and not B's", at)
	}
}

// TestCoverSearchDB_AtMostTwentyAndTheWildcardsAreLiteral: twenty-two matches answer twenty, in name order; "%" and
// "_" find only the names that contain them.
func TestCoverSearchDB_AtMostTwentyAndTheWildcardsAreLiteral(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	for i := range 22 {
		id := uuid.New()
		w.person(id, w.venueB, "active", "", "")
		w.name(id, fmt.Sprintf("Cover %02d", i))
	}
	percent, under := uuid.New(), uuid.New()
	w.person(percent, w.venueB, "active", "", "")
	w.name(percent, "Ninety% Cook")
	w.person(under, w.venueB, "active", "", "")
	w.name(under, "Snake_Case Cook")

	got := w.search(w.unitA(), wk, "cover")
	if len(got) != CoverSearchMax || got[0].Name != "Cover 00" || got[len(got)-1].Name != "Cover 19" {
		t.Errorf("twenty-two matches answered %d (%v ... %v), want the first twenty by name", len(got), got[0].Name, got[len(got)-1].Name)
	}
	if p := w.search(w.unitA(), wk, "%"); len(p) != 1 || p[0].ID != percent {
		t.Errorf(`"%%" found %+v, want only the name with a percent sign`, p)
	}
	if p := w.search(w.unitA(), wk, "_"); len(p) != 1 || p[0].ID != under {
		t.Errorf(`"_" found %+v, want only the name with an underscore`, p)
	}
}
