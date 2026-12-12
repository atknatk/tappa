package adminauth

// preferences_db_test.go -- M17-10 (docs/plan/m17-ik.md M17-10, ADR 0052; migration 00128) against real
// Postgres, committed, on the application pool (scopeWorld): the preference reader over the product's own
// statements -- a scope that narrows after a choice falls back as the card says (one location -> that
// location; several -> no selection and every scoped read empty) and never offers the old choice; head office's
// and the owner's default is the first unit; the writer refuses a unit the reader would not offer; one
// membership's choice is its own.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// prefWorld is a scopeWorld with the preference service and a cleanup that removes the business's rows.
type prefWorld struct {
	*scopeWorld
	p *Preferences
}

func newPrefWorld(t *testing.T) *prefWorld {
	t.Helper()
	w := &prefWorld{scopeWorld: newScopeWorld(t)}
	var err error
	if w.p, err = NewPreferences(testDB(t)); err != nil {
		t.Fatal(err)
	}
	tenant := w.tenant
	t.Cleanup(func() {
		if _, err := w.owner.Exec(context.Background(), `DELETE FROM admin_preferences WHERE tenant_id = $1`, tenant); err != nil {
			t.Errorf("cleanup the preferences: %v", err)
		}
	})
	return w
}

// named is a venue of this business with a chosen name (ListPanelUnits orders venues by name).
func (w *prefWorld) named(name string) uuid.UUID { return w.namedAs(uuid.New(), name) }

// namedAs is named with a chosen id (TestPreferencesDB_TheDefaults sets ids against the names' order).
func (w *prefWorld) namedAs(id uuid.UUID, name string) uuid.UUID {
	w.t.Helper()
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, $3)`, id, w.tenant, name)
	return id
}

func (w *prefWorld) dept(venue uuid.UUID, name string) uuid.UUID {
	return w.deptAs(uuid.New(), venue, name)
}

func (w *prefWorld) deptAs(id, venue uuid.UUID, name string) uuid.UUID {
	w.t.Helper()
	w.exec(`INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, $4)`, id, w.tenant, venue, name)
	return id
}

// resolved is the Resolved Verify makes for row: its role, the scope the one reader returns, the Actor.
func (w *prefWorld) resolved(row uuid.UUID) Resolved { return w.resolvedIn(w.tenant, row) }

// resolvedIn is resolved for a membership of another business (the person's second membership).
func (w *prefWorld) resolvedIn(tenant, row uuid.UUID) Resolved {
	w.t.Helper()
	var role string
	if err := w.owner.QueryRow(context.Background(), `SELECT role FROM admin_users WHERE id = $1`, row).Scan(&role); err != nil {
		w.t.Fatal(err)
	}
	var scope permission.Scope
	if err := testDB(w.t).WithTenant(context.Background(), tenant, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		scope, e = ReadScope(ctx, tx, tenant, row)
		return e
	}); err != nil {
		w.t.Fatalf("ReadScope: %v", err)
	}
	return Resolved{TenantID: tenant, AdminUserID: row, Role: role, Scope: scope, actor: testActor(tenant, row)}
}

func (w *prefWorld) scope(row uuid.UUID, locs ...uuid.UUID) {
	w.t.Helper()
	to := permission.Scope{Mode: permission.ModeAll}
	if locs != nil {
		to = permission.Scope{Mode: permission.ModeLocations, Locations: locs}
	}
	if _, err := w.sc.Set(context.Background(), testActor(w.tenant, w.owner1), row, to); err != nil && !errors.Is(err, ErrMemberUnchanged) {
		w.t.Fatalf("Set(%v): %v", to, err)
	}
}

func (w *prefWorld) unit(r Resolved, key UnitKey) UnitChoice {
	w.t.Helper()
	got, err := w.p.Unit(context.Background(), r, key)
	if err != nil {
		w.t.Fatalf("Unit(%s): %v", key, err)
	}
	return got
}

func (w *prefWorld) stored(row uuid.UUID, key string) string {
	w.t.Helper()
	var v string
	err := w.owner.QueryRow(context.Background(), `SELECT value::text FROM admin_preferences WHERE admin_user_id = $1 AND key = $2`, row, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return v
}

func wantChoice(t *testing.T, what string, got UnitChoice, unit PanelUnit, selected, stored bool) {
	t.Helper()
	if got.Selected != selected || got.Stored != stored || (selected && !got.Unit.same(unit)) {
		t.Errorf("%s: %+v (department %v), want unit %v/%v selected=%v stored=%v", what, got, got.Unit.DepartmentID,
			unit.LocationID, unit.DepartmentID, selected, stored)
	}
}

// TestPreferencesDB_ANarrowedScopeFallsBackAndNeverOffersTheOldChoice is the card's acceptance criterion: a
// branch manager of {L1, L2} chooses a department of L2 (stored, read back); the owner narrows the scope to {L1}
// -> the reader answers L1, the default, NOT the stored choice; to {L1, L3} -> NO selection (the picker opens,
// every scoped read empty), still not the stored choice; with L2 back in scope the stored choice reads again --
// the row was never the thing that decided, the scope is. The row itself is unchanged throughout (a narrowing
// writes nothing to it). Every key reads the same way (shifts.unit, workhours.unit; panel.branch is a venue).
func TestPreferencesDB_ANarrowedScopeFallsBackAndNeverOffersTheOldChoice(t *testing.T) {
	w := newPrefWorld(t)
	ctx := context.Background()
	m := w.person(w.tenant, "manager")
	l1, l2, l3 := w.named("M17-10 L1"), w.named("M17-10 L2"), w.named("M17-10 L3")
	d2 := w.dept(l2, "M17-10 L2 Kitchen")
	w.scope(m, l1, l2)

	r := w.resolved(m)
	if err := w.p.SetUnit(ctx, r, PrefShiftsUnit, department(l2, d2)); err != nil {
		t.Fatalf("SetUnit(L2's department): %v", err)
	}
	if err := w.p.SetUnit(ctx, r, PrefWorkHoursUnit, venue(l2)); err != nil {
		t.Fatalf("SetUnit(L2): %v", err)
	}
	if err := w.p.SetUnit(ctx, r, PrefPanelBranch, venue(l2)); err != nil {
		t.Fatalf("SetUnit(branch L2): %v", err)
	}
	wantChoice(t, "the choice, in scope", w.unit(r, PrefShiftsUnit), department(l2, d2), true, true)
	wantChoice(t, "the Work Hours choice, in scope", w.unit(r, PrefWorkHoursUnit), venue(l2), true, true)
	wantChoice(t, "the branch, in scope", w.unit(r, PrefPanelBranch), venue(l2), true, true)
	before := w.stored(m, "shifts.unit")

	w.scope(m, l1)
	r = w.resolved(m)
	for _, key := range []UnitKey{PrefShiftsUnit, PrefWorkHoursUnit, PrefPanelBranch} {
		wantChoice(t, "narrowed to one location: "+string(key), w.unit(r, key), venue(l1), true, false)
	}

	w.scope(m, l1, l3)
	r = w.resolved(m)
	for _, key := range []UnitKey{PrefShiftsUnit, PrefWorkHoursUnit, PrefPanelBranch} {
		wantChoice(t, "narrowed to two other locations: "+string(key), w.unit(r, key), PanelUnit{}, false, false)
	}

	w.scope(m, l1, l2, l3)
	r = w.resolved(m)
	wantChoice(t, "L2 back in scope", w.unit(r, PrefShiftsUnit), department(l2, d2), true, true)
	if after := w.stored(m, "shifts.unit"); after != before || after == "" {
		t.Errorf("the stored row moved with the scope: %q -> %q", before, after)
	}

	// No location at all: nothing, whatever is stored.
	if err := w.execAside(`DELETE FROM admin_user_scopes WHERE admin_user_id = $1`, m); err != nil {
		t.Fatal(err)
	}
	r = w.resolved(m)
	if r.Scope.Mode != permission.ModeLocations || len(r.Scope.Locations) != 0 {
		t.Fatalf("PREMISE: the scope is %+v, want 'locations' and none", r.Scope)
	}
	wantChoice(t, "no location in scope", w.unit(r, PrefShiftsUnit), PanelUnit{}, false, false)
}

// TestPreferencesDB_TheDefaults: nothing stored, the reader answers --
//   - the owner and a head-office manager: the business's FIRST unit, ListPanelUnits' order: the venue whose
//     name sorts first, its own unit before its departments; for panel.branch the same venue;
//   - a branch manager of one location: that location's venue unit -- also when the location has departments;
//   - a branch manager of several: no selection;
//   - the owner of a business with no venue: no selection.
//
// THE ORDER IS PINNED, NOT SAMPLED (the third eye's fix round, 2026-12-12): every id runs AGAINST its name's
// order -- Alpha's venue id is the largest, the two same-named Charlie venues the smallest, Echo's department id
// larger than Zulu's -- so neither insertion order nor id order can explain a green run; and the two Charlie
// venues, each with a department, pin the id tie-break between same-named venues and that a venue's departments
// stay grouped under it. MUTATIONS (measured, red on every run of six): venues sorted by location_id before their
// name; departments sorted by department_id before their name; location_id removed from the ORDER BY.
//
// A stored value that does not parse (written by the owner: no product path writes one) reads as nothing stored.
func TestPreferencesDB_TheDefaults(t *testing.T) {
	w := newPrefWorld(t)
	// Ascending byte order (uuid's canonical text sorts as PostgreSQL's uuid comparison does).
	v := sortedIDs(uuid.New(), uuid.New(), uuid.New(), uuid.New())
	d := sortedIDs(uuid.New(), uuid.New())
	c1, c2, b, a := v[0], v[1], v[2], v[3]
	w.namedAs(c2, "M17-10 Charlie")
	w.namedAs(c1, "M17-10 Charlie")
	w.namedAs(b, "M17-10 Bravo")
	bDept := w.dept(b, "M17-10 Bravo Kitchen")
	w.namedAs(a, "M17-10 Alpha")
	aZulu, aEcho := w.deptAs(d[0], a, "M17-10 Zulu"), w.deptAs(d[1], a, "M17-10 Echo")
	// The later-sorting department name under the first Charlie: grouped under its venue, it still comes before
	// the second Charlie's.
	c1Mike, c2Lima := w.dept(c1, "M17-10 Mike"), w.dept(c2, "M17-10 Lima")
	head, one, two := w.person(w.tenant, "manager"), w.person(w.tenant, "manager"), w.person(w.tenant, "manager")
	w.scope(one, b)
	w.scope(two, a, b)

	units, err := listUnitsAs(t, w, PrefShiftsUnit)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []PanelUnit{venue(a), department(a, aEcho), department(a, aZulu), venue(b), department(b, bDept),
		venue(c1), department(c1, c1Mike), venue(c2), department(c2, c2Lima)}
	if len(units) != len(wantOrder) {
		t.Fatalf("ListPanelUnits gave %d units, want %d", len(units), len(wantOrder))
	}
	for i := range units {
		if !units[i].same(wantOrder[i]) {
			t.Fatalf("ListPanelUnits[%d] = %v/%v, want %v/%v", i, units[i].LocationID, units[i].DepartmentID, wantOrder[i].LocationID, wantOrder[i].DepartmentID)
		}
	}

	// A branch is a venue: the branch key's units are the venues alone, in the same order -- so its default can
	// never be a department, whatever order the list is given in.
	branches, err := listUnitsAs(t, w, PrefPanelBranch)
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 4 || !branches[0].same(venue(a)) || !branches[1].same(venue(b)) || !branches[2].same(venue(c1)) || !branches[3].same(venue(c2)) {
		t.Fatalf("the branch key's units are %+v, want the venues Alpha, Bravo, Charlie (the smaller id), Charlie", branches)
	}

	for _, key := range []UnitKey{PrefShiftsUnit, PrefWorkHoursUnit, PrefPanelBranch} {
		wantChoice(t, "the owner: "+string(key), w.unit(w.resolved(w.owner1), key), venue(a), true, false)
		wantChoice(t, "head office: "+string(key), w.unit(w.resolved(head), key), venue(a), true, false)
		wantChoice(t, "one location: "+string(key), w.unit(w.resolved(one), key), venue(b), true, false)
		wantChoice(t, "several locations: "+string(key), w.unit(w.resolved(two), key), PanelUnit{}, false, false)
	}

	// A value no product path writes reads as nothing stored.
	w.exec(`INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, 'shifts.unit', '{"location": "not-a-venue"}')`, w.tenant, head)
	wantChoice(t, "a malformed stored value", w.unit(w.resolved(head), PrefShiftsUnit), venue(a), true, false)

	// A business with no venue.
	empty := newPrefWorld(t)
	wantChoice(t, "the owner of a business with no venue", empty.unit(empty.resolved(empty.owner1), PrefShiftsUnit), PanelUnit{}, false, false)
}

func listUnitsAs(t *testing.T, w *prefWorld, key UnitKey) ([]PanelUnit, error) {
	t.Helper()
	var out []PanelUnit
	err := testDB(t).WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		out, e = panelUnits(ctx, store.New(tx), w.tenant, key)
		return e
	})
	return out, err
}

// TestPreferencesDB_TheWriterRefusesWhatTheReaderWouldNotOffer: a branch manager of {L1} cannot store L2, a
// department of L2, another business's venue, a department that does not exist, or a department of L1 named
// under L2 -- one answer, ErrPreferenceRefused, for all of them, and nothing written; a department as a branch
// is ErrPreferenceInvalid. The controls: L1 and its department are stored. The owner may store any unit of its
// business and none of another's.
func TestPreferencesDB_TheWriterRefusesWhatTheReaderWouldNotOffer(t *testing.T) {
	w := newPrefWorld(t)
	ctx := context.Background()
	m := w.person(w.tenant, "manager")
	l1, l2 := w.named("M17-10 One"), w.named("M17-10 Two")
	d1, d2 := w.dept(l1, "M17-10 One Bar"), w.dept(l2, "M17-10 Two Bar")
	w.scope(m, l1)
	foreign := newPrefWorld(t)
	foreignVenue := foreign.named("M17-10 Elsewhere")

	r := w.resolved(m)
	for what, u := range map[string]PanelUnit{
		"another branch":                   venue(l2),
		"another branch's department":      department(l2, d2),
		"another business's venue":         venue(foreignVenue),
		"a department that does not exist": department(l1, uuid.New()),
		"its own department under another": department(l2, d1),
	} {
		if err := w.p.SetUnit(ctx, r, PrefShiftsUnit, u); !errors.Is(err, ErrPreferenceRefused) {
			t.Errorf("SetUnit(%s) = %v, want ErrPreferenceRefused", what, err)
		}
	}
	if err := w.p.SetUnit(ctx, r, PrefPanelBranch, department(l1, d1)); !errors.Is(err, ErrPreferenceInvalid) {
		t.Errorf("SetUnit(a department as a branch) = %v, want ErrPreferenceInvalid", err)
	}
	if n := w.int(`SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1`, m); n != 0 {
		t.Fatalf("%d row(s) written by refused writes", n)
	}
	if err := w.p.SetUnit(ctx, r, PrefShiftsUnit, venue(l1)); err != nil {
		t.Fatalf("the control (its own branch): %v", err)
	}
	if err := w.p.SetUnit(ctx, r, PrefShiftsUnit, department(l1, d1)); err != nil {
		t.Fatalf("the control (its own branch's department): %v", err)
	}
	if n := w.int(`SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1`, m); n != 1 {
		t.Fatalf("%d row(s) after two writes of one key, want 1", n)
	}
	wantChoice(t, "the last write", w.unit(r, PrefShiftsUnit), department(l1, d1), true, true)

	o := w.resolved(w.owner1)
	if err := w.p.SetUnit(ctx, o, PrefWorkHoursUnit, department(l2, d2)); err != nil {
		t.Errorf("the owner storing a unit of its business: %v", err)
	}
	if err := w.p.SetUnit(ctx, o, PrefWorkHoursUnit, venue(foreignVenue)); !errors.Is(err, ErrPreferenceRefused) {
		t.Errorf("the owner storing another business's venue = %v, want ErrPreferenceRefused", err)
	}
}

// TestPreferencesDB_OneMembershipsChoiceIsItsOwn: two members of one business store different units and each
// reads its own; ONE PERSON IN TWO BUSINESSES (ADR 0031: one identity, two admin_users rows -- linked by the
// identity tests' own owner-side fixture, idWorld.linked) stores a unit in each and reads each membership's own,
// because admin_user_id is in the primary key and every read and write names the membership the Actor carries
// (never the identity); columns round-trip and are per key; a write's updated_at is the database's and moves with
// each write.
func TestPreferencesDB_OneMembershipsChoiceIsItsOwn(t *testing.T) {
	w := newPrefWorld(t)
	ctx := context.Background()
	l1, l2 := w.named("M17-10 North"), w.named("M17-10 South")
	head := w.person(w.tenant, "manager")
	o, h := w.resolved(w.owner1), w.resolved(head)
	if err := w.p.SetUnit(ctx, o, PrefShiftsUnit, venue(l2)); err != nil {
		t.Fatal(err)
	}
	if err := w.p.SetUnit(ctx, h, PrefShiftsUnit, venue(l1)); err != nil {
		t.Fatal(err)
	}
	wantChoice(t, "the owner's own", w.unit(o, PrefShiftsUnit), venue(l2), true, true)
	wantChoice(t, "the manager's own", w.unit(h, PrefShiftsUnit), venue(l1), true, true)

	// One person, two businesses: the world's identity linked to a membership row in each.
	secondCo := w.tenant2("M17-10 Second Co")
	t.Cleanup(func() {
		if _, err := w.owner.Exec(context.Background(), `DELETE FROM admin_preferences WHERE tenant_id = $1`, secondCo); err != nil {
			t.Errorf("cleanup the second business's preferences: %v", err)
		}
	})
	here, there := w.linked(w.tenant, "active", "backfill", 48*time.Hour), w.linked(secondCo, "active", "backfill", 48*time.Hour)
	if n := w.int(`SELECT count(DISTINCT identity_id) FROM admin_users WHERE id IN ($1, $2) AND identity_id IS NOT NULL`, here, there); n != 1 {
		t.Fatalf("PREMISE: the two memberships carry %d identities, want one", n)
	}
	far := uuid.New()
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-10 Second Venue')`, far, secondCo)
	rh, rt := w.resolved(here), w.resolvedIn(secondCo, there)
	if err := w.p.SetUnit(ctx, rh, PrefShiftsUnit, venue(l1)); err != nil {
		t.Fatal(err)
	}
	if err := w.p.SetUnit(ctx, rt, PrefShiftsUnit, venue(far)); err != nil {
		t.Fatal(err)
	}
	wantChoice(t, "the person's membership here", w.unit(rh, PrefShiftsUnit), venue(l1), true, true)
	wantChoice(t, "the person's membership there", w.unit(rt, PrefShiftsUnit), venue(far), true, true)
	if n := w.int(`SELECT count(*) FROM admin_preferences WHERE admin_user_id IN ($1, $2) AND key = 'shifts.unit'`, here, there); n != 2 {
		t.Errorf("%d rows for the person's two memberships, want 2 (one each)", n)
	}
	if err := w.p.SetUnit(ctx, rt, PrefShiftsUnit, venue(l1)); !errors.Is(err, ErrPreferenceRefused) {
		t.Errorf("the second membership storing the first business's venue = %v, want ErrPreferenceRefused", err)
	}

	cols := map[string]bool{"code": false, "position": true}
	if err := w.p.SetColumns(ctx, h, PrefShiftsColumns, cols); err != nil {
		t.Fatal(err)
	}
	var first time.Time
	if err := w.owner.QueryRow(ctx, `SELECT updated_at FROM admin_preferences WHERE admin_user_id = $1 AND key = 'shifts.columns'`, head).Scan(&first); err != nil {
		t.Fatal(err)
	}
	got, err := w.p.Columns(ctx, h, PrefShiftsColumns)
	if err != nil || len(got) != 2 || got["code"] || !got["position"] {
		t.Fatalf("Columns = %v (%v)", got, err)
	}
	if got, err := w.p.Columns(ctx, h, PrefWorkHoursColumns); err != nil || len(got) != 0 {
		t.Errorf("another key's columns = %v (%v), want none", got, err)
	}
	if got, err := w.p.Columns(ctx, o, PrefShiftsColumns); err != nil || len(got) != 0 {
		t.Errorf("another member's columns = %v (%v), want none", got, err)
	}
	if err := w.p.SetColumns(ctx, h, PrefShiftsColumns, map[string]bool{"code": true}); err != nil {
		t.Fatal(err)
	}
	var second time.Time
	if err := w.owner.QueryRow(ctx, `SELECT updated_at FROM admin_preferences WHERE admin_user_id = $1 AND key = 'shifts.columns'`, head).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if !second.After(first) {
		t.Errorf("updated_at did not move with the second write: %v -> %v", first, second)
	}
	if got, err := w.p.Columns(ctx, h, PrefShiftsColumns); err != nil || len(got) != 1 || !got["code"] {
		t.Errorf("the replaced map = %v (%v)", got, err)
	}
	// A value no product path writes reads as the grid's defaults.
	w.exec(`UPDATE admin_preferences SET value = '{"columns": {"Not A Name": true}}' WHERE admin_user_id = $1 AND key = 'shifts.columns'`, head)
	if got, err := w.p.Columns(ctx, h, PrefShiftsColumns); err != nil || len(got) != 0 {
		t.Errorf("a malformed stored map = %v (%v), want none", got, err)
	}
}
