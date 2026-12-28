package tenant

// unarchive_db_test.go -- M17-07 (ADR 0052 K3 and its sub-decisions #3a, #3b; docs/plan/m17-ik.md M17-07): the
// archive's last working day and the way back, through the domain, against real Postgres.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/fixtures"
)

// bonds is everything an unarchive cancels, counted live for one person.
type bonds struct {
	sessions, devices, invites, openRequests, approvedUncollected, queued int
}

func (f *staffFixture) bondsOf(t *testing.T, employeeID uuid.UUID) bonds {
	t.Helper()
	q := func(sql string) int {
		return f.countRows(t, f.tenantID, sql, f.tenantID, employeeID)
	}
	return bonds{
		sessions: f.liveSessions(t, f.tenantID, employeeID),
		devices:  f.liveAppDevices(t, f.tenantID, employeeID),
		invites: q(`SELECT count(*) FROM employee_invites WHERE tenant_id = $1 AND employee_id = $2
		            AND used_at IS NULL AND cancelled_at IS NULL AND expires_at > now()`),
		openRequests: q(`SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND employee_id = $2
		                 AND decision IS NULL AND withdrawn_at IS NULL`),
		approvedUncollected: q(`SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND employee_id = $2
		                        AND decision = 'approved' AND collected_at IS NULL`),
		queued: q(`SELECT count(*) FROM invite_requests WHERE tenant_id = $1 AND employee_id = $2`),
	}
}

// seedBonds gives the fixture's employee two live sessions, one live app device, two pending invitations -- one
// with an open approval request -- and a queued invitation request (K-17): every bond #3a cancels.
func (f *staffFixture) seedBonds(t *testing.T) {
	t.Helper()
	f.seedSessions(t, f.tenantID, f.employeeID, 2)
	f.addAppDevice(t, f.tenantID, f.employeeID)
	var invite uuid.UUID
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at)
		                         VALUES ($1, $2, $3, now() + interval '7 days')`, f.tenantID, f.employeeID, summaryHex(t)); e != nil {
			return e
		}
		if e := tx.QueryRow(ctx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, consented_at, consent_binding_hash)
		                          VALUES ($1, $2, $3, now() + interval '7 days', now(), $4) RETURNING id`,
			f.tenantID, f.employeeID, summaryHex(t), summaryHex(t)).Scan(&invite); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO activation_requests (tenant_id, employee_id, invite_id, client, binding_hash, pairing_code, expires_at)
		                         VALUES ($1, $2, $3, 'browser', $4, '123456', now() + interval '15 minutes')`,
			f.tenantID, f.employeeID, invite, summaryHex(t)); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO invite_requests (tenant_id, employee_id) VALUES ($1, $2)`, f.tenantID, f.employeeID)
		return e
	}); err != nil {
		t.Fatalf("the bonds: %v", err)
	}
}

func (f *staffFixture) archive(t *testing.T) {
	t.Helper()
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{
		TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: f.actorID, Actor: f.actor(),
	}); err != nil {
		t.Fatalf("Deactivate: %v", err)
	}
}

func (f *staffFixture) unarchive() UnarchiveCommand {
	return UnarchiveCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: f.actorID, Actor: f.actor()}
}

// lifecycleOf reads the row's status, termination date and the two billing stamps.
func (f *staffFixture) lifecycleOf(t *testing.T, employeeID uuid.UUID) (status, termination string, activated, deactivated bool) {
	t.Helper()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT status, coalesce(termination_date::text, ''), activated_at IS NOT NULL, deactivated_at IS NOT NULL
		                         FROM employees WHERE tenant_id = $1 AND id = $2`, f.tenantID, employeeID).Scan(&status, &termination, &activated, &deactivated)
	}); err != nil {
		t.Fatal(err)
	}
	return
}

// TestUnarchiveDB_BringsBackAsInvitedAndCancelsEveryBond (#3a): an archived person with two live sessions, a live app
// device, two pending invitations (one with an open approval request) and a queued invitation request is brought
// back as 'invited' -- termination date cleared, the two billing stamps KEPT to the microsecond (00138, user decision
// 2026-12-17) -- and every one of those bonds is cancelled; the
// trail row carries the actor and the counts, and no name, address, id or token.
func TestUnarchiveDB_BringsBackAsInvitedAndCancelsEveryBond(t *testing.T) {
	f := newStaffFixture(t)
	f.exec(t, f.tenantID, `UPDATE employees SET email = $3, activated_at = now() WHERE tenant_id = $1 AND id = $2`,
		f.tenantID, f.employeeID, "unarchive-"+f.employeeID.String()+"@iso.example")
	f.seedBonds(t)
	f.archive(t)
	if got := f.bondsOf(t, f.employeeID); got != (bonds{sessions: 2, devices: 1, invites: 2, openRequests: 1, queued: 1}) {
		t.Fatalf("PREMISE: the archived person's bonds are %+v (the archive revokes nothing -- ADR 0010 §1)", got)
	}

	_, _, actBefore, deactBefore := f.stampsOf(t, f.employeeID)
	out, err := f.staff.Unarchive(context.Background(), f.unarchive())
	if err != nil {
		t.Fatalf("Unarchive: %v", err)
	}
	if out != (Unarchived{Sessions: 2, AppDevices: 1, Invites: 2, ActivationRequests: 1, InviteRequests: 1}) {
		t.Errorf("Unarchive answered %+v", out)
	}
	if got := f.bondsOf(t, f.employeeID); got != (bonds{}) {
		t.Errorf("after the unarchive the bonds are %+v, want none", got)
	}
	status, termination, activated, deactivated := f.lifecycleOf(t, f.employeeID)
	if status != statusInvited || termination != "" || !activated || !deactivated {
		t.Errorf("after the unarchive: status %q, termination %q, activated_at %v, deactivated_at %v; want invited, the date "+
			"cleared and both billing stamps kept", status, termination, activated, deactivated)
	}
	if _, _, act, deact := f.stampsOf(t, f.employeeID); act == nil || deact == nil || actBefore == nil || deactBefore == nil ||
		*act != *actBefore || *deact != *deactBefore {
		t.Errorf("the unarchive moved the billing stamps (their one writer is COALESCE(..., now())): %v/%v -> %v/%v",
			actBefore, deactBefore, act, deact)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeUnarchived, f.employeeID); n != 1 {
		t.Fatalf("%d employee.unarchived rows, want 1", n)
	}
	detail, actor := f.auditDetail(t, f.tenantID, ActionEmployeeUnarchived, f.employeeID)
	if actor == nil || *actor != f.actorID {
		t.Errorf("the trail's actor is %v, want %s", actor, f.actorID)
	}
	want := `{"sessions_revoked": 2, "invites_cancelled": 2, "app_devices_revoked": 1, "invite_requests_removed": 1, "staff_passwords_removed": 0, "staff_password_links_revoked": 0, "activation_requests_withdrawn": 1}`
	if detail != want {
		t.Errorf("the trail's detail is %s, want %s", detail, want)
	}
	for _, never := range []string{"Maria", "Borg", "@", "unarchive-", "token", "code"} {
		if strings.Contains(detail, never) {
			t.Errorf("the trail's detail carries %q: %s", never, detail)
		}
	}
}

// TestUnarchiveDB_CutsTheAppPasswordAndItsLiveLinks (M16-51's card, "M17-07'den devir"; Q13-S2's security lens): a
// person with an app password, a live password link and a spent one is archived and brought back. The unarchive
// deletes the password row and revokes the live link in its own transaction -- neither the old password nor the old
// link opens anything -- and leaves the spent link as its history; the trail carries the two counts only.
func TestUnarchiveDB_CutsTheAppPasswordAndItsLiveLinks(t *testing.T) {
	f := newStaffFixture(t)
	email := "unarchive-pw-" + f.employeeID.String() + "@iso.example"
	f.exec(t, f.tenantID, `UPDATE employees SET email = $3, activated_at = now() WHERE tenant_id = $1 AND id = $2`,
		f.tenantID, f.employeeID, email)
	f.exec(t, f.tenantID, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)`,
		f.tenantID, f.employeeID, fixtures.UnusablePasswordHash, email)
	// The first link is spent (the password above was set through it): it is history, not a live link. It is spent
	// before the second is minted -- 00182's employee_password_links_one_live_key allows one live link per person.
	link := func() {
		f.exec(t, f.tenantID, `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
		                       VALUES ($1, $2, $3, $4, now() + interval '30 minutes')`, f.tenantID, f.employeeID, summaryHex(t), email)
	}
	link()
	f.exec(t, f.tenantID, `UPDATE employee_password_links SET used_at = now()
	                       WHERE tenant_id = $1 AND employee_id = $2 AND used_at IS NULL AND revoked_at IS NULL`,
		f.tenantID, f.employeeID)
	link()
	passwords := func() int {
		return f.countRows(t, f.tenantID, `SELECT count(*) FROM employee_passwords WHERE tenant_id = $1 AND employee_id = $2`,
			f.tenantID, f.employeeID)
	}
	liveLinks := func() int {
		return f.countRows(t, f.tenantID, `SELECT count(*) FROM employee_password_links WHERE tenant_id = $1 AND employee_id = $2
		                                   AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now()`, f.tenantID, f.employeeID)
	}
	spent := func() int {
		return f.countRows(t, f.tenantID, `SELECT count(*) FROM employee_password_links WHERE tenant_id = $1 AND employee_id = $2
		                                   AND used_at IS NOT NULL AND revoked_at IS NULL`, f.tenantID, f.employeeID)
	}
	f.archive(t)
	if p, l := passwords(), liveLinks(); p != 1 || l != 1 {
		t.Fatalf("PREMISE: the archived person holds %d password(s) and %d live link(s), want 1 and 1 (the archive revokes nothing)", p, l)
	}

	out, err := f.staff.Unarchive(context.Background(), f.unarchive())
	if err != nil {
		t.Fatalf("Unarchive: %v", err)
	}
	if out.StaffAppSignIns != 1 || out.StaffAppLinks != 1 {
		t.Errorf("Unarchive answered %+v, want one password removed and one live link revoked", out)
	}
	if p, l, s := passwords(), liveLinks(), spent(); p != 0 || l != 0 || s != 1 {
		t.Errorf("after the unarchive: %d password(s), %d live link(s), %d spent link(s); want 0, 0 and the spent one kept", p, l, s)
	}
	detail, _ := f.auditDetail(t, f.tenantID, ActionEmployeeUnarchived, f.employeeID)
	if !strings.Contains(detail, `"staff_passwords_removed": 1`) || !strings.Contains(detail, `"staff_password_links_revoked": 1`) {
		t.Errorf("the trail's detail is %s, want the two counts", detail)
	}
	for _, never := range []string{"@", "unarchive-", "digest", "token", "$2"} {
		if strings.Contains(detail, never) {
			t.Errorf("the trail's detail carries %q: %s", never, detail)
		}
	}
}

// TestUnarchiveDB_OneTransaction (#3a: "işlem yarıda düşünce hiçbiri iptal edilmiş kalmıyor"): the trail -- the last
// write -- fails, and NOTHING of the seven survives: the person is still archived with their date, every session,
// device, invitation, request and queued request is as it was.
func TestUnarchiveDB_OneTransaction(t *testing.T) {
	f := newStaffFixture(t)
	f.seedBonds(t)
	f.archive(t)
	before := f.bondsOf(t, f.employeeID)
	_, termBefore, _, _ := f.lifecycleOf(t, f.employeeID)

	broken, err := NewStaff(f.data, brokenTrail{err: errors.New("audit is down")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := broken.Unarchive(context.Background(), f.unarchive()); err == nil {
		t.Fatal("a failing trail was reported as success")
	}
	if got := f.bondsOf(t, f.employeeID); got != before {
		t.Errorf("after a failed unarchive the bonds are %+v, want them as they were (%+v)", got, before)
	}
	status, termination, _, _ := f.lifecycleOf(t, f.employeeID)
	if status != statusDeactivated || termination != termBefore || termination == "" {
		t.Errorf("after a failed unarchive: status %q, termination %q; want deactivated with %q", status, termination, termBefore)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeUnarchived, f.employeeID); n != 0 {
		t.Errorf("%d trail rows after a failed unarchive", n)
	}
}

// TestUnarchiveDB_ASecondUnarchiveWritesNothing: the confirmation's second defence (confirminventory_test.go) -- a
// second spend finds the person not archived: ErrNotArchived, no second trail row. So is an ACTIVE person's.
func TestUnarchiveDB_ASecondUnarchiveWritesNothing(t *testing.T) {
	f := newStaffFixture(t)
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); !errors.Is(err, ErrNotArchived) {
		t.Fatalf("unarchiving an ACTIVE person: %v, want ErrNotArchived", err)
	}
	f.archive(t)
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); err != nil {
		t.Fatalf("the first unarchive: %v", err)
	}
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); !errors.Is(err, ErrNotArchived) {
		t.Fatalf("the second unarchive: %v, want ErrNotArchived", err)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeUnarchived, f.employeeID); n != 1 {
		t.Errorf("%d trail rows after two presses, want 1", n)
	}
}

// TestUnarchiveDB_AnAddressTakenSinceWritesNothing: while the person was archived another live row took their
// address (K-24 allows it: the partial key skips 'deactivated'). The unarchive is ErrUnarchiveEmailTaken --
// employees_tenant_email_key's 23505 recognised by name -- and nothing is written: still archived, every bond as it
// was, no trail row.
func TestUnarchiveDB_AnAddressTakenSinceWritesNothing(t *testing.T) {
	f := newStaffFixture(t)
	address := "taken-" + f.employeeID.String() + "@iso.example"
	f.exec(t, f.tenantID, `UPDATE employees SET email = $3 WHERE tenant_id = $1 AND id = $2`, f.tenantID, f.employeeID, address)
	f.seedBonds(t)
	f.archive(t)
	f.exec(t, f.tenantID, `INSERT INTO employees (tenant_id, location_id, full_name, email) VALUES ($1, $2, 'Address Holder', $3)`,
		f.tenantID, f.locationID, address)
	before := f.bondsOf(t, f.employeeID)

	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); !errors.Is(err, ErrUnarchiveEmailTaken) {
		t.Fatalf("Unarchive: %v, want ErrUnarchiveEmailTaken", err)
	}
	if got := f.bondsOf(t, f.employeeID); got != before {
		t.Errorf("the refused unarchive changed the bonds: %+v, want %+v", got, before)
	}
	if status, _, _, _ := f.lifecycleOf(t, f.employeeID); status != statusDeactivated {
		t.Errorf("the refused unarchive left status %q", status)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeUnarchived, f.employeeID); n != 0 {
		t.Errorf("%d trail rows after a refused unarchive", n)
	}
}

// TestUnarchiveDB_AnIntegrationsRowIsNotBroughtBack (#3b): an archived row with an external_ref is
// ErrUnarchiveExternalRef and nothing is written. Its belt: the statement itself, run on such a row while another
// live row holds the same reference, fails with employees_tenant_external_ref_key's 23505 -- measured here by
// constraint NAME -- and unarchiveWriteErr makes it ErrUnarchiveExternalRefTaken, never a bare error.
func TestUnarchiveDB_AnIntegrationsRowIsNotBroughtBack(t *testing.T) {
	f := newStaffFixture(t)
	ref := "M1707-" + f.employeeID.String()[:8]
	f.exec(t, f.tenantID, `UPDATE employees SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, f.tenantID, f.employeeID, ref)
	f.seedBonds(t)
	f.archive(t)
	before := f.bondsOf(t, f.employeeID)
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); !errors.Is(err, ErrUnarchiveExternalRef) {
		t.Fatalf("Unarchive: %v, want ErrUnarchiveExternalRef", err)
	}
	if got := f.bondsOf(t, f.employeeID); got != before {
		t.Errorf("the refused unarchive changed the bonds: %+v, want %+v", got, before)
	}

	// THE BELT: the integration rehired with a new row under the same reference (K-25); the statement collides.
	f.exec(t, f.tenantID, `INSERT INTO employees (tenant_id, location_id, full_name, external_ref) VALUES ($1, $2, 'Rehired', $3)`,
		f.tenantID, f.locationID, ref)
	var raw error
	_ = f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := f.actor().Mark(ctx, tx); err != nil {
			return err
		}
		_, raw = store.New(tx).UnarchiveEmployee(ctx, store.UnarchiveEmployeeParams{TenantID: f.tenantID, ID: f.employeeID})
		return raw
	})
	var pg *pgconn.PgError
	if !errors.As(raw, &pg) || pg.Code != "23505" || pg.ConstraintName != employeeExternalRefKey {
		t.Fatalf("the statement on a row whose reference is live again: %v, want 23505 on %s", raw, employeeExternalRefKey)
	}
	if got := unarchiveWriteErr(raw); !errors.Is(got, ErrUnarchiveExternalRefTaken) {
		t.Errorf("unarchiveWriteErr(%v) = %v, want ErrUnarchiveExternalRefTaken", raw, got)
	}
}

// TestUnarchive_TheTwoKeysAreRecognisedByName: the mapping, alone -- by constraint name, never by message; another
// unique key or another code stays an error.
func TestUnarchive_TheTwoKeysAreRecognisedByName(t *testing.T) {
	for _, c := range []struct {
		err  *pgconn.PgError
		want error
	}{
		{&pgconn.PgError{Code: "23505", ConstraintName: employeeEmailKey}, ErrUnarchiveEmailTaken},
		{&pgconn.PgError{Code: "23505", ConstraintName: employeeExternalRefKey}, ErrUnarchiveExternalRefTaken},
		{&pgconn.PgError{Code: "23505", ConstraintName: "employees_pkey"}, nil},
		{&pgconn.PgError{Code: "23514", ConstraintName: employeeEmailKey}, nil},
	} {
		got := unarchiveWriteErr(c.err)
		if c.want != nil && !errors.Is(got, c.want) {
			t.Errorf("%s on %s: %v, want %v", c.err.Code, c.err.ConstraintName, got, c.want)
		}
		if c.want == nil && (errors.Is(got, ErrUnarchiveEmailTaken) || errors.Is(got, ErrUnarchiveExternalRefTaken)) {
			t.Errorf("%s on %s became a sentence: %v", c.err.Code, c.err.ConstraintName, got)
		}
	}
}

// TestUnarchiveDB_ALinkedManagerDoesNotBringBackTheirOwnRow (ADR 0037, M17-49): ErrOwnLinkedRow, nothing written;
// CONTROL: the owner brings the same row back.
func TestUnarchiveDB_ALinkedManagerDoesNotBringBackTheirOwnRow(t *testing.T) {
	f := newStaffFixture(t)
	manager := ownCardManager(t, f, f.tenantID, f.employeeID)
	f.archive(t)
	if _, err := f.staff.Unarchive(context.Background(), UnarchiveCommand{TenantID: f.tenantID, EmployeeID: f.employeeID,
		ActorID: manager, Actor: newTestCardActor(f.tenantID, manager)}); !errors.Is(err, ErrOwnLinkedRow) {
		t.Fatalf("the linked manager's own unarchive: %v, want ErrOwnLinkedRow", err)
	}
	if status, _, _, _ := f.lifecycleOf(t, f.employeeID); status != statusDeactivated {
		t.Fatalf("the refused unarchive left status %q", status)
	}
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); err != nil {
		t.Errorf("CONTROL: the owner brings the manager's row back: %v", err)
	}
}

// TestUnarchiveDB_ACommandWithoutAVerifiedActorWritesNothing: no actor, or one of another business or another admin,
// is ErrNoCardActor before anything is read (unitActor) -- for the unarchive and for the archive.
func TestUnarchiveDB_ACommandWithoutAVerifiedActorWritesNothing(t *testing.T) {
	f := newStaffFixture(t)
	for _, a := range []CardActor{nil, newTestCardActor(f.foreignTenant, f.actorID), newTestCardActor(f.tenantID, uuid.New())} {
		if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{TenantID: f.tenantID, EmployeeID: f.employeeID,
			ActorID: f.actorID, Actor: a}); !errors.Is(err, ErrNoCardActor) {
			t.Errorf("Deactivate with actor %v: %v, want ErrNoCardActor", a, err)
		}
	}
	if status, _, _, _ := f.lifecycleOf(t, f.employeeID); status != statusActive {
		t.Fatalf("an actorless archive wrote status %q", status)
	}
	f.archive(t)
	if _, err := f.staff.Unarchive(context.Background(), UnarchiveCommand{TenantID: f.tenantID, EmployeeID: f.employeeID,
		ActorID: f.actorID}); !errors.Is(err, ErrNoCardActor) {
		t.Errorf("Unarchive with no actor: %v, want ErrNoCardActor", err)
	}
}

// archiveClearOfMidnight is how far from Malta's midnight TestArchiveDB_TheLastWorkingDay starts (fixtures.StayClearOf).
const archiveClearOfMidnight = 2 * time.Minute

// TestArchiveDB_TheLastWorkingDay: the archive writes termination_date -- today in the business's zone when none is
// given, the given day otherwise -- and its trail row names it; a day after today, before the hire date or before
// 1900 is refused with nothing written. And the card's writer holds the same rule from the other side: a hire
// date after the last working day is refused.
func TestArchiveDB_TheLastWorkingDay(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	loc, err := time.LoadLocation("Europe/Malta") // the fixture's zone (00001's default)
	if err != nil {
		t.Fatal(err)
	}
	// today here and the archive's own today (its default and its "after today" refusal) must be one day: the test is
	// a handful of writes, far below the bound.
	if waited := fixtures.StayClearOf(fixtures.Midnight, archiveClearOfMidnight, loc); waited > 0 {
		t.Logf("waited %v past Malta's midnight", waited)
	}
	today := workweek.DateIn(time.Now(), loc)
	hire := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if _, err := f.staff.SetEmployment(ctx, f.actor(), f.employeeID, Employment{HireDate: &hire, FixedHours: "0",
		StandardHoursPerDay: "8", DefaultPayType: PayHourly}); err != nil {
		t.Fatal(err)
	}
	day := func(d workweek.Date) *workweek.Date { return &d }
	for _, c := range []struct {
		what string
		date *workweek.Date
		want error
	}{
		{"tomorrow", day(today.AddDays(1)), ErrTerminationInFuture},
		{"the day before the hire date", day(workweek.Date{Year: 2026, Month: time.January, Day: 4}), ErrTerminationBeforeHire},
		{"1899-12-31", day(workweek.Date{Year: 1899, Month: time.December, Day: 31}), ErrTerminationDate},
		{"no calendar day", day(workweek.Date{Year: 2026, Month: time.February, Day: 30}), ErrTerminationDate},
	} {
		if _, err := f.staff.Deactivate(ctx, DeactivateCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: f.actorID,
			Actor: f.actor(), TerminationDate: c.date}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.what, err, c.want)
		}
	}
	if status, _, _, _ := f.lifecycleOf(t, f.employeeID); status != statusActive {
		t.Fatalf("a refused archive wrote status %q", status)
	}

	// The given day (the hire date itself: the earliest allowed).
	if _, err := f.staff.Deactivate(ctx, DeactivateCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: f.actorID,
		Actor: f.actor(), TerminationDate: day(workweek.Date{Year: 2026, Month: time.January, Day: 5})}); err != nil {
		t.Fatal(err)
	}
	if _, termination, _, _ := f.lifecycleOf(t, f.employeeID); termination != "2026-01-05" {
		t.Errorf("the given day wrote %q, want 2026-01-05", termination)
	}
	if detail, _ := f.auditDetail(t, f.tenantID, ActionEmployeeDeactivated, f.employeeID); !strings.Contains(detail, `"termination_date": "2026-01-05"`) {
		t.Errorf("the archive's trail row is %s, want it to name the day", detail)
	}
	// The card's writer: a hire date after the last working day.
	later := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	if _, err := f.staff.SetEmployment(ctx, f.actor(), f.employeeID, Employment{HireDate: &later, FixedHours: "0",
		StandardHoursPerDay: "8", DefaultPayType: PayHourly}); !errors.Is(err, ErrTerminationBeforeHire) {
		t.Errorf("a hire date after the last working day: %v, want ErrTerminationBeforeHire", err)
	}

	// No day given: today in the business's zone.
	if _, err := f.staff.Unarchive(ctx, f.unarchive()); err != nil {
		t.Fatal(err)
	}
	f.archive(t)
	if _, termination, _, _ := f.lifecycleOf(t, f.employeeID); termination != today.String() {
		t.Errorf("no day given wrote %q, want today in Europe/Malta (%s)", termination, today)
	}
}
