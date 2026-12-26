package handler

// anonymise.go -- Q13 step S6: "anonymise this person" from the person card (tenant.Staff.Anonymise). The step's words
// are web/templates/pages/anonymise.go's; this file writes none of its own.
//
// 🔴 THE SWITCH. While the retention period is not configured (config.Retention.Set() false -- the Q13 legal gate is
// closed), both routes answer the router's own 404 and the card draws no button and no word: the panel offers the step
// only when the deployment says the retention rules are in force (U2). The switch is a field given at wiring
// (PersonAnonymisation), never an environment read here. The routes stay mounted so the route inventory and the
// suspension walk see them (scope.go's class table; routewalk_test.go).
//
// 🔴 THE OWNER'S, AND ONLY THE OWNER'S (permission.ActEmployeeAnonymise). The scope gate keeps a branch manager out
// (class 1); head office passes it and is refused here with 403; the domain re-reads the actor's row (an active owner),
// and 00135 refuses clearing a linked row's link under anything but an owner's mark.
//
// ⚠️ A SUSPENSION STOPS IT (ADR 0025 §3): the press is mounted on mountWriting's main group. It is irreversible and it
// is not a defence -- archiving already cut the person's access -- so it is not one of §3's named exceptions, and that
// list is not widened.
//
// THE CONFIRMATION is the owner typing the person's name (no script, a plain form; the binding is the panel's). The
// name is compared inside the domain's statement, under the row's lock.
//
// THE TWO CONDITIONAL COSTS (security M2, lens B1): the name does not live only on the employee row. The page says so
// only where it is true of this business -- the group sentence while it is a live holding member (the Group tab's own
// reader, ledger InGroup, read once and given to the chrome), the connected-system sentence when a connected system is
// on or ever was (tenant.Staff.EverConnected's closed set). Either read failing fails the page: a cost is never
// guessed away.
//
// LOGS: ids and fixed words only (§7) -- never the typed name.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// employeeCardAnonymiseHref is the confirmation page (GET ?id=) and the press (POST).
var employeeCardAnonymiseHref = employeeCardHref + "/anonymise"

// maxAnonymiseBody bounds the press's form: an id and a typed name.
const maxAnonymiseBody = 4 << 10

// panelAnonymiser is what the panel needs of tenant.Staff's anonymisation, declared at the consumer.
type panelAnonymiser interface {
	Anonymise(ctx context.Context, c tenant.AnonymiseCommand) (tenant.Anonymised, error)
	EverConnected(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

var _ panelAnonymiser = (*tenant.Staff)(nil)

// PersonAnonymisation gives the panel the step and its switch: on is config.Retention.Set() (cmd/tappa). Off, or no
// option at all, the routes answer 404 and the card draws nothing of the step.
func PersonAnonymisation(s panelAnonymiser, on bool) AdminAuthOption {
	return func(a *AdminAuth) {
		a.anonymiser = s
		a.anonymiseOn = on && s != nil
	}
}

func anonymiseHref(id uuid.UUID) string { return employeeCardAnonymiseHref + "?id=" + id.String() }

var (
	problemAnonymiseActive  = pages.ProblemView{Title: pages.AnonymiseActiveTitle, Message: pages.AnonymiseActive}
	problemAnonymiseAlready = pages.ProblemView{Title: pages.AnonymiseAlreadyTitle, Message: pages.AnonymiseAlready}
	problemAnonymiseOwner   = pages.ProblemView{Title: pages.AnonymiseOwnerTitle, Message: pages.AnonymiseOwnerOnly}
	problemAnonymiseOwnRow  = pages.ProblemView{Title: pages.AnonymiseOwnRowTitle, Message: pages.AnonymiseOwnRow}
	problemUnarchiveAnon    = pages.ProblemView{Title: pages.UnarchiveAnonTitle, Message: pages.UnarchiveAnonymised}
)

// mayAnonymise is the matrix's answer for the session: an owner, and nobody else.
func mayAnonymise(id httpx.AdminIdentity) bool {
	return id.Live() && permission.Decide(reviewActor(id.Admin), permission.ActEmployeeAnonymise, permission.Target{}).Allow
}

// anonymiseCardActions fills the card's two fields for the step (both unset while the switch is off): the marker on an
// anonymised person; the owner's button on an archived one. The template draws them (anonymise.templ).
func (a *AdminAuth) anonymiseCardActions(r *http.Request, c tenant.Card, v *pages.EmployeeCardView) {
	if !a.anonymiseOn {
		return
	}
	v.AnonymisedMarker = c.Anonymised()
	if c.Archived() && !c.Anonymised() && mayAnonymise(httpx.AdminOf(r)) {
		v.AnonymiseHref = anonymiseHref(c.ID)
	}
}

// anonymiseGate is the two routes' common front: the switch (404), the service (503), the owner (403).
func (a *AdminAuth) anonymiseGate(w http.ResponseWriter, r *http.Request) bool {
	if !a.anonymiseOn {
		http.NotFound(w, r)
		return false
	}
	if a.card == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, readFailedProblem(r))
		return false
	}
	id := httpx.AdminOf(r)
	if !mayAnonymise(id) {
		a.log.Warn("panel anonymisation refused: not an owner", "actor_id", id.Admin.AdminUserID, "role", id.Admin.Role)
		a.renderProblem(w, r, http.StatusForbidden, problemAnonymiseOwner)
		return false
	}
	return true
}

// employeeAnonymisePage serves GET employeeCardAnonymiseHref?id=: the confirmation page. It writes nothing.
func (a *AdminAuth) employeeAnonymisePage(w http.ResponseWriter, r *http.Request) {
	if !a.anonymiseGate(w, r) {
		return
	}
	id := httpx.AdminOf(r)
	employeeID, err := uuid.Parse(r.URL.Query().Get("id"))
	if err != nil {
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	}
	view, ok := a.viewOrUnavailable(w, r)
	if !ok {
		return
	}
	c, err := a.card.Card(r.Context(), id.TenantID(), employeeID, view)
	switch {
	case err == nil:
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	default:
		a.log.Error("panel: could not read the person card for anonymisation", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	switch {
	case c.Anonymised():
		a.renderProblem(w, r, http.StatusConflict, problemAnonymiseAlready)
		return
	case !c.Archived():
		a.renderProblem(w, r, http.StatusConflict, problemAnonymiseActive)
		return
	}
	inGroup, err := a.ledger.InGroup(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read whether the business is in a group, for anonymisation", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	connected, err := a.anonymiser.EverConnected(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read whether the business was ever connected, for anonymisation", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return
	}
	v := pages.AnonymiseView{
		PanelChrome:   a.chromeInGroup(r, pages.TabEmployees, inGroup),
		ID:            c.ID.String(),
		Name:          c.Name,
		Action:        employeeCardAnonymiseHref,
		BackHref:      cardHref(c.ID),
		Mismatch:      r.URL.Query().Get("problem") == "name",
		GroupNote:     inGroup,
		ConnectedNote: connected,
	}
	v.PanelChrome.Crumbs = []pages.Crumb{
		{Label: pages.SectionLabel(pages.TabEmployees), Href: employeesHref}, {Label: c.Name, Href: cardHref(c.ID)},
		{Label: pages.AnonymiseButton},
	}
	v.PanelChrome.Title = pages.AnonymiseTitle
	v.PanelChrome.Kicker = pages.AnonymiseKicker
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminEmployeeAnonymise(v))
}

// employeeAnonymise serves POST employeeCardAnonymiseHref: the press. Success and a typed name that does not match go
// back with a word (303); every other refusal is its own page.
func (a *AdminAuth) employeeAnonymise(w http.ResponseWriter, r *http.Request) {
	if !a.anonymiseGate(w, r) {
		return
	}
	id := httpx.AdminOf(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxAnonymiseBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel anonymisation refused: the form could not be read")
		a.renderProblem(w, r, http.StatusBadRequest, problemPanelWriteFailed)
		return
	}
	employeeID, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("id")))
	if err != nil {
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return
	}
	out, err := a.anonymiser.Anonymise(r.Context(), tenant.AnonymiseCommand{
		TenantID:    id.TenantID(),
		EmployeeID:  employeeID,
		ActorID:     id.Admin.AdminUserID,
		Actor:       id.Admin.Actor(),
		ConfirmName: r.PostFormValue("confirm_name"),
		Placeholder: pages.AnonymisedName,
	})
	switch {
	case err == nil:
		a.log.Info("panel: employee anonymised", "employee_id", employeeID, "fields", len(out.Fields))
		a.redirect(w, cardHref(employeeID)+"&done=anonymised")
	case errors.Is(err, tenant.ErrAnonymiseNameMismatch):
		a.log.Info("panel anonymisation refused: the typed name does not match", "employee_id", employeeID)
		a.redirect(w, anonymiseHref(employeeID)+"&problem=name")
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
	case errors.Is(err, tenant.ErrAnonymiseActive):
		a.renderProblem(w, r, http.StatusConflict, problemAnonymiseActive)
	case errors.Is(err, tenant.ErrAlreadyAnonymised):
		a.renderProblem(w, r, http.StatusConflict, problemAnonymiseAlready)
	case errors.Is(err, tenant.ErrAnonymiseNotPermitted):
		a.log.Warn("panel anonymisation refused by the domain: not an active owner", "actor_id", id.Admin.AdminUserID)
		a.renderProblem(w, r, http.StatusForbidden, problemAnonymiseOwner)
	case errors.Is(err, tenant.ErrOwnLinkedRow):
		a.renderProblem(w, r, http.StatusForbidden, problemAnonymiseOwnRow)
	default:
		a.log.Error("panel: could not anonymise the employee", "err", err, "employee_id", employeeID)
		a.writeFailed(w, r, err)
	}
}
