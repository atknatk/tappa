package tenant

// cardfeed_db_test.go -- M17-06 round 2 against real Postgres: the card's recent-activity feed (three trail kinds,
// newest first, the right person, the business-day change included), the unit history masked outside the view, both
// statements carrying the view themselves, and the employment form's write applying only what the page changed.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestCardDB_TheActivityFeed (B2): a pay type, an employment change and a business-day change of ONE person come
// back newest first, each its own kind, and nothing of another person; the statement itself answers nothing for a
// view that does not show the person.
func TestCardDB_TheActivityFeed(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	person, other := f.newEmployee(t), f.newEmployee(t)
	if _, err := f.staff.SetPayType(ctx, f.actor(), person, PayMonthly, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.SetPayType(ctx, f.actor(), other, PayDaily, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	card, err := f.staff.Card(ctx, f.tenantID, person, permission.ViewAll())
	if err != nil {
		t.Fatal(err)
	}
	e := card.Employment
	e.FixedHours = "30"
	if _, err := f.staff.SetEmployment(ctx, f.actor(), person, e); err != nil {
		t.Fatal(err)
	}
	dir, err := NewDirectory(f.data, nil)
	if err != nil {
		t.Fatal(err)
	}
	cutoffs, err := NewDayCutoffs(f.data, f.trail, dir, f.staff.log)
	if err != nil {
		t.Fatal(err)
	}
	v, err := cutoffs.Version(ctx, f.tenantID, CutoffPerson, person)
	if err != nil {
		t.Fatal(err)
	}
	six := 6 * time.Hour
	if _, err := cutoffs.Set(ctx, SetCutoffCommand{TenantID: f.tenantID, ActorID: f.actorID, Actor: f.actor(),
		Level: CutoffPerson, SubjectID: person, Value: &six, ExpectedVersion: v}); err != nil {
		t.Fatal(err)
	}

	card, err = f.staff.Card(ctx, f.tenantID, person, permission.ViewOf(f.locationID))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, a := range card.Activity {
		kinds = append(kinds, a.Action)
	}
	want := []string{ActionEmployeeDayCutoffUpdated, ActionEmployeeEmploymentUpdated, ActionEmployeePayTypeSet}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("the feed reads %v, want %v (newest first, this person's only)", kinds, want)
	}
	if a := card.Activity[0]; a.To != "06:00" {
		t.Errorf("the business day row: %+v, want To 06:00", a)
	}
	// The card's own business-day line (security round 3): read in the card's transaction, the value just set.
	if d := card.BusinessDay; d == nil || d.Value != six || d.Source.Level != CutoffPerson || d.Own == nil || *d.Own != six {
		t.Errorf("the card's business day: %+v, want 06:00 set for this person", d)
	}
	if a := card.Activity[1]; len(a.Fields) != 1 || a.Fields[0] != "fixed_hours" {
		t.Errorf("the employment row: %+v, want the one field's name", a)
	}
	if a := card.Activity[2]; a.PayType != PayMonthly || a.StartDate != "2026-01-05" {
		t.Errorf("the pay type row: %+v", a)
	}
	for i := 1; i < len(card.Activity); i++ {
		if card.Activity[i].At.After(card.Activity[i-1].At) {
			t.Errorf("the feed is not newest first at %d", i)
		}
	}

	// THE STATEMENT CARRIES THE VIEW: another venue's view reads no row of the person, whatever the caller did first.
	read := func(view permission.View) int {
		var n int
		if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			rows, err := store.New(tx).ListEmployeeCardActivity(ctx, store.ListEmployeeCardActivityParams{
				TenantID: f.tenantID, Target: person.String(), Actions: cardActivityActions,
				EmployeeID: person, ScopeAll: view.All(), ScopeLocations: view.Locations(),
			})
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := read(permission.ViewOf(f.otherVenue)); n != 0 {
		t.Errorf("another venue's view reads %d of the person's trail rows, want 0", n)
	}
	if n := read(permission.ViewOf(f.locationID)); n != 3 {
		t.Errorf("CONTROL: the person's venue's view reads %d rows, want 3", n)
	}
}

// TestCardDB_TheUnitHistoryIsMaskedOutsideTheView (B2, security ORTA): a person added at one venue in its
// department and moved to another keeps the whole timeline on their card; in the new venue's view the old row comes
// back with its date only -- no venue name, no department name -- and head office reads both names, the department's
// included.
func TestCardDB_TheUnitHistoryIsMaskedOutsideTheView(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	add := f.addCmd("Unit Mask " + uuid.NewString()[:6])
	add.LocationID, add.DepartmentID = f.otherVenue, &f.departmentID // the fixture's Kitchen is at otherVenue
	p, err := f.staff.Add(ctx, add)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: p.ID, ActorID: f.actorID, Actor: f.actor(),
		LocationID: f.locationID}); err != nil {
		t.Fatal(err)
	}
	head, err := f.staff.Card(ctx, f.tenantID, p.ID, permission.ViewAll())
	if err != nil {
		t.Fatal(err)
	}
	if len(head.Units) != 2 {
		t.Fatalf("PREMISE: %d unit rows, want the add's and the move's", len(head.Units))
	}
	for _, u := range head.Units {
		if !u.InView || u.LocationName == "" {
			t.Errorf("head office reads a masked row: %+v", u)
		}
	}
	if head.Units[1].DepartmentName != "Kitchen" {
		t.Fatalf("PREMISE: head office reads the first unit's department as %q, want Kitchen", head.Units[1].DepartmentName)
	}
	branch, err := f.staff.Card(ctx, f.tenantID, p.ID, permission.ViewOf(f.locationID))
	if err != nil {
		t.Fatal(err)
	}
	if len(branch.Units) != 2 {
		t.Fatalf("the branch's card has %d unit rows, want the whole timeline (2)", len(branch.Units))
	}
	newest, oldest := branch.Units[0], branch.Units[1]
	if !newest.InView || newest.LocationName != head.Units[0].LocationName {
		t.Errorf("the row of the branch's own venue: %+v", newest)
	}
	if oldest.InView || oldest.LocationName != "" || oldest.DepartmentName != "" || oldest.EffectiveFrom.IsZero() {
		t.Errorf("the other venue's row: %+v, want its date and no venue or department name", oldest)
	}
	if !oldest.EffectiveFrom.Equal(head.Units[1].EffectiveFrom) {
		t.Errorf("the masked row's date %v, head office's %v", oldest.EffectiveFrom, head.Units[1].EffectiveFrom)
	}
	if _, err := f.staff.Card(ctx, f.tenantID, p.ID, permission.ViewOf(f.otherVenue)); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("CONTROL: the old venue's view opens the moved person's card: %v", err)
	}
}

// TestCardDB_TheFormWritesOnlyWhatItChanged (B4): A drew the page; B then set the position; A saves a changed hire
// date from the page as drawn -- the hire date is written and B's position is kept. The same page sent back with
// nothing changed writes nothing.
func TestCardDB_TheFormWritesOnlyWhatItChanged(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	person := f.newEmployee(t)
	page, err := f.staff.Card(ctx, f.tenantID, person, permission.ViewAll())
	if err != nil {
		t.Fatal(err)
	}
	base := page.Employment
	// B, after A's page was drawn.
	pos, err := f.staff.CreatePosition(ctx, f.actor(), "Stale Form "+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	b := base
	b.PositionID = &pos
	if _, err := f.staff.SetEmployment(ctx, f.actor(), person, b); err != nil {
		t.Fatal(err)
	}
	// A.
	hire := time.Date(2025, 11, 3, 0, 0, 0, 0, time.UTC)
	next := base
	next.HireDate = &hire
	got, err := f.staff.UpdateEmployment(ctx, f.actor(), person, base, next)
	if err != nil {
		t.Fatal(err)
	}
	if got.PositionID == nil || *got.PositionID != pos {
		t.Errorf("B's position was written back: %v", got.PositionID)
	}
	if got.HireDate == nil || !got.HireDate.Equal(hire) {
		t.Errorf("A's hire date: %v", got.HireDate)
	}
	rows := f.cardTrail(t, ActionEmployeeEmploymentUpdated, person.String())
	if len(rows) != 2 || !strings.Contains(rows[len(rows)-1]+rows[0], `"hire_date"`) {
		t.Errorf("the trail: %v, want B's row and A's naming hire_date", rows)
	}
	for _, r := range rows {
		if strings.Contains(r, `"hire_date"`) && strings.Contains(r, `"position_id"`) {
			t.Errorf("A's row names B's field: %s", r)
		}
	}
	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), person, base, base); !errors.Is(err, ErrCardUnchanged) {
		t.Errorf("the page sent back unchanged: %v, want ErrCardUnchanged", err)
	}
}

// TestCardDB_ThePersonalFormWritesOnlyWhatItChanged (security round 3): A drew the personal form; B then set the
// nationality; A saves a changed nickname from the page as drawn -- the nickname is written and B's nationality is
// kept. The same page sent back with nothing changed writes nothing.
func TestCardDB_ThePersonalFormWritesOnlyWhatItChanged(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	person := f.newEmployee(t)
	str := func(s string) *string { return &s }
	if _, err := f.staff.SetPersonalDetails(ctx, f.actor(), person, PersonalDetails{Nickname: str("Nic"), Address: str("1 Old Street")}); err != nil {
		t.Fatal(err)
	}
	drawn, err := f.staff.PersonalDetails(ctx, f.tenantID, person)
	if err != nil {
		t.Fatal(err)
	}
	// B, after A's page was drawn.
	b := drawn
	b.Nationality = str("MLT")
	if _, err := f.staff.SetPersonalDetails(ctx, f.actor(), person, b); err != nil {
		t.Fatal(err)
	}
	next := drawn
	next.Nickname = str("Nico")
	if _, err := f.staff.UpdatePersonalDetails(ctx, f.actor(), person, drawn, next); err != nil {
		t.Fatal(err)
	}
	got, err := f.staff.PersonalDetails(ctx, f.tenantID, person)
	if err != nil {
		t.Fatal(err)
	}
	if got.Nickname == nil || *got.Nickname != "Nico" {
		t.Errorf("the changed nickname: %v", got.Nickname)
	}
	if got.Nationality == nil || *got.Nationality != "MLT" {
		t.Errorf("B's nationality was put back by a stale page: %v", got.Nationality)
	}
	if got.Address == nil || *got.Address != "1 Old Street" {
		t.Errorf("CONTROL: the untouched address: %v", got.Address)
	}
	if _, err := f.staff.UpdatePersonalDetails(ctx, f.actor(), person, drawn, drawn); !errors.Is(err, ErrCardUnchanged) {
		t.Errorf("the page sent back unchanged: %v, want ErrCardUnchanged", err)
	}
}
