package adminauth

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
)

// staffpassword_db_test.go -- the staff app password's service (M16-51) against real Postgres: the link
// request's transaction (re-read, live link, budgets, mint) and the setting's (link spent, others
// revoked, digest written, password invitations cancelled). The fixtures are committed as the owner and
// the two tables' rows taken away again (00118's Down refuses while they exist); the business, its venue
// and its person stay inert (rls_test.go's convention). Nothing here prints an address or a token.

// staffFlowWorld is one business whose switch is on, one venue and one active person.
type staffFlowWorld struct {
	w                *idWorld
	tenant, employee uuid.UUID
	email            string
	svc              *StaffPasswords
}

func newStaffFlowWorld(t *testing.T) *staffFlowWorld {
	t.Helper()
	d := testDB(t)
	owner := ownerConn(t)
	w := &idWorld{t: t, owner: owner}
	tenant := w.tenant("M16-51 Staff Co")
	venue, employee := uuid.New(), uuid.New()
	email := "m1651-" + uuid.NewString() + "@staff.example"
	w.exec(`UPDATE tenants SET staff_password_signin = true WHERE id = $1`, tenant)
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M16-51 venue')`, venue, tenant)
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, email, status) VALUES ($1, $2, $3, 'Maria Borg', $4, 'active')`,
		employee, tenant, venue, email)
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM employee_password_links WHERE tenant_id = $1`,
			`DELETE FROM employee_passwords WHERE tenant_id = $1`,
			`UPDATE employee_invites SET origin = 'employer' WHERE tenant_id = $1`,
		} {
			if _, err := owner.Exec(context.Background(), sql, tenant); err != nil {
				t.Errorf("cleanup %s: %v", sql, err)
			}
		}
	})
	cfg := testConfig()
	cfg.StaffPasswordTenants = config.NewStaffPasswordTenants(false, tenant)
	svc, err := NewStaffPasswords(d, cfg)
	if err != nil {
		t.Fatal(err)
	}
	svc.digest = func(pw string) (string, error) { return fixtureDigest(t, pw), nil }
	return &staffFlowWorld{w: w, tenant: tenant, employee: employee, email: email, svc: svc}
}

// TestStaffPasswords_TheFlowAgainstTheDatabase drives RequestLinks and SetPassword end to end: one link to
// the stored address; a second request while it lives mints nothing ([H51-d]); setting the password
// spends the link, writes the digest for the current address and cancels the person's pending password
// invitation but not the employer's ([H51-m]); the spent link cannot set it again; the person's budget
// then stops a third link within the hour; an address that matches nobody mints nothing ([H51-c]).
func TestStaffPasswords_TheFlowAgainstTheDatabase(t *testing.T) {
	sw := newStaffFlowWorld(t)
	ctx := context.Background()
	if res, err := sw.svc.RequestLinks(ctx, "nobody-"+uuid.NewString()+"@staff.example", nil); err != nil || len(res.Grants)+len(res.Skipped) != 0 {
		t.Fatalf("an unknown address: %d grants, %d skipped (%v)", len(res.Grants), len(res.Skipped), err)
	}
	first, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(first.Grants) != 1 {
		t.Fatalf("the first request: %d grants (%v), want 1", len(first.Grants), err)
	}
	g := first.Grants[0]
	if g.TenantID != sw.tenant || g.EmployeeID != sw.employee || g.Recipient != sw.email {
		t.Fatal("the link is not the person's, or not to the stored address")
	}
	second, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(second.Grants) != 0 || len(second.Skipped) != 1 || second.Skipped[0].Reason != StaffLinkSkipLive {
		t.Fatalf("[H51-d] a request while the link lives: %d grants, skipped %v (%v)", len(second.Grants), second.Skipped, err)
	}
	byPassword, byEmployer := uuid.New(), uuid.New()
	sw.w.exec(`INSERT INTO employee_invites (id, tenant_id, employee_id, code_hash, expires_at, origin) VALUES ($1, $2, $3, $4, now() + interval '1 day', 'password')`,
		byPassword, sw.tenant, sw.employee, uuid.NewString()[:8]+uuid.NewString()[:8]+"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	sw.w.exec(`INSERT INTO employee_invites (id, tenant_id, employee_id, code_hash, expires_at) VALUES ($1, $2, $3, $4, now() + interval '7 days')`,
		byEmployer, sw.tenant, sw.employee, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"+uuid.NewString()[:8]+uuid.NewString()[:8])
	set, refusal, err := sw.svc.SetPassword(ctx, g.Token, "copper kettle on the shelf")
	if err != nil || refusal != nil || set.EmployeeID != sw.employee || set.CancelledInvites != 1 {
		t.Fatalf("setting the password: %+v refusal %v (%v)", set, refusal, err)
	}
	if n := sw.w.int(`SELECT count(*) FROM employee_passwords WHERE tenant_id = $1 AND employee_id = $2 AND set_email = $3`, sw.tenant, sw.employee, sw.email); n != 1 {
		t.Fatal("the digest is not written for the current address")
	}
	if n := sw.w.int(`SELECT count(*) FROM employee_invites WHERE id = $1 AND cancelled_at IS NOT NULL`, byPassword); n != 1 {
		t.Fatal("[H51-m] the password sign-in's invitation was not cancelled")
	}
	if n := sw.w.int(`SELECT count(*) FROM employee_invites WHERE id = $1 AND cancelled_at IS NULL`, byEmployer); n != 1 {
		t.Fatal("[H51-m] the employer's invitation was touched")
	}
	if _, refusal, err := sw.svc.SetPassword(ctx, g.Token, "copper kettle on the shelf"); !errors.Is(err, ErrStaffLinkUnusable) || refusal == nil || refusal.Reason != StaffLinkRefusedDead {
		t.Fatalf("a spent link set it again: %v (refusal %+v)", err, refusal)
	}
	third, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(third.Grants) != 0 || len(third.Skipped) != 1 || third.Skipped[0].Reason != StaffLinkSkipPersonBudget {
		t.Fatalf("a third request within the hour: %d grants, skipped %v (%v); want the person's budget", len(third.Grants), third.Skipped, err)
	}
	if _, _, err := sw.svc.SetPassword(ctx, ParseStaffPasswordToken("junk"), "copper kettle on the shelf"); !errors.Is(err, ErrStaffLinkUnusable) {
		t.Fatalf("a junk token: %v", err)
	}
	if _, _, err := sw.svc.SetPassword(ctx, g.Token, "password1"); !errors.Is(err, ErrStaffPasswordCommon) {
		t.Fatalf("[H51-h] a listed password: %v", err)
	}
}

// TestStaffPasswords_H51n_AnAddressChangedSinceTheLinkKillsIt is [H51-n] through the service: a link minted
// to an address that changed afterwards answers ErrStaffLinkUnusable naming the address, and no password
// is written.
func TestStaffPasswords_H51n_AnAddressChangedSinceTheLinkKillsIt(t *testing.T) {
	sw := newStaffFlowWorld(t)
	ctx := context.Background()
	first, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(first.Grants) != 1 {
		t.Fatalf("the request: %d grants (%v)", len(first.Grants), err)
	}
	sw.w.exec(`UPDATE employees SET email = $2 WHERE id = $1`, sw.employee, "moved-"+uuid.NewString()+"@staff.example")
	_, refusal, err := sw.svc.SetPassword(ctx, first.Grants[0].Token, "copper kettle on the shelf")
	if !errors.Is(err, ErrStaffLinkUnusable) || refusal == nil || refusal.Reason != StaffLinkRefusedAddress {
		t.Fatalf("a link to a changed address: %v (refusal %+v)", err, refusal)
	}
	if n := sw.w.int(`SELECT count(*) FROM employee_passwords WHERE tenant_id = $1`, sw.tenant); n != 0 {
		t.Fatal("a password was written through a link to a changed address")
	}
}

// TestStaffPasswords_H51p_AnExpiredLiveLinkGivesWayToANewOne is [H51-p] through the service: a link that
// expired unspent and unrevoked still holds the one-live-link index, yet the next request mints a new
// link (its transaction revokes the expired one first), and the expired link's token sets nothing.
func TestStaffPasswords_H51p_AnExpiredLiveLinkGivesWayToANewOne(t *testing.T) {
	sw := newStaffFlowWorld(t)
	ctx := context.Background()
	first, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(first.Grants) != 1 {
		t.Fatalf("the first request: %d grants (%v)", len(first.Grants), err)
	}
	old := first.Grants[0]
	// Two hours old, expired an hour ago: out of the person's hourly budget, still live by the index.
	sw.w.exec(`UPDATE employee_password_links SET created_at = now() - interval '2 hours', expires_at = now() - interval '1 hour' WHERE id = $1`, old.LinkID)
	if n := sw.w.int(`SELECT count(*) FROM employee_password_links WHERE id = $1 AND used_at IS NULL AND revoked_at IS NULL`, old.LinkID); n != 1 {
		t.Fatal("PREMISE: the expired link is not live by the index")
	}
	next, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(next.Grants) != 1 || len(next.Skipped) != 0 {
		t.Fatalf("[H51-p] a request after the link expired: %d grants, skipped %v (%v); want a new link", len(next.Grants), next.Skipped, err)
	}
	if next.Grants[0].LinkID == old.LinkID {
		t.Fatal("[H51-p] the new grant is the expired link")
	}
	if n := sw.w.int(`SELECT count(*) FROM employee_password_links WHERE id = $1 AND revoked_at IS NOT NULL`, old.LinkID); n != 1 {
		t.Fatal("[H51-p] the expired link was not revoked")
	}
	if _, refusal, err := sw.svc.SetPassword(ctx, old.Token, "copper kettle on the shelf"); !errors.Is(err, ErrStaffLinkUnusable) || refusal == nil || refusal.Reason != StaffLinkRefusedDead {
		t.Fatalf("the expired link set a password: %v (refusal %+v)", err, refusal)
	}
	if _, refusal, err := sw.svc.SetPassword(ctx, next.Grants[0].Token, "copper kettle on the shelf"); err != nil || refusal != nil {
		t.Fatalf("POSITIVE CONTROL: the new link: %v (refusal %+v)", err, refusal)
	}
}

// TestStaffPasswords_AWithdrawnLinkLetsThePersonAskAgainAtOnce pins the security lens's LOW finding through
// the service: a link the outbox would not take (or could not send) is withdrawn, and the person -- who
// received nothing -- may ask again at once: neither the live link nor their hourly budget stops it.
// CONTROL: a link merely revoked (the old withdrawal) still spends the hourly budget.
func TestStaffPasswords_AWithdrawnLinkLetsThePersonAskAgainAtOnce(t *testing.T) {
	sw := newStaffFlowWorld(t)
	ctx := context.Background()
	first, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(first.Grants) != 1 {
		t.Fatalf("the first request: %d grants (%v)", len(first.Grants), err)
	}
	if err := sw.svc.Withdraw(ctx, first.Grants[0]); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	again, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(again.Grants) != 1 || len(again.Skipped) != 0 {
		t.Fatalf("asking again after a withdrawn link: %d grants, skipped %v (%v); want a new link", len(again.Grants), again.Skipped, err)
	}
	// The withdrawn link is gone: an unknown token (no refusal row -- there is no link to name).
	if _, refusal, err := sw.svc.SetPassword(ctx, first.Grants[0].Token, "copper kettle on the shelf"); !errors.Is(err, ErrStaffLinkUnusable) || refusal != nil {
		t.Fatalf("the withdrawn link: %v (refusal %+v), want an unknown link", err, refusal)
	}
	sw.w.exec(`UPDATE employee_password_links SET revoked_at = now() WHERE id = $1`, again.Grants[0].LinkID)
	stopped, err := sw.svc.RequestLinks(ctx, sw.email, nil)
	if err != nil || len(stopped.Grants) != 0 || len(stopped.Skipped) != 1 || stopped.Skipped[0].Reason != StaffLinkSkipPersonBudget {
		t.Fatalf("CONTROL: after a revoked link: %d grants, skipped %v (%v); want the person's budget", len(stopped.Grants), stopped.Skipped, err)
	}
}
