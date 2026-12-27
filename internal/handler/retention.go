package handler

// retention.go -- Q13 step S7: the owner's "anonymise people past retention" (tenant.Staff.AnonymisePastRetention). The
// step's words are web/templates/pages/retention.go's (and anonymise.go's, reused); this file writes none of its own.
//
// 🔴 THE SWITCH. While the retention period is not configured (config.Retention: TAPPA_RETENTION_DAYS unset), both
// routes answer the router's own 404 and the People page draws no link and no word -- the page is byte for byte the
// page before S7. The switch and the period are fields given at wiring (RetentionAction), never an environment read
// here. The routes stay mounted so the route inventory and the suspension walk see them (scope.go; routewalk_test.go).
//
// 🔴 THE OWNER'S, AND ONLY THE OWNER'S (permission.ActEmployeeAnonymise, the card's act): the scope gate keeps a branch
// manager out (class 1); head office passes it and is refused here with 403; the domain re-reads the actor's row.
//
// ⚠️ A SUSPENSION STOPS IT (ADR 0025 §3): the press is on mountWriting's main group, as the card's step is.
//
// THE RESULT IS THE POST'S OWN PAGE, not a redirect with a count in the URL: a figure printed from a query string is a
// claim nobody checked (M6-04's lesson). The page is re-read after the press, so it shows what remains.
//
// LOGS: ids and counts only (§7).

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// employeesRetentionHref is the confirmation page (GET) and the press (POST).
var employeesRetentionHref = employeesHref + "/retention"

// maxRetentionBody bounds the press's form: a typed number.
const maxRetentionBody = 1 << 10

// panelRetention is what the panel needs of tenant.Staff's retention action, declared at the consumer.
type panelRetention interface {
	RetentionReach(ctx context.Context, tenantID uuid.UUID, afterDays int) (tenant.RetentionReach, error)
	AnonymisePastRetention(ctx context.Context, c tenant.RetentionCommand) (tenant.RetentionDone, error)
}

var _ panelRetention = (*tenant.Staff)(nil)

// RetentionAction gives the panel the step, its switch and its period: on and days are config.Retention.Days()
// (cmd/tappa). Off, a period below one day, or no option at all: the routes answer 404 and People draws nothing of it.
func RetentionAction(s panelRetention, days int, on bool) AdminAuthOption {
	return func(a *AdminAuth) {
		a.retention = s
		a.retentionDays = days
		a.retentionOn = on && days >= 1 && s != nil
	}
}

var (
	problemRetentionBusy = pages.ProblemView{Title: pages.RetentionBusyTitle, Message: pages.RetentionBusy}
	// The owner-only refusal is the card's sentence (anonymise.go): the same decision, the same words.
	problemRetentionOwner = problemAnonymiseOwner
)

// retentionPeopleHref is the People page's link for the session: the owner's, while the switch is on; "" otherwise.
func (a *AdminAuth) retentionPeopleHref(r *http.Request) string {
	if !a.retentionOn || !mayAnonymise(httpx.AdminOf(r)) {
		return ""
	}
	return employeesRetentionHref
}

// retentionGate is the two routes' common front: the switch (404), the owner (403).
func (a *AdminAuth) retentionGate(w http.ResponseWriter, r *http.Request) bool {
	if !a.retentionOn {
		http.NotFound(w, r)
		return false
	}
	id := httpx.AdminOf(r)
	if !mayAnonymise(id) {
		a.log.Warn("panel retention action refused: not an owner", "actor_id", id.Admin.AdminUserID, "role", id.Admin.Role)
		a.renderProblem(w, r, http.StatusForbidden, problemRetentionOwner)
		return false
	}
	return true
}

// retentionView reads the page's facts and builds the view; false: the page was answered (a failed read).
func (a *AdminAuth) retentionView(w http.ResponseWriter, r *http.Request) (pages.RetentionView, bool) {
	id := httpx.AdminOf(r)
	reach, err := a.retention.RetentionReach(r.Context(), id.TenantID(), a.retentionDays)
	if err != nil {
		a.log.Error("panel: could not read who is past retention", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return pages.RetentionView{}, false
	}
	v := pages.RetentionView{
		PanelChrome:   a.chrome(r, pages.TabEmployees),
		Days:          a.retentionDays,
		Eligible:      reach.Eligible,
		Undated:       reach.Undated,
		Batch:         tenant.RetentionBatch,
		Action:        employeesRetentionHref,
		BackHref:      employeesHref,
		GroupNote:     reach.AtPartnerSites,
		ConnectedNote: reach.Connected(),
	}
	v.PanelChrome.Crumbs = []pages.Crumb{
		{Label: pages.SectionLabel(pages.TabEmployees), Href: employeesHref}, {Label: pages.RetentionLink},
	}
	v.PanelChrome.Title = pages.RetentionTitle
	v.PanelChrome.Kicker = pages.RetentionKicker
	return v, true
}

// employeesRetentionPage serves GET employeesRetentionHref: the confirmation page. It writes nothing.
func (a *AdminAuth) employeesRetentionPage(w http.ResponseWriter, r *http.Request) {
	if !a.retentionGate(w, r) {
		return
	}
	v, ok := a.retentionView(w, r)
	if !ok {
		return
	}
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminEmployeesRetention(v))
}

// employeesRetention serves POST employeesRetentionHref: the press. Success and a typed number that does not match
// answer the page again (re-read); every other refusal is its own page.
func (a *AdminAuth) employeesRetention(w http.ResponseWriter, r *http.Request) {
	if !a.retentionGate(w, r) {
		return
	}
	id := httpx.AdminOf(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxRetentionBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel retention action refused: the form could not be read")
		a.renderProblem(w, r, http.StatusBadRequest, problemPanelWriteFailed)
		return
	}
	done, err := a.retention.AnonymisePastRetention(r.Context(), tenant.RetentionCommand{
		TenantID:     id.TenantID(),
		ActorID:      id.Admin.AdminUserID,
		Actor:        id.Admin.Actor(),
		AfterDays:    a.retentionDays,
		ConfirmCount: r.PostFormValue("confirm_count"),
		Placeholder:  pages.AnonymisedName,
	})
	status := http.StatusOK
	mismatch := false
	switch {
	case err == nil:
		a.log.Info("panel: people past retention anonymised", "anonymised", done.Anonymised, "remaining", done.Remaining)
	case errors.Is(err, tenant.ErrRetentionCountMismatch):
		a.log.Info("panel retention action refused: the typed number does not match")
		status, mismatch = http.StatusConflict, true
	case errors.Is(err, tenant.ErrRetentionNobody):
		// The page, re-read, says nobody is past the period.
		status = http.StatusConflict
	case errors.Is(err, tenant.ErrRetentionBusy):
		a.renderProblem(w, r, http.StatusConflict, problemRetentionBusy)
		return
	case errors.Is(err, tenant.ErrAnonymiseNotPermitted):
		a.log.Warn("panel retention action refused by the domain: not an active owner", "actor_id", id.Admin.AdminUserID)
		a.renderProblem(w, r, http.StatusForbidden, problemRetentionOwner)
		return
	case errors.Is(err, tenant.ErrOwnLinkedRow):
		// Unreachable today (refuseOwnLinkedRow passes an active owner, and only an owner reaches here); kept as defence
		// in depth so a future change to that rule answers the card's own refusal, never a 500.
		a.renderProblem(w, r, http.StatusForbidden, problemAnonymiseOwnRow)
		return
	default:
		a.log.Error("panel: could not anonymise the people past retention", "err", err)
		a.writeFailed(w, r, err)
		return
	}
	v, ok := a.retentionView(w, r)
	if !ok {
		return
	}
	v.Mismatch = mismatch
	if err == nil {
		v.Done, v.DoneNum = true, done.Anonymised
	}
	a.renderPanel(w, r, status, v.PanelChrome, pages.AdminEmployeesRetention(v))
}
