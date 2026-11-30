package adminauth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
)

// THE STAFF PASSWORD SIGN-IN (M16-52, ADR 0051 §2.4; the HTTP surface is internal/handler's POST
// /app/v1/signin).
//
// An e-mail address and a password come in; what goes out is WHICH of the address's workplaces the
// password opens -- never a session, never a device. The caller then issues, in each such business, an
// activation invitation (origin 'password', a day's life) whose code goes back to the app, and the phone
// is bound to the employer only at its first plaque, live QR or manager approval (ADR 0026's rule, kept:
// the password alone binds nothing).
//
// THE ORDER (ADR 0051 §2.4.1) -- the caller's in-memory budgets are spent first, then here:
//
//	WorkGate        one place in the process-wide password work gate for the whole comparison (ErrBusy:
//	                nothing was looked up)
//	candidates      00118's resolve_staff_signin_candidates: at most three people the address belongs to,
//	                oldest business first, every filter before the LIMIT, and only rows whose password
//	                was set for that same, current address -- a row an attacker can create has none
//	stamps          each candidate's password stamp (set_at) read in its business, then the candidates
//	                resolved AGAIN and kept only where the digest did not move in between: the stamp is
//	                then the version of the very digest compared (the issue gate re-asks it under the
//	                invitation lock -- IssueGate)
//	K comparisons   EXACTLY StaffSigninComparisons bcrypt comparisons, every time: one per candidate and
//	                the dummy for the rest -- an unknown address, a known one and one with three
//	                workplaces cost the same
//
// WHAT NEVER LEAVES THIS FILE: the password (compared, never stored, never in an error), the address (no
// error and no field carries it), the digest (db.PasswordHash, revealed only into Compare).

// StaffSigninComparisons is K (ADR 0051 §2.4.1): the bcrypt comparisons every sign-in pays, whatever the
// address -- the resolver's LIMIT 3.
const StaffSigninComparisons = 3

// PasswordInviteHourLimit is how many invitations a password sign-in may issue to one person in an
// hour (ADR 0051 §2.5: "parola daveti -- kişi 5 / sa"), counted under the invitation lock (IssueGate).
const PasswordInviteHourLimit = 5

var (
	// ErrPasswordInviteLimit: the person's password-sign-in invitations of the last hour are spent.
	ErrPasswordInviteLimit = errors.New("adminauth: the person's password sign-in invitations of the hour are spent")
	// ErrSigninChanged: between the comparison and the issue, something the sign-in stood on changed --
	// a new password (whose transaction cancelled the codes the old one bought), the address, the
	// person's status or revocation, the business's switch or suspension. Nothing is issued.
	ErrSigninChanged = errors.New("adminauth: the sign-in no longer holds")
)

// StaffSigninMatch is a workplace the password opened: the person, and the stamp of the password that
// was verified (IssueGate's version check).
type StaffSigninMatch struct {
	TenantID, EmployeeID uuid.UUID
	SetAt                time.Time
}

// StaffSigninMiss is a candidate the password did NOT open: the person whose trail gets the
// staff.signin.failed row (ids only).
type StaffSigninMiss struct {
	TenantID, EmployeeID uuid.UUID
}

// StaffSignin is one sign-in's outcome. No match is the failure; the caller answers it ONE way whatever
// the reason (unknown address, wrong password, nobody eligible).
type StaffSignin struct {
	Matches []StaffSigninMatch
	Misses  []StaffSigninMiss
}

// staffSigninCandidate is a resolver row with its stamp.
type staffSigninCandidate struct {
	db.StaffSigninCandidate
	setAt time.Time
}

// Signin compares password against the address's candidates: always StaffSigninComparisons bcrypt
// comparisons inside the work gate. ErrBusy: the gate was full and nothing was looked up. Any other error
// is the database's, and nothing was decided.
func (s *StaffPasswords) Signin(ctx context.Context, email, password string) (StaffSignin, error) {
	var out StaffSignin
	release, err := s.gate.enter(ctx)
	if err != nil {
		return out, err
	}
	defer release()

	cands, err := s.signinCandidates(ctx, strings.TrimSpace(email))
	if err != nil {
		return out, fmt.Errorf("adminauth: staff sign-in: %w", err)
	}
	for i := range StaffSigninComparisons {
		if i >= len(cands) {
			s.dummy(password)
			continue
		}
		c := cands[i]
		if s.compare(c.PasswordHash.RevealForPasswordComparison(), password) {
			out.Matches = append(out.Matches, StaffSigninMatch{TenantID: c.TenantID, EmployeeID: c.EmployeeID, SetAt: c.setAt})
		} else {
			out.Misses = append(out.Misses, StaffSigninMiss{TenantID: c.TenantID, EmployeeID: c.EmployeeID})
		}
	}
	return out, nil
}

// signinCandidates is the resolver, the stamps and the second resolution (Signin's order). An address
// that cannot be one -- empty, longer than the column allows, no "@" -- or a deployment open to no
// business has no candidate, and costs no query.
func (s *StaffPasswords) signinCandidates(ctx context.Context, email string) ([]staffSigninCandidate, error) {
	if !s.scope.Enabled() || email == "" || len(email) > maxStaffEmailBytes || !strings.Contains(email, "@") {
		return nil, nil
	}
	first, err := s.data.ResolveStaffSigninCandidates(ctx, email, s.scope.IDs(), s.scope.All())
	if err != nil || len(first) == 0 {
		return nil, err
	}
	stamps := make(map[[2]uuid.UUID]time.Time, len(first))
	for _, c := range first {
		at, ok, err := s.stamp(ctx, c.TenantID, c.EmployeeID)
		if err != nil {
			return nil, err
		}
		if ok {
			stamps[[2]uuid.UUID{c.TenantID, c.EmployeeID}] = at
		}
	}
	// THE SECOND RESOLUTION: a password set between the first resolution and the stamp's read would pair
	// the old digest with the new stamp. Kept only where the digest is the one the first resolution read.
	again, err := s.data.ResolveStaffSigninCandidates(ctx, email, s.scope.IDs(), s.scope.All())
	if err != nil {
		return nil, err
	}
	before := make(map[[2]uuid.UUID]string, len(first))
	for _, c := range first {
		before[[2]uuid.UUID{c.TenantID, c.EmployeeID}] = c.PasswordHash.RevealForPasswordComparison()
	}
	out := make([]staffSigninCandidate, 0, len(again))
	for _, c := range again {
		k := [2]uuid.UUID{c.TenantID, c.EmployeeID}
		at, stamped := stamps[k]
		if d, seen := before[k]; !seen || !stamped || d != c.PasswordHash.RevealForPasswordComparison() {
			continue
		}
		out = append(out, staffSigninCandidate{StaffSigninCandidate: c, setAt: at})
	}
	return out, nil
}

// stamp reads one person's password stamp in their business; ok false when they have no password row.
func (s *StaffPasswords) stamp(ctx context.Context, tenantID, employeeID uuid.UUID) (time.Time, bool, error) {
	var (
		at time.Time
		ok bool
	)
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		v, e := store.New(tx).GetStaffPasswordStamp(ctx, store.GetStaffPasswordStampParams{TenantID: tenantID, EmployeeID: employeeID})
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		at, ok = v, true
		return nil
	})
	if err != nil {
		return time.Time{}, false, fmt.Errorf("read the credential stamp: %w", err)
	}
	return at, ok, nil
}

// IssueGate is the password sign-in's invite.IssueParams.Gate for one match (ADR 0051 §2.4.4): run by the
// invitation's minting transaction after LockTenantForInviteLimits, it refuses the sixth invitation of
// the hour for the person (ErrPasswordInviteLimit) and anything issued for a password that no longer
// stands (ErrSigninChanged -- GetStaffSigninIssueHolds re-asks every resolver filter, the current
// address and the stamp). A new password's transaction takes the same lock and cancels the codes the old
// one bought, so a concurrent issue either finishes first and is cancelled, or comes after and is refused
// here (ADR 0051 §2.3.5, [A2-A18]).
func (s *StaffPasswords) IssueGate(m StaffSigninMatch) func(ctx context.Context, q *store.Queries) error {
	return func(ctx context.Context, q *store.Queries) error {
		n, err := q.CountRecentPasswordInvitesForEmployee(ctx, store.CountRecentPasswordInvitesForEmployeeParams{
			TenantID: m.TenantID, EmployeeID: m.EmployeeID,
		})
		if err != nil {
			return fmt.Errorf("count the app sign-in invitations: %w", err)
		}
		if n >= PasswordInviteHourLimit {
			return ErrPasswordInviteLimit
		}
		holds, err := q.GetStaffSigninIssueHolds(ctx, store.GetStaffSigninIssueHoldsParams{
			TenantID: m.TenantID, EmployeeID: m.EmployeeID, SetAt: m.SetAt,
		})
		if err != nil {
			return fmt.Errorf("re-read the sign-in: %w", err)
		}
		if !holds {
			return ErrSigninChanged
		}
		return nil
	}
}
