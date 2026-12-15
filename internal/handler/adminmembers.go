package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// MEMBERSHIP MANAGEMENT (M14-16, ADR 0031 §5.12; K-6, K-11): the people who run this business in the
// panel, listed on the owner's Managers page beside the invitations, and the four presses on them --
// disable, enable, make owner, make manager. An ownership transfer is the last two, in two steps
// (adminauth.Memberships carries the argument).
//
// 🔴 FLAG-GATED, EVERY ROUTE (adminauth.SurfaceMembershipManagement, ADR 0031 §8): closed, the list is
// not drawn and the four POSTs are not mounted -- a path the panel never had, for every method.
//
// 🔴 THE OWNER GATE IS M14-15's, READ RATHER THAN RESTATED: a.mayInvite -- the policy engine's
// policy:edit (sys:policy-edit-owner-only refuses anybody else terminally), with the shipped baseline
// for a business whose rulebook was never materialised (tenant.RuleWriter.MayInviteManager, the
// user's decision of 2026-10-27). Deciding who holds panel authority IS changing the business's
// authorisation, and a new action would meet "deny sid=default" in every materialised rulebook (M7-07's
// trap). The belt is the service's: the actor's row must be an active owner under the owners' lock.
//
// ⚠️ TWO CHAINS, BY WHAT THE PRESS DOES (ADR 0025 §3, its M11 note's K-26 and its M14 note). The two
// presses that NARROW who can act for the business -- disabling a membership and making an owner a
// manager -- are defences: a suspended business that could not shut out a compromised manager is the
// opposite of what a suspension is for, so they hang off protectWritingThroughSuspension beside K-26's
// key revocations. The two that WIDEN it -- enabling and making an owner -- are ordinary writes and a
// suspension stops them, as it stops sending an invitation (M14-15, the user's decision of 2026-10-27).
// Both chains carry the tenant binding (formBindingGate), so a page drawn for another business cannot
// press here.
//
// LOGS: ids and fixed words only -- never the address or the name (CLAUDE.md §7, ADR 0022 §10).

var (
	membersDisableHref     = managersHref + "/disable"
	membersEnableHref      = managersHref + "/enable"
	membersMakeOwnerHref   = managersHref + "/make-owner"
	membersMakeManagerHref = managersHref + "/make-manager"
)

// panelMemberships is what the panel needs of adminauth.Memberships, declared at the consumer.
type panelMemberships interface {
	List(ctx context.Context, tenantID uuid.UUID) ([]adminauth.Member, error)
	Change(ctx context.Context, actor adminauth.Actor, memberID uuid.UUID, act adminauth.MembershipAct) (adminauth.MembershipChange, error)
}

var _ panelMemberships = (*adminauth.Memberships)(nil)

// AdminMemberships gives the panel the membership service (cmd/tappa always does). Without it the
// gated routes answer 503 and the page draws no list.
func AdminMemberships(s panelMemberships) AdminAuthOption {
	return func(a *AdminAuth) { a.memberships = s }
}

var problemMembersUnavailable = pages.ProblemView{
	Title:   "Managing people is not available",
	Message: "This Taptime was started without its membership service, so nothing here can be changed.",
}

// The redirect's words for the membership presses (joined to managersDone / managersProblem).
var membersDone = map[string]string{
	"disabled":   "That person can no longer sign in to this business. Their other businesses on Taptime are not affected.",
	"enabled":    "That person can sign in to this business again.",
	"made-owner": "That person is now an owner of this business. To hand the business over, step down to manager below.",
	"made-mgr":   "That person is now a manager of this business.",
}

var membersProblem = map[string]string{
	"last-owner":    "A business always keeps at least one active owner, so that was not changed. Make someone else an owner first.",
	"self":          "You cannot disable or enable yourself. To stop being an owner, step down to manager once someone else is an owner.",
	"unchanged":     "That person already was that, so nothing was changed. Reload the page to see the current list.",
	"unknown":       "That person is not part of this business, so nothing was changed.",
	"confirm":       "Tick the box to confirm you are stepping down, then press the button again.",
	"confirm-owner": "Tick the box to confirm you are making that person an owner, then press the button again.",
}

// membersRedirect is the managers page with one of the two closed vocabularies' words.
func membersRedirect(kind, word string) string {
	return managersHref + "?" + kind + "=" + word
}

// membersChange serves the four POSTs.
func (a *AdminAuth) membersChange(act adminauth.MembershipAct) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := httpx.AdminOf(r)
		if a.memberships == nil {
			a.renderProblem(w, r, http.StatusServiceUnavailable, problemMembersUnavailable)
			return
		}
		if !a.readManagersForm(w, r) {
			return
		}
		if !a.mayInvite(r.Context(), id) {
			a.refuseManagers(w, r, id, "membership-"+string(act))
			return
		}
		memberID, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("member_id")))
		if err != nil {
			a.redirect(w, managersHref+"?problem=unreadable")
			return
		}
		actor := id.Admin.AdminUserID
		self := memberID == actor
		// Stepping down is the one press that takes the presser's own authority away: it asks for a
		// tick, so a stray tap does not end someone's ownership.
		if act == adminauth.MemberMakeManager && self && r.PostFormValue("confirm") != "yes" {
			a.redirect(w, membersRedirect("problem", "confirm"))
			return
		}
		// Making someone an owner hands them the whole business in one press -- the same tick (the
		// third eye's DÜŞÜK, 2026-10-27).
		if act == adminauth.MemberMakeOwner && r.PostFormValue("confirm") != "yes" {
			a.redirect(w, membersRedirect("problem", "confirm-owner"))
			return
		}
		// The verified session's actor (M17-05): the write marks it inside its own transaction.
		ch, err := a.memberships.Change(r.Context(), id.Admin.Actor(), memberID, act)
		switch {
		case err == nil:
			a.log.Info("panel membership changed", "act", string(act), "tenant_id", id.TenantID(),
				"actor_id", actor, "member_id", memberID, "revoked_sessions", ch.RevokedSessions)
			if ch.Self {
				// A step-down: the presser is a manager now, and the Managers page is an owner's.
				a.redirect(w, accountReturn("stepped-down", ""))
				return
			}
			a.redirect(w, membersRedirect("done", membersDoneWord(act)))
		case errors.Is(err, adminauth.ErrLastOwner):
			a.log.Warn("panel membership refused: the last active owner", "act", string(act), "actor_id", actor, "member_id", memberID)
			a.redirect(w, membersRedirect("problem", "last-owner"))
		case errors.Is(err, adminauth.ErrMemberSelf):
			a.redirect(w, membersRedirect("problem", "self"))
		case errors.Is(err, adminauth.ErrMemberUnchanged):
			a.redirect(w, membersRedirect("problem", "unchanged"))
		case errors.Is(err, adminauth.ErrMemberUnknown):
			a.log.Warn("panel membership refused: not a membership of this business", "act", string(act), "actor_id", actor, "member_id", memberID)
			a.redirect(w, membersRedirect("problem", "unknown"))
		case errors.Is(err, adminauth.ErrMemberNotOwner):
			a.log.Warn("panel membership refused: the actor's row is not an active owner", "act", string(act), "actor_id", actor)
			a.renderProblem(w, r, http.StatusForbidden, problemManagersOwnerOnly)
		default:
			a.log.Error("panel: could not change a membership", "act", string(act), "err", err)
			a.renderProblem(w, r, http.StatusInternalServerError, problemPanelWriteFailed)
		}
	}
}

func membersDoneWord(act adminauth.MembershipAct) string {
	switch act {
	case adminauth.MemberDisable:
		return "disabled"
	case adminauth.MemberEnable:
		return "enabled"
	case adminauth.MemberMakeOwner:
		return "made-owner"
	}
	return "made-mgr"
}

// membersView fills the page's membership section: the rows and the presses each one offers. The
// buttons follow the service's rules (no button the service would refuse is drawn), but the service
// decides -- a stale page's press is refused there.
func (a *AdminAuth) membersView(r *http.Request, id httpx.AdminIdentity, v *pages.ManagersView) {
	if !a.identityGate.Open(adminauth.SurfaceMembershipManagement) {
		return
	}
	v.MembersShown = true
	v.DisableHref, v.EnableHref = membersDisableHref, membersEnableHref
	v.MakeOwnerHref, v.MakeManagerHref = membersMakeOwnerHref, membersMakeManagerHref
	v.APIKeysHref = apiKeysHref
	if a.memberships == nil {
		v.MembersFailed = true
		return
	}
	list, err := a.memberships.List(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the memberships", "err", err)
		v.MembersFailed = true
		return
	}
	// The owners who can sign in (M14-16b): an active owner row the person refused on the confirmation
	// list can get no session and is not counted -- the service's own rule (adminauth.Memberships).
	owners := 0
	for _, m := range list {
		if m.Owner() && m.Active() && !m.RefusedOwner {
			owners++
		}
	}
	// The venues the scope press offers and names (M17-04): head office's page, so the unfiltered list.
	var venues []tenant.Venue
	var venuesErr error
	if a.scopes != nil {
		v.ScopeHref = managersScopeHref
		screen, err := a.venues.Screen(r.Context(), id.TenantID(), permission.ViewAll())
		if err != nil {
			a.log.Error("panel: could not read the venues for the managers' scopes", "err", err)
		}
		venues, venuesErr = screen.Venues, err
	}
	actor := id.Admin.AdminUserID
	for _, m := range list {
		row := pages.ManagerMemberRow{
			ID: m.ID.String(), Name: m.FullName, Email: m.Email, Self: m.ID == actor,
			Role: "Manager", Status: "Active",
		}
		if m.Owner() {
			row.Role = "Owner"
		}
		if !m.Active() {
			row.Status = "Disabled"
		}
		if m.RefusedOwner {
			row.Status, row.Refused = "Can't sign in", true
		}
		switch {
		case row.Self:
			row.CanStepDown = m.Owner() && m.Active() && !m.RefusedOwner && owners >= 2
			v.OnlyOwner = m.Owner() && m.Active() && !m.RefusedOwner && owners < 2
		case m.Active():
			row.CanDisable = true
			row.CanMakeOwner = !m.Owner()
			row.CanMakeManager = m.Owner()
		default:
			row.CanEnable = true
		}
		// An owner's integration keys outlive their ownership (backlog T174, ADR 0031 §5.13): until T174
		// is decided, every press that disables or demotes an owner says so beside it.
		row.KeysNote = m.Owner() && (row.CanDisable || row.CanMakeManager || row.CanStepDown)
		if !m.Owner() {
			row.Scope = a.memberScope(r, id, m.ID, venues, venuesErr)
		}
		v.Members = append(v.Members, row)
	}
}

// memberScope is a manager row's branches and the owner's press (M17-04). A read that fails says so on the row and
// offers no press -- never "every branch".
func (a *AdminAuth) memberScope(r *http.Request, id httpx.AdminIdentity, member uuid.UUID, venues []tenant.Venue, venuesErr error) pages.ManagerScopeRow {
	row := pages.ManagerScopeRow{Shown: true}
	if a.scopes == nil || venuesErr != nil {
		row.Failed = true
		return row
	}
	s, err := a.scopes.Read(r.Context(), id.TenantID(), member)
	if err != nil {
		a.log.Error("panel: could not read a manager's scope", "err", err)
		row.Failed = true
		return row
	}
	row.All = s.Mode == permission.ModeAll
	for _, v := range venues {
		in := !row.All && s.Contains(v.ID)
		if in {
			row.Names = append(row.Names, v.Name)
		}
		row.Options = append(row.Options, pages.ManagerScopeOption{ID: v.ID.String(), Name: v.Name, Checked: in})
	}
	// A scope row naming a venue the list did not hold (past its cap) still counts: the row says branches, not none.
	row.None = !row.All && len(s.Locations) == 0
	if !row.All && len(s.Locations) > len(row.Names) {
		row.Names = append(row.Names, fmt.Sprintf("and %d more", len(s.Locations)-len(row.Names)))
	}
	return row
}

// The redirect's words for the scope press (M17-04), joined to the Managers page's vocabularies.
var scopesDone = map[string]string{
	"scope": "That manager's branches were saved.",
}

var scopesProblem = map[string]string{
	"scope-unchanged": "That manager already saw those branches, so nothing was changed.",
	"scope-refused":   "That change could not be made: only a manager's branches can be set, by an owner, to this business's branches.",
	"scope-mode":      "Choose head office or some branches, then save again.",
}

// managersScope serves POST managersScopeHref: the owner sets a manager's mode and branches in one transaction, the
// mode first (adminauth.Scopes.Set). "Only these branches" with none ticked is a manager who sees no branch -- a
// legal state the page marks, never a widening.
func (a *AdminAuth) managersScope(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if a.scopes == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemMembersUnavailable)
		return
	}
	if !a.readManagersForm(w, r) {
		return
	}
	if !id.Live() || !permission.Decide(reviewActor(id.Admin), permission.ActManagerScope, permission.Target{}).Allow {
		a.refuseManagers(w, r, id, "scope")
		return
	}
	memberID, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("member_id")))
	if err != nil {
		a.redirect(w, managersHref+"?problem=unreadable")
		return
	}
	var to permission.Scope
	switch r.PostFormValue("mode") {
	case "all":
		to = permission.Scope{Mode: permission.ModeAll}
	case "locations":
		to = permission.Scope{Mode: permission.ModeLocations}
		for _, raw := range r.PostForm["location"] {
			loc, err := uuid.Parse(strings.TrimSpace(raw))
			if err != nil {
				a.redirect(w, managersHref+"?problem=unreadable")
				return
			}
			to.Locations = append(to.Locations, loc)
		}
	default:
		a.redirect(w, membersRedirect("problem", "scope-mode"))
		return
	}
	ch, err := a.scopes.Set(r.Context(), id.Admin.Actor(), memberID, to)
	switch {
	case err == nil:
		a.log.Info("panel manager scope changed", "tenant_id", id.TenantID(), "actor_id", id.Admin.AdminUserID,
			"member_id", memberID, "mode", string(ch.To.Mode), "locations", len(ch.To.Locations))
		a.redirect(w, membersRedirect("done", "scope"))
	case errors.Is(err, adminauth.ErrMemberUnchanged):
		a.redirect(w, membersRedirect("problem", "scope-unchanged"))
	case errors.Is(err, adminauth.ErrMemberUnknown):
		a.redirect(w, membersRedirect("problem", "unknown"))
	case errors.Is(err, adminauth.ErrScopeRefused), errors.Is(err, adminauth.ErrScopeInvalid):
		a.log.Warn("panel manager scope refused", "actor_id", id.Admin.AdminUserID, "member_id", memberID)
		a.redirect(w, membersRedirect("problem", "scope-refused"))
	case errors.Is(err, adminauth.ErrMemberNotOwner), errors.Is(err, adminauth.ErrNoActor):
		a.renderProblem(w, r, http.StatusForbidden, problemManagersOwnerOnly)
	default:
		a.log.Error("panel: could not change a manager's scope", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelWriteFailed)
	}
}
