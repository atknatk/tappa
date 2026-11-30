package adminauth

// ownership_db_test.go -- M16-55 [H55-a]: ProveOwnership is the panel sign-in's comparison and answers the
// businesses a person OWNS. A manager's right password, a disabled owner's right password and a wrong
// password all come back as ErrBadCredentials, and nothing is written (no session, no row).

import (
	"context"
	"errors"
	"testing"
)

func TestProveOwnership_OnlyAnActiveOwnersRightPasswordProvesIt(t *testing.T) {
	d := testDB(t)
	m := testManager(t, d)
	ctx := context.Background()
	tenantID := newTenantRow(t, d, "Ownership Ltd")
	other := newTenantRow(t, d, "Ownership Elsewhere Ltd")
	const good = "the-right-password"
	owner, manager, disabled := randEmail(t), randEmail(t), randEmail(t)
	ownerID := newAdminRow(t, d, tenantID, owner, good, "active", "owner", "Owner")
	// The same address owns a second business and manages a third: only the owned ones come back.
	elsewhereID := newAdminRow(t, d, other, owner, good, "active", "owner", "Owner")
	managed := newTenantRow(t, d, "Ownership Managed Ltd")
	newAdminRow(t, d, managed, owner, good, "active", "manager", "Owner as manager")
	newAdminRow(t, d, tenantID, manager, good, "active", "manager", "Manager")
	newAdminRow(t, d, tenantID, disabled, good, "disabled", "owner", "Disabled Owner")

	sessionsBefore := countSessions(t, d, tenantID, ownerID)
	owned, _, err := m.ProveOwnership(ctx, owner, good)
	if err != nil {
		t.Fatalf("the owner: %v", err)
	}
	got := map[string]bool{}
	for _, o := range owned {
		got[o.TenantID.String()+" "+o.AdminUserID.String()] = true
	}
	if len(owned) != 2 || !got[tenantID.String()+" "+ownerID.String()] || !got[other.String()+" "+elsewhereID.String()] {
		t.Errorf("the owner proves %+v, want exactly the two owned businesses", owned)
	}
	for _, o := range owned {
		if o.TenantName == "" {
			t.Errorf("an owned business has no name: %+v", o)
		}
	}
	if countSessions(t, d, tenantID, ownerID) != sessionsBefore {
		t.Error("ProveOwnership opened a session")
	}
	for _, c := range []struct{ what, email, password string }{
		{"a manager's right password", manager, good},
		{"a disabled owner's right password", disabled, good},
		{"the owner's wrong password", owner, "not-the-password"},
		{"an unknown address", randEmail(t), good},
	} {
		if owned, _, err := m.ProveOwnership(ctx, c.email, c.password); !errors.Is(err, ErrBadCredentials) || owned != nil {
			t.Errorf("%s: %v %+v, want ErrBadCredentials and nothing", c.what, err, owned)
		}
	}
}
