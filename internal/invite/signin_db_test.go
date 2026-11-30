package invite

// signin_db_test.go -- M16-52 (ADR 0051 §2.4) against real Postgres: a password sign-in's invitation
// (origin 'password'), the retiring rule in both directions, the consumption's sibling retirement, the
// revocation a "Delete my account" stamps, the narrowed lookup and the employer-only count. Fixtures are
// committed and not cleaned up (manager_db_test.go's convention); 00118's Down walk sets a password
// sign-in's invitation and a revoked app sign-in aside itself.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
)

// issuePassword issues a password sign-in's invitation with an open gate.
func issuePassword(t *testing.T, m *Manager, f fixture) (Invite, Code) {
	t.Helper()
	ch := &captureChannel{}
	inv, err := m.IssueAndDeliver(context.Background(), IssueParams{
		TenantID: f.tenantID, EmployeeID: f.employeeID, TTL: PasswordInviteTTL, Origin: OriginPassword,
		Gate: func(context.Context, *store.Queries) error { return nil },
	}, ch)
	if err != nil {
		t.Fatalf("IssueAndDeliver (password): %v", err)
	}
	return inv, ch.code(t)
}

// inviteState reads one invitation's origin and whether it was cancelled.
func inviteState(t *testing.T, d *db.DB, f fixture, id uuid.UUID) (origin string, cancelled bool) {
	t.Helper()
	err := d.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT origin, cancelled_at IS NOT NULL FROM employee_invites WHERE tenant_id = $1 AND id = $2`,
			f.tenantID, id).Scan(&origin, &cancelled)
	})
	if err != nil {
		t.Fatalf("read the invitation: %v", err)
	}
	return origin, cancelled
}

func execAs(t *testing.T, d *db.DB, f fixture, sql string, args ...any) {
	t.Helper()
	if err := d.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, sql, args...)
		return e
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func countAs(t *testing.T, d *db.DB, f fixture, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := d.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&n)
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// TestPasswordInvite_H52b_OneRowForADayAndNoCredential is [H52-b] at the issuing layer: a password
// sign-in's invitation is ONE origin='password' row living 24 hours, and issuing it creates no session
// and no app device -- the phone is bound only at its first plaque, live QR or approval.
func TestPasswordInvite_H52b_OneRowForADayAndNoCredential(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusActive, "Kebab-WiFi")
	inv, _ := issuePassword(t, m, f)
	if origin, cancelled := inviteState(t, d, f, inv.ID); origin != OriginPassword || cancelled {
		t.Fatalf("the invitation's origin %q, cancelled %v; want password, live", origin, cancelled)
	}
	if life := inv.ExpiresAt.Sub(inv.CreatedAt); life < 24*time.Hour-time.Minute || life > 24*time.Hour+time.Minute {
		t.Errorf("the invitation lives %v, want a day", life)
	}
	if n := countAs(t, d, f, `SELECT (SELECT count(*) FROM sessions WHERE tenant_id = $1 AND employee_id = $2)
	                             + (SELECT count(*) FROM app_devices WHERE tenant_id = $1 AND employee_id = $2)`, f.tenantID, f.employeeID); n != 0 {
		t.Fatalf("issuing a password sign-in's invitation created %d session(s) or device(s)", n)
	}
	// The gate is required, and a refusal from it mints nothing and retires nothing.
	if _, err := m.IssueAndDeliver(context.Background(), IssueParams{TenantID: f.tenantID, EmployeeID: f.employeeID,
		TTL: PasswordInviteTTL, Origin: OriginPassword}, &captureChannel{}); err == nil {
		t.Error("a password sign-in's invitation without a gate was issued")
	}
	refused := errors.New("gate says no")
	if _, err := m.IssueAndDeliver(context.Background(), IssueParams{TenantID: f.tenantID, EmployeeID: f.employeeID,
		TTL: PasswordInviteTTL, Origin: OriginPassword, Gate: func(context.Context, *store.Queries) error { return refused }}, &captureChannel{}); !errors.Is(err, refused) {
		t.Fatalf("a refusing gate: %v", err)
	}
	if _, cancelled := inviteState(t, d, f, inv.ID); cancelled {
		t.Fatal("a refused press retired the live invitation")
	}
	if _, err := m.IssueAndDeliver(context.Background(), IssueParams{TenantID: f.tenantID, EmployeeID: f.employeeID,
		Origin: "self"}, &captureChannel{}); err == nil {
		t.Error("an unknown origin was issued")
	}
}

// TestIssue_H52j_RetiresBothOrigins is [H52-j]: the issuing rule is unchanged -- a new invitation retires
// every pending one of the person, whatever its origin, in both directions.
func TestIssue_H52j_RetiresBothOrigins(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusInvited, "")
	employer, _ := issue(t, m, f, 0)
	password, _ := issuePassword(t, m, f)
	if _, cancelled := inviteState(t, d, f, employer.ID); !cancelled {
		t.Error("a password sign-in's invitation left the employer's alive")
	}
	again, _ := issue(t, m, f, 0)
	if _, cancelled := inviteState(t, d, f, password.ID); !cancelled {
		t.Error("an employer's invitation left the password sign-in's alive")
	}
	if origin, cancelled := inviteState(t, d, f, again.ID); origin != OriginEmployer || cancelled {
		t.Errorf("the newest invitation: origin %q, cancelled %v", origin, cancelled)
	}
}

// TestCountRecentInvites_H52k_CountsTheEmployersAlone is [H52-k]: the e-mail route's limits count only
// the employer's invitations -- a password sign-in's never spend the manager's presses.
func TestCountRecentInvites_H52k_CountsTheEmployersAlone(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusActive, "")
	issue(t, m, f, 0)
	for range 3 {
		issuePassword(t, m, f)
	}
	var n store.CountRecentInvitesRow
	if err := d.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		n, e = store.New(tx).CountRecentInvites(ctx, store.CountRecentInvitesParams{TenantID: f.tenantID, EmployeeID: f.employeeID})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if n.TenantLastHour != 1 || n.TenantLastDay != 1 || n.EmployeeLastHour != 1 {
		t.Fatalf("CountRecentInvites = %+v, want the one employer invitation", n)
	}
}

// TestLookup_H52p_APasswordInvitationNamesNoVenueAndNoNetwork is [H52-p]: a password sign-in's
// invitation's lookup carries the person and the employer but neither the venue's name nor its Wi-Fi;
// the employer's invitation still carries both (CONTROL).
func TestLookup_H52p_APasswordInvitationNamesNoVenueAndNoNetwork(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusInvited, "Kebab-WiFi")
	_, employerCode := issue(t, m, f, 0)
	look, err := m.Lookup(context.Background(), employerCode)
	if err != nil || look.LocationName != "St Julians" || look.WiFiSSID != "Kebab-WiFi" || look.Origin != OriginEmployer {
		t.Fatalf("CONTROL: the employer's lookup = %+v (%v)", look, err)
	}
	_, code := issuePassword(t, m, f)
	look, err = m.Lookup(context.Background(), code)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if look.LocationName != "" || look.WiFiSSID != "" {
		t.Errorf("a password sign-in's lookup names the venue %q and the network %q", look.LocationName, look.WiFiSSID)
	}
	if look.FullName != "Maria Borg" || look.TenantName != "Invite Test Ltd" || look.Origin != OriginPassword {
		t.Errorf("a password sign-in's lookup = %+v; the person and the employer must stay", look)
	}
}

// TestConsume_H52c_APasswordActivationRetiresTheEmployersCode is [H52-c]: two spendable codes of one
// person (the issuing rule normally prevents it -- a race, or a row from another path); completing with
// the password sign-in's retires the employer's in the same transaction, and the employer's code then
// completes nothing. And the other way round for the employer's.
func TestConsume_H52c_APasswordActivationRetiresTheEmployersCode(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusInvited, "")
	_, password := issuePassword(t, m, f)
	employer := m.plantCode(t, d, f, OriginEmployer)
	act, err := m.Activate(context.Background(), password, consent(t, m, password))
	if err != nil {
		t.Fatalf("Activate (password): %v", err)
	}
	if act.Origin != OriginPassword || act.SiblingsCancelled != 1 {
		t.Fatalf("the activation: origin %q, %d sibling(s) retired; want password, 1", act.Origin, act.SiblingsCancelled)
	}
	if _, err := m.Activate(context.Background(), employer, newBinding(t)); !errors.Is(err, ErrCodeCancelled) {
		t.Fatalf("[H52-c] the employer's code after a password activation: %v, want ErrCodeCancelled", err)
	}

	g := newFixture(t, d, statusInvited, "")
	_, emp := issue(t, m, g, 0)
	pw := m.plantCode(t, d, g, OriginPassword)
	if act, err := m.Activate(context.Background(), emp, consent(t, m, emp)); err != nil || act.SiblingsCancelled != 1 || act.Origin != OriginEmployer {
		t.Fatalf("Activate (employer): %+v, %v", act, err)
	}
	if _, err := m.Activate(context.Background(), pw, newBinding(t)); !errors.Is(err, ErrCodeCancelled) {
		t.Fatalf("the password code after the employer's activation: %v, want ErrCodeCancelled", err)
	}
}

// plantCode writes a second spendable invitation directly (tappa_app may INSERT), so two live codes
// coexist -- the shape only a race or another writer leaves.
func (m *Manager) plantCode(t *testing.T, d *db.DB, f fixture, origin string) Code {
	t.Helper()
	c, err := newCode()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := c.hash(m.hmacKey.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	execAs(t, d, f, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, origin) VALUES ($1, $2, $3, now() + interval '1 day', $4)`,
		f.tenantID, f.employeeID, hash, origin)
	return c
}

// TestConsume_ARevokedAppSigninRefusesAPasswordCode: after the person's "Delete my account" stamped
// employees.app_signin_revoked_at, a password sign-in's code is refused -- by the lookup and by the
// consuming statement, without burning it -- while an EMPLOYER's code completes and clears the stamp
// (ADR 0051 §2.4.5, [B3-N-M2]; the database half of [H52-o]).
func TestConsume_ARevokedAppSigninRefusesAPasswordCode(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusActive, "")
	_, password := issuePassword(t, m, f)
	b := consent(t, m, password)
	execAs(t, d, f, `UPDATE employees SET app_signin_revoked_at = now() WHERE tenant_id = $1 AND id = $2`, f.tenantID, f.employeeID)
	if _, err := m.Lookup(context.Background(), password); !errors.Is(err, ErrSigninRevoked) {
		t.Errorf("the lookup of a password code after the revocation: %v, want ErrSigninRevoked", err)
	}
	if _, err := m.Activate(context.Background(), password, b); !errors.Is(err, ErrSigninRevoked) {
		t.Fatalf("a password code after the revocation: %v, want ErrSigninRevoked", err)
	}
	if n := countAs(t, d, f, `SELECT count(*) FROM employee_invites WHERE tenant_id = $1 AND employee_id = $2 AND used_at IS NOT NULL`, f.tenantID, f.employeeID); n != 0 {
		t.Fatal("the refused password code was burned")
	}
	_, employer := issue(t, m, f, 0)
	if _, err := m.Activate(context.Background(), employer, consent(t, m, employer)); err != nil {
		t.Fatalf("an employer's code after the revocation: %v", err)
	}
	if n := countAs(t, d, f, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND app_signin_revoked_at IS NULL`, f.tenantID, f.employeeID); n != 1 {
		t.Fatal("the employer's consumption did not clear the revocation")
	}
}

// TestRetireUndelivered_LeavesAPasswordCodeAlone (M16-52 review): the K-17 queue giving up on a person
// retires the employer's undelivered invitations only -- a password sign-in's live code, handed to the
// app in the sign-in's answer, survives it. CONTROL: an undelivered employer invitation is retired.
func TestRetireUndelivered_LeavesAPasswordCodeAlone(t *testing.T) {
	m, d := testManager(t)
	f := newFixture(t, d, statusActive, "")
	pw, _ := issuePassword(t, m, f)
	m.plantCode(t, d, f, OriginEmployer)
	var n int64
	if err := d.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		n, e = store.New(tx).RetireUndeliveredInvites(ctx, store.RetireUndeliveredInvitesParams{TenantID: f.tenantID, EmployeeID: f.employeeID})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("RetireUndeliveredInvites retired %d invitation(s), want the employer's one", n)
	}
	if _, cancelled := inviteState(t, d, f, pw.ID); cancelled {
		t.Fatal("the queue's give-up retired a live password sign-in code")
	}
}
