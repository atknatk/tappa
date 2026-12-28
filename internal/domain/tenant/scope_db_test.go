package tenant

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/fixtures"
	"log/slog"
	"reflect"
	"slices"
	"time"
)

// branchManager writes an active manager of the fixture's business scoped to venue by the fixture's owner (00136 bears
// it 'locations'; the scope row through 00126's arm).
func (f *staffFixture) branchManager(t *testing.T, venue uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
		                         VALUES ($1, $2, 'branch-login', $3, $4, 'manager', 'active')`,
			id, f.tenantID, "branch-"+id.String()+"@iso.example", fixtures.UnusablePasswordHash); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, f.actorID.String()); e != nil {
			return e
		}
		return fixtures.GiveScope(ctx, tx, f.tenantID, id, f.actorID, venue)
	}); err != nil {
		t.Fatalf("a branch manager: %v", err)
	}
	return id
}

// TestStaffDB_ABranchManagersPersonWritesStayInItsScope (M17-04, ADR 0052 Ç1): the person-level writes a branch
// manager may make are checked INSIDE the write against its scope, and a target outside it answers exactly like a
// target that does not exist -- nothing written, no trail row:
//   - adding a person to a venue outside the scope is ErrUnknownPlacement; inside it, the person is born on probation;
//   - signing another branch's person's phones out is ErrUnknownEmployee (the sessions stay);
//   - PersonInScopeTx (the invitation's gate and the sign-out's) refuses another branch's person and a person with no
//     home venue, and passes its own branch's person and, for head office, every person.
func TestStaffDB_ABranchManagersPersonWritesStayInItsScope(t *testing.T) {
	f := newStaffFixture(t)
	there := f.branchManager(t, f.otherVenue) // f.employeeID's home is f.locationID
	here := f.branchManager(t, f.locationID)
	trail := func(actor uuid.UUID) int {
		return f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND actor_id = $2`, f.tenantID, actor)
	}
	ctx := context.Background()

	// Add.
	before := f.countEmployees(t, f.tenantID)
	cmd := f.addCmd("Outside Scope")
	cmd.ActorID, cmd.Actor = there, newTestCardActor(f.tenantID, there)
	if _, err := f.staff.Add(ctx, cmd); !errors.Is(err, ErrUnknownPlacement) {
		t.Errorf("adding to a venue outside the scope: %v, want ErrUnknownPlacement", err)
	}
	if n, a := f.countEmployees(t, f.tenantID), trail(there); n != before || a != 0 {
		t.Errorf("the refused add wrote %d rows and %d trail rows", n-before, a)
	}
	// The scope is asked BEFORE the administrator-address refusal (audit S1): an out-of-scope venue with a panel
	// login's address is still only ErrUnknownPlacement -- it says nothing about the address.
	withLogin := f.addCmd("Outside Scope With A Login")
	withLogin.ActorID, withLogin.Actor = there, newTestCardActor(f.tenantID, there)
	withLogin.Email = "branch-" + here.String() + "@iso.example"
	if _, err := f.staff.Add(ctx, withLogin); !errors.Is(err, ErrUnknownPlacement) {
		t.Errorf("adding a panel login's address to a venue outside the scope: %v, want ErrUnknownPlacement", err)
	}
	withLogin.LocationID = f.otherVenue
	if _, err := f.staff.Add(ctx, withLogin); !errors.Is(err, ErrEmailIsAnAdministrators) {
		t.Errorf("CONTROL: the same address in the scope's venue: %v, want ErrEmailIsAnAdministrators", err)
	}
	cmd.ActorID, cmd.Actor, cmd.FullName = here, newTestCardActor(f.tenantID, here), "Inside Scope"
	// M17-06 (HR-REF §1.3.5): a branch manager's add carries the card fields its form requires.
	hire, birth := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC), time.Date(1995, 7, 1, 0, 0, 0, 0, time.UTC)
	cmd.Role, cmd.Gender, cmd.Mobile, cmd.HireDate, cmd.BirthDate = "Cook", "male", "+35699123450", &hire, &birth
	cmd.Email = "inside-" + uuid.NewString()[:8] + "@iso.example"
	p, err := f.staff.Add(ctx, cmd)
	if err != nil {
		t.Fatalf("CONTROL: adding to the scope's venue: %v", err)
	}
	var employment *string
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT employment_type FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, p.ID).Scan(&employment)
	}); err != nil {
		t.Fatal(err)
	}
	if employment == nil || *employment != EmploymentProbation {
		t.Errorf("a branch manager's new person is born %v, want %q", employment, EmploymentProbation)
	}

	// Sign-out.
	f.seedSessions(t, f.tenantID, f.employeeID, 2)
	so := f.signOut()
	so.ActorID = there
	if _, err := f.staff.SignOutPhones(ctx, so); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("signing another branch's person out: %v, want ErrUnknownEmployee", err)
	}
	if n, a := f.liveSessions(t, f.tenantID, f.employeeID), trail(there); n != 2 || a != 0 {
		t.Errorf("the refused sign-out left %d of 2 sessions and wrote %d trail rows", n, a)
	}
	so.ActorID = here
	if out, err := f.staff.SignOutPhones(ctx, so); err != nil || out.Sessions != 2 {
		t.Errorf("CONTROL: the person's branch manager signs them out: %+v %v", out, err)
	}

	// The gate itself.
	var homeless uuid.UUID
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO employees (tenant_id, full_name, status, external_ref) VALUES ($1, 'No Home', 'invited', 'm1704-homeless') RETURNING id`, f.tenantID).Scan(&homeless)
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what          string
		actor, person uuid.UUID
		want          error
	}{
		{"another branch's person", there, f.employeeID, ErrUnknownEmployee},
		{"a person with no home venue", here, homeless, ErrUnknownEmployee},
		{"a person who does not exist", here, uuid.New(), ErrUnknownEmployee},
		{"CONTROL: its own branch's person", here, f.employeeID, nil},
		{"CONTROL: head office, a person with no home venue", f.actorID, homeless, nil},
	} {
		err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			return PersonInScopeTx(ctx, tx, f.tenantID, c.actor, c.person)
		})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.what, err, c.want)
		}
	}
}

// TestVenuesAndPlaquesDB_TheScreensFollowTheView (M17-04): the Locations section's two lists read the view inside their
// statements. Two venues, a department under each, a plaque on each wall and one in stock: head office reads all of
// them; a branch manager of the first venue reads that venue, its department and its plaque -- the stock plaque is on
// no wall and is head office's; the empty view reads nothing.
func TestVenuesAndPlaquesDB_TheScreensFollowTheView(t *testing.T) {
	f := newPlaqueFixture(t)
	venues, err := NewVenues(f.data, f.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'Here Kitchen'), ($1, $3, 'There Kitchen')`,
			f.tenantID, f.locationID, f.otherWall)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	here, there, stock := f.load(t, f.tenantID, "active", f.locationID), f.load(t, f.tenantID, "active", f.otherWall), f.load(t, f.tenantID, "unassigned", uuid.Nil)
	for _, c := range []struct {
		name               string
		view               permission.View
		venues, plaqueUIDs []string
		departments        int
	}{
		{"head office", permission.ViewAll(), []string{f.locationID.String(), f.otherWall.String()}, []string{here, there, stock}, 2},
		{"the first branch", permission.ViewOf(f.locationID), []string{f.locationID.String()}, []string{here}, 1},
		{"no branch", permission.View{}, nil, nil, 0},
	} {
		screen, err := venues.Screen(ctx, f.tenantID, c.view)
		if err != nil {
			t.Fatalf("%s: venues: %v", c.name, err)
		}
		var got []string
		for _, v := range screen.Venues {
			got = append(got, v.ID.String())
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(c.venues))
		if !slices.Equal(got, want) {
			t.Errorf("%s's venues: %v, want %v", c.name, got, want)
		}
		for _, d := range screen.Departments {
			if !slices.Contains(c.venues, d.LocationID.String()) {
				t.Errorf("%s's departments hold one under %v", c.name, d.LocationID)
			}
		}
		if len(screen.Departments) != c.departments {
			t.Errorf("%s's departments: %d, want %d", c.name, len(screen.Departments), c.departments)
		}
		plaques, err := f.plaques.Screen(ctx, f.tenantID, c.view)
		if err != nil {
			t.Fatalf("%s: plaques: %v", c.name, err)
		}
		var uids []string
		for _, p := range plaques.Plaques {
			uids = append(uids, p.UID)
		}
		slices.Sort(uids)
		if wantUIDs := slices.Sorted(slices.Values(c.plaqueUIDs)); !slices.Equal(uids, wantUIDs) {
			t.Errorf("%s's plaques: %v, want %v", c.name, uids, wantUIDs)
		}
	}
}

// TestPlaquesDB_LastSeenFollowsThePunchRule (M17-04 audit round 2, item 9): a plaque's "last seen" in a branch view is
// the last tap of the branch's people at the branch's venues. Maria (this branch) tapped the plaque three hours ago,
// a person of the other branch one hour ago: head office reads the hour; the branch reads the three hours -- the
// other branch's person's tap time is not the branch's to see.
func TestPlaquesDB_LastSeenFollowsThePunchRule(t *testing.T) {
	f := newPlaqueFixture(t)
	here := f.load(t, f.tenantID, "active", f.locationID)
	f.seedTap(t, here, 3*time.Hour)
	visitor := uuid.New()
	if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
			VALUES ($1, $2, $3, 'Other Branch', 'active', now())`, visitor, f.tenantID, f.otherWall); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, type,
			                           occurred_at, created_at, verdict, channel, sun_valid, trust)
			 VALUES ($1, $2, $3, $4, 'in', now() - interval '1 hour', now() - interval '1 hour', 'ok', 'nfc', true, 100)`,
			f.tenantID, visitor, f.locationID, here)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		view permission.View
		ago  time.Duration
	}{{"head office", permission.ViewAll(), time.Hour}, {"the branch", permission.ViewOf(f.locationID), 3 * time.Hour}} {
		screen, err := f.plaques.Screen(context.Background(), f.tenantID, c.view)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var seen *time.Time
		for _, p := range screen.Plaques {
			if p.UID == here {
				seen = p.LastSeen
			}
		}
		if seen == nil {
			t.Fatalf("%s: the plaque has no 'last seen'", c.name)
		}
		if d := time.Since(*seen) - c.ago; d < -10*time.Minute || d > 10*time.Minute {
			t.Errorf("%s: last seen %v ago, want about %v", c.name, time.Since(*seen).Round(time.Minute), c.ago)
		}
	}
}

// TestPlaquesDB_ABranchsChipReadsAreItsOwnReads (M17-04 audit round 6): tags.last_ctr is advanced by every accepted
// read -- here through the real AdvanceTagCounter -- another branch's person's included. The branch's plaque screen
// (the list, the venue detail and the card all draw from it) is identical before and after another branch's person's
// read; head office's counter moves. A plaque the view has no verified read of prints 0 (the fixture loads every
// plaque at 41, so 0 is not last_ctr). "Last seen" is head office's rule over the view (audit round 9, E11): the view's
// latest punch of any kind -- here the refused read two hours ago, not the last verified read three hours ago -- as
// ListTagLastSeen counts every row; only the chip reads are the verified ones.
func TestPlaquesDB_ABranchsChipReadsAreItsOwnReads(t *testing.T) {
	f := newPlaqueFixture(t)
	here := f.load(t, f.tenantID, "active", f.locationID)
	quiet := f.load(t, f.tenantID, "active", f.locationID)
	visitor := uuid.New()
	readAt := func(who, venue uuid.UUID, uid string, ctr int32, ago string) {
		t.Helper()
		if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, e := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, type,
				                           occurred_at, created_at, verdict, channel, sun_valid, trust)
				 VALUES ($1, $2, $3, $4, $5, 'in', now() - $6::interval, now() - $6::interval, 'ok', 'nfc', true, 100)`,
				f.tenantID, who, venue, uid, ctr, ago)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, e := store.New(tx).AdvanceTagCounter(ctx, store.AdvanceTagCounterParams{Ctr: ctr, TenantID: f.tenantID, Uid: uid})
			return e
		}); err != nil {
			t.Fatalf("advance %s to %d: %v", uid, ctr, err)
		}
	}
	read := func(who uuid.UUID, uid string, ctr int32, ago string) { readAt(who, f.locationID, uid, ctr, ago) }
	read(f.employeeID, here, 50, "3 hours")
	// The branch's own person's read while the plaque hung at another venue (audit round 8, X09): a read at a venue
	// outside the view is not the branch's, whoever took it.
	readAt(f.employeeID, f.otherWall, here, 52, "150 minutes")
	// A row whose SUN validity is unknown (NULL; audit round 8, X17) is no read the chip vouched for.
	if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, type,
			                           occurred_at, created_at, verdict, channel, sun_valid, trust)
			 VALUES ($1, $2, $3, $4, 998, 'in', now() - interval '140 minutes', now() - interval '140 minutes', 'flag', 'nfc', NULL, 20)`,
			f.tenantID, f.employeeID, f.locationID, here)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	// The branch's own person's refused read (a replayed or forged URL): its counter is what the phone sent, never one
	// the chip's advance accepted, so it is no chip read.
	if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr,
			                           occurred_at, created_at, verdict, channel, sun_valid, trust)
			 VALUES ($1, $2, $3, $4, 999, now() - interval '2 hours', now() - interval '2 hours', 'reject', 'nfc', false, 20)`,
			f.tenantID, f.employeeID, f.locationID, here)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
			VALUES ($1, $2, $3, 'Other Branch', 'active', now())`, visitor, f.tenantID, f.otherWall)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	screens := func() (head, branch PlaqueScreen) {
		t.Helper()
		var err error
		if head, err = f.plaques.Screen(context.Background(), f.tenantID, permission.ViewAll()); err != nil {
			t.Fatal(err)
		}
		if branch, err = f.plaques.Screen(context.Background(), f.tenantID, permission.ViewOf(f.locationID)); err != nil {
			t.Fatal(err)
		}
		return head, branch
	}
	counter := func(s PlaqueScreen, uid string) int32 {
		for _, p := range s.Plaques {
			if p.UID == uid {
				return p.LastCtr
			}
		}
		t.Fatalf("PREMISE: no plaque %s", uid)
		return -1
	}
	headBefore, branchBefore := screens()
	for _, c := range []struct {
		who    string
		screen PlaqueScreen
	}{{"the branch", branchBefore}, {"CONTROL: head office", headBefore}} {
		var seen *time.Time
		for _, p := range c.screen.Plaques {
			if p.UID == here {
				seen = p.LastSeen
			}
		}
		if seen == nil {
			t.Fatalf("%s: the plaque has no 'last seen'", c.who)
		}
		if d := time.Since(*seen) - 2*time.Hour; d < -10*time.Minute || d > 10*time.Minute {
			t.Errorf("%s: last seen %v ago, want about 2h -- the refused read, the latest punch", c.who, time.Since(*seen).Round(time.Minute))
		}
	}
	read(visitor, here, 55, "1 hour")
	read(visitor, quiet, 60, "1 hour")
	headAfter, branchAfter := screens()
	if !reflect.DeepEqual(branchBefore, branchAfter) {
		t.Errorf("the branch's plaque screen moved on another branch's person's reads:\n before %+v\n after  %+v", branchBefore, branchAfter)
	}
	if got := counter(branchAfter, here); got != 50 {
		t.Errorf("the branch's chip reads %d, want 50 -- its own person's read", got)
	}
	if got := counter(branchAfter, quiet); got != 0 {
		t.Errorf("a plaque only another branch's person read prints %d in the branch, want 0", got)
	}
	if counter(headBefore, here) != 52 || counter(headAfter, here) != 55 || counter(headAfter, quiet) != 60 {
		t.Errorf("CONTROL: head office reads %d then %d (and %d), want last_ctr: 52, 55, 60",
			counter(headBefore, here), counter(headAfter, here), counter(headAfter, quiet))
	}
}

// TestPunchDay_TheBusinessDayAnchorWinsOverTheInstant (M17-04): a punch's week is read from its business day when
// the row carries the anchor (business_day_start), else from the instant's local date -- both in the business's
// zone. A 02:00 Monday close of a Sunday shift belongs to the Sunday's week when anchored, to the Monday's when not.
func TestPunchDay_TheBusinessDayAnchorWinsOverTheInstant(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	sunday := time.Date(2026, 2, 1, 5, 0, 0, 0, malta)    // the business day's start, a Sunday
	closing := time.Date(2026, 2, 2, 2, 0, 0, 0, malta)   // its close, 02:00 Monday
	late := time.Date(2026, 2, 1, 23, 30, 0, 0, time.UTC) // 00:30 Monday in Malta, 23:30 Sunday in UTC
	for _, c := range []struct {
		what   string
		zone   *time.Location
		anchor *time.Time
		at     time.Time
		want   workweek.Date
	}{
		{"anchored: the business day's date", malta, &sunday, closing, workweek.Date{Year: 2026, Month: time.February, Day: 1}},
		{"no anchor: the instant's local date", malta, nil, closing, workweek.Date{Year: 2026, Month: time.February, Day: 2}},
		{"no anchor: local in the business's zone, not UTC", malta, nil, late, workweek.Date{Year: 2026, Month: time.February, Day: 2}},
		{"no zone: UTC", nil, nil, late, workweek.Date{Year: 2026, Month: time.February, Day: 1}},
	} {
		if got := PunchDay(c.zone, c.anchor, c.at); got != c.want {
			t.Errorf("%s: %v, want %v", c.what, got, c.want)
		}
	}
}

// TestPunchTargetDB_BothHalvesTheWeeksUnitAndItsMonday (M17-04, ADR 0052 Ç1's one rule): a punch write needs the
// punch's venue AND the person's unit on the Monday of the punch's week in a branch manager's scope. The person's
// profile venue is A; their unit history says B from Monday 5 January and A from Monday 2 February. A branch manager
// of A:
//   - is allowed only where both halves are A: a punch at A in a week whose unit is A;
//   - is refused a punch at B by its own unit-A person (the punch's half), and a punch at A in a week whose unit is
//     B (the unit's half -- the profile, A, would have allowed it);
//   - reads the Monday edge: Sunday 1 February is still B's week, Monday 2 February is A's;
//   - before any unit row, falls back to the profile venue (A).
//
// A punch with no venue and a peer venue's punch are refused too (fail-closed).
func TestPunchTargetDB_BothHalvesTheWeeksUnitAndItsMonday(t *testing.T) {
	f := newStaffFixture(t)
	a, b := f.locationID, f.otherVenue
	ctx := context.Background()
	// The history is fixed in the past, so the owner lays it down: a panel row after the first may not start before this
	// week through the application (00161's unit belt, M17-31 choice 12); the actor marker is still the panel row's rule.
	if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, f.actorID.String()); e != nil {
			return e
		}
		for _, r := range []struct {
			venue uuid.UUID
			from  string
		}{{b, "2026-01-05"}, {a, "2026-02-02"}} {
			if _, e := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by)
			                         VALUES ($1, $2, $3, $4::date, $5)`, f.tenantID, f.employeeID, r.venue, r.from, f.actorID); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("the unit history: %v", err)
	}
	branch := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{a}}}
	day := func(m time.Month, d int) workweek.Date { return workweek.Date{Year: 2026, Month: m, Day: d} }
	person := f.employeeID
	for _, c := range []struct {
		what  string
		at    *uuid.UUID
		peer  bool
		day   workweek.Date
		allow bool
	}{
		{"unit A, punch at A", &a, false, day(time.February, 4), true},
		{"unit A, punch at B (the punch's half)", &b, false, day(time.February, 4), false},
		{"unit B, punch at A (the unit's half; the profile is A)", &a, false, day(time.January, 7), false},
		{"unit B, punch at B", &b, false, day(time.January, 7), false},
		{"Sunday before the move: still B's week", &a, false, day(time.February, 1), false},
		{"the move's Monday: A's week", &a, false, day(time.February, 2), true},
		{"before any unit row: the profile venue", &a, false, day(time.January, 2), true},
		{"a punch with no venue", nil, false, day(time.February, 4), false},
		{"a peer venue's punch", nil, true, day(time.February, 4), false},
	} {
		var target permission.Target
		if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			var e error
			target, e = PunchTarget(ctx, store.New(tx), f.tenantID, &person, c.at, c.peer, c.day)
			return e
		}); err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		for _, act := range []permission.Act{permission.ActTapFlagDecide, permission.ActClaimReject} {
			if got := permission.Decide(branch, act, target).Allow; got != c.allow {
				t.Errorf("%s, %s: allowed %v, want %v (target %+v)", c.what, act, got, c.allow, target)
			}
		}
		head := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeAll}}
		if !c.peer && !permission.Decide(head, permission.ActTapFlagDecide, target).Allow {
			t.Errorf("%s: CONTROL: head office is refused", c.what)
		}
	}
}

// TestStaffDB_AScopeThatCannotBeReadIsUnavailable (M17-04 audit D5): a write whose actor's scope cannot be read in its
// own transaction -- here an actor with no membership in this business, so the one reader finds no row -- answers
// adminauth.ErrScopeUnavailable (the panel's 503), not a bare failure, and writes nothing; and the person-level gate
// (PersonInScopeTx, the invitation's and the sign-out's) answers the same.
func TestStaffDB_AScopeThatCannotBeReadIsUnavailable(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	nobody := uuid.New()
	before := f.countEmployees(t, f.tenantID)
	cmd := f.addCmd("Nobody Added")
	cmd.ActorID, cmd.Actor = nobody, newTestCardActor(f.tenantID, nobody)
	if _, err := f.staff.Add(ctx, cmd); !errors.Is(err, adminauth.ErrScopeUnavailable) {
		t.Errorf("add by an actor whose scope cannot be read: %v, want ErrScopeUnavailable", err)
	}
	if n := f.countEmployees(t, f.tenantID); n != before {
		t.Errorf("the refused add wrote %d people", n-before)
	}
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return PersonInScopeTx(ctx, tx, f.tenantID, nobody, f.employeeID)
	}); !errors.Is(err, adminauth.ErrScopeUnavailable) {
		t.Errorf("the person gate for an actor whose scope cannot be read: %v, want ErrScopeUnavailable", err)
	}
}
