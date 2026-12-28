package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// THE LINK SCREEN (M17-51, ADR 0037 §4, §9 question 3 (a), §10 T148-4): the owner says which employee row is the
// person behind a panel login (employees.admin_user_id). A linked manager cannot decide their own records, their
// manual entries are written 'flag', and their own protected card fields are closed to them (M17-49, M17-50).
//
// 🔴 THE OWNER'S, AND ONLY THE OWNER'S. The gate is the Managers page's (a.mayInvite: the policy engine's
// policy:edit, ADR 0037 §4 names it), the matrix agrees (permission.ActManagerLink: owner-only), the domain re-reads
// the actor's row (tenant.Staff.Link and Unlink), and 00135 refuses a change of the value whose transaction names no owner
// who can sign in. There is no automatic link (ADR 0037 §9 question 3): an address that matches is a suggestion on
// the pick list, never a write.
//
// ⚠️ TWO CHAINS (ADR 0025 §3, its K-26 and M14 notes; ADR 0037 §4: "Bağ kurmak daraltır, K-26 zinciriyle askıda da
// geçer; çözmek durur"). Linking takes decisions away from the linked manager, so it is a defence and hangs off
// protectWritingThroughSuspension beside disabling a membership; unlinking gives them back, so a suspension stops it.
// (ADR 0052's M17-50 note (g): a link can also open the owner's narrow four-eyes exception -- the owner reaches the
// same by disabling the other approver, which a suspension does not stop either.)
//
// 🔴 REFUSALS LEAVE A ROW. A login that is not an owner gets 403 and one employee.manager_link_refused row, written in
// its own transaction (nothing else was written): the act and the role, never a name or an address (§7).
//
// LOGS: ids and fixed words only.

var (
	managersLinkHref   = managersHref + "/link"
	managersUnlinkHref = managersHref + "/unlink"
)

// ActionManagerLinkRefused is a refused look at, or press on, the link screen.
const ActionManagerLinkRefused = "employee.manager_link_refused"

// panelLinks is what the panel needs of tenant.Staff's link, declared at the consumer.
type panelLinks interface {
	LinksByMember(ctx context.Context, tenantID uuid.UUID) (map[uuid.UUID][]tenant.LinkRow, error)
	LinkCandidates(ctx context.Context, tenantID, memberID uuid.UUID) (tenant.LinkMember, []tenant.LinkRow, error)
	PreviewLink(ctx context.Context, tenantID, memberID, rowID uuid.UUID) (tenant.LinkPreview, error)
	Link(ctx context.Context, c tenant.LinkCommand) error
	Unlink(ctx context.Context, c tenant.UnlinkCommand) error
	InviteDraft(ctx context.Context, tenantID, employeeID uuid.UUID) (tenant.LinkRow, error)
	AwaitingAnotherDecider(ctx context.Context, tenantID, readerID uuid.UUID) (tenant.AwaitingAnotherDecider, error)
}

var _ panelLinks = (*tenant.Staff)(nil)

// ManagerLinks gives the panel the link (cmd/tappa always does).
func ManagerLinks(s panelLinks) AdminAuthOption {
	return func(a *AdminAuth) { a.links = s }
}

var problemLinksUnavailable = pages.ProblemView{
	Title:   "Linking is not available",
	Message: "This Taptime was started without the link between sign-ins and employees, so nothing here can be changed.",
}

// linksDone / linksProblem: the redirect's word -> the Managers page's sentence (closed tables, oneOfWords).
var linksDone = map[string]string{
	"linked":   "The sign-in is linked to that employee. From now on they cannot decide their own records.",
	"unlinked": "The link was removed. That sign-in is no longer tied to an employee.",
}

var linksProblem = map[string]string{
	"link-unknown":   "That person or that employee is not part of this business, or the employee has been deactivated. Nothing was changed.",
	"link-unchanged": "That link already was that, so nothing was changed. Reload the page to see the current links.",
	"link-linked":    "That employee is linked to another sign-in. Nothing was changed. Unlink them first, then link this sign-in.",
}

// mayLink is the link screen's gate: the Managers page's owner gate (ADR 0037 §4) and the matrix's owner-only cell.
func (a *AdminAuth) mayLink(ctx context.Context, id httpx.AdminIdentity) bool {
	return a.mayInvite(ctx, id) && permission.Decide(reviewActor(id.Admin), permission.ActManagerLink, permission.Target{}).Allow
}

// refuseLink answers a refused gate with 403 and writes the refusal's row.
func (a *AdminAuth) refuseLink(w http.ResponseWriter, r *http.Request, id httpx.AdminIdentity, act string) {
	a.record(r.Context(), audit.Event{TenantID: id.TenantID(), ActorID: &id.Admin.AdminUserID,
		Action: ActionManagerLinkRefused, Target: r.URL.Path, Detail: map[string]any{"act": act, "role": id.Admin.Role}})
	a.refuseManagers(w, r, id, "link-"+act)
}

// managerLinkPage serves GET managersLinkHref: ?member=<id> lists the rows to pick; &employee=<id> is the
// confirmation screen (ADR 0037 §4). It writes nothing.
func (a *AdminAuth) managerLinkPage(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if a.links == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemLinksUnavailable)
		return
	}
	if !a.mayLink(r.Context(), id) {
		a.refuseLink(w, r, id, "read")
		return
	}
	memberID, err := uuid.Parse(strings.TrimSpace(r.URL.Query().Get("member")))
	if err != nil {
		a.redirect(w, managersHref+"?problem=link-unknown")
		return
	}
	v := pages.ManagerLinkView{
		PanelChrome: a.chrome(r, pages.TabAccount),
		PickHref:    managersLinkHref,
		LinkHref:    managersLinkHref,
		UnlinkHref:  managersUnlinkHref,
		BackHref:    managersHref,
	}
	v.Kicker = "Owner only · which employee is this sign-in"
	if raw := strings.TrimSpace(r.URL.Query().Get("employee")); raw != "" {
		rowID, err := uuid.Parse(raw)
		if err != nil {
			a.redirect(w, managersHref+"?problem=link-unknown")
			return
		}
		p, err := a.links.PreviewLink(r.Context(), id.TenantID(), memberID, rowID)
		switch {
		case errors.Is(err, tenant.ErrUnknownMember), errors.Is(err, tenant.ErrUnknownEmployee):
			a.redirect(w, managersHref+"?problem=link-unknown")
			return
		case err != nil:
			a.log.Error("panel: could not read the link's confirmation", "err", err)
			a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
			return
		}
		v.Member = linkMemberView(p.Member)
		c := &pages.ManagerLinkConfirm{
			RowID: p.Row.ID.String(), RowName: p.Row.Name, RowEmail: p.Row.Email,
			SelfDecisions: p.SelfDecisions,
			AlreadyThis:   p.Row.LinkedTo != nil && *p.Row.LinkedTo == memberID,
		}
		if p.Replaces != nil {
			c.ReplacesName = p.Replaces.Name
		}
		for _, o := range p.AlsoLinked {
			c.AlsoLinked = append(c.AlsoLinked, o.Name)
		}
		v.Confirm = c
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminManagerLink(v))
		return
	}
	member, rows, err := a.links.LinkCandidates(r.Context(), id.TenantID(), memberID)
	switch {
	case errors.Is(err, tenant.ErrUnknownMember):
		a.redirect(w, managersHref+"?problem=link-unknown")
		return
	case err != nil:
		a.log.Error("panel: could not read the employees to link", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	v.Member = linkMemberView(member)
	for _, row := range rows {
		v.Candidates = append(v.Candidates, pages.ManagerLinkCandidate{
			ID: row.ID.String(), Name: row.Name, Email: row.Email, SameAddress: row.SameAddress,
			LinkedHere: row.LinkedTo != nil && *row.LinkedTo == memberID,
			LinkedElse: row.LinkedTo != nil && *row.LinkedTo != memberID,
		})
	}
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminManagerLink(v))
}

func linkMemberView(m tenant.LinkMember) pages.ManagerLinkMember {
	role := "Manager"
	if m.Role == adminRoleOwner {
		role = "Owner"
	}
	return pages.ManagerLinkMember{ID: m.ID.String(), Name: m.Name, Email: m.Email, Role: role}
}

// managerLink serves POST managersLinkHref (link) and managerUnlink POST managersUnlinkHref.
func (a *AdminAuth) managerLink(w http.ResponseWriter, r *http.Request)   { a.setLink(w, r, true) }
func (a *AdminAuth) managerUnlink(w http.ResponseWriter, r *http.Request) { a.setLink(w, r, false) }

func (a *AdminAuth) setLink(w http.ResponseWriter, r *http.Request, link bool) {
	id := httpx.AdminOf(r)
	act := "unlink"
	if link {
		act = "link"
	}
	if a.links == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemLinksUnavailable)
		return
	}
	if !a.readManagersForm(w, r) {
		return
	}
	if !a.mayLink(r.Context(), id) {
		a.refuseLink(w, r, id, act)
		return
	}
	rowID, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("employee_id")))
	if err != nil {
		a.redirect(w, managersHref+"?problem=unreadable")
		return
	}
	head := tenant.UnlinkCommand{TenantID: id.TenantID(), ActorID: id.Admin.AdminUserID, Actor: id.Admin.Actor(), RowID: rowID}
	if link {
		member, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("member_id")))
		// The nil uuid parses, and names no login: the link route never unlinks (round 2 of the M17-51 audit).
		if err != nil || member == uuid.Nil {
			a.redirect(w, managersHref+"?problem=unreadable")
			return
		}
		// The confirmation is a tick: the screen said both sides' names and addresses and the count.
		if r.PostFormValue("confirm") != "yes" {
			a.redirect(w, managersLinkHref+"?member="+member.String()+"&employee="+rowID.String())
			return
		}
		err = a.links.Link(r.Context(), tenant.LinkCommand{TenantID: head.TenantID, ActorID: head.ActorID, Actor: head.Actor, RowID: rowID, MemberID: member})
		a.linkAnswer(w, r, id, act, rowID, err)
		return
	}
	a.linkAnswer(w, r, id, act, rowID, a.links.Unlink(r.Context(), head))
}

// linkAnswer maps a link or unlink press's result to the redirect, refusal or problem page.
func (a *AdminAuth) linkAnswer(w http.ResponseWriter, r *http.Request, id httpx.AdminIdentity, act string, rowID uuid.UUID, err error) {
	switch {
	case err == nil:
		a.log.Info("panel manager link changed", "act", act, "tenant_id", id.TenantID(), "actor_id", id.Admin.AdminUserID, "employee_id", rowID)
		a.redirect(w, membersRedirect("done", act+"ed"))
	case errors.Is(err, tenant.ErrLinkNotPermitted), errors.Is(err, tenant.ErrNoCardActor):
		// The gate admitted an owner the domain (or 00135) did not: disabled or refused in between.
		a.refuseLink(w, r, id, act)
	case errors.Is(err, tenant.ErrUnknownMember), errors.Is(err, tenant.ErrUnknownEmployee), errors.Is(err, tenant.ErrAlreadyDeactivated):
		a.redirect(w, membersRedirect("problem", "link-unknown"))
	case errors.Is(err, tenant.ErrLinkUnchanged):
		a.redirect(w, membersRedirect("problem", "link-unchanged"))
	case errors.Is(err, tenant.ErrRowAlreadyLinked):
		a.redirect(w, membersRedirect("problem", "link-linked"))
	default:
		a.log.Error("panel: could not change a manager link", "act", act, "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelWriteFailed)
	}
}

// linksView fills the Managers page's link column (ADR 0037 §10 T148-4): per membership, the employee rows linked to
// it that are not deactivated -- "Not linked" otherwise -- and the not-linked view (?view=not-linked).
func (a *AdminAuth) linksView(r *http.Request, id httpx.AdminIdentity, v *pages.ManagersView) {
	if a.links == nil || !v.MembersShown || v.MembersFailed {
		return
	}
	links, err := a.links.LinksByMember(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the manager links", "err", err)
		v.LinksFailed = true
		return
	}
	v.LinksShown = true
	v.LinkHref, v.UnlinkHref = managersLinkHref, managersUnlinkHref
	v.NotLinkedView = r.URL.Query().Get("view") == "not-linked"
	v.NotLinkedHref = managersHref + "?view=not-linked"
	kept := v.Members[:0]
	for _, m := range v.Members {
		mid, err := uuid.Parse(m.ID)
		if err != nil {
			continue
		}
		for _, row := range links[mid] {
			m.Linked = append(m.Linked, pages.ManagerLinkedRow{ID: row.ID.String(), Name: row.Name})
		}
		if len(m.Linked) == 0 {
			v.NotLinked++
		}
		if v.NotLinkedView && len(m.Linked) != 0 {
			continue
		}
		kept = append(kept, m)
	}
	v.Members = kept
}

// managerInviteHref is "Invite as manager" on an employee's card (ADR 0037 §10 T148-4): drawn only for an owner the
// Managers page admits (mayInvite, and the matrix's owner-only cell -- mayLink) while the page is mounted, and only
// for a row that is not deactivated. The link carries the employee's id, never an address: the Managers page reads
// the name and the address.
func (a *AdminAuth) managerInviteHref(r *http.Request, employeeID uuid.UUID, deactivated bool) string {
	if deactivated || a.links == nil || a.adminInvites == nil || !a.identityGate.Open(adminauth.SurfaceAdminInvites) ||
		!a.mayLink(r.Context(), httpx.AdminOf(r)) {
		return ""
	}
	return managersHref + "?employee=" + employeeID.String() + "#managers-invite-title"
}

// inviteDraft fills the invitation form from ?employee=<id>; an unknown or deactivated row fills nothing.
func (a *AdminAuth) inviteDraft(r *http.Request, id httpx.AdminIdentity, v *pages.ManagersView) {
	raw := strings.TrimSpace(r.URL.Query().Get("employee"))
	if raw == "" || a.links == nil {
		return
	}
	rowID, err := uuid.Parse(raw)
	if err != nil {
		return
	}
	row, err := a.links.InviteDraft(r.Context(), id.TenantID(), rowID)
	if err != nil {
		if !errors.Is(err, tenant.ErrUnknownEmployee) {
			a.log.Error("panel: could not read the employee to invite", "err", err)
		}
		return
	}
	v.DraftName, v.DraftEmail = row.Name, row.Email
}

// selfReviewBand is the panel home's band (ADR 0037 §4: "N kaydı siz karar vermelisiniz"): for a reader who decides
// every channel (an owner, head office), the pending records and claims of people linked to ANOTHER manager login --
// that manager cannot decide them. A failed read draws nothing and logs.
func (a *AdminAuth) selfReviewBand(r *http.Request, id httpx.AdminIdentity) pages.SelfReviewBand {
	if a.links == nil || !id.Live() || !mayDecideManual(id.Admin) {
		return pages.SelfReviewBand{}
	}
	n, err := a.links.AwaitingAnotherDecider(r.Context(), id.TenantID(), id.Admin.AdminUserID)
	if err != nil {
		a.log.Error("panel: could not count the records waiting for another decider", "err", err)
		return pages.SelfReviewBand{}
	}
	return pages.SelfReviewBand{Records: n.Records, Claims: n.Claims, ReviewHref: reviewHref}
}
