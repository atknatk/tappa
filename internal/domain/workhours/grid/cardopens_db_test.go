package grid_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_HeadOfficeLinksACardWithNoProfileVenue: a row's card link is tenant.CardOpensIn over the profile venue,
// the card route's own predicate -- head office's view links a home person with no profile venue (an API-managed row,
// 00037), whose card it opens; a branch's view still does not. Every other row's link and every figure stay as they
// were: the profiled home person links in both views, the visitor homed at B links in head office's view alone.
func TestGridDB_HeadOfficeLinksACardWithNoProfileVenue(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	p, visitor := w.person(w.a), w.person(w.b)
	bare := uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, external_ref, full_name, status, invited_at) VALUES ($1, $2, NULL, $3, 'M17-34 Bare', 'active', now())`,
		bare, w.tenant, "wh-card-"+bare.String()[:12])
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		w.tenant, bare, w.a, w.week.Monday().AddDays(-56).String())
	for _, id := range []uuid.UUID{p, bare, visitor} {
		w.tap(id, w.a, 2, 9, "in")
		w.tap(id, w.a, 2, 13, "out")
	}
	profile := map[uuid.UUID]*uuid.UUID{p: &w.a, bare: nil, visitor: &w.b}
	unit := tenant.Unit{LocationID: w.a}
	read := func(view permission.View) workhours.Grid {
		t.Helper()
		g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: view, CardView: view})
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Rows) != 3 {
			t.Fatalf("%d rows, want 3", len(g.Rows))
		}
		return g
	}
	head, branch := read(permission.ViewAll()), read(permission.ViewOf(w.a))
	tests := []struct {
		name string
		g    workhours.Grid
		id   uuid.UUID
		want bool
	}{
		{"head office, no profile venue", head, bare, true},
		{"head office, profile at A", head, p, true},
		{"head office, visitor homed at B", head, visitor, true},
		{"branch A, no profile venue", branch, bare, false},
		{"branch A, profile at A", branch, p, true},
		{"branch A, visitor homed at B", branch, visitor, false},
	}
	for _, tc := range tests {
		r := rowOf(t, tc.g, tc.id)
		if r.CardInView != tc.want {
			t.Errorf("%s: CardInView %v, want %v", tc.name, r.CardInView, tc.want)
		}
		if r.Total != 240 {
			t.Errorf("%s: total %d, want 240", tc.name, r.Total)
		}
	}
	// The link's rule is the card's own, and only head office's bare row moved: the old rule (a profile venue the view
	// shows) answers every other row the same.
	for _, c := range []struct {
		g    workhours.Grid
		view permission.View
	}{{head, permission.ViewAll()}, {branch, permission.ViewOf(w.a)}} {
		for _, r := range c.g.Rows {
			pv := profile[r.EmployeeID]
			if got := tenant.CardOpensIn(c.view, pv); r.CardInView != got {
				t.Errorf("%s: CardInView %v, CardOpensIn %v", r.EmployeeID, r.CardInView, got)
			}
			old := pv != nil && c.view.Shows(*pv)
			if moved := r.CardInView != old; moved != (c.view.All() && r.EmployeeID == bare) {
				t.Errorf("%s: CardInView %v, the old rule %v", r.EmployeeID, r.CardInView, old)
			}
		}
	}
	if rowOf(t, head, bare).Limited || rowOf(t, branch, bare).Limited {
		t.Error("a home person with no profile venue is never limited")
	}
	sameFigures(t, head, branch)
}
