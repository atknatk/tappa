package adminauth

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// ownership.go -- PROVING THAT A PERSON OWNS A BUSINESS, WITHOUT SIGNING THEM IN (M16-55, ADR 0051 §2.9.3;
// the "Delete a business account" page, Q57 (a)).
//
// The page asks for the panel's e-mail and password and then lets the person ask for one of their
// businesses to be deleted. It must not open a panel session (the page lives outside /admin and the person
// may be on a phone's in-app browser), and it must not be a cheaper or louder oracle than the panel's own
// sign-in. So ProveOwnership IS the sign-in's work: Authenticate -- the work gate first, every row the
// address resolves to compared (disabled ones included), padded to MaxCandidates comparisons, one
// ErrBadCredentials for every failure -- and then, only after a password verified, the verified rows'
// business, name and role read inside each business's own context (TenantChoices: an active row only).
// It keeps the rows whose role is owner.
//
// A LINKED ROW IS PROVEN THROUGH ITS DIGEST COPY (ADR 0031 K-14: the identity's definer mirrors the
// identity's digest onto every linked row), which is what the flag-off sign-in compares too -- so the proof
// holds whatever TAPPA_ADMIN_IDENTITY says, and no identity function is called.
//
// THE ANSWER FOR "NOT AN OWNER" IS THE FAILURE'S: a manager's right password, a disabled owner's right
// password and a wrong password all come back as ErrBadCredentials ([H55-a]). What the caller may still
// tell apart is the TIME of the role read (a right password costs TenantChoices' reads) -- the same fact the
// panel's own sign-in answers by signing the person in, so nothing new is learnt.

// OwnedBusiness is one business the proven person owns: their admin_users row there, the business and its
// name (read only after the password verified -- 00011's rule for names).
type OwnedBusiness struct {
	AdminUserID uuid.UUID
	TenantID    uuid.UUID
	TenantName  string
}

// ownerRole is admin_users.role's owner.
const ownerRole = "owner"

// ProveOwnership compares the password as the panel's sign-in does and answers the businesses the person
// OWNS (active owner rows only). It opens no session and writes nothing. The Authentication is returned
// for the caller's failure accounting (the panel sign-in's budgets): on ErrBadCredentials its Attempts are
// the rows that were compared. ErrBusy is the work gate's refusal; any other error is the database's.
func (m *Manager) ProveOwnership(ctx context.Context, email, password string) ([]OwnedBusiness, Authentication, error) {
	auth, err := m.Authenticate(ctx, email, password)
	if err != nil {
		return nil, auth, err
	}
	choices, err := m.TenantChoices(ctx, auth.Verified())
	if err != nil {
		return nil, auth, fmt.Errorf("adminauth: prove ownership: %w", err)
	}
	var owned []OwnedBusiness
	for _, c := range choices {
		if c.Role == ownerRole {
			owned = append(owned, OwnedBusiness{AdminUserID: c.AdminUserID, TenantID: c.TenantID, TenantName: c.TenantName})
		}
	}
	if len(owned) == 0 {
		return nil, auth, ErrBadCredentials
	}
	return owned, auth, nil
}
