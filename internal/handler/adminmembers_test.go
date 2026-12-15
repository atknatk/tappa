package handler

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"slices"
)

// countingMemberships is a panelMemberships that records the changes it is asked for.
type countingMemberships struct {
	changes []adminauth.MembershipAct
	list    []adminauth.Member
}

func (c *countingMemberships) List(context.Context, uuid.UUID) ([]adminauth.Member, error) {
	return c.list, nil
}

func (c *countingMemberships) Change(_ context.Context, _ adminauth.Actor, member uuid.UUID, act adminauth.MembershipAct) (adminauth.MembershipChange, error) {
	c.changes = append(c.changes, act)
	return adminauth.MembershipChange{Member: member}, nil
}

// emptyInvites is a panelAdminInvites with no invitation: the managers page draws its membership
// section (any other call panics through the nil embedded interface).
type emptyInvites struct{ panelAdminInvites }

func (emptyInvites) List(context.Context, uuid.UUID) ([]adminauth.AdminInvite, error) {
	return nil, nil
}

func membersBrowser(t *testing.T, scribe panelScribe, ms panelMemberships) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: adminRoleOwner, FullName: "Owner", TenantName: "Members Ltd"}, nil
	}}
	cfg := adminTestConfig()
	cfg.AdminIdentity = true
	h, err := NewAdminAuth(admins, &fakeTrail{}, newFakeLedger(), newFakeLedger(), &fakeReviewer{},
		&fakeStaff{}, &fakeInviter{}, &fakeVenues{}, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), scribe,
		newFakeBooks(), newFakeAccount(), newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, cfg,
		slog.New(slog.DiscardHandler), AdminMemberships(ms), AdminInvitations(emptyInvites{}))
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

// TestAdminMembers_ThePolicyGateComesBeforeAnyChange: the four presses ask M14-15's owner gate
// (a.mayInvite -- policy:edit) first; refused, each answers 403 and the service is never asked.
// MUTATION (measured): the mayInvite check removed from membersChange -> red (four changes made).
func TestAdminMembers_ThePolicyGateComesBeforeAnyChange(t *testing.T) {
	ms := &countingMemberships{}
	b := membersBrowser(t, &fakeScribe{may: false}, ms)
	for _, path := range []string{membersDisableHref, membersEnableHref, membersMakeOwnerHref, membersMakeManagerHref} {
		rec := b.do(http.MethodPost, path, url.Values{"member_id": {uuid.NewString()}, "confirm": {"yes"}})
		if rec.Code != http.StatusForbidden {
			t.Errorf("POST %s by a refused actor answered %d, want 403", path, rec.Code)
		}
	}
	if len(ms.changes) != 0 {
		t.Fatalf("a refused actor reached the service: %v", ms.changes)
	}
}

// TestAdminMembers_SteppingDownNeedsTheTick: an owner's own make-manager press without confirm=yes is
// sent back with the "confirm" word and the service is not asked; with it, it is. Another person's
// make-manager press needs no tick. MUTATION (measured): the confirm check removed -> red.
func TestAdminMembers_SteppingDownNeedsTheTick(t *testing.T) {
	ms := &countingMemberships{}
	b := membersBrowser(t, newFakeScribe(), ms)
	rec := b.do(http.MethodPost, membersMakeManagerHref, url.Values{"member_id": {panelTestAdmin.String()}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != managersHref+"?problem=confirm" || len(ms.changes) != 0 {
		t.Fatalf("an untucked step-down: %d %q, %d change(s)", rec.Code, rec.Header().Get("Location"), len(ms.changes))
	}
	rec = b.do(http.MethodPost, membersMakeManagerHref, url.Values{"member_id": {panelTestAdmin.String()}, "confirm": {"yes"}})
	if rec.Code != http.StatusSeeOther || len(ms.changes) != 1 {
		t.Fatalf("a ticked step-down: %d, %d change(s)", rec.Code, len(ms.changes))
	}
	rec = b.do(http.MethodPost, membersMakeManagerHref, url.Values{"member_id": {uuid.NewString()}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != managersHref+"?done=made-mgr" || len(ms.changes) != 2 {
		t.Fatalf("another owner made manager: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

// TestAdminMembers_MakingAnOwnerNeedsTheTick: "Make owner" hands over the whole business, so it asks
// for the same tick as a step-down; without confirm=yes the service is not asked. MUTATION
// (measured): the make-owner confirm check removed -> red.
func TestAdminMembers_MakingAnOwnerNeedsTheTick(t *testing.T) {
	ms := &countingMemberships{}
	b := membersBrowser(t, newFakeScribe(), ms)
	member := uuid.NewString()
	rec := b.do(http.MethodPost, membersMakeOwnerHref, url.Values{"member_id": {member}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != managersHref+"?problem=confirm-owner" || len(ms.changes) != 0 {
		t.Fatalf("an unticked make-owner: %d %q, %d change(s)", rec.Code, rec.Header().Get("Location"), len(ms.changes))
	}
	rec = b.do(http.MethodPost, membersMakeOwnerHref, url.Values{"member_id": {member}, "confirm": {"yes"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != managersHref+"?done=made-owner" || len(ms.changes) != 1 {
		t.Fatalf("a ticked make-owner: %d %q, %d change(s)", rec.Code, rec.Header().Get("Location"), len(ms.changes))
	}
}

// TestAdminMembers_ARefusedOwnerIsNotCountedOnThePage (M14-16b): the reader is an owner, and the only
// other owner row is one the person refused (adminauth.Member.RefusedOwner). The page counts owners
// the way the service does: no "Step down" for the reader, the "only owner" notice, and the refused row
// says it cannot sign in and does not count. CONTROL: the same page with that row a real owner offers
// the step-down and no notice. MUTATION (measured): membersView counting every active owner -> red.
func TestAdminMembers_ARefusedOwnerIsNotCountedOnThePage(t *testing.T) {
	const stepDown, only, refusedNote = "Step down to manager", "You are the only owner", "Can&#39;t sign in"
	for _, refused := range []bool{true, false} {
		ms := &countingMemberships{list: []adminauth.Member{
			{ID: panelTestAdmin, FullName: "Owner", Email: "owner@members.example", Role: "owner", Status: "active"},
			{ID: uuid.New(), FullName: "Other", Email: "other@members.example", Role: "owner", Status: "active", RefusedOwner: refused},
		}}
		b := membersBrowser(t, newFakeScribe(), ms)
		rec := b.do(http.MethodGet, managersHref, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("refused=%v: GET %s = %d", refused, managersHref, rec.Code)
		}
		body := rec.Body.String()
		if got := strings.Contains(body, stepDown); got == refused {
			t.Errorf("refused=%v: the page offers the step-down: %v", refused, got)
		}
		if got := strings.Contains(body, only); got != refused {
			t.Errorf("refused=%v: the only-owner notice shown: %v", refused, got)
		}
		if got := strings.Contains(body, refusedNote) && strings.Contains(body, "do not count as one of its owners"); got != refused {
			t.Errorf("refused=%v: the refused row's words shown: %v", refused, got)
		}
	}
}

// fakeScopes is the Managers page's scope service: what Read answers per member, and every Set asked.
type fakeScopes struct {
	read map[uuid.UUID]permission.Scope
	sets []permission.Scope
	err  error
}

func (f *fakeScopes) Read(_ context.Context, _, member uuid.UUID) (permission.Scope, error) {
	return f.read[member], nil
}

func (f *fakeScopes) Set(_ context.Context, _ adminauth.Actor, member uuid.UUID, to permission.Scope) (adminauth.ScopeChange, error) {
	f.sets = append(f.sets, to)
	if f.err != nil {
		return adminauth.ScopeChange{}, f.err
	}
	return adminauth.ScopeChange{Member: member, To: to}, nil
}

// TestManagersScope_ThePageSaysEachModeAndThePressAsksForOne (M17-04): the Managers page says each manager's scope in
// words -- head office, a branch manager's branches by name, and a manager with no branch marked as seeing none --
// and its press asks the scope service for exactly the mode and branches posted (the service writes the mode first
// and the rows after it, in one transaction: adminauth's own tests). An unknown mode is refused before the service
// is asked; "unchanged" is a problem word, not a 500.
func TestManagersScope_ThePageSaysEachModeAndThePressAsksForOne(t *testing.T) {
	head, branch, none := uuid.New(), uuid.New(), uuid.New()
	ms := &countingMemberships{list: []adminauth.Member{
		{ID: panelTestAdmin, FullName: "Owner", Email: "owner@members.example", Role: "owner", Status: "active"},
		{ID: head, FullName: "Head", Email: "head@members.example", Role: "manager", Status: "active"},
		{ID: branch, FullName: "Branch", Email: "branch@members.example", Role: "manager", Status: "active"},
		{ID: none, FullName: "None", Email: "none@members.example", Role: "manager", Status: "active"},
	}}
	scopes := &fakeScopes{read: map[uuid.UUID]permission.Scope{
		head:   {Mode: permission.ModeAll},
		branch: {Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}},
		none:   {Mode: permission.ModeLocations},
	}}
	venues := &fakeVenues{screen: tenant.VenueScreen{Venues: []tenant.Venue{{ID: panelTestLocation, Name: "St Julians Branch"}}}}
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: adminRoleOwner, FullName: "Owner", TenantName: "Members Ltd"}, nil
	}}
	cfg := adminTestConfig()
	cfg.AdminIdentity = true
	h, err := NewAdminAuth(admins, &fakeTrail{}, newFakeLedger(), newFakeLedger(), &fakeReviewer{},
		&fakeStaff{}, &fakeInviter{}, venues, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(),
		newFakeBooks(), newFakeAccount(), newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, cfg,
		slog.New(slog.DiscardHandler), AdminMemberships(ms), AdminInvitations(emptyInvites{}), ManagerScopes(scopes))
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	rec := b.do(http.MethodGet, managersHref, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", managersHref, rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Head office: sees every branch.", "Branch manager: St Julians Branch",
		"No branches: this manager sees no branch until you choose some."} {
		if !strings.Contains(body, want) {
			t.Errorf("the Managers page does not say %q", want)
		}
	}

	for _, c := range []struct {
		form  url.Values
		want  *permission.Scope
		where string
	}{
		{url.Values{"member_id": {none.String()}, "mode": {"locations"}, "location": {panelTestLocation.String()}},
			&permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, "?done=scope"},
		{url.Values{"member_id": {branch.String()}, "mode": {"all"}}, &permission.Scope{Mode: permission.ModeAll}, "?done=scope"},
		{url.Values{"member_id": {branch.String()}, "mode": {"everything"}}, nil, "?problem=scope-mode"},
	} {
		before := len(scopes.sets)
		rec := b.do(http.MethodPost, managersScopeHref, c.form)
		if rec.Code != http.StatusSeeOther || !strings.HasSuffix(rec.Header().Get("Location"), c.where) {
			t.Errorf("%v: %d %q, want a redirect to %s", c.form, rec.Code, rec.Header().Get("Location"), c.where)
		}
		switch {
		case c.want == nil && len(scopes.sets) != before:
			t.Errorf("%v reached the service", c.form)
		case c.want != nil && (len(scopes.sets) != before+1 || scopes.sets[before].Mode != c.want.Mode ||
			!slices.Equal(scopes.sets[before].Locations, c.want.Locations)):
			t.Errorf("%v asked the service for %+v, want %+v", c.form, scopes.sets[before:], *c.want)
		}
	}
	scopes.err = adminauth.ErrMemberUnchanged
	rec = b.do(http.MethodPost, managersScopeHref, url.Values{"member_id": {head.String()}, "mode": {"all"}})
	if rec.Code != http.StatusSeeOther || !strings.HasSuffix(rec.Header().Get("Location"), "?problem=scope-unchanged") {
		t.Errorf("an unchanged scope: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
