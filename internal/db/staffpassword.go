package db

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// THE STAFF PASSWORD RESOLVERS (M16-51, migration 00118; ADR 0051 §2.3.3, §2.4.2; ADR 0002 md. 7).
//
// A link request and a password sign-in arrive with only an address, so the tenant is the RESULT of the
// lookup: both run WITHOUT a tenant context, on the raw pool, through a SECURITY DEFINER function owned by
// tappa_resolver (column grants only; EXECUTE to tappa_app alone) -- resolve.go's rule, hand-written for
// resolve.go's reason (sqlc cannot type a RETURNS TABLE call).
//
// THE BOUND IS THE FUNCTION'S LIMIT 3, applied after every filter (the businesses in the list or all of
// them, not suspended, the owner's switch on, the app sign-in not revoked, active or invited with a live
// employer invitation, no active panel administrator of the business holding the address) and in a fixed
// order (the oldest business, the oldest row, the id). The order is the security property: a row an
// attacker registers today is never older than the victim's workplace ([B2-H2], [A2-A10]).
//
// The address is not logged here and is not put in any error (§7).

// StaffPasswordTarget is one row resolve_staff_password_targets returns: whose link a request may mint.
// It carries no address: the caller re-reads the person in their own business, under its lock.
type StaffPasswordTarget struct {
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
}

// StaffSigninCandidate is one row resolve_staff_signin_candidates returns (M16-52's sign-in): a person
// whose password row belongs to their current address, and its digest -- wrapped, so it cannot print
// itself (PasswordHash).
type StaffSigninCandidate struct {
	TenantID     uuid.UUID
	EmployeeID   uuid.UUID
	PasswordHash PasswordHash
}

const (
	resolveStaffPasswordTargetsSQL = `SELECT tenant_id, employee_id
	FROM public.resolve_staff_password_targets($1::citext, $2::uuid[], $3::boolean)`
	resolveStaffSigninCandidatesSQL = `SELECT tenant_id, employee_id, digest
	FROM public.resolve_staff_signin_candidates($1::citext, $2::uuid[], $3::boolean)`
)

// ResolveStaffPasswordTargets returns at most three people an address belongs to in businesses the
// staff password sign-in is open to: all of them (all), or those named. An empty answer is a normal one.
func (d *DB) ResolveStaffPasswordTargets(ctx context.Context, email string, tenants []uuid.UUID, all bool) ([]StaffPasswordTarget, error) {
	if tenants == nil {
		tenants = []uuid.UUID{}
	}
	rows, err := d.quiet().Query(ctx, resolveStaffPasswordTargetsSQL, email, tenants, all)
	if err != nil {
		return nil, fmt.Errorf("db: resolve staff link targets: %w", err)
	}
	defer rows.Close()
	out := []StaffPasswordTarget{}
	for rows.Next() {
		var t StaffPasswordTarget
		if err := rows.Scan(&t.TenantID, &t.EmployeeID); err != nil {
			return nil, fmt.Errorf("db: resolve staff link targets: scan: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: resolve staff link targets: %w", err)
	}
	return out, nil
}

// ResolveStaffSigninCandidates returns at most three people an address belongs to whose password row was
// set for that same, current address -- the sign-in's whole window (M16-52 compares each digest).
func (d *DB) ResolveStaffSigninCandidates(ctx context.Context, email string, tenants []uuid.UUID, all bool) ([]StaffSigninCandidate, error) {
	if tenants == nil {
		tenants = []uuid.UUID{}
	}
	rows, err := d.quiet().Query(ctx, resolveStaffSigninCandidatesSQL, email, tenants, all)
	if err != nil {
		return nil, fmt.Errorf("db: resolve staff sign-in candidates: %w", err)
	}
	defer rows.Close()
	out := []StaffSigninCandidate{}
	for rows.Next() {
		var (
			c      StaffSigninCandidate
			digest string
		)
		if err := rows.Scan(&c.TenantID, &c.EmployeeID, &digest); err != nil {
			return nil, fmt.Errorf("db: resolve staff sign-in candidates: scan: %w", err)
		}
		c.PasswordHash = NewPasswordHash(digest)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: resolve staff sign-in candidates: %w", err)
	}
	return out, nil
}
