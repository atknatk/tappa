package handler

// rmsowned.go -- M17-54 at the panel (docs/plan/m17-ik.md M17-54; the domain's half is internal/domain/tenant
// rmsowned.go): on a business connected to its RMS, the person card's protected employment fields and pay type, the
// move of a person with a ref to another venue with a ref, and a venue's name (when it has a ref) are drawn read only
// and refused. A row with no ref, and a business that is not connected, are drawn and answered as before
// (rmsowned_golden_test.go).
//
// TWO LAYERS, AND THE UI IS NEVER ENOUGH (choice 4): the page draws the fields read only from its own read of the mark;
// the handler refuses a change early, where the own-card refusal sits; the domain refuses again in the write's own
// transaction; 00179's belt a third time. A draw read that fails draws the fields open -- the refusals stay. Nothing
// a failure prints says "not connected".
//
// THE REFUSAL WRITES NO TRAIL (choice 7, the own-card refusal's precedent) and its log line carries ids only (§7).

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// rmsMark is the panel's read of the business's RMS connection mark (tenant.Staff.RMSConnected).
type rmsMark interface {
	RMSConnected(ctx context.Context, tenantID uuid.UUID) (bool, error)
}

// RMSMark gives the panel the connection mark's reader (M17-54). Without it every page is drawn as for a business
// that is not connected, and only the domain refuses.
func RMSMark(m rmsMark) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(m) {
			a.rms = m
		}
	}
}

// rmsConnected answers whether the request's business is connected, for drawing a page and for the early refusal. No
// reader, or a read that fails (logged), is false: the page draws the fields open and the domain's own read decides.
func (a *AdminAuth) rmsConnected(r *http.Request) bool {
	if a.rms == nil {
		return false
	}
	on, err := a.rms.RMSConnected(r.Context(), httpx.AdminOf(r).TenantID())
	if err != nil {
		a.log.Error("panel: could not read the RMS connection mark; the page is drawn open", "err", err)
		return false
	}
	return on
}

// rmsOwned reports whether a row with ref is the connected system's on the request's business (choice 1). A row with
// no ref reads no mark.
func (a *AdminAuth) rmsOwned(r *http.Request, ref string) bool {
	return ref != "" && a.rmsConnected(r)
}

// problemRMSOwned is the refusal of a write of the connected system's field: nothing was written. One sentence
// (components.RMSOwnedSentence, USER-approved 2026-12-26 (text page)).
var problemRMSOwned = pages.ProblemView{
	Title:   "Nothing was changed",
	Message: components.RMSOwnedSentence,
}

// rmsMoveLocations keeps, of a move form's venues, the ones a person with a ref may be moved to on a connected
// business (choice 3): their own profile venue and every venue with no ref. refs is each venue's ref by id.
func rmsMoveLocations(opts []components.OptionView, home string, refs map[string]string) []components.OptionView {
	var out []components.OptionView
	for _, o := range opts {
		if o.Value == home || refs[o.Value] == "" {
			out = append(out, o)
		}
	}
	return out
}

// rmsMoveDepartments keeps the departments of the venues rmsMoveLocations kept (a department belongs to one venue).
func rmsMoveDepartments(opts []components.OptionView, deptVenue map[string]string, kept []components.OptionView) []components.OptionView {
	venues := map[string]bool{}
	for _, o := range kept {
		venues[o.Value] = true
	}
	var out []components.OptionView
	for _, o := range opts {
		if venues[deptVenue[o.Value]] {
			out = append(out, o)
		}
	}
	return out
}

// venueRefsOf is the venue screen's refs by venue id and each department's venue id, as the move forms' option values
// spell them.
func venueRefsOf(screen tenant.VenueScreen) (refs, deptVenue map[string]string) {
	refs, deptVenue = map[string]string{}, map[string]string{}
	for _, v := range screen.Venues {
		refs[v.ID.String()] = v.ExternalRef
	}
	for _, d := range screen.Departments {
		deptVenue[d.ID.String()] = d.LocationID.String()
	}
	return refs, deptVenue
}

// rmsMoveRefused is the move's early refusal (choice 3, the handler's layer): a person with a ref, on a connected
// business, moved to another venue that has a ref. A read that fails refuses nothing here -- Staff.Move reads again in
// its own transaction and refuses there.
func (a *AdminAuth) rmsMoveRefused(r *http.Request, employeeID, locationID uuid.UUID) bool {
	if a.rms == nil {
		return false
	}
	tenantID := httpx.AdminOf(r).TenantID()
	person, err := a.staff.Person(r.Context(), tenantID, employeeID)
	if err != nil || person.ExternalRef == "" || (person.LocationID != nil && *person.LocationID == locationID) {
		return false
	}
	if !a.rmsConnected(r) {
		return false
	}
	ven, err := a.venues.Venue(r.Context(), tenantID, locationID)
	return err == nil && ven.ExternalRef != ""
}
