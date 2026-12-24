package tenant

// overtimerows_db_test.go -- the Overtime page's row read against REAL Postgres (M17-40 choices 2 and 4, Kabul 4's first
// two lines): the view is in the statement, the home unit is the resolver's on the month's last day, and the other
// business's person is in no answer.

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestOvertimeRowsDB_TheViewIsInTheStatement: head office reads the business's three people -- the fixture's person
// has no unit row, so their row has no home unit --; St Julians' view reads its own person alone and Sliema's its own;
// an empty view reads nothing and fails nothing. The other business's person is in none of them.
func TestOvertimeRowsDB_TheViewIsInTheStatement(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	here, err := f.staff.Add(ctx, f.addCmd("Overtime Here"))
	if err != nil {
		t.Fatalf("Add here: %v", err)
	}
	cmd := f.addCmd("Overtime There")
	cmd.LocationID = f.otherVenue
	there, err := f.staff.Add(ctx, cmd)
	if err != nil {
		t.Fatalf("Add there: %v", err)
	}
	d, err := workweek.ParseDate("2054-06-15")
	if err != nil {
		t.Fatal(err)
	}
	june := workweek.MonthOf(d)
	read := func(what string, view permission.View) map[uuid.UUID]OvertimeRow {
		t.Helper()
		rows, err := f.staff.OvertimeRows(ctx, f.tenantID, june, view)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		out := map[uuid.UUID]OvertimeRow{}
		for _, r := range rows {
			out[r.EmployeeID] = r
		}
		if _, ok := out[f.foreignEmployee]; ok {
			t.Errorf("%s: the other business's person is a row", what)
		}
		return out
	}

	all := read("head office", permission.ViewAll())
	if len(all) != 3 {
		t.Fatalf("head office: %d rows, want 3 (two placed people and the fixture's unit-less person)", len(all))
	}
	if r := all[here.ID]; !r.HasHome || r.Home.LocationID != f.locationID || r.HomeName != "St Julians" {
		t.Errorf("head office: the St Julians person's home is %+v", r)
	}
	if r := all[there.ID]; !r.HasHome || r.Home.LocationID != f.otherVenue || r.HomeName != "Sliema" {
		t.Errorf("head office: the Sliema person's home is %+v", r)
	}
	if r, ok := all[f.employeeID]; !ok || r.HasHome {
		t.Errorf("head office: the unit-less person is %+v (in the answer: %v), want a row with no home unit", r, ok)
	}

	if got := read("St Julians", permission.ViewOf(f.locationID)); len(got) != 1 || got[here.ID].EmployeeID != here.ID {
		t.Errorf("St Julians' view: %v, want its own person alone", got)
	}
	if got := read("Sliema", permission.ViewOf(f.otherVenue)); len(got) != 1 || got[there.ID].EmployeeID != there.ID {
		t.Errorf("Sliema's view: %v, want its own person alone", got)
	}
	if got := read("an empty view", permission.View{}); len(got) != 0 {
		t.Errorf("an empty view: %d row(s), want none", len(got))
	}
	if _, err := f.staff.OvertimeRows(ctx, uuid.Nil, june, permission.ViewAll()); err == nil {
		t.Error("a read with no business answered, want a refusal")
	}
}

// TestOvertimeRowsDB_AMoveInsideTheMonthIsTheStatementsSupersetAndGosDrop (choices 2 and 4): a person added at St
// Julians and moved to Sliema inside June (the move takes effect on 06-15) has both unit rows in force by 06-30.
//   - The statement, asked for St Julians' view, returns them: one of their rows is at St Julians (the superset).
//   - The row read drops them from St Julians' view: the row in force on the month's last day is Sliema's.
//   - Sliema's view and head office's draw them with Sliema as the home unit.
func TestOvertimeRowsDB_AMoveInsideTheMonthIsTheStatementsSupersetAndGosDrop(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	mover, err := f.staff.Add(ctx, f.addCmd("Overtime Mover"))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	f.at(t, "2054-06-10T10:00:00Z")
	if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: mover.ID, ActorID: f.actorID, Actor: f.actor(),
		LocationID: f.otherVenue}); err != nil {
		t.Fatalf("Move: %v", err)
	}
	d, err := workweek.ParseDate("2054-06-15")
	if err != nil {
		t.Fatal(err)
	}
	june := workweek.MonthOf(d)

	var superset bool
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		got, err := store.New(tx).ListOvertimeRowPeople(ctx, store.ListOvertimeRowPeopleParams{
			TenantID: f.tenantID, AsOf: pgDay(june.Last()), ScopeLocations: []uuid.UUID{f.locationID},
		})
		for _, p := range got {
			superset = superset || p.ID == mover.ID
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !superset {
		t.Fatal("PREMISE: the statement does not return the mover for St Julians' view, so the Go drop is not exercised")
	}

	rows := func(view permission.View) map[uuid.UUID]OvertimeRow {
		t.Helper()
		got, err := f.staff.OvertimeRows(ctx, f.tenantID, june, view)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]OvertimeRow{}
		for _, r := range got {
			out[r.EmployeeID] = r
		}
		return out
	}
	if _, ok := rows(permission.ViewOf(f.locationID))[mover.ID]; ok {
		t.Error("St Julians' view draws the mover, whose unit on 06-30 is Sliema's")
	}
	if r, ok := rows(permission.ViewOf(f.otherVenue))[mover.ID]; !ok || r.Home.LocationID != f.otherVenue || r.HomeName != "Sliema" {
		t.Errorf("Sliema's view: the mover is %+v (drawn %v), want a row with Sliema as home", r, ok)
	}
	if r := rows(permission.ViewAll())[mover.ID]; r.Home.LocationID != f.otherVenue {
		t.Errorf("head office: the mover's home is %+v, want Sliema", r.Home)
	}
}

// TestOvertimeRowsStoreDB_TheStatementsReadOneBusiness (the store-level twin of a96779bb for this file's two
// statements; CLAUDE.md §6: the isolation test and the production query want different shapes). The data is the
// fixture's business A -- a person added there has a unit row --, the other business is B:
//   - Belt: in A's transaction (RLS shows A), asked for B by name, head office's view -- only the statements' own
//     tenant predicates hide A's rows.
//   - RLS: in B's transaction, asked for A by name -- the predicates name A, so only RLS hides them.
//   - CONTROL: in A's transaction, asked for A, each statement reads the person.
func TestOvertimeRowsStoreDB_TheStatementsReadOneBusiness(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	p, err := f.staff.Add(ctx, f.addCmd("Overtime Store"))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	asOf, err := workweek.ParseDate("2054-06-30")
	if err != nil {
		t.Fatal(err)
	}
	count := func(ctxTenant, asked uuid.UUID) (people, units int) {
		t.Helper()
		if err := f.data.WithTenant(ctx, ctxTenant, func(ctx context.Context, tx pgx.Tx) error {
			q := store.New(tx)
			got, err := q.ListOvertimeRowPeople(ctx, store.ListOvertimeRowPeopleParams{TenantID: asked, AsOf: pgDay(asOf), ScopeAll: true})
			if err != nil {
				return err
			}
			for _, g := range got {
				if g.ID == p.ID {
					people++
				}
			}
			u, err := q.ListOvertimeRowUnits(ctx, store.ListOvertimeRowUnitsParams{TenantID: asked, EmployeeIds: []uuid.UUID{p.ID}, AsOf: pgDay(asOf)})
			units = len(u)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return people, units
	}
	if people, units := count(f.tenantID, f.tenantID); people != 1 || units != 1 {
		t.Fatalf("CONTROL: A reads %d of its person and %d unit rows; want 1 and 1", people, units)
	}
	if people, units := count(f.tenantID, f.foreignTenant); people != 0 || units != 0 {
		t.Errorf("belt: in A's transaction, asked for B, %d people and %d unit rows of A's person are read", people, units)
	}
	if people, units := count(f.foreignTenant, f.tenantID); people != 0 || units != 0 {
		t.Errorf("RLS: in B's transaction, asked for A, %d people and %d unit rows of A's person are read", people, units)
	}
}

// TestOvertimeRowsDB_TheCardGapsAreTheRowsOwn (choice 12, T18 (a)): the gaps come from the real card and pay period
// reads, asked for the rows alone. St Julians has a complete person (monthly, full time, 40 h) and one on 0 h; Sliema
// has a bare person (no pay type, no employment type).
//   - St Julians' view: the complete person has no gap, the 0 h one has NoContractHours, and the bare person -- whose
//     gaps are the largest -- is neither a row nor a gap there.
//   - Head office's view: the bare person is a row with NoPayType and NoEmploymentType (the control: the read sees them).
func TestOvertimeRowsDB_TheCardGapsAreTheRowsOwn(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	add := func(name string, venue uuid.UUID) uuid.UUID {
		t.Helper()
		cmd := f.addCmd(name)
		cmd.LocationID = venue
		p, err := f.staff.Add(ctx, cmd)
		if err != nil {
			t.Fatalf("Add %s: %v", name, err)
		}
		return p.ID
	}
	card := func(id uuid.UUID, hours string) {
		t.Helper()
		e, err := f.staff.Employment(ctx, f.tenantID, id)
		if err != nil {
			t.Fatal(err)
		}
		full := "full_time"
		e.EmploymentType, e.FixedHours = &full, hours
		if _, err := f.staff.SetEmployment(ctx, f.actor(), id, e); err != nil {
			t.Fatalf("SetEmployment: %v", err)
		}
		if _, err := f.staff.SetPayType(ctx, f.actor(), id, "monthly", time.Date(2054, time.May, 1, 0, 0, 0, 0, time.UTC)); err != nil {
			t.Fatalf("SetPayType: %v", err)
		}
	}
	complete, zero, bare := add("Gap Complete", f.locationID), add("Gap Zero", f.locationID), add("Gap Bare", f.otherVenue)
	card(complete, "40")
	card(zero, "0")

	d, err := workweek.ParseDate("2054-06-15")
	if err != nil {
		t.Fatal(err)
	}
	rows := func(view permission.View) map[uuid.UUID]OvertimeRow {
		t.Helper()
		got, err := f.staff.OvertimeRows(ctx, f.tenantID, workweek.MonthOf(d), view)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]OvertimeRow{}
		for _, r := range got {
			out[r.EmployeeID] = r
		}
		return out
	}
	julians := rows(permission.ViewOf(f.locationID))
	if r, ok := julians[complete]; !ok || r.Gaps.Any() {
		t.Errorf("the complete person: row %v, gaps %+v; want a row with no gap", ok, r.Gaps)
	}
	if r := julians[zero]; r.Gaps != (OvertimeGaps{NoContractHours: true}) {
		t.Errorf("the 0 h person's gaps %+v, want NoContractHours alone", r.Gaps)
	}
	if _, ok := julians[bare]; ok {
		t.Error("St Julians' view carries Sliema's bare person")
	}
	if r := rows(permission.ViewAll())[bare]; r.Gaps != (OvertimeGaps{NoPayType: true, NoEmploymentType: true}) {
		t.Errorf("CONTROL: head office reads the bare person's gaps as %+v, want no pay type and no employment type", r.Gaps)
	}
}

// TestCardOpensInDB_IsTheCardsOwnAnswer: CardInView, the page's link decision, is the card's own read for every view.
// A person added at St Julians in May 2054 and moved to Sliema in June (the profile venue moves now, the dated unit on
// the next Monday) is a May row of St Julians by the unit and has a Sliema profile: St Julians' May row is an unlinked
// name, because St Julians' card read refuses the person; head office's links. Each (view, person) answer is asked of
// Staff.Card too.
func TestCardOpensInDB_IsTheCardsOwnAnswer(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-05-06T10:00:00Z")
	mover, err := f.staff.Add(ctx, f.addCmd("Card Mover"))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	stayer, err := f.staff.Add(ctx, f.addCmd("Card Stayer"))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	f.at(t, "2054-06-10T10:00:00Z")
	if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: mover.ID, ActorID: f.actorID, Actor: f.actor(),
		LocationID: f.otherVenue}); err != nil {
		t.Fatalf("Move: %v", err)
	}
	d, err := workweek.ParseDate("2054-05-15")
	if err != nil {
		t.Fatal(err)
	}
	may := workweek.MonthOf(d)
	for _, view := range []permission.View{permission.ViewAll(), permission.ViewOf(f.locationID), permission.ViewOf(f.otherVenue)} {
		got, err := f.staff.OvertimeRows(ctx, f.tenantID, may, view)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got {
			if r.EmployeeID != mover.ID && r.EmployeeID != stayer.ID {
				continue
			}
			_, cardErr := f.staff.Card(ctx, f.tenantID, r.EmployeeID, view)
			if opens := cardErr == nil; opens != r.CardInView {
				t.Errorf("view all %v, %s: CardInView %v, the card read opens %v (%v)", view.All(), r.Name, r.CardInView, opens, cardErr)
			}
		}
	}
	julians, err := f.staff.OvertimeRows(ctx, f.tenantID, may, permission.ViewOf(f.locationID))
	if err != nil {
		t.Fatal(err)
	}
	var moverRow *OvertimeRow
	for i := range julians {
		if julians[i].EmployeeID == mover.ID {
			moverRow = &julians[i]
		}
	}
	if moverRow == nil {
		t.Fatal("PREMISE: the mover is not St Julians' May row (their unit on 05-31 is St Julians')")
	}
	if moverRow.CardInView {
		t.Error("St Julians' May row links the mover, whose card (profile at Sliema) is not St Julians'")
	}
}

// TestOvertimeRowsDB_TheVenuesWorkedAreTheMonthsOwn (choice 10): a person with worked records at St Julians and at
// Sliema in June 2054 has both venues, by name, in head office's view; in St Julians' view St Julians by name and
// Sliema as "another branch" with no id; a person whose Sliema record is in August has St Julians alone in June. The refused-flag and void clauses are ListCountablePunches'/endpointState's
// text and the partner arm is head office's alone (the statement's @with_partners); this test reads the own arm.
func TestOvertimeRowsDB_TheVenuesWorkedAreTheMonthsOwn(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	add := func(name string) uuid.UUID {
		t.Helper()
		p, err := f.staff.Add(ctx, f.addCmd(name))
		if err != nil {
			t.Fatalf("Add %s: %v", name, err)
		}
		return p.ID
	}
	both, one := add("Venues Both"), add("Venues One")
	punch := func(person, venue uuid.UUID, at string) {
		t.Helper()
		when, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
			                        VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in')`, f.tenantID, person, venue, when)
			return err
		}); err != nil {
			t.Fatalf("punch: %v", err)
		}
	}
	punch(both, f.locationID, "2054-06-10T09:00:00Z")
	punch(both, f.locationID, "2054-06-17T09:00:00Z")
	punch(both, f.otherVenue, "2054-06-11T09:00:00Z")
	punch(one, f.locationID, "2054-06-10T09:00:00Z")
	punch(one, f.otherVenue, "2054-08-12T09:00:00Z")
	d, err := workweek.ParseDate("2054-06-15")
	if err != nil {
		t.Fatal(err)
	}
	june := workweek.MonthOf(d)
	for _, view := range []permission.View{permission.ViewAll(), permission.ViewOf(f.locationID)} {
		got, err := f.staff.OvertimeRows(ctx, f.tenantID, june, view)
		if err != nil {
			t.Fatal(err)
		}
		worked := map[uuid.UUID][]uuid.UUID{}
		for _, r := range got {
			for _, v := range r.Worked {
				named := v.Name != "" && v.Name != overtimeAnotherBranch && !v.Outside
				if outside := !view.All() && v.LocationID != f.locationID; outside {
					named = v.Outside && v.Name == overtimeAnotherBranch && v.LocationID == uuid.Nil
				}
				if v.Partner || !named {
					t.Errorf("view all %v, %s: venue %+v", view.All(), r.Name, v)
				}
				worked[r.EmployeeID] = append(worked[r.EmployeeID], v.LocationID)
			}
		}
		sliema := f.otherVenue
		if !view.All() {
			sliema = uuid.Nil
		}
		if w := worked[both]; len(w) != 2 || !slices.Contains(w, f.locationID) || !slices.Contains(w, sliema) {
			t.Errorf("view all %v: the two-venue person worked %v, want St Julians and Sliema (another branch in St Julians' view)", view.All(), w)
		}
		if w := worked[one]; len(w) != 1 || w[0] != f.locationID {
			t.Errorf("view all %v: the one-venue person worked %v, want St Julians alone (August is not June's)", view.All(), w)
		}
	}
}

// TestOvertimeRowsDB_TheVenuesWorkedArms (choice 10, the statement's three arms): a flag the review rejected is listed,
// never worked, so its venue is not the person's; a flag still waiting is kept (the person was there). A punch at a
// holding partner's venue is head office's alone: there it is the partner venue by the holding's name, and a branch's
// view of the same person reads no partner punch.
func TestOvertimeRowsDB_TheVenuesWorkedArms(t *testing.T) {
	t.Run("flags", func(t *testing.T) {
		f := newStaffFixture(t)
		ctx := context.Background()
		f.at(t, "2054-06-03T10:00:00Z")
		add := func(name string) uuid.UUID {
			t.Helper()
			p, err := f.staff.Add(ctx, f.addCmd(name))
			if err != nil {
				t.Fatalf("Add %s: %v", name, err)
			}
			return p.ID
		}
		refused, waiting := add("Arms Refused"), add("Arms Waiting")
		punch := func(person, venue uuid.UUID, verdict, at string) uuid.UUID {
			t.Helper()
			when, err := time.Parse(time.RFC3339, at)
			if err != nil {
				t.Fatal(err)
			}
			var id uuid.UUID
			if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
				return tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
				                         VALUES ($1, $2, $3, $4, $5, 'qr', 'in') RETURNING id`, f.tenantID, person, venue, when, verdict).Scan(&id)
			}); err != nil {
				t.Fatalf("punch: %v", err)
			}
			return id
		}
		for _, p := range []uuid.UUID{refused, waiting} {
			punch(p, f.locationID, "ok", "2054-06-10T09:00:00Z")
		}
		rejected := punch(refused, f.otherVenue, "flag", "2054-06-11T09:00:00Z")
		punch(waiting, f.otherVenue, "flag", "2054-06-11T09:00:00Z")
		if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'rejected')`,
				f.tenantID, rejected, f.actorID)
			return err
		}); err != nil {
			t.Fatalf("reject the flag: %v", err)
		}
		d, err := workweek.ParseDate("2054-06-15")
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.staff.OvertimeRows(ctx, f.tenantID, workweek.MonthOf(d), permission.ViewAll())
		if err != nil {
			t.Fatal(err)
		}
		worked := map[uuid.UUID][]uuid.UUID{}
		for _, r := range got {
			for _, v := range r.Worked {
				worked[r.EmployeeID] = append(worked[r.EmployeeID], v.LocationID)
			}
		}
		if w := worked[refused]; len(w) != 1 || w[0] != f.locationID {
			t.Errorf("the person whose Sliema flag was rejected worked %v, want St Julians alone", w)
		}
		if w := worked[waiting]; len(w) != 2 || !slices.Contains(w, f.otherVenue) {
			t.Errorf("the person whose Sliema flag waits worked %v, want St Julians and Sliema", w)
		}
	})

	t.Run("a partner venue", func(t *testing.T) {
		f := newSiteFixture(t)
		partner := f.venue("Partner Bay")
		uid := f.plaque(partner)
		var own uuid.UUID
		if err := f.owner.QueryRow(f.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'KM Yard') RETURNING id`, f.km).Scan(&own); err != nil {
			t.Fatal(err)
		}
		f.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2026-05-04'::date, 'backfill')`,
			f.km, f.emp, own)
		if err := pgx.BeginFunc(f.ctx, f.owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(f.ctx, `SELECT set_config('app.tenant_id', $1, true)`, f.km.String()); err != nil {
				return err
			}
			_, err := tx.Exec(f.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
			                          VALUES ($1, $2, $3, '2026-06-10T09:00:00Z', 'ok', 'qr', 'in')`, f.km, f.emp, own)
			return err
		}); err != nil {
			t.Fatalf("the own punch: %v", err)
		}
		f.tap(partner, uid, "ok", time.Date(2026, time.June, 11, 9, 0, 0, 0, time.UTC))
		staff, err := NewStaff(f.data, f.trail, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		june := workweek.Month{Year: 2026, Month: time.June}
		worked := func(view permission.View) []OvertimeVenue {
			t.Helper()
			got, err := staff.OvertimeRows(f.ctx, f.km, june, view)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range got {
				if r.EmployeeID == f.emp {
					return r.Worked
				}
			}
			t.Fatalf("PREMISE: the KM person is not a row of view all %v", view.All())
			return nil
		}
		head := worked(permission.ViewAll())
		if !slices.ContainsFunc(head, func(v OvertimeVenue) bool {
			return v.Partner && v.LocationID == partner && v.Name == "Partner Bay" && !v.Generic
		}) || !slices.ContainsFunc(head, func(v OvertimeVenue) bool { return !v.Partner && v.LocationID == own }) {
			t.Errorf("head office's venues worked are %+v, want KM Yard and the partner's Partner Bay by name", head)
		}
		if branch := worked(permission.ViewOf(own)); len(branch) != 1 || branch[0].LocationID != own || branch[0].Partner {
			t.Errorf("the branch's venues worked are %+v, want KM Yard alone (a branch reads no partner punch)", branch)
		}
	})
}
