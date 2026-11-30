package adminauth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// staffsignin_db_test.go -- M16-52's sign-in against real Postgres (ADR 0051 §2.4): the K comparisons
// whatever the address, and the issue gate under the invitation lock. The fixtures follow
// staffpassword_db_test.go (newStaffFlowWorld): committed as the owner, the password rows taken away
// again at cleanup.

const signinTestPassword = "copper kettle on the shelf"

// withPassword gives the world's person a password for their current address (as the owner: the
// digest is the fixture's, cost 4, so a comparison is cheap) and returns its stamp.
func (sw *staffFlowWorld) withPassword(t *testing.T, password string) time.Time {
	t.Helper()
	sw.w.exec(`INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)
	           ON CONFLICT (tenant_id, employee_id) DO UPDATE SET digest = EXCLUDED.digest, set_email = EXCLUDED.set_email, set_at = clock_timestamp()`,
		sw.tenant, sw.employee, fixtureDigest(t, password), sw.email)
	var at time.Time
	if err := sw.w.owner.QueryRow(context.Background(), `SELECT set_at FROM employee_passwords WHERE tenant_id = $1 AND employee_id = $2`,
		sw.tenant, sw.employee).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// countComparisons replaces the service's two comparison functions with counting ones (real bcrypt
// still decides the real ones; the dummy costs nothing here).
func countComparisons(s *StaffPasswords) (real, dummy *atomic.Int32) {
	real, dummy = &atomic.Int32{}, &atomic.Int32{}
	s.compare = func(d, p string) bool { real.Add(1); return Compare(d, p) }
	s.dummy = func(string) bool { dummy.Add(1); return false }
	return real, dummy
}

// TestStaffSignin_H52a_EveryFailureIsFlatAndPaysK is [H52-a]: five ways an address and a password open
// nothing -- an unknown address, an address that cannot be one, a wrong password, a person without a
// password and a business whose switch is off -- each end with no workplace and EXACTLY K comparisons
// (real + dummy). CONTROL: the right password opens the one workplace, also for K.
func TestStaffSignin_H52a_EveryFailureIsFlatAndPaysK(t *testing.T) {
	sw := newStaffFlowWorld(t)
	ctx := context.Background()
	noPassword := newStaffFlowWorld(t)
	switchedOff := newStaffFlowWorld(t)
	switchedOff.withPassword(t, signinTestPassword)
	switchedOff.w.exec(`UPDATE tenants SET staff_password_signin = false WHERE id = $1`, switchedOff.tenant)

	sw.withPassword(t, signinTestPassword)
	for _, tc := range []struct {
		name      string
		s         *StaffPasswords
		email, pw string
	}{
		{"an unknown address", sw.svc, "nobody-" + uuid.NewString() + "@staff.example", signinTestPassword},
		{"an address that cannot be one", sw.svc, "no-at-sign", signinTestPassword},
		{"a wrong password", sw.svc, sw.email, "a different kettle entirely"},
		{"a person without a password", noPassword.svc, noPassword.email, signinTestPassword},
		{"a business whose switch is off", switchedOff.svc, switchedOff.email, signinTestPassword},
	} {
		t.Run(tc.name, func(t *testing.T) {
			real, dummy := countComparisons(tc.s)
			res, err := tc.s.Signin(ctx, tc.email, tc.pw)
			if err != nil || len(res.Matches) != 0 {
				t.Fatalf("Signin = %d match(es) (%v), want none", len(res.Matches), err)
			}
			if n := real.Load() + dummy.Load(); n != StaffSigninComparisons {
				t.Fatalf("%d comparison(s) (%d real, %d dummy), want exactly K = %d", n, real.Load(), dummy.Load(), StaffSigninComparisons)
			}
		})
	}
	real, dummy := countComparisons(sw.svc)
	res, err := sw.svc.Signin(ctx, sw.email, signinTestPassword)
	if err != nil || len(res.Matches) != 1 || res.Matches[0].TenantID != sw.tenant || res.Matches[0].EmployeeID != sw.employee {
		t.Fatalf("CONTROL: the right password = %+v (%v)", res, err)
	}
	if real.Load() != 1 || dummy.Load() != StaffSigninComparisons-1 {
		t.Fatalf("CONTROL: %d real and %d dummy comparison(s)", real.Load(), dummy.Load())
	}
	if wrong, _ := sw.svc.Signin(ctx, sw.email, "a different kettle entirely"); len(wrong.Misses) != 1 || wrong.Misses[0].EmployeeID != sw.employee {
		t.Fatalf("a wrong password names %v as missed, want the person (the trail's row)", wrong.Misses)
	}
	// A deployment open to no business looks nothing up and still pays K.
	closed, err := NewStaffPasswords(testDB(t), testConfig())
	if err != nil {
		t.Fatal(err)
	}
	real, dummy = countComparisons(closed)
	if res, err := closed.Signin(ctx, sw.email, signinTestPassword); err != nil || len(res.Matches) != 0 || real.Load()+dummy.Load() != StaffSigninComparisons {
		t.Fatalf("an empty list: %+v (%v), %d comparisons", res, err, real.Load()+dummy.Load())
	}
}

// gate runs the issue gate in the person's business, under the invitation lock (IssueAndDeliver's order).
func (sw *staffFlowWorld) gate(t *testing.T, m StaffSigninMatch) error {
	t.Helper()
	return testDB(t).WithTenant(context.Background(), sw.tenant, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockTenantForInviteLimits(ctx, sw.tenant); err != nil {
			return err
		}
		return sw.svc.IssueGate(m)(ctx, q)
	})
}

// TestStaffSignin_H52l_TheGateCountsAndReasks is [H52-l] and the gate's second half: the person's sixth
// password sign-in invitation in an hour is refused (an employer's invitations do not count), and a
// password set since the comparison -- a new stamp -- or a revoked app sign-in refuses the issue.
func TestStaffSignin_H52l_TheGateCountsAndReasks(t *testing.T) {
	sw := newStaffFlowWorld(t)
	stamp := sw.withPassword(t, signinTestPassword)
	m := StaffSigninMatch{TenantID: sw.tenant, EmployeeID: sw.employee, SetAt: stamp}
	if err := sw.gate(t, m); err != nil {
		t.Fatalf("POSITIVE CONTROL: a fresh person's gate: %v", err)
	}
	plant := func(origin string) {
		sw.w.exec(`INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, origin, cancelled_at)
		           VALUES ($1, $2, encode(sha256(gen_random_uuid()::text::bytea), 'hex'), now() + interval '1 day', $3, now())`,
			sw.tenant, sw.employee, origin)
	}
	for range PasswordInviteHourLimit - 1 {
		plant("password")
	}
	plant("employer")
	plant("employer")
	if err := sw.gate(t, m); err != nil {
		t.Fatalf("the fifth password invitation of the hour (employer ones beside it): %v", err)
	}
	plant("password")
	if err := sw.gate(t, m); !errors.Is(err, ErrPasswordInviteLimit) {
		t.Fatalf("[H52-l] the sixth password invitation of the hour: %v, want ErrPasswordInviteLimit", err)
	}
	sw.w.exec(`UPDATE employee_invites SET created_at = now() - interval '2 hours' WHERE tenant_id = $1 AND origin = 'password'`, sw.tenant)
	if err := sw.gate(t, m); err != nil {
		t.Fatalf("an hour later: %v", err)
	}
	newer := sw.withPassword(t, "a brand new kettle song")
	if newer.Equal(stamp) {
		t.Fatal("PREMISE: the new password did not move the stamp")
	}
	if err := sw.gate(t, m); !errors.Is(err, ErrSigninChanged) {
		t.Fatalf("a password set since the comparison: %v, want ErrSigninChanged", err)
	}
	m.SetAt = newer
	if err := sw.gate(t, m); err != nil {
		t.Fatalf("the current stamp: %v", err)
	}
	sw.w.exec(`UPDATE employees SET app_signin_revoked_at = now() WHERE id = $1`, sw.employee)
	t.Cleanup(func() { sw.w.exec(`UPDATE employees SET app_signin_revoked_at = NULL WHERE id = $1`, sw.employee) })
	if err := sw.gate(t, m); !errors.Is(err, ErrSigninChanged) {
		t.Fatalf("a revoked app sign-in: %v, want ErrSigninChanged", err)
	}
}
