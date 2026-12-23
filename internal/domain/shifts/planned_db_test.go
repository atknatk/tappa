package shifts

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestPlannedMinutes_IsTheGridsPlannedHours (M17-39 choice 3): the Shifts grid's Planned Hours and footer shifts are
// PlannedMinutes' own figures, person by person -- the home person's two Monday slices and a Friday night slice in A
// (8 h + 8 h, three shifts; their Tuesday in B is not A's), and a visitor's one day -- and the people filter reads only
// the people named.
func TestPlannedMinutes_IsTheGridsPlannedHours(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := wk.Monday()
	guest := uuid.New()
	w.person(guest, w.venueB, "active", "", "")
	w.home(w.employee, w.unitA(), wk.Prev().Monday())
	w.home(guest, w.unitB(), wk.Prev().Monday())
	w.mustWrite(w.unitA(), []workweek.Date{mon}, slice(t, "08:00", "12:00"), slice(t, "13:00", "17:00"))
	w.mustWrite(w.unitA(), []workweek.Date{mon.AddDays(4)}, slice(t, "22:00", "06:00"))
	w.mustWrite(w.unitB(), []workweek.Date{mon.AddDays(1)}, slice(t, "09:00", "17:00"))
	if _, err := w.writeFor(guest, w.ownerActor(), w.unitA(), []workweek.Date{mon.AddDays(2)}, slice(t, "10:00", "18:00")); err != nil {
		t.Fatalf("PREMISE: the visitor's row: %v", err)
	}

	var all, only map[uuid.UUID]UnitPlan
	err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if all, err = PlannedMinutes(ctx, q, w.tenant, w.unitA(), wk, nil); err != nil {
			return err
		}
		only, err = PlannedMinutes(ctx, q, w.tenant, w.unitA(), wk, []uuid.UUID{guest})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if p := all[w.employee]; p.Minutes != 960 || p.Shifts != 3 || len(p.Slices) != 3 {
		t.Errorf("the home person in A: %d minutes, %d shifts, %d slices; want 960, 3, 3", p.Minutes, p.Shifts, len(p.Slices))
	}
	if p := all[guest]; p.Minutes != 480 || p.Shifts != 1 {
		t.Errorf("the visitor in A: %d minutes, %d shifts; want 480, 1", p.Minutes, p.Shifts)
	}
	if len(all) != 2 {
		t.Errorf("PlannedMinutes read %d people; want the two with a row in A", len(all))
	}
	if _, ok := only[guest]; !ok || len(only) != 1 {
		t.Errorf("the filter read %d people; want the visitor alone", len(only))
	}

	people := peopleOf(w.grid(w.unitA(), wk, permission.ViewAll(), false))
	for id, p := range all {
		if g := people[id]; g.Planned != p.Minutes || g.Shifts != p.Shifts {
			t.Errorf("%v: the grid's Planned Hours %d and shifts %d are not PlannedMinutes' %d and %d", id, g.Planned, g.Shifts, p.Minutes, p.Shifts)
		}
	}
}
