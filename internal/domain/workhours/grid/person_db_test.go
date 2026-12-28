package grid_test

import (
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/permission"
)

// TestPersonDB_TheCardsDaysReadTheLock (M17-36 choices 9, 11; Kabul 9, 10): p, homed at A, with 180 minutes at A and
// 120 at B on Tuesday. Head office locks A's week, then p makes a late pair at A on Thursday. In head office's view
// Tuesday is the lock's 300 (unit + elsewhere) and Thursday, which the snapshot does not hold as a day, is the lock's
// 0 -- both locked; the card's total is the grid's unit total plus its elsewhere. In A's branch view the same days and
// minutes, and B's pair keeps its minutes and B's name but no times.
func TestPersonDB_TheCardsDaysReadTheLock(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	w.tap(p, w.a, 1, 9, "in")
	w.tap(p, w.a, 1, 12, "out")
	w.tap(p, w.b, 1, 13, "in")
	w.tap(p, w.b, 1, 15, "out")
	unit := tenant.Unit{LocationID: w.a}
	gridLockWait(t, "PREMISE: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	w.tap(p, w.a, 3, 9, "in")
	w.tap(p, w.a, 3, 10, "out")
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, g, p)
	tue, thu := w.week.Monday().AddDays(1), w.week.Monday().AddDays(3)
	for _, tc := range []struct {
		name   string
		view   permission.View
		masked int
	}{{"head office", permission.ViewAll(), 0}, {"the A branch", permission.ViewOf(w.a), 1}} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := svc.Person(w.ctx, workhours.PersonQuery{TenantID: w.tenant, EmployeeID: p, Range: w.week.Range(), View: tc.view})
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Days) != 2 || d.Days[0].Date != tue || d.Days[1].Date != thu {
				t.Fatalf("days %+v, want Tuesday and Thursday", d.Days)
			}
			if x := d.Days[0]; !x.Locked || x.Minutes != 300 || len(x.Pairs) != 2 || strings.Join(x.Areas, ",") != "m17-34 A,m17-34 B" {
				t.Errorf("Tuesday %+v, want locked at 300 with two pairs at A and B", x)
			}
			if x := d.Days[1]; !x.Locked || x.Minutes != 0 || len(x.Pairs) != 1 {
				t.Errorf("Thursday %+v, want locked at the lock's 0 with its live pair", x)
			}
			masked := 0
			for _, pr := range d.Days[0].Pairs {
				if pr.Masked {
					masked++
					if !pr.In.IsZero() || pr.Minutes != 120 {
						t.Errorf("the masked pair %+v, want no times and its 120 minutes", pr)
					}
				}
			}
			if masked != tc.masked {
				t.Errorf("masked pairs %d, want %d", masked, tc.masked)
			}
			if d.Total != row.Total+row.ElsewhereTotal || d.Total != 300 {
				t.Errorf("the card's total %d, the grid's %d + %d elsewhere", d.Total, row.Total, row.ElsewhereTotal)
			}
			// The day modal's person mode (choice 9) on the same days: "Worked" is the card row's figure and the lock is
			// the home unit's; A's branch reads B as a sentence, never its rows.
			for _, card := range d.Days {
				m, err := svc.Day(w.ctx, workhours.DayQuery{GridQuery: workhours.GridQuery{TenantID: w.tenant, View: tc.view},
					EmployeeID: p, Day: card.Date, Mode: workhours.DayPerson})
				if err != nil {
					t.Fatal(err)
				}
				if m.Worked != card.Minutes || !m.Locked || m.Zone == nil || m.Row.Name == "" {
					t.Errorf("%s in the person mode: worked %d locked %v, want the card's %d, locked", card.Date, m.Worked, m.Locked, card.Minutes)
				}
				if card.Date == tue && (len(m.Hidden) != tc.masked || (tc.masked == 1 && m.Hidden[0].Minutes != 120)) {
					t.Errorf("Tuesday's sentences %+v, want %d (B's 120 minutes for the branch)", m.Hidden, tc.masked)
				}
			}
		})
	}
}
