package adminauth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/permission"
)

// preferences_test.go -- M17-10 (docs/plan/m17-ik.md M17-10, ADR 0052): the preference reader's rule, pure --
// the stored unit while the matrix lets the membership read it today, else the scope's default -- and the
// stored values' shapes. The database half (00128, the product's statements, a scope that narrows) is
// preferences_db_test.go; the table itself is internal/db's adminpreferences_test.go.

// prefUnits is a business of two venues: A (with two departments) and B -- in ListPanelUnits' order.
type prefUnits struct {
	a, b, aKitchen, aBar uuid.UUID
	all                  []PanelUnit
}

func newPrefUnits() prefUnits {
	u := prefUnits{a: uuid.New(), b: uuid.New(), aKitchen: uuid.New(), aBar: uuid.New()}
	u.all = []PanelUnit{
		{LocationID: u.a},
		{LocationID: u.a, DepartmentID: &u.aBar},
		{LocationID: u.a, DepartmentID: &u.aKitchen},
		{LocationID: u.b},
	}
	return u
}

func venue(id uuid.UUID) PanelUnit            { return PanelUnit{LocationID: id} }
func department(loc, dep uuid.UUID) PanelUnit { return PanelUnit{LocationID: loc, DepartmentID: &dep} }
func branchOf(locs ...uuid.UUID) permission.Actor {
	return permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: locs}}
}

// TestChooseUnit_TheStoredUnitWhileTheMatrixAllowsItElseTheScopesDefault is the card's rule, cell by cell, for
// each of the three unit keys' reads:
//   - the owner and head office: a stored unit that is still one of the business's units; else the FIRST unit
//     (the list's order -- venue A's own unit), never a unit the list no longer holds;
//   - a branch manager of ONE location: a stored unit inside that location (its venue or a department of it);
//     else that location's venue unit -- also when the stored unit is another branch's (the scope narrowed);
//   - a branch manager of SEVERAL locations: a stored unit inside one of them; else NO selection -- never the
//     first of them (the picker opens, every scoped read is empty);
//   - a branch manager with no location, an owner the matrix does not trust ('locations'), an unknown role:
//     nothing, whatever is stored.
//
// The default is never outside the scope: the single-location default is the scope's own location, and every
// answer is passed through permission.Decide (an out-of-scope answer would be a matrix-refused unit -- the last
// loop checks every case's answer against the matrix).
//
// MUTATIONS (measured, each red here): the stored unit returned without selectable (its matrix half) ->
// "a branch manager whose scope narrowed" cases; the single-location default removed -> "one location, nothing
// stored"; the several-locations case answering the scope's first location -> "several locations, nothing
// stored"; head office's default taken from the list's LAST unit -> "head office, nothing stored".
func TestChooseUnit_TheStoredUnitWhileTheMatrixAllowsItElseTheScopesDefault(t *testing.T) {
	u := newPrefUnits()
	other := uuid.New() // a venue that is not (or no longer) one of the business's units
	owner := permission.Actor{Role: permission.RoleOwner, Scope: permission.Scope{Mode: permission.ModeAll}}
	head := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeAll}}
	ptr := func(p PanelUnit) *PanelUnit { return &p }
	type want struct {
		unit             PanelUnit
		selected, stored bool
	}
	none := want{}
	for _, c := range []struct {
		name   string
		actor  permission.Actor
		stored *PanelUnit
		want   want
	}{
		{"the owner, nothing stored: the first unit", owner, nil, want{venue(u.a), true, false}},
		{"the owner, a stored department", owner, ptr(department(u.a, u.aKitchen)), want{department(u.a, u.aKitchen), true, true}},
		{"the owner, a stored unit that is gone: the first unit", owner, ptr(venue(other)), want{venue(u.a), true, false}},
		{"the owner, a stored department moved to another venue: the first unit", owner, ptr(department(u.b, u.aKitchen)), want{venue(u.a), true, false}},
		{"head office, nothing stored: the first unit", head, nil, want{venue(u.a), true, false}},
		{"head office, a stored venue", head, ptr(venue(u.b)), want{venue(u.b), true, true}},

		{"one location, nothing stored: that location", branchOf(u.b), nil, want{venue(u.b), true, false}},
		{"one location, a stored department of it", branchOf(u.a), ptr(department(u.a, u.aBar)), want{department(u.a, u.aBar), true, true}},
		{"a branch manager whose scope narrowed to one location: that location, not the old choice", branchOf(u.a), ptr(venue(u.b)), want{venue(u.a), true, false}},
		{"a branch manager whose scope narrowed to one location: not the old department either", branchOf(u.b), ptr(department(u.a, u.aKitchen)), want{venue(u.b), true, false}},
		{"one location that is no longer a unit: nothing", branchOf(other), nil, none},

		{"several locations, nothing stored: no selection", branchOf(u.a, u.b), nil, none},
		{"several locations, a stored unit inside them", branchOf(u.a, u.b), ptr(venue(u.b)), want{venue(u.b), true, true}},
		{"a branch manager whose scope narrowed to several others: no selection", branchOf(u.b, other), ptr(department(u.a, u.aKitchen)), none},

		{"a branch manager with no location: nothing", branchOf(), ptr(venue(u.a)), none},
		{"an owner the matrix does not trust ('locations'): nothing", permission.Actor{Role: permission.RoleOwner,
			Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{u.a}}}, ptr(venue(u.a)), none},
		{"an unknown role: nothing", permission.Actor{Role: "auditor", Scope: permission.Scope{Mode: permission.ModeAll}}, ptr(venue(u.a)), none},
		{"an unknown mode: nothing", permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: "region"}}, nil, none},
	} {
		for _, key := range []UnitKey{PrefShiftsUnit, PrefWorkHoursUnit} {
			t.Run(string(key)+"/"+c.name, func(t *testing.T) {
				act, _ := key.act()
				got := chooseUnit(c.actor, act, c.stored, u.all)
				if !got.Unit.same(c.want.unit) || got.Selected != c.want.selected || got.Stored != c.want.stored {
					t.Fatalf("chooseUnit = %+v (dept %v), want %+v", got, got.Unit.DepartmentID, c.want)
				}
				if got.Selected && !permission.Decide(c.actor, act, permission.Target{Locations: []uuid.UUID{got.Unit.LocationID}}).Allow {
					t.Fatalf("the answer %v is a unit the matrix refuses this actor", got.Unit.LocationID)
				}
			})
		}
	}
}

// TestChooseUnit_ABranchIsAVenue: for panel.branch the reader's units are the venues alone (panelUnits drops
// the departments), so head office's default is the first venue and a stored department never reads; a
// branch manager of one location gets that location.
func TestChooseUnit_ABranchIsAVenue(t *testing.T) {
	u := newPrefUnits()
	venues := slices.DeleteFunc(slices.Clone(u.all), func(p PanelUnit) bool { return p.DepartmentID != nil })
	act, _ := PrefPanelBranch.act()
	head := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeAll}}
	if got := chooseUnit(head, act, nil, venues); !got.Selected || !got.Unit.same(venue(u.a)) {
		t.Errorf("head office's default branch = %+v, want venue A", got)
	}
	dep := department(u.a, u.aKitchen)
	if got := chooseUnit(head, act, &dep, venues); got.Stored {
		t.Errorf("a stored department read as a branch: %+v", got)
	}
	if got := chooseUnit(branchOf(u.b), act, nil, venues); !got.Selected || !got.Unit.same(venue(u.b)) {
		t.Errorf("one location's default branch = %+v, want venue B", got)
	}
	if got := chooseUnit(branchOf(u.a, u.b), act, nil, venues); got.Selected {
		t.Errorf("several locations' default branch = %+v, want none", got)
	}
}

// TestUnitKeys_EachHasTheReadItsPageMakes: the three unit keys are bound to the matrix acts of the reads their
// pages make (Shifts -> shift.read, Work Hours -> workhours.read, a branch -> employee.read); a key outside the
// set has none, and every method refuses it.
func TestUnitKeys_EachHasTheReadItsPageMakes(t *testing.T) {
	for key, want := range map[UnitKey]permission.Act{
		PrefShiftsUnit: permission.ActShiftRead, PrefWorkHoursUnit: permission.ActWorkHours, PrefPanelBranch: permission.ActEmployeeRead,
	} {
		if got, ok := key.act(); !ok || got != want {
			t.Errorf("%s reads %q (%v), want %q", key, got, ok, want)
		}
	}
	if _, ok := UnitKey("shifts.columns").act(); ok {
		t.Error("a columns key read as a unit key")
	}
	if ColumnsKey("shifts.unit").known() {
		t.Error("a unit key read as a columns key")
	}
}

// TestPreferenceKeys_AreThe00128CheckExactly: the Go keys and 00128's closed CHECK are one set -- a key added
// on one side alone is red here (the database would refuse the Go key, or a database key would have no reader).
func TestPreferenceKeys_AreThe00128CheckExactly(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "db", "migrations", "00128_remember_manager_preferences.sql"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)admin_preferences_key_known CHECK \(key IN \((.*?)\)\)`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatal("00128's admin_preferences_key_known CHECK was not found")
	}
	var inCheck []string
	for _, q := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(m[1], -1) {
		inCheck = append(inCheck, q[1])
	}
	inGo := []string{string(PrefShiftsUnit), string(PrefWorkHoursUnit), string(PrefPanelBranch),
		string(PrefShiftsColumns), string(PrefWorkHoursColumns)}
	slices.Sort(inCheck)
	slices.Sort(inGo)
	if !slices.Equal(inCheck, inGo) {
		t.Fatalf("00128's key CHECK names %v, the Go keys are %v", inCheck, inGo)
	}
}

// TestUnitValue_OnlyTheShapeTheWriterWritesIsRead: a unit is stored as {"location": id} or {"location": id,
// "department": id} and read back the same -- also in jsonb's own text (a space after each colon); everything else
// reads as "no valid preference": an unknown field, trailing data, another JSON type, a zero or malformed id, a
// department on a branch, a field name in another case (encoding/json's struct match would take it), an id in a
// spelling uuid.Parse accepts but the writer never writes (urn:uuid:, braces, upper case, no hyphens), a null or
// numeric id, an empty object.
//
// MUTATIONS (measured, each red here): the decoder back on encoding/json's struct match -> the field-case rows;
// the canonical-text comparison removed -> the five spelling rows (urn:uuid:, braces, upper case, no hyphens, a
// non-canonical department).
func TestUnitValue_OnlyTheShapeTheWriterWritesIsRead(t *testing.T) {
	loc, dep := uuid.New(), uuid.New()
	for _, c := range []struct {
		key UnitKey
		u   PanelUnit
	}{{PrefShiftsUnit, venue(loc)}, {PrefWorkHoursUnit, department(loc, dep)}, {PrefPanelBranch, venue(loc)}} {
		b, err := encodeUnit(c.u, c.key)
		if err != nil {
			t.Fatalf("encode %s: %v", c.key, err)
		}
		got, err := decodeUnit(b, c.key)
		if err != nil || !got.same(c.u) {
			t.Fatalf("%s: %s read back as %+v (%v)", c.key, b, got, err)
		}
	}
	if b, _ := encodeUnit(venue(loc), PrefShiftsUnit); string(b) != `{"location":"`+loc.String()+`"}` {
		t.Errorf("a venue unit is stored as %s", b)
	}
	// As the database hands it back (jsonb's text: a space after each colon and comma, the shorter key first).
	if got, err := decodeUnit([]byte(`{"location": "`+loc.String()+`", "department": "`+dep.String()+`"}`), PrefShiftsUnit); err != nil || !got.same(department(loc, dep)) {
		t.Errorf("jsonb's text of a department unit read as %+v (%v)", got, err)
	}
	for _, c := range []struct {
		what string
		key  UnitKey
		raw  string
	}{
		{"an unknown field", PrefShiftsUnit, `{"location": "` + loc.String() + `", "all": true}`},
		{"trailing data", PrefShiftsUnit, `{"location": "` + loc.String() + `"} {}`},
		{"an array", PrefShiftsUnit, `["` + loc.String() + `"]`},
		{"null", PrefShiftsUnit, `null`},
		{"no location", PrefShiftsUnit, `{"department": "` + dep.String() + `"}`},
		{"a zero location", PrefShiftsUnit, `{"location": "00000000-0000-0000-0000-000000000000"}`},
		{"a zero department", PrefShiftsUnit, `{"location": "` + loc.String() + `", "department": "00000000-0000-0000-0000-000000000000"}`},
		{"a malformed id", PrefShiftsUnit, `{"location": "not-a-venue"}`},
		{"a department on a branch", PrefPanelBranch, `{"location": "` + loc.String() + `", "department": "` + dep.String() + `"}`},
		// The fix round of the third eye (2026-12-12): exact names, canonical ids, no null.
		{"an upper-case field name", PrefShiftsUnit, `{"LOCATION": "` + loc.String() + `"}`},
		{"title-case field names and a null department", PrefShiftsUnit, `{"Location": "` + loc.String() + `", "Department": null}`},
		{"a null department", PrefShiftsUnit, `{"location": "` + loc.String() + `", "department": null}`},
		{"a title-case department", PrefShiftsUnit, `{"location": "` + loc.String() + `", "Department": "` + dep.String() + `"}`},
		{"a urn:uuid: id", PrefShiftsUnit, `{"location": "urn:uuid:` + loc.String() + `"}`},
		{"a braced id", PrefShiftsUnit, `{"location": "{` + loc.String() + `}"}`},
		{"an upper-case id", PrefShiftsUnit, `{"location": "` + strings.ToUpper(loc.String()) + `"}`},
		{"an id without hyphens", PrefShiftsUnit, `{"location": "` + strings.ReplaceAll(loc.String(), "-", "") + `"}`},
		{"a non-canonical department id", PrefWorkHoursUnit, `{"location": "` + loc.String() + `", "department": "urn:uuid:` + dep.String() + `"}`},
		{"a null location", PrefShiftsUnit, `{"location": null}`},
		{"a numeric location", PrefShiftsUnit, `{"location": 12}`},
		{"an empty object", PrefShiftsUnit, `{}`},
	} {
		if got, err := decodeUnit([]byte(c.raw), c.key); !errors.Is(err, ErrPreferenceInvalid) {
			t.Errorf("%s read as %+v (%v), want ErrPreferenceInvalid", c.what, got, err)
		}
	}
	for _, c := range []struct {
		what string
		key  UnitKey
		u    PanelUnit
	}{
		{"no venue", PrefShiftsUnit, PanelUnit{}},
		{"a zero department", PrefShiftsUnit, department(loc, uuid.Nil)},
		{"a department on a branch", PrefPanelBranch, department(loc, dep)},
	} {
		if _, err := encodeUnit(c.u, c.key); !errors.Is(err, ErrPreferenceInvalid) {
			t.Errorf("encoding %s answered %v, want ErrPreferenceInvalid", c.what, err)
		}
	}
}

// TestColumnsValue_AShortListOfShortNames: a column map is stored as {"columns": {name: shown}} and read back
// the same (an empty map too, and jsonb's own text); a name outside ^[a-z][a-z0-9_]{0,31}$, more than 32 names,
// an unknown field and a missing map are refused on the way in and read as "nothing stored" on the way out -- and
// so are "columns" in another case, a null or non-boolean value (a null is not false) and a map that is not an
// object.
//
// MUTATION (measured, red here): the decoder back on encoding/json's struct match -> the field-case and null rows.
func TestColumnsValue_AShortListOfShortNames(t *testing.T) {
	ok := map[string]bool{"code": false, "position": true, "hours_total": true}
	b, err := encodeColumns(ok)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"columns":{"code":false,"hours_total":true,"position":true}}` {
		t.Errorf("a column map is stored as %s", b)
	}
	got, err := decodeColumns(b)
	if err != nil || len(got) != 3 || got["code"] || !got["position"] {
		t.Fatalf("read back as %v (%v)", got, err)
	}
	if got, err := decodeColumns([]byte(`{"columns": {"code": false, "position": true}}`)); err != nil || len(got) != 2 || got["code"] || !got["position"] {
		t.Errorf("jsonb's text of a column map read as %v (%v)", got, err)
	}
	if b, err := encodeColumns(nil); err != nil || string(b) != `{"columns":{}}` {
		t.Errorf("an empty map is stored as %s (%v)", b, err)
	}
	many := map[string]bool{}
	for i := 0; i <= maxPreferenceColumns; i++ {
		many[fmt.Sprintf("c%02d", i)] = true
	}
	if len(many) != maxPreferenceColumns+1 {
		t.Fatalf("PREMISE: %d names, want %d", len(many), maxPreferenceColumns+1)
	}
	for what, cols := range map[string]map[string]bool{
		"an upper-case name":      {"Code": true},
		"a dash":                  {"hours-total": true},
		"a leading digit":         {"1st": true},
		"an empty name":           {"": true},
		"a 33-character name":     {"a" + strings.Repeat("b", 32): true},
		"more than 32 names":      many,
		"a name with a space":     {"total hours": true},
		"a name with a dot":       {"shift.start": true},
		"a non-ASCII letter name": {"şube": true},
	} {
		if _, err := encodeColumns(cols); !errors.Is(err, ErrPreferenceInvalid) {
			t.Errorf("encoding %s answered %v, want ErrPreferenceInvalid", what, err)
		}
	}
	for what, raw := range map[string]string{
		"an unknown field":   `{"columns": {"code": true}, "order": ["code"]}`,
		"no map":             `{}`,
		"a null map":         `{"columns": null}`,
		"a non-boolean":      `{"columns": {"code": "yes"}}`,
		"a bad name":         `{"columns": {"Code": true}}`,
		"another JSON value": `["code"]`,
		// The fix round of the third eye (2026-12-12): the exact name, a boolean each.
		"an upper-case field name": `{"COLUMNS": {"code": true}}`,
		"a title-case field name":  `{"Columns": {"code": true}}`,
		"a null value":             `{"columns": {"code": null}}`,
		"a numeric value":          `{"columns": {"code": 1}}`,
		"a string boolean":         `{"columns": {"code": "true"}}`,
		"an array for the map":     `{"columns": ["code"]}`,
		"trailing data":            `{"columns": {}} {}`,
	} {
		if got, err := decodeColumns([]byte(raw)); !errors.Is(err, ErrPreferenceInvalid) {
			t.Errorf("%s read as %v (%v), want ErrPreferenceInvalid", what, got, err)
		}
	}
}

// refusingDB fails every transaction: a method that must refuse before the database is reached never gets there.
type refusingDB struct{ calls int }

func (d *refusingDB) WithTenant(context.Context, uuid.UUID, db.TxFunc) error {
	d.calls++
	return errors.New("refusingDB: the database was reached")
}

// TestPreferences_ARequestWithoutAVerifiedActorOrAKnownKeyIsRefusedBeforeTheDatabase: a Resolved built by hand
// (its exported fields filled, the Actor zero) is ErrNoActor for every method -- the membership is never taken
// from anything but Verify's Actor -- and a key outside the set, or a malformed value, is ErrPreferenceInvalid;
// none of them opens a transaction.
func TestPreferences_ARequestWithoutAVerifiedActorOrAKnownKeyIsRefusedBeforeTheDatabase(t *testing.T) {
	d := &refusingDB{}
	p, err := NewPreferences(d)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tenant, admin := uuid.New(), uuid.New()
	forged := Resolved{TenantID: tenant, AdminUserID: admin, Role: "owner", Scope: permission.Scope{Mode: permission.ModeAll}}
	if _, err := p.Unit(ctx, forged, PrefShiftsUnit); !errors.Is(err, ErrNoActor) {
		t.Errorf("Unit with no actor: %v", err)
	}
	if err := p.SetUnit(ctx, forged, PrefShiftsUnit, venue(uuid.New())); !errors.Is(err, ErrNoActor) {
		t.Errorf("SetUnit with no actor: %v", err)
	}
	if _, err := p.Columns(ctx, forged, PrefShiftsColumns); !errors.Is(err, ErrNoActor) {
		t.Errorf("Columns with no actor: %v", err)
	}
	if err := p.SetColumns(ctx, forged, PrefShiftsColumns, nil); !errors.Is(err, ErrNoActor) {
		t.Errorf("SetColumns with no actor: %v", err)
	}
	verified := forged
	verified.actor = testActor(tenant, admin)
	if _, err := p.Unit(ctx, verified, UnitKey("payroll.unit")); !errors.Is(err, ErrPreferenceInvalid) {
		t.Errorf("Unit of an unknown key: %v", err)
	}
	if err := p.SetUnit(ctx, verified, PrefPanelBranch, department(uuid.New(), uuid.New())); !errors.Is(err, ErrPreferenceInvalid) {
		t.Errorf("SetUnit of a department as a branch: %v", err)
	}
	if _, err := p.Columns(ctx, verified, ColumnsKey("shifts.unit")); !errors.Is(err, ErrPreferenceInvalid) {
		t.Errorf("Columns of a unit key: %v", err)
	}
	if err := p.SetColumns(ctx, verified, PrefShiftsColumns, map[string]bool{"Bad Name": true}); !errors.Is(err, ErrPreferenceInvalid) {
		t.Errorf("SetColumns of a bad name: %v", err)
	}
	if d.calls != 0 {
		t.Errorf("%d transaction(s) opened for requests that are refused before the database", d.calls)
	}
	// The control: a verified actor and a known key reach the database.
	if _, err := p.Unit(ctx, verified, PrefShiftsUnit); err == nil || d.calls != 1 {
		t.Errorf("the control did not reach the database (calls %d, %v)", d.calls, err)
	}
}
