package tenant

// card_db_test.go -- M17-06 against real Postgres: the card is read in the request's view; the rename and the personal
// save write only their own columns (a foreign key on the card is never written back); the own-card rule (the belt's
// refusal named, the owner's self_decided stamp); the directory's counts are the filtered set's; and a branch
// manager's add needs the card fields its form requires.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/permission"
)

// TestCardDB_TheCardIsReadInTheView: the card of the fixture's person (home f.locationID) opens for head office and
// for a view of its venue; a view of another venue, an empty view, another business's person and a person who does
// not exist are all ErrUnknownEmployee -- the same answer.
func TestCardDB_TheCardIsReadInTheView(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	for name, v := range map[string]permission.View{"all": permission.ViewAll(), "its venue": permission.ViewOf(f.locationID)} {
		c, err := f.staff.Card(ctx, f.tenantID, f.employeeID, v)
		if err != nil || c.ID != f.employeeID || c.Zone == nil {
			t.Errorf("CONTROL %s: %+v %v", name, c.ID, err)
		}
	}
	for name, c := range map[string]struct {
		tenant, id uuid.UUID
		view       permission.View
	}{
		"another venue's view":        {f.tenantID, f.employeeID, permission.ViewOf(f.otherVenue)},
		"an empty view":               {f.tenantID, f.employeeID, permission.View{}},
		"another business's person":   {f.tenantID, f.foreignEmployee, permission.ViewAll()},
		"a person who does not exist": {f.tenantID, uuid.New(), permission.ViewAll()},
	} {
		if _, err := f.staff.Card(ctx, c.tenant, c.id, c.view); !errors.Is(err, ErrUnknownEmployee) {
			t.Errorf("%s: %v, want ErrUnknownEmployee", name, err)
		}
	}
}

// cardColumns reads the person's card columns other than the name, as one text, to compare before and after.
func (f *staffFixture) cardColumns(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var out string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT concat_ws('|', location_id, department_id, position_id, company_label_id, hire_date,
		                         employment_type, registration_status, fixed_hours, standard_hours_per_day, default_pay_type,
		                         role, email, status, admin_user_id, external_ref, employee_code)
		                         FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, id).Scan(&out)
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCardDB_AnUpdateWritesOnlyWhatItWasGiven (the card's trap): the rename writes the name and nothing else -- a
// position set AFTER the page was read (a second writer) is still there afterwards, never reverted -- and the personal
// save writes no column of the person's row. Each write's trail row names the field, never the value.
func TestCardDB_AnUpdateWritesOnlyWhatItWasGiven(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	actor := f.actor()
	employee := f.newEmployee(t)
	page, err := f.staff.Card(ctx, f.tenantID, employee, permission.ViewAll()) // what the edit page drew
	if err != nil {
		t.Fatal(err)
	}
	// A second writer sets the position after the page was drawn.
	pos, err := f.staff.CreatePosition(ctx, actor, "Trap Cook "+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	e := page.Employment
	e.PositionID = &pos
	if _, err := f.staff.SetEmployment(ctx, actor, employee, e); err != nil {
		t.Fatal(err)
	}
	before := f.cardColumns(t, employee)
	if !strings.Contains(before, pos.String()) {
		t.Fatalf("PREMISE: the position is not on the row: %s", before)
	}
	name, err := f.staff.Rename(ctx, actor, employee, "  renamed   trap  person ")
	if err != nil || name != "Renamed Trap Person" {
		t.Fatalf("the rename: %q %v", name, err)
	}
	if after := f.cardColumns(t, employee); after != before {
		t.Errorf("the rename wrote other columns:\n  before %s\n  after  %s", before, after)
	}
	if _, err := f.staff.Rename(ctx, actor, employee, "Renamed Trap Person"); !errors.Is(err, ErrCardUnchanged) {
		t.Errorf("the same name again: %v, want ErrCardUnchanged", err)
	}
	mobile := "+35699001122"
	if _, err := f.staff.SetPersonalDetails(ctx, actor, employee, PersonalDetails{PhonePrimary: &mobile, GreetingsEnabled: true}); err != nil {
		t.Fatal(err)
	}
	if after := f.cardColumns(t, employee); after != before {
		t.Errorf("the personal save wrote the person's row:\n  before %s\n  after  %s", before, after)
	}
	rows := f.cardTrail(t, ActionEmployeeRenamed, employee.String())
	if len(rows) != 1 || !strings.Contains(rows[0], `"full_name"`) || strings.Contains(strings.ToLower(rows[0]), "trap") {
		t.Errorf("the rename's trail reads %v, want one row naming the field and no value", rows)
	}
}

// TestCardDB_TheOwnCardRule (ADR 0037, M17-49): a linked manager's change of their own protected field is the belt's
// refusal (42501), named ErrOwnCardField with the database's error kept in the chain, and nothing is written; the
// owner linked to their own row may, and the trail row says self_decided -- for the employment fields and the pay
// type alike; the owner's write of a row linked to nobody says nothing of the kind.
func TestCardDB_TheOwnCardRule(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	manager := ownCardManager(t, f, f.tenantID, f.employeeID)
	hire := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	card := Employment{HireDate: &hire, FixedHours: "20", StandardHoursPerDay: "8", DefaultPayType: PayHourly}
	_, err := f.staff.SetEmployment(ctx, newTestCardActor(f.tenantID, manager), f.employeeID, card)
	var pg *pgconn.PgError
	if !errors.Is(err, ErrOwnCardField) || !errors.As(err, &pg) || pg.Code != "42501" {
		t.Errorf("the linked manager's own hire date: %v, want ErrOwnCardField around the belt's 42501", err)
	}
	if _, err := f.staff.SetPayType(ctx, newTestCardActor(f.tenantID, manager), f.employeeID, PayMonthly, hire); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's own pay type: %v, want ErrOwnCardField", err)
	}

	// The owner, linked to a row of their own.
	own := f.newEmployee(t)
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := f.actor().Mark(ctx, tx); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE employees SET admin_user_id = $2 WHERE tenant_id = $3 AND id = $1`, own, f.actorID, f.tenantID)
		return e
	}); err != nil {
		t.Fatalf("the owner's link: %v", err)
	}
	if _, err := f.staff.SetEmployment(ctx, f.actor(), own, card); err != nil {
		t.Fatalf("the owner's own hire date: %v", err)
	}
	if _, err := f.staff.SetPayType(ctx, f.actor(), own, PayMonthly, hire); err != nil {
		t.Fatalf("the owner's own pay type: %v", err)
	}
	for _, action := range []string{ActionEmployeeEmploymentUpdated, ActionEmployeePayTypeSet} {
		rows := f.cardTrail(t, action, own.String())
		if len(rows) != 1 || !strings.Contains(rows[0], `"self_decided": true`) {
			t.Errorf("%s on the owner's own row: %v, want self_decided", action, rows)
		}
	}
	other := f.newEmployee(t)
	if _, err := f.staff.SetEmployment(ctx, f.actor(), other, card); err != nil {
		t.Fatal(err)
	}
	if rows := f.cardTrail(t, ActionEmployeeEmploymentUpdated, other.String()); len(rows) != 1 || strings.Contains(rows[0], "self_decided") {
		t.Errorf("CONTROL: a row linked to nobody: %v, want no self_decided", rows)
	}
}

// dirPerson inserts one person of the directory's test set (the owner marks the write, as the card's writers do).
func (f *staffFixture) dirPerson(t *testing.T, name string, venue uuid.UUID, status, employment, registration, pay string, hire *time.Time, birth *time.Time) uuid.UUID {
	t.Helper()
	id := uuid.New()
	opt := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := f.actor().Mark(ctx, tx); e != nil {
			return e
		}
		var gone *time.Time
		if status == statusDeactivated {
			now := time.Now()
			gone = &now
		}
		if _, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, deactivated_at,
		                         employment_type, registration_status, default_pay_type, hire_date)
		                         VALUES ($1, $2, $3, $4, $5, now(), $6, $7, $8, $9, $10)`,
			id, f.tenantID, venue, name, status, gone, opt(employment), opt(registration), pay, pgDate(hire)); e != nil {
			return e
		}
		if birth != nil {
			_, e := tx.Exec(ctx, `INSERT INTO employee_personal_details (tenant_id, employee_id, birth_date) VALUES ($1, $2, $3)`,
				f.tenantID, id, pgDate(birth))
			return e
		}
		return nil
	})
	if err != nil {
		t.Fatalf("a directory person: %v", err)
	}
	return id
}

// TestCardDB_TheDirectoryCountsAreTheFilteredSet (M17-06: the status filter is the server's and the counters are the
// filtered set's): five people under one search word -- each filter (status, employment with registration, pay type,
// the view) narrows the counts exactly as it narrows the list, and the birthday card counts a birthday today and
// none outside the window.
func TestCardDB_TheDirectoryCountsAreTheFilteredSet(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	word := "Dir" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	today := civilDay(time.Now().UTC())
	recent := today.AddDate(0, 0, -3)
	long := today.AddDate(-2, 0, 0)
	// The birthday is TOMORROW (UTC): the window starts on the business's today, which is UTC's today or tomorrow,
	// so it holds the day either way. 1992 keeps a 29 February valid.
	soon := today.AddDate(0, 0, 1)
	soon = time.Date(1992, soon.Month(), soon.Day(), 0, 0, 0, 0, time.UTC)
	later := today.AddDate(0, 2, 0)
	away := time.Date(1992, later.Month(), later.Day(), 0, 0, 0, 0, time.UTC)
	one := f.dirPerson(t, word+" One", f.locationID, "active", EmploymentFullTime, RegistrationRegistered, PayHourly, &recent, &soon)
	two := f.dirPerson(t, word+" Two", f.locationID, "active", EmploymentFullTime, RegistrationUnregistered, PayMonthly, &long, &away)
	three := f.dirPerson(t, word+" Three", f.otherVenue, "active", EmploymentProbation, "", PayHourly, &recent, nil)
	// B1 (M17-06 round 2): the pay filter reads a DATED period only. One is monthly by a period (its default says
	// hourly), Two hourly by a period (its default says monthly); Three and Five have no period -- their default is
	// the default for a new period's record, never a pay type in force, so no pay filter matches them.
	if _, err := f.staff.SetPayType(ctx, f.actor(), one, PayMonthly, long); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.SetPayType(ctx, f.actor(), two, PayHourly, long); err != nil {
		t.Fatal(err)
	}
	// B8: the search reads the position dictionary's name too.
	posWord := "Grill" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	pos, err := f.staff.CreatePosition(ctx, f.actor(), posWord+" Cook")
	if err != nil {
		t.Fatal(err)
	}
	card, err := f.staff.Card(ctx, f.tenantID, three, permission.ViewAll())
	if err != nil {
		t.Fatal(err)
	}
	e := card.Employment
	e.PositionID = &pos
	if _, err := f.staff.SetEmployment(ctx, f.actor(), three, e); err != nil {
		t.Fatal(err)
	}
	f.dirPerson(t, word+" Four", f.otherVenue, statusDeactivated, EmploymentPartTime, RegistrationRegistered, PayDaily, &long, nil)
	f.dirPerson(t, word+" Five", f.locationID, "invited", "", "", PayHourly, nil, nil)

	count := func(df DirectoryFilter) DirectoryCounts {
		t.Helper()
		df.Name = word
		if !df.View.All() && len(df.View.Locations()) == 0 {
			df.View = permission.ViewAll()
		}
		got, err := f.staff.DirectoryCounts(ctx, f.tenantID, df)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, c := range []struct {
		name string
		f    DirectoryFilter
		want DirectoryCounts
	}{
		{"everyone", DirectoryFilter{}, DirectoryCounts{Total: 5, OnBooks: 4, Units: 2, NewHires: 2, UpcomingBirthdays: 1}},
		{"the status filter", DirectoryFilter{Status: statusDeactivated}, DirectoryCounts{Total: 1, OnBooks: 0, Units: 1}},
		{"active only", DirectoryFilter{Status: "active"}, DirectoryCounts{Total: 3, OnBooks: 3, Units: 2, NewHires: 2, UpcomingBirthdays: 1}},
		{"full time registered", DirectoryFilter{EmploymentType: EmploymentFullTime, RegistrationStatus: RegistrationRegistered},
			DirectoryCounts{Total: 1, OnBooks: 1, Units: 1, NewHires: 1, UpcomingBirthdays: 1}},
		{"hourly by a period only", DirectoryFilter{PayType: PayHourly}, DirectoryCounts{Total: 1, OnBooks: 1, Units: 1}},
		{"monthly by a period only", DirectoryFilter{PayType: PayMonthly}, DirectoryCounts{Total: 1, OnBooks: 1, Units: 1, NewHires: 1, UpcomingBirthdays: 1}},
		{"a branch's view", DirectoryFilter{View: permission.ViewOf(f.otherVenue)}, DirectoryCounts{Total: 2, OnBooks: 1, Units: 1, NewHires: 1}},
	} {
		if got := count(c.f); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if got, err := f.staff.DirectoryCounts(ctx, f.tenantID, DirectoryFilter{Name: posWord, View: permission.ViewAll()}); err != nil || got.Total != 1 {
		t.Errorf("B8: a search for the position's name counts %+v (%v), want Three", got, err)
	}
	// The list reads the same sets (the ledger's roster over the same statement shape).
	if got, err := f.staff.DirectoryCounts(ctx, f.tenantID, DirectoryFilter{Name: word, View: permission.View{}}); err != nil || got != (DirectoryCounts{}) {
		t.Errorf("an empty view counts %+v (%v), want nothing", got, err)
	}
}

// TestStaffDB_ABranchManagersAddNeedsTheCardFields (HR-REF §1.3.5): a branch manager's add without one of the fields
// its form requires is refused by field -- nothing written -- and with all of them the person is born on probation
// with the hire date, the position and the personal fields; the first unit row starts on the hire week's Monday.
func TestStaffDB_ABranchManagersAddNeedsTheCardFields(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	here := f.branchManager(t, f.locationID)
	pos, err := f.staff.CreatePosition(ctx, f.actor(), "Branch Cook "+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	hire := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC) // a Wednesday
	birth := time.Date(1995, 7, 1, 0, 0, 0, 0, time.UTC)
	full := func() AddCommand {
		c := f.addCmd("branch new " + uuid.NewString()[:6])
		c.ActorID, c.Actor = here, newTestCardActor(f.tenantID, here)
		c.Email = "branch-new-" + uuid.NewString()[:8] + "@iso.example"
		c.PositionID, c.HireDate, c.Gender, c.BirthDate, c.Mobile = &pos, &hire, "female", &birth, "+35699123456"
		return c
	}
	for field, drop := range map[string]func(*AddCommand){
		"position_id":   func(c *AddCommand) { c.PositionID = nil },
		"gender":        func(c *AddCommand) { c.Gender = "" },
		"birth_date":    func(c *AddCommand) { c.BirthDate = nil },
		"phone_primary": func(c *AddCommand) { c.Mobile = " " },
		"email":         func(c *AddCommand) { c.Email = "" },
		"hire_date":     func(c *AddCommand) { c.HireDate = nil },
	} {
		before := f.countEmployees(t, f.tenantID)
		c := full()
		drop(&c)
		_, err := f.staff.Add(ctx, c)
		var fe *CardFieldError
		if !errors.As(err, &fe) || fe.Field != field || !errors.Is(err, ErrBranchAddField) {
			t.Errorf("without %s: %v, want ErrBranchAddField naming it", field, err)
		}
		if n := f.countEmployees(t, f.tenantID); n != before {
			t.Errorf("without %s: %d rows written", field, n-before)
		}
	}
	p, err := f.staff.Add(ctx, full())
	if err != nil {
		t.Fatalf("CONTROL: the whole form: %v", err)
	}
	c, err := f.staff.Card(ctx, f.tenantID, p.ID, permission.ViewOf(f.locationID))
	if err != nil {
		t.Fatal(err)
	}
	if c.Employment.EmploymentType == nil || *c.Employment.EmploymentType != EmploymentProbation || c.Employment.HireDate == nil ||
		!c.Employment.HireDate.Equal(hire) || c.Employment.PositionID == nil || *c.Employment.PositionID != pos {
		t.Errorf("the new person's card: %+v", c.Employment)
	}
	if !strings.HasPrefix(c.Name, "Branch New ") {
		t.Errorf("the new person's name %q, want the panel's case", c.Name)
	}
	if len(c.Units) != 1 || c.Units[0].EffectiveFrom.Format(time.DateOnly) != "2026-03-02" {
		t.Errorf("the first unit row: %+v, want from the hire week's Monday 2026-03-02", c.Units)
	}
	pd, err := f.staff.PersonalDetails(ctx, f.tenantID, p.ID)
	if err != nil || pd.Gender == nil || *pd.Gender != "female" || pd.PhonePrimary == nil || pd.BirthDate == nil {
		t.Errorf("the new person's personal row: %v %v", pd, err)
	}
	// The add's trail row NAMES the card fields it set, never a value (M17-06 round 2; §7, ADR 0052 K6).
	rows := f.cardTrail(t, ActionEmployeeAdded, p.ID.String())
	if len(rows) != 1 {
		t.Fatalf("the add's trail: %v", rows)
	}
	for _, name := range []string{"birth_date", "employment_type", "gender", "hire_date", "phone_primary", "position_id"} {
		if !strings.Contains(rows[0], `"`+name+`"`) {
			t.Errorf("the add's trail row does not name %s: %s", name, rows[0])
		}
	}
	for _, value := range []string{"female", "35699123456", "1995-07-01", "2026-03-04", pos.String()} {
		if strings.Contains(rows[0], value) {
			t.Errorf("the add's trail row carries a value (%s)", value)
		}
	}
	// Head office: the card fields stay optional (CONTROL).
	if _, err := f.staff.Add(ctx, f.addCmd("Head Office Minimal")); err != nil {
		t.Errorf("CONTROL: head office's minimal add: %v", err)
	}
}
