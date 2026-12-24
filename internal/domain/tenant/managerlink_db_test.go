package tenant

// managerlink_db_test.go -- M17-51 (ADR 0037 §4, §6; T148-4) against real Postgres as tappa_app: the owner's link
// writer, the carry on the panel's add and its selection rule, the API that does not carry, and the two remedies of
// §6 (a manager's own linked row, an administrator's address).

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// mlAdmin writes an active login of the fixture's business with role. A manager is then made head office ('all')
// by the fixture's owner, through 00126's arm (M17-04: 00136 bears a manager as a scopeless branch manager, and
// tappa_app cannot write the mode on INSERT) -- the _test.go exception of redline R5d.
func (f *staffFixture) mlAdmin(t *testing.T, role string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
		                      VALUES ($1, $2, 'link-login', $3, $4, $5, 'active')`,
			id, f.tenantID, "link-"+id.String()+"@iso.example", fixtures.UnusablePasswordHash, role)
		if e != nil || role != "manager" {
			return e
		}
		if _, e := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, f.actorID.String()); e != nil {
			return e
		}
		_, e = db.SetAdminScopeMode(ctx, tx, f.tenantID, f.actorID, id, db.ScopeModeAll)
		return e
	}); err != nil {
		t.Fatalf("a %s login: %v", role, err)
	}
	return id
}

// mlAdd is the panel's add as actor, with email ("" for none).
func (f *staffFixture) mlAdd(t *testing.T, actor uuid.UUID, email string) (Person, error) {
	t.Helper()
	return f.staff.Add(context.Background(), AddCommand{
		TenantID: f.tenantID, ActorID: actor, Actor: newTestCardActor(f.tenantID, actor),
		FullName: "Linked Person", Email: email, LocationID: f.locationID,
	})
}

// mlLinkedTo is the row's link, read in its business's context.
func (f *staffFixture) mlLinkedTo(t *testing.T, row uuid.UUID) *uuid.UUID {
	t.Helper()
	var out *uuid.UUID
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT admin_user_id FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, row).Scan(&out)
	}); err != nil {
		t.Fatalf("read the link: %v", err)
	}
	return out
}

// mlSetLink is the owner's (or actor's) press: Link to member, or Unlink when member is uuid.Nil.
func (f *staffFixture) mlSetLink(actor, row, member uuid.UUID) error {
	if member == uuid.Nil {
		return f.staff.Unlink(context.Background(), UnlinkCommand{TenantID: f.tenantID, ActorID: actor,
			Actor: newTestCardActor(f.tenantID, actor), RowID: row})
	}
	return f.mlLink(actor, row, member)
}

// mlLink is the link press itself, whatever the member.
func (f *staffFixture) mlLink(actor, row, member uuid.UUID) error {
	return f.staff.Link(context.Background(), LinkCommand{TenantID: f.tenantID, ActorID: actor,
		Actor: newTestCardActor(f.tenantID, actor), RowID: row, MemberID: member})
}

// mlLiveLinkedRow writes an active row with email, linked to admin, as the business's owner (00135's born arm).
func (f *staffFixture) mlLiveLinkedRow(t *testing.T, id uuid.UUID, email string, admin uuid.UUID) {
	t.Helper()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := newTestCardActor(f.tenantID, f.actorID).Mark(ctx, tx); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, email, status, admin_user_id)
		                      VALUES ($1, $2, $3, 'Live', $4, 'active', $5)`, id, f.tenantID, f.locationID, email, admin)
		return e
	}); err != nil {
		t.Fatalf("a live linked row: %v", err)
	}
}

// mlDeactivatedRow writes a deactivated row with email, linked to admin -- born linked, as the business's owner
// (00135's born arm) -- at deactivatedAt (nil: NULL).
func (f *staffFixture) mlDeactivatedRow(t *testing.T, id uuid.UUID, email string, admin uuid.UUID, deactivatedAt *time.Time) {
	t.Helper()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := newTestCardActor(f.tenantID, f.actorID).Mark(ctx, tx); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, email, status, deactivated_at, admin_user_id)
		                      VALUES ($1, $2, $3, 'Gone', $4, 'deactivated', $5, $6)`, id, f.tenantID, f.locationID, email, deactivatedAt, admin)
		return e
	}); err != nil {
		t.Fatalf("a deactivated linked row: %v", err)
	}
}

func mlEmail() string { return "carry-" + uuid.NewString()[:12] + "@iso.example" }

func mlIs(t *testing.T, got *uuid.UUID, want uuid.UUID, what string) {
	t.Helper()
	switch {
	case want == uuid.Nil && got != nil:
		t.Errorf("%s: linked to %s, want unlinked", what, *got)
	case want != uuid.Nil && (got == nil || *got != want):
		t.Errorf("%s: linked to %v, want %s", what, got, want)
	}
}

// TestManagerLinkDB_OnlyAnOwnerLinksAndEachChangeIsTrailed: the owner links, unlinks and links again, each one
// actor row (employee.manager_link_set / _cleared, the owner as actor) beside the database's own row
// (employee.manager_link_changed); a manager -- the linked one too -- is ErrLinkNotPermitted and nothing changes;
// a second press of the same link is ErrLinkUnchanged; a link press on a row linked to another login is
// ErrRowAlreadyLinked and moves nothing (round 1); a disabled login is ErrUnknownMember on the press, the
// confirmation and the pick list (round 1); a login of another business is ErrUnknownMember; another
// business's row is ErrUnknownEmployee; a deactivated row is not linked.
//
// MUTATION (measured, M17-51, overlay + the builder's own database): the role check in the link writer removed -> still green,
// because 00135 refuses the manager's press and the arm maps to ErrLinkNotPermitted; with the arm disabled as well ->
// red. The database half alone is internal/db TestManagerLinkOwner00135_OnlyAnOwnerWhoCanSignInChangesALink. Round 1
// (overlay): Link's ErrRowAlreadyLinked return removed -> red; activeMember's status check removed -> red. Round 2
// (overlay): Link's nil-member refusal removed -> red.
func TestManagerLinkDB_OnlyAnOwnerLinksAndEachChangeIsTrailed(t *testing.T) {
	f := newStaffFixture(t)
	owner := f.actorID
	m1, m2 := f.mlAdmin(t, "manager"), f.mlAdmin(t, "manager")
	row := f.employeeID

	if err := f.mlSetLink(m1, row, m1); !errors.Is(err, ErrLinkNotPermitted) {
		t.Fatalf("a manager links a row to themselves: %v, want ErrLinkNotPermitted", err)
	}
	mlIs(t, f.mlLinkedTo(t, row), uuid.Nil, "after the manager's press")
	if err := f.mlSetLink(owner, row, m1); err != nil {
		t.Fatalf("the owner links: %v", err)
	}
	mlIs(t, f.mlLinkedTo(t, row), m1, "after the owner's link")
	if err := f.mlSetLink(owner, row, m1); !errors.Is(err, ErrLinkUnchanged) {
		t.Errorf("the same link again: %v, want ErrLinkUnchanged", err)
	}
	if err := f.mlSetLink(m1, row, uuid.Nil); !errors.Is(err, ErrLinkNotPermitted) {
		t.Errorf("the linked manager unlinks their own row: %v, want ErrLinkNotPermitted", err)
	}
	// Round 1 of the M17-51 audit: a link press never moves a link -- unlink first (the unlink is the suspension's).
	if err := f.mlSetLink(owner, row, m2); !errors.Is(err, ErrRowAlreadyLinked) {
		t.Fatalf("the owner links a row linked to another login: %v, want ErrRowAlreadyLinked", err)
	}
	mlIs(t, f.mlLinkedTo(t, row), m1, "after the refused relink")
	// Round 2: Link never unlinks -- the nil member is ErrUnknownMember and the link stays.
	if err := f.mlLink(owner, row, uuid.Nil); !errors.Is(err, ErrUnknownMember) {
		t.Fatalf("Link with the nil member: %v, want ErrUnknownMember", err)
	}
	mlIs(t, f.mlLinkedTo(t, row), m1, "after Link with the nil member")
	if err := f.mlSetLink(owner, row, uuid.Nil); err != nil {
		t.Fatalf("the owner unlinks: %v", err)
	}
	// A disabled login is no link target (round 1: a disabled decoy was accepted). Born disabled: this directory writes
	// admin_users only as one plain INSERT of a fresh row (cmd/opadmin's tables-lock scan).
	disabled := uuid.New()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
		                      VALUES ($1, $2, 'link-login', $3, $4, 'manager', 'disabled')`,
			disabled, f.tenantID, "link-"+disabled.String()+"@iso.example", fixtures.UnusablePasswordHash)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.mlSetLink(owner, row, disabled); !errors.Is(err, ErrUnknownMember) {
		t.Errorf("a disabled login as the target: %v, want ErrUnknownMember", err)
	}
	if _, err := f.staff.PreviewLink(context.Background(), f.tenantID, disabled, row); !errors.Is(err, ErrUnknownMember) {
		t.Errorf("the confirmation of a disabled login: %v, want ErrUnknownMember", err)
	}
	if _, _, err := f.staff.LinkCandidates(context.Background(), f.tenantID, disabled); !errors.Is(err, ErrUnknownMember) {
		t.Errorf("the pick list of a disabled login: %v, want ErrUnknownMember", err)
	}
	mlIs(t, f.mlLinkedTo(t, row), uuid.Nil, "after the disabled target")
	if err := f.mlSetLink(owner, row, m2); err != nil {
		t.Fatalf("the owner links the other login: %v", err)
	}
	if err := f.mlSetLink(owner, row, uuid.Nil); err != nil {
		t.Fatalf("the owner unlinks: %v", err)
	}
	mlIs(t, f.mlLinkedTo(t, row), uuid.Nil, "after the owner's unlink")
	if err := f.mlSetLink(owner, row, f.foreignActorID); !errors.Is(err, ErrUnknownMember) {
		t.Errorf("a login of another business: %v, want ErrUnknownMember", err)
	}
	if err := f.mlSetLink(owner, f.foreignEmployee, m1); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("another business's row: %v, want ErrUnknownEmployee", err)
	}
	gone := uuid.New()
	f.mlDeactivatedRow(t, gone, mlEmail(), m2, nil)
	if err := f.mlSetLink(owner, gone, m1); !errors.Is(err, ErrAlreadyDeactivated) {
		t.Errorf("a deactivated row: %v, want ErrAlreadyDeactivated", err)
	}

	set := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 AND actor_id = $4`,
		f.tenantID, ActionManagerLinkSet, row.String(), owner)
	cleared := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 AND actor_id = $4`,
		f.tenantID, ActionManagerLinkCleared, row.String(), owner)
	db := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'employee.manager_link_changed' AND target = $2`,
		f.tenantID, row.String())
	if set != 2 || cleared != 2 || db != 4 {
		t.Errorf("trail: %d set, %d cleared (the owner's), %d database rows; want 2, 2, 4", set, cleared, db)
	}
}

// TestManagerLinkDB_TheCarryFollowsTheNewestDeactivatedRow (ADR 0037 §6): a row the panel opens with the address of
// a deactivated linked row is born linked to the same login; with several, the newest deactivated_at wins, NULLS
// LAST, and on a tie the greatest id; the address matches whatever its capitals (citext). CONTROLS: another address,
// no address, and a deactivated row that is not linked carry nothing. The carry is the add's, whoever the actor -- a
// manager's add carries the owner's link.
//
// Round 2 of the M17-51 audit: every case runs with the OWNER and with a (non-owner) MANAGER as the actor. The owner
// passes 00135's born arm whatever the database computes; the manager passes it only when the database's carry is
// CreateEmployee's -- so the manager's half pins the two agree, by behaviour. One more case: a live row of the
// address linked to another login, beside a deactivated one whose deactivated_at is NULL and whose id is smaller --
// the add is refused by the unique index (ErrEmailTaken), not by the arm.
//
// MUTATION (measured, M17-51, overlay): CreateEmployee's ORDER BY reversed to ASC -> the newest/oldest case red; NULLS
// FIRST -> the NULL case red; c.id ASC -> the tie case red. (Round 2, the builder's own database, restored and its
// sha256 checked) 00135's carry with a case-sensitive comparison (email::text) -> the capitals case red; without
// status = 'deactivated' -> the live-row case red (ErrBornLinkRefused, not ErrEmailTaken); NULLS FIRST -> the NULL
// case red; id ASC -> the tie case red.
func TestManagerLinkDB_TheCarryFollowsTheNewestDeactivatedRow(t *testing.T) {
	f := newStaffFixture(t)
	manager := f.mlAdmin(t, "manager")
	a, b, c := f.mlAdmin(t, "manager"), f.mlAdmin(t, "manager"), f.mlAdmin(t, "manager")
	now := time.Now().UTC().Truncate(time.Second)
	older, newer := now.Add(-48*time.Hour), now.Add(-time.Hour)

	carried := func(email string, actor uuid.UUID, what string) *uuid.UUID {
		t.Helper()
		p, err := f.mlAdd(t, actor, email)
		if err != nil {
			t.Fatalf("%s: add: %v", what, err)
		}
		return f.mlLinkedTo(t, p.ID)
	}

	// The panel's own path: link, deactivate (the owner), add again with the address -- a manager adds.
	e1 := mlEmail()
	p, err := f.mlAdd(t, f.actorID, e1)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.mlSetLink(f.actorID, p.ID, a); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{TenantID: f.tenantID, EmployeeID: p.ID, ActorID: f.actorID, Actor: newTestCardActor(f.tenantID, f.actorID)}); err != nil {
		t.Fatal(err)
	}
	mlIs(t, carried(e1, manager, "the panel's path"), a, "a manager re-adds the address of a deactivated linked row")

	for _, actor := range []struct {
		who string
		id  uuid.UUID
	}{{"the owner", f.actorID}, {"a manager", manager}} {
		// Newest deactivated_at wins.
		e2 := mlEmail()
		f.mlDeactivatedRow(t, uuid.New(), e2, a, &older)
		f.mlDeactivatedRow(t, uuid.New(), e2, b, &newer)
		mlIs(t, carried(e2, actor.id, actor.who+": newest"), b, actor.who+": two deactivated rows: the newer")

		// NULLS LAST: a row with no deactivation instant loses to one that has it.
		e3 := mlEmail()
		f.mlDeactivatedRow(t, uuid.New(), e3, a, nil)
		f.mlDeactivatedRow(t, uuid.New(), e3, c, &older)
		mlIs(t, carried(e3, actor.id, actor.who+": nulls"), c, actor.who+": a NULL deactivated_at beside a dated one")

		// A tie: the greatest id.
		e4 := mlEmail()
		lo, hi := uuid.New(), uuid.New()
		lo[0], hi[0] = 0x00, 0xff // random per run, ordered by their first byte (uuid compares bytewise)
		f.mlDeactivatedRow(t, lo, e4, a, &newer)
		f.mlDeactivatedRow(t, hi, e4, b, &newer)
		mlIs(t, carried(e4, actor.id, actor.who+": tie"), b, actor.who+": a tie on deactivated_at: the greatest id")

		// Capitals make no difference (citext, both sides).
		e5 := mlEmail()
		f.mlDeactivatedRow(t, uuid.New(), strings.ToUpper(e5[:1])+e5[1:], c, &older)
		mlIs(t, carried(e5, actor.id, actor.who+": capitals"), c, actor.who+": the address differs only in its capitals")

		// A live row of the address (linked to b, greater id) beside a deactivated one with a NULL deactivated_at
		// (linked to a): the carry reads only the deactivated row, and the unique index refuses the add.
		e6 := mlEmail()
		low, high := uuid.New(), uuid.New()
		low[0], high[0] = 0x00, 0xff
		f.mlDeactivatedRow(t, low, e6, a, nil)
		f.mlLiveLinkedRow(t, high, e6, b)
		if _, err := f.mlAdd(t, actor.id, e6); !errors.Is(err, ErrEmailTaken) {
			t.Errorf("%s: a live row of the address: %v, want ErrEmailTaken", actor.who, err)
		}

		// CONTROLS.
		mlIs(t, carried(mlEmail(), actor.id, actor.who+": another"), uuid.Nil, actor.who+": another address")
		mlIs(t, carried("", actor.id, actor.who+": none"), uuid.Nil, actor.who+": no address")
		e7 := mlEmail()
		if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			_, e := tx.Exec(ctx, `INSERT INTO employees (tenant_id, location_id, full_name, email, status, deactivated_at) VALUES ($1, $2, 'Gone', $3, 'deactivated', now())`,
				f.tenantID, f.locationID, e7)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		mlIs(t, carried(e7, actor.id, actor.who+": unlinked"), uuid.Nil, actor.who+": a deactivated row that is not linked")
	}
}

// TestManagerLinkDB_TheAPIDoesNotCarry (ADR 0037 §6: "API taşımaz"): a row the API opens with the address of a
// deactivated linked row is born unlinked; the owner links it. CONTROL: the panel's add with the same address does
// carry.
func TestManagerLinkDB_TheAPIDoesNotCarry(t *testing.T) {
	f := newStaffFixture(t)
	m := f.mlAdmin(t, "manager")
	email := mlEmail()
	f.mlDeactivatedRow(t, uuid.New(), email, m, nil)
	res := f.hire(t, f.tenantID, apiRef("CARRY"), &email)
	if !res.Created {
		t.Fatalf("PREMISE: the API did not open a row: %+v", res)
	}
	mlIs(t, f.mlLinkedTo(t, res.Employee.ID), uuid.Nil, "the API's row")
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{TenantID: f.tenantID, EmployeeID: res.Employee.ID, ActorID: f.actorID, Actor: newTestCardActor(f.tenantID, f.actorID)}); err != nil {
		t.Fatal(err)
	}
	p, err := f.mlAdd(t, f.actorID, email)
	if err != nil {
		t.Fatal(err)
	}
	mlIs(t, f.mlLinkedTo(t, p.ID), m, "CONTROL: the panel's add")
}

// TestManagerLinkDB_TheTwoRemediesOfSection6 (ADR 0037 §6): a manager cannot deactivate the row linked to their own
// login (ErrOwnLinkedRow, the row stays active, nothing trailed by the domain); the owner can. A manager cannot add a
// row with the address of a login of this business (ErrEmailIsAnAdministrators, no row); the owner can; a manager
// can with another address (CONTROL). A manager deactivating ANOTHER login's linked row is not refused (CONTROL).
//
// MUTATION (measured, M17-51, overlay): refuseOwnLinkedRow returning nil where it refuses -> red; the same for
// refuseAdministratorAddress -> red (and both red in internal/handler's
// TestManagerLinkDB_TheThreePressesAreClosedForALinkedManager).
func TestManagerLinkDB_TheTwoRemediesOfSection6(t *testing.T) {
	f := newStaffFixture(t)
	m, other := f.mlAdmin(t, "manager"), f.mlAdmin(t, "manager")
	if err := f.mlSetLink(f.actorID, f.employeeID, m); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: m, Actor: newTestCardActor(f.tenantID, m)}); !errors.Is(err, ErrOwnLinkedRow) {
		t.Fatalf("the linked manager deactivates their own row: %v, want ErrOwnLinkedRow", err)
	}
	if got := f.statusOf(t, f.tenantID, f.employeeID); got == statusDeactivated {
		t.Fatal("the refused deactivation deactivated the row")
	}

	var adminEmail string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT email FROM admin_users WHERE tenant_id = $1 AND id = $2`, f.tenantID, m).Scan(&adminEmail)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mlAdd(t, m, adminEmail); !errors.Is(err, ErrEmailIsAnAdministrators) {
		t.Errorf("a manager adds their own login's address: %v, want ErrEmailIsAnAdministrators", err)
	}
	if _, err := f.mlAdd(t, other, adminEmail); !errors.Is(err, ErrEmailIsAnAdministrators) {
		t.Errorf("a manager adds another login's address: %v, want ErrEmailIsAnAdministrators", err)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND email = $2`, f.tenantID, adminEmail); n != 0 {
		t.Errorf("%d rows with the administrator's address after the refusals", n)
	}
	if _, err := f.mlAdd(t, m, mlEmail()); err != nil {
		t.Errorf("CONTROL: a manager adds with another address: %v", err)
	}

	// CONTROL: another manager deactivates m's linked row -- not their own -- and the owner could too.
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: other, Actor: newTestCardActor(f.tenantID, other)}); err != nil {
		t.Errorf("CONTROL: another manager deactivates the linked row: %v", err)
	}
	if _, err := f.mlAdd(t, f.actorID, adminEmail); err != nil {
		t.Errorf("the owner adds with a login's address: %v", err)
	}

	// The owner's own linked row: an owner may deactivate it.
	own, err := f.mlAdd(t, f.actorID, mlEmail())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.mlSetLink(f.actorID, own.ID, f.actorID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{TenantID: f.tenantID, EmployeeID: own.ID, ActorID: f.actorID, Actor: newTestCardActor(f.tenantID, f.actorID)}); err != nil {
		t.Errorf("the owner deactivates their own linked row: %v", err)
	}
}

// TestManagerLinkDB_ALinkedManagerDoesNotMoveTheirOwnRow (ADR 0037's self-decision rule; M17 Phase A audit): Move
// refuses a manager's move of the row linked to their own login as archive and unarchive do (ErrOwnLinkedRow), and the
// refusal writes nothing -- the placement stays and no employee.moved row is trailed. CONTROLS: the same manager moves
// somebody else's row; another manager moves the linked row; the owner moves their own linked row.
//
// MUTATION (not run locally -- CI): dropping refuseOwnLinkedRow from Staff.Move -> red on the first assertion.
func TestManagerLinkDB_ALinkedManagerDoesNotMoveTheirOwnRow(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	m, other := f.mlAdmin(t, "manager"), f.mlAdmin(t, "manager")
	if err := f.mlSetLink(f.actorID, f.employeeID, m); err != nil {
		t.Fatal(err)
	}
	move := func(actor, row uuid.UUID) error {
		_, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: row, ActorID: actor,
			Actor: newTestCardActor(f.tenantID, actor), LocationID: f.otherVenue})
		return err
	}

	if err := move(m, f.employeeID); !errors.Is(err, ErrOwnLinkedRow) {
		t.Fatalf("the linked manager moves their own row: %v, want ErrOwnLinkedRow", err)
	}
	if loc, _ := f.placementOf(t, f.employeeID); loc != f.locationID {
		t.Errorf("the refused move moved the row to %s", loc)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeMoved, f.employeeID); n != 0 {
		t.Errorf("%d employee.moved row(s) after the refused move, want 0", n)
	}

	// CONTROL: the same manager moves a row that is not linked to them.
	someone, err := f.mlAdd(t, f.actorID, mlEmail())
	if err != nil {
		t.Fatal(err)
	}
	if err := move(m, someone.ID); err != nil {
		t.Errorf("CONTROL: the linked manager moves somebody else: %v", err)
	}
	// CONTROL: another manager moves m's linked row -- not their own.
	if err := move(other, f.employeeID); err != nil {
		t.Errorf("CONTROL: another manager moves the linked row: %v", err)
	}
	if loc, _ := f.placementOf(t, f.employeeID); loc != f.otherVenue {
		t.Errorf("CONTROL: the linked row is at %s after another manager's move, want %s", loc, f.otherVenue)
	}

	// The owner's own linked row: an owner may move it (the rule archive and unarchive follow).
	own, err := f.mlAdd(t, f.actorID, mlEmail())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.mlSetLink(f.actorID, own.ID, f.actorID); err != nil {
		t.Fatal(err)
	}
	if err := move(f.actorID, own.ID); err != nil {
		t.Errorf("the owner moves their own linked row: %v", err)
	}
}

// TestManagerLinkDB_AddingTheirOwnRowBackWithAHireDateIsNamed (M17 Phase A audit): a manager re-adds the address of
// their own deactivated linked row, so CreateEmployee carries their link (00135) and SetNewEmployeeHire's hire date
// meets 00132's own-card belt (42501). The add names it ErrOwnCardField -- the panel's sentence, not a 500 -- and
// nothing is written. CONTROLS: the same add without a hire date carries the link; the owner's add with a hire date
// of another address carrying the manager's link is allowed.
//
// MUTATION (not run locally -- CI): employmentWriteErr without ownCardBelt -> red on the first assertion.
func TestManagerLinkDB_AddingTheirOwnRowBackWithAHireDateIsNamed(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	m := f.mlAdmin(t, "manager")
	gone := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	hire := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	add := func(actor uuid.UUID, email string, hireDate *time.Time) (Person, error) {
		return f.staff.Add(ctx, AddCommand{TenantID: f.tenantID, ActorID: actor, Actor: newTestCardActor(f.tenantID, actor),
			FullName: "Linked Person", Email: email, LocationID: f.locationID, HireDate: hireDate})
	}

	e := mlEmail()
	f.mlDeactivatedRow(t, uuid.New(), e, m, &gone)
	if _, err := add(m, e, &hire); !errors.Is(err, ErrOwnCardField) {
		t.Fatalf("the linked manager re-adds their own row with a hire date: %v, want ErrOwnCardField", err)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND email = $2 AND status <> 'deactivated'`, f.tenantID, e); n != 0 {
		t.Errorf("%d live row(s) of the address after the refused add, want 0", n)
	}

	// CONTROL: no hire date, no protected field -- the add goes through and carries the link.
	p, err := add(m, e, nil)
	if err != nil {
		t.Fatalf("CONTROL: the same add without a hire date: %v", err)
	}
	mlIs(t, f.mlLinkedTo(t, p.ID), m, "CONTROL: the add without a hire date carries the link")

	// CONTROL: the owner may write the hire date of a row carrying the manager's link.
	e2 := mlEmail()
	f.mlDeactivatedRow(t, uuid.New(), e2, m, &gone)
	if _, err := add(f.actorID, e2, &hire); err != nil {
		t.Errorf("CONTROL: the owner's add with a hire date: %v", err)
	}
}

// TestManagerLinkDB_ADecisionHoldingThePersonDoesNotDeadlockTheLink (rounds 2 and 3 of the M17-51 audit; ADR 0052's
// M17-50 note (c)): the REAL Link is paused right after it marks its actor and BEFORE any lock (Staff.afterLinkMarked,
// one of Staff's test windows like beforeBudget). In that window the business's sole owner, in another session,
// holds the person's row FOR SHARE -- the first lock of the owner's own-decision path (00133's statement) -- and the
// link is let go. Once the link's backend is blocked behind that session (pg_blocking_pids), the session inserts the
// owner's decision on the manual flagged record they wrote: 00134's owner exception, which takes the owners FOR SHARE.
// A link whose locks before the person include no owner row cannot hold what the decision waits for: no 40P01.
// Outcomes, deterministic: the decision runs first and is refused by four eyes (the head-office manager M is still
// another approver -- 23514 manual_review_four_eyes), then the link commits.
//
// What it proves: no link lock taken before the employee row conflicts with the decision's owner lock -- the
// realistic regression (the owners locked first, FOR NO KEY UPDATE or FOR UPDATE, before the employee row) deadlocks
// here whatever the hook's place.
//
// MUTATION (measured, M17-51 round 3, overlay, the hook untouched): LockActiveAdminOwners (FOR NO KEY UPDATE)
// inserted before LockEmployeeForLink -> 40P01, red; the same with FOR UPDATE -> 40P01, red.
func TestManagerLinkDB_ADecisionHoldingThePersonDoesNotDeadlockTheLink(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL / DATABASE_MIGRATE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	ctx := context.Background()
	f := newStaffFixture(t)
	manager := f.mlAdmin(t, "manager") // an 'all' manager (the column's default): another approver until linked
	p, err := f.mlAdd(t, f.actorID, "")
	if err != nil {
		t.Fatal(err)
	}
	// The owner's manual flagged record of the person, written by the owner (entered_by): the owner's own decision is
	// 00134's exception path, the owners' lock.
	var record uuid.UUID
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := newTestCardActor(f.tenantID, f.actorID).Mark(ctx, tx); e != nil {
			return e
		}
		return tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		                         VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 0) RETURNING id`,
			f.tenantID, p.ID, f.locationID, f.actorID).Scan(&record)
	}); err != nil {
		t.Fatalf("the owner's manual flag: %v", err)
	}
	watch, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = watch.Close(context.Background()) })
	decider, err := pgx.Connect(ctx, appDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decider.Close(context.Background()) })
	var pid uint32
	if err := decider.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	dtx, err := decider.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dtx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, f.tenantID.String()); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var decideErr error
	blocked := false
	f.staff.afterLinkMarked = func(context.Context) {
		// The decision's first lock, before the link takes any.
		if _, err := dtx.Exec(ctx, `SELECT 1 FROM employees WHERE tenant_id = $1 AND id = $2 FOR SHARE`, f.tenantID, p.ID); err != nil {
			t.Errorf("the decision's hold on the person: %v", err)
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for deadline := time.Now().Add(5 * time.Second); !blocked && time.Now().Before(deadline); {
				var n int64
				if err := watch.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, int(pid)).Scan(&n); err != nil {
					t.Error(err)
					return
				}
				blocked = n > 0
				if !blocked {
					time.Sleep(10 * time.Millisecond)
				}
			}
			_, decideErr = dtx.Exec(ctx, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'approved')`,
				f.tenantID, record, f.actorID)
			if decideErr == nil {
				decideErr = dtx.Commit(ctx)
			} else {
				_ = dtx.Rollback(ctx)
			}
		}()
	}
	t.Cleanup(func() { f.staff.afterLinkMarked = nil })
	linkErr := f.mlLink(f.actorID, p.ID, manager)
	f.staff.afterLinkMarked = nil
	wg.Wait()
	if !blocked {
		t.Error("PREMISE: the link never blocked behind the decision's hold -- the interleaving was not the one under test")
	}
	var pg *pgconn.PgError
	for _, e := range []struct {
		who string
		err error
	}{{"the link", linkErr}, {"the decision", decideErr}} {
		if errors.As(e.err, &pg) && pg.Code == "40P01" {
			t.Errorf("%s was the deadlock victim: %v", e.who, e.err)
		}
	}
	if linkErr != nil {
		t.Errorf("the link: %v, want it to commit", linkErr)
	}
	if !errors.As(decideErr, &pg) || pg.Code != "23514" || pg.ConstraintName != "manual_review_four_eyes" {
		t.Errorf("the decision: %v, want 23514 manual_review_four_eyes (the manager was another approver when it ran)", decideErr)
	}
	mlIs(t, f.mlLinkedTo(t, p.ID), manager, "after the race")
}

// TestCreateEmployeeError_TheBornArmIsASentence (M17-51 round 3; no database): the add's mapping turns 00135's born
// arm (23514 with its constraint) into ErrBornLinkRefused; another 23514 is not it, and the unique index's 23505 is
// still ErrEmailTaken.
//
// MUTATION (measured, M17-51 round 3, overlay): the isLinkArm branch removed from createEmployeeError -> red.
func TestCreateEmployeeError_TheBornArmIsASentence(t *testing.T) {
	t.Parallel()
	if err := createEmployeeError(&pgconn.PgError{Code: "23514", ConstraintName: linkArm}); !errors.Is(err, ErrBornLinkRefused) {
		t.Errorf("the born arm: %v, want ErrBornLinkRefused", err)
	}
	if err := createEmployeeError(&pgconn.PgError{Code: "23514", ConstraintName: "employees_full_name_check"}); errors.Is(err, ErrBornLinkRefused) {
		t.Errorf("CONTROL: another check is ErrBornLinkRefused: %v", err)
	}
	if err := createEmployeeError(&pgconn.PgError{Code: "23505", ConstraintName: "employees_tenant_email_key"}); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("CONTROL: the unique index: %v, want ErrEmailTaken", err)
	}
	// 00132's own-card belt on the born row (M17 Phase A audit, third eye B1): a branch manager's add is born on
	// probation, so a carried own link refuses the INSERT itself -- named ErrOwnCardField, not a 500.
	own := &pgconn.PgError{Code: "42501", Message: "a manager cannot change the protected card fields of their own employee row"}
	if err := createEmployeeError(own); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("the own-card belt on the insert: %v, want ErrOwnCardField", err)
	}
	// CONTROL: another 42501 of the same belt (no actor set) is a failure, not the own-card sentence.
	other := &pgconn.PgError{Code: "42501", Message: "a protected card field of a linked employee row needs a panel actor or a system source, and neither is set"}
	if err := createEmployeeError(other); errors.Is(err, ErrOwnCardField) {
		t.Errorf("CONTROL: a 42501 without the own-row message is ErrOwnCardField: %v", err)
	}
}
