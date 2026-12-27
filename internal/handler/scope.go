package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// A BRANCH MANAGER'S SCOPE ON EVERY PANEL SURFACE (M17-04; docs/plan/m17-ik.md M17-04, ADR 0052 Ç1 and its
// "M17-04 uygulama notu").
//
// THREE THINGS LIVE HERE:
//
//  1. THE ROUTE INVENTORY. Every route the panel registers behind the session (mountSections, both writing groups,
//     the encode relay's business route) is in exactly one of three classes (routeScopes):
//     scopeHeadOffice  -- the owner or head office alone; a branch manager's request is answered by ONE refusal
//     (problemHeadOfficeOnly, 403) before its handler runs, so it reads nothing;
//     scopeScoped      -- the handler filters what it reads by the request's View and checks what it writes
//     against the scope, inside the write;
//     scopeFree        -- the route reads and writes nothing tied to a location or a person (one's own account,
//     signing out, the business switch, the legal pages). A route that shows a business-wide total or list is
//     never here.
//     scopeGate is the middleware that looks the matched route up; a route that is not in the table is refused
//     for EVERYBODY (500, logged) -- an unclassified route cannot ship quietly, and
//     TestRouteInventory_EveryPanelRouteIsInExactlyOneClass turns red on it first.
//  2. THE REQUEST'S VIEW (viewOf): head office reads unfiltered (permission.ViewAll); a branch manager reads the
//     branch selected in the header (M17-10's panel.branch, offered only inside the scope) -- a manager of several
//     branches with no selection reads NOTHING (Ç1: "never everything"); a scope or a selection that cannot be read
//     is a 503, never "all".
//  3. THE COLLISION BUDGET: a business-wide unique key (an employee's address, K-24's 23505) answers a branch
//     manager's add with one uniform sentence whatever branch holds the value -- the user's accepted cost (#23,
//     ADR 0052 §5.5) -- with a trail row that carries no value and a per-actor budget, so an address list cannot be
//     walked through the form.

// scopeClass is a panel route's class in the inventory.
type scopeClass int

const (
	scopeUnclassified scopeClass = iota // the zero value: not in the table -- refused
	scopeHeadOffice                     // class 1: the owner or head office alone
	scopeScoped                         // class 2: filtered and checked by the scope
	scopeFree                           // class 3: reads and writes nothing tied to a location or a person
)

func (c scopeClass) String() string {
	switch c {
	case scopeHeadOffice:
		return "head-office"
	case scopeScoped:
		return "scoped"
	case scopeFree:
		return "free"
	}
	return "unclassified"
}

// The two routes M17-04 adds.
const (
	// panelBranchHref stores a branch manager's selected branch (the header's selector; M17-10's panel.branch).
	panelBranchHref = "/admin/branch"
	// managersScopeHref is the owner's mode-and-scope press on the Managers page.
	managersScopeHref = "/admin/account/managers/scope"
)

// routeKey is a route's inventory key: its method and its chi pattern.
func routeKey(method, pattern string) string { return method + " " + pattern }

// routeScopes is the inventory (the card's three classes), built from the routes' own href values so the table and
// the router cannot spell a path two ways. A route registered only under a deployment option (the live QR screens,
// the identity surfaces) is listed whether or not this build mounts it.
func routeScopes() map[string]scopeClass {
	get, post := http.MethodGet, http.MethodPost
	out := map[string]scopeClass{}
	add := func(c scopeClass, method string, paths ...string) {
		for _, p := range paths {
			out[routeKey(method, p)] = c
		}
	}
	// --- reads (mountSections) ---
	add(scopeScoped, get,
		transactionsHref,                    // the transactions section: the punches of the view
		mustSectionHref(pages.TabReview),    // the review queue
		claimsHref,                          // the claim queue
		mustSectionHref(pages.TabEmployees), // the people list (and its phone approvals)
		mustSectionHref(pages.TabLocations), // venues, departments under them, plaques, live QR screens
		mustSectionHref(pages.TabReports),   // The Roll
		mustSectionHref(pages.TabAnomalies), // Odd shapes
		docketFragmentPath,                  // one docket of the transactions list
		reportsCSVHref,                      // the hours export
		manualEntryHref,                     // the manual record's form (one person)
		employeeCardHref,                    // the person card (M17-06): a person of the view
		employeeCardWorkHoursXLSXHref,       // the person's work hours as a spreadsheet (M17-36): the card's gate
		employeeCardWorkHoursPDFHref,        // the person's work hours as a PDF (M17-36): the card's gate
		mustSectionHref(pages.TabShifts),    // the Shifts page (M17-16): a unit of the scope, asked of the matrix
		shiftsLogHref,                       // the shift log (M17-16): the scope's entries, filtered in the statement
		shiftsPDFHref,                       // the week's schedule as a PDF (M17-18): the page's unit, asked of the matrix
		shiftsEditorHref,                    // a cell's editor (M17-17): ActShiftPlan on the unit, the person's leave by view
		shiftsCoverHref,                     // the cover search (M17-17): ActCoverSearch on the unit, three limited fields
		workHoursHref,                       // the Work Hours grid (M17-34): a unit of the scope, asked of the matrix (ActWorkHours)
		workHoursExportHref,                 // the unit export (M17-36): the same unit rule (ActWorkHours), 404 while the switch is off
		overtimeHref,                        // the Overtime page (M17-40): the request's view (ActWorkHours), a ?person= asked of the card first
		workDayHref,                         // the day modal (M17-35): the unit as the grid's, then the person in its week row set; its person mode (M17-36) the card's gate, in the card's view
		workDayManualHref,                   // the day modal's manual dialog (M17-30): the modal's gate, the scope's venues
	)
	add(scopeHeadOffice, get,
		mustSectionHref(pages.TabPolicies), // the rulebook (business-wide)
		policyVersionHref,
		mustSectionHref(pages.TabBilling), // billing (business-wide)
		billingCSVHref,
		mustSectionHref(pages.TabAPIKeys), // integration keys (owner-only inside)
		connectedAppsHref,
		mustSectionHref(pages.TabGroup), // the holding's Group tab (#22 -> (a))
		managersHref,                    // the Managers page (memberships, invitations, scopes)
		managersLinkHref,                // the link screen (owner-only inside)
		plaqueEncodeBusinessHref,        // the encode relay's business (plaques: head office)
		employeeCardEditHref,            // the person card's edit page (M17-06)
		employeeCardAnonymiseHref,       // the anonymisation's confirmation (Q13 S6): owner-only inside, 404 while off
		employeesRetentionHref,          // the retention action's confirmation (Q13 S7): owner-only inside, 404 while off
		employeeListsHref,               // the business's positions, companies and employment types (M17-06)
		mustSectionHref(pages.TabHR),    // head office's HR settings (M17-24): holidays, leave types, HR parameters
		workHoursLockHref,               // the week lock's confirmation (M17-34): the pre-lock list, ActWeekLock
	)
	add(scopeFree, get,
		mustSectionHref(pages.TabAccount), // the business's details as a read, one's own password and address
		adminSwitchHref,                   // one's own businesses
		accountLinkBusinessesHref,         // one's own address's other businesses
		adminLogoRoute,                    // the business's own logo in the panel's header
	)
	// --- writes (mountWriting, both groups) ---
	add(scopeScoped, post,
		reviewHref,           // a flagged record's decision: the punch's location and the person's unit in scope
		claimsHref,           // a claim's decision (a branch manager rejects only)
		employeeApprovalHref, // a phone approval of one's own branch
		employeeAddHref,      // adding a person to one's own branch (probation)
		employeeInviteHref,   // inviting a person of one's own branch
		employeeSignOutHref,  // signing a person's phones out (a defence) in one's own branch
		manualEntryHref,      // the manual record's review step
		manualRecordHref,     // the manual record ('flag' for a branch manager)
		panelBranchHref,      // choosing one's branch in the header (a preference, inside the scope)
		shiftDaysHref,        // a person's days at one unit (M17-14): the unit's venue in scope, inside the write
		shiftsUnitHref,       // the Shifts page's unit (M17-16): a preference, the unit in scope
		leaveMarkHref,        // marking leave (M17-22): every day's Monday home unit in view, inside the write
		leaveConfirmHref,     // confirming a roster label (M17-22): the record in view, else the same 404 as none
		leaveCancelHref,      // cancelling leave (M17-22): the record in view, else the same 404 as none
		voidsHref,            // voiding records (M17-29): each record in view inside the write, else the same 404 as none
		workHoursUnitHref,    // the Work Hours page's unit (M17-34): a preference, the unit in scope
		workDayVoidHref,      // the day modal's bin (M17-35): the modal's gate, then the void's own (the record in view)
		workDayManualHref,    // the day modal's manual record (M17-30): the modal's gate, a venue of the scope, the domain's own
		workDayDecideHref,    // a pending record's decision in the day modal (M17-30): the modal's gate, then review's own
	)
	// Copying a week and the unit's templates (M17-15): the unit's venue (a template's unit) in scope, inside the write; a
	// template of an out-of-scope unit answers as one that does not exist.
	add(scopeScoped, post, shiftsCopyHref, shiftsTemplatesHref, shiftsTemplateApplyHref, shiftsTemplateDeleteHref)
	add(scopeHeadOffice, post,
		employeeDeactivateHref, employeeUnarchiveHref, employeeMoveHref, employeeEmailHref, employeeExternalRefHref,
		venueSaveHref, venueExternalRefHref, departmentSaveHref, venueDeleteHref, departmentDeleteHref,
		plaqueMountHref, plaqueReplaceHref, plaqueUnmountHref,
		liveQRCreateHref, liveQRRevokeHref,
		policyChangeHref, policyApplyHref,
		billingCloseHref, billingFreezeHref,
		accountHref, accountStaffShiftHref, accountStaffHoursHref, accountStaffPasswordHref, // M16-51: owner-only, a write to tenants
		businessDayHref, businessDayApplyHref,
		businessDayHistoryHref, businessDayExceptionHref, businessDayExceptionWithdrawHref, // M17-28: ActBusinessDayWrite
		apiKeysHref, apiKeyRevokeHref, apiKeyRevokeAllHref, appDisconnectHref,
		oauthAuthorizeHref,
		managersInviteHref, managersCancelHref,
		membersEnableHref, membersMakeOwnerHref, membersDisableHref, membersMakeManagerHref,
		managersLinkHref, managersUnlinkHref, managersScopeHref,
		brandAccentHref, brandResetHref, brandLogoHref,
		plaqueEncodeHref, plaqueEncodeStepHref, plaqueEncodeAbortHref,
		employeeCardNameHref, employeeCardEmploymentHref, employeeCardPersonalHref, employeeCardPayHref,
		employeeListsHref,
		employeeCardAnonymiseHref,                            // anonymising an archived person (Q13 S6): owner-only inside, 404 while off
		employeesRetentionHref,                               // anonymising the people past retention (Q13 S7): owner-only inside, 404 while off
		leaveDecideHref,                                      // deciding pending leave (M17-22): ActLeaveDecide, owners and head office; the pending block's form (M17-25)
		employeeCardAnnualHref, employeeCardAnnualDeleteHref, // the card's annual allowance rows (M17-25): ActLeaveSettings
		// The HR settings' presses (M17-24): ActLeaveSettings, head office alone.
		hrSettingsSaveHref, hrTypesHref, hrHolidayAddHref, hrHolidayEditHref, hrHolidayRemoveHref, hrHolidaySeedHref,
		// Locking and unlocking a unit's week (M17-34): ActWeekLock, head office alone; the lock checks it again inside.
		workHoursLockHref, workHoursUnlockHref,
		// The day modal's "Day starts at" (M17-35): ActBusinessDayWrite, as M17-28's dated presses.
		workDayStartOnlyHref, workDayStartOnwardHref,
	)
	for _, w := range (&AdminAuth{}).webhookWrites() {
		add(scopeHeadOffice, post, w.href)
	}
	// The app consent's two reads (mountOAuthReads): the consent page names the business an owner grants.
	add(scopeHeadOffice, get, oauthAuthorizeHref, oauthContinueHref)
	add(scopeFree, post,
		accountPasswordHref, oauthDenyHref,
		accountSignOutEverywhereHref, accountVerifyHref, accountVerifyConfirmHref, accountKeepAllHref,
		accountUnlinkHref, accountUndoHref, accountLinkBusinessesHref, accountLinkBusinessesConfirmHref,
		accountEmailHref, accountEmailConfirmHref,
		adminSwitchHref,
		shiftsColumnsHref,        // the Shifts page's columns (M17-16): one's own display preference, head office's menu
		workHoursColumnsHref,     // the Work Hours page's columns (M17-39): the same
		overtimeAnnouncementHref, // dismissing the overtime announcement (T21): one's own preference, head office's notice
	)
	return out
}

// panelRouteScopes is the inventory, built once.
var panelRouteScopes = routeScopes()

// PanelRouteInventory is the inventory as "METHOD /pattern" -> class word, a copy: cmd/tappa's application-wide walk
// (TestRouteInventory_EveryPanelRouteIsInExactlyOneClass) compares it with the routes run() really serves.
func PanelRouteInventory() map[string]string {
	out := make(map[string]string, len(panelRouteScopes))
	for k, c := range panelRouteScopes {
		out[k] = c.String()
	}
	return out
}

// problemHeadOfficeOnly is class 1's ONE answer to a branch manager: it names no record, no venue and no group --
// who may look, never what they would have seen -- and it is the same page at every head-office route.
var problemHeadOfficeOnly = pages.ProblemView{
	Title:   "This page is head office's",
	Message: "Your sign-in manages your own branch, and this page is kept by the owner and head office. Nothing is wrong with your account.",
	Hint:    "If something here needs changing, ask an owner of the business.",
}

// problemRouteUnclassified answers a route the inventory does not name -- for everybody: a route nobody classified
// is a build defect, and the defect must not decide in the open direction.
var problemRouteUnclassified = pages.ProblemView{
	Title:   "This page is not available",
	Message: "Taptime could not decide who may open this page, so it was not opened. Nothing was changed.",
	Hint:    "Tell us and we will look.",
}

// scopeGate classifies the matched route (the inventory above) and refuses what the class refuses: a branch manager
// at a head-office route, and anybody at an unclassified one. It runs after the identity is resolved (the Protect
// and ProtectWriting chains), and before the handler -- so a refused request reads nothing.
func (a *AdminAuth) scopeGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routes := a.routes
		if routes == nil {
			routes = panelRouteScopes
		}
		class := routes[routeKey(r.Method, chi.RouteContext(r.Context()).RoutePattern())]
		switch class {
		case scopeHeadOffice:
			id := httpx.AdminOf(r)
			if !permission.HeadOffice(reviewActor(id.Admin)) {
				a.log.Info("panel: a head-office page refused to a branch manager", "actor_id", id.AdminUserID())
				a.renderProblem(w, r, http.StatusForbidden, problemHeadOfficeOnly)
				return
			}
		case scopeScoped, scopeFree:
		default:
			a.log.Error("panel: a route the scope inventory does not classify was refused", "method", r.Method)
			a.renderProblem(w, r, http.StatusInternalServerError, problemRouteUnclassified)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// panelPreferences is the slice of adminauth.Preferences the panel uses: the branch a scoped panel reads.
type panelPreferences interface {
	Unit(ctx context.Context, r adminauth.Resolved, key adminauth.UnitKey) (adminauth.UnitChoice, error)
	SetUnit(ctx context.Context, r adminauth.Resolved, key adminauth.UnitKey, u adminauth.PanelUnit) error
}

// PanelPreferences gives the panel the members' preferences (M17-10), for a branch manager's selected branch.
func PanelPreferences(p panelPreferences) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(p) {
			a.prefs = p
		}
	}
}

// errNoView: the request's view could not be decided -- a role or a mode the matrix does not know, or a selection
// that could not be read. The caller answers 503 (a read) and never reads "all".
var errNoView = errors.New("handler: the request's scope could not be decided")

// viewOf is the request's View: everything for head office; for a branch manager the selected branch, inside the
// scope, or nothing. An error is never "all".
func (a *AdminAuth) viewOf(r *http.Request) (permission.View, error) {
	id := httpx.AdminOf(r)
	if !id.Live() {
		return permission.View{}, errNoView
	}
	actor := reviewActor(id.Admin)
	if permission.HeadOffice(actor) {
		return permission.ViewAll(), nil
	}
	if !permission.Branch(actor) {
		return permission.View{}, errNoView
	}
	if a.prefs == nil {
		return permission.View{}, nil
	}
	c, err := a.prefs.Unit(r.Context(), id.Admin, adminauth.PrefPanelBranch)
	if err != nil {
		return permission.View{}, fmt.Errorf("%w: %v", errNoView, err)
	}
	// The reader offers only a unit the matrix allows today; the scope is asked again here anyway -- a selection is a
	// suggestion, never a filter this file trusts.
	if !c.Selected || c.Unit.DepartmentID != nil || !actor.Scope.Contains(c.Unit.LocationID) {
		return permission.View{}, nil
	}
	return permission.ViewOf(c.Unit.LocationID), nil
}

// viewOrUnavailable is viewOf for a page: the 503 page on an error (and false).
func (a *AdminAuth) viewOrUnavailable(w http.ResponseWriter, r *http.Request) (permission.View, bool) {
	v, err := a.viewOf(r)
	if err != nil {
		a.log.Error("panel: could not decide the request's scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return permission.View{}, false
	}
	return v, true
}

// writeFailed answers a write's error that no sentence names: 503 when the actor's scope could not be read inside the
// write (adminauth.ErrScopeUnavailable -- an outage, like Verify's; M17-04 audit D5), else 500. The writer's problem
// page either way: nothing was written.
func (a *AdminAuth) writeFailed(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, adminauth.ErrScopeUnavailable) {
		status = http.StatusServiceUnavailable
	}
	a.renderProblem(w, r, status, problemPanelWriteFailed)
}

// inviteFailed is writeFailed for an invitation (audit round 2, item 8): inviteFailure's page -- nothing minted, or
// minted and not delivered -- with 503 when nothing was minted because the minting transaction could not read the
// actor's scope (the person gate, personGate), else 500.
func (a *AdminAuth) inviteFailed(w http.ResponseWriter, r *http.Request, inv invite.Invite, err error) {
	status := http.StatusInternalServerError
	if inv.ID == uuid.Nil && errors.Is(err, adminauth.ErrScopeUnavailable) {
		status = http.StatusServiceUnavailable
	}
	a.renderProblem(w, r, status, inviteFailure(inv))
}

// mayWriteIn reports whether the session may take act on a target of these locations, by the matrix alone -- the
// handler's early answer. A scoped write checks again inside its own transaction against the scope it reads there.
func mayWriteIn(id httpx.AdminIdentity, act permission.Act, locations ...uuid.UUID) bool {
	return id.Live() && permission.Decide(reviewActor(id.Admin), act, permission.Target{Locations: locations}).Allow
}

// The collision budget: how many uniform "already used" answers one actor gets per period. A branch manager adding
// people fills a form a few times an hour; twenty answers an hour is far above that and far below a walk of an
// address list.
const (
	collisionLimit  = 20
	collisionPeriod = time.Hour
)

// ActionUniqueKeyCollision is the trail row of a unique-key collision: the field's NAME and the actor, never the
// value (ADR 0052 §5.5).
const ActionUniqueKeyCollision = "employee.unique_key_collision"

// locationsOf is a person's home venue as a target's locations: none for a person with no venue (which no scope
// contains).
func locationsOf(home *uuid.UUID) []uuid.UUID {
	if home == nil {
		return nil
	}
	return []uuid.UUID{*home}
}

// personGate is the in-write scope check of a person-level write a branch manager may make (M17-04): the
// invitation's minting transaction runs it first (invite.IssueParams.Gate).
func personGate(id httpx.AdminIdentity, employeeID uuid.UUID) func(ctx context.Context, tx pgx.Tx) error {
	return func(ctx context.Context, tx pgx.Tx) error {
		return tenant.PersonInScopeTx(ctx, tx, id.TenantID(), id.Admin.AdminUserID, employeeID)
	}
}

// collisionDetail is the collision's trail payload: the field's name, never its value (§7, ADR 0052 §5.5).
type collisionDetail struct {
	Field string `json:"field"`
}

// collisionKey is the budget's key: one actor of one business.
func collisionKey(id httpx.AdminIdentity) string {
	return id.TenantID().String() + "/" + id.Admin.AdminUserID.String()
}

// headOffice reports whether the session is the owner's or head office's (M17-04).
func (a *AdminAuth) headOffice(r *http.Request) bool {
	id := httpx.AdminOf(r)
	return id.Live() && permission.HeadOffice(reviewActor(id.Admin))
}

// managerScopes is the slice of adminauth.Scopes the Managers page uses: the owner's mode-and-scope press.
type managerScopes interface {
	Read(ctx context.Context, tenantID, memberID uuid.UUID) (permission.Scope, error)
	Set(ctx context.Context, actor adminauth.Actor, memberID uuid.UUID, to permission.Scope) (adminauth.ScopeChange, error)
}

// ManagerScopes gives the Managers page the scope service (M17-04): the owner sets a manager's mode and branches.
func ManagerScopes(s managerScopes) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(s) {
			a.scopes = s
		}
	}
}

// branchSelector is the header's selector for a branch manager of two branches or more (M17-04): the scope's
// venues, named by the view-filtered venue read, the current choice marked. Anybody else, or a read that fails
// (logged), gets the zero value -- the chrome draws nothing, and the page's own view still decides what it lists.
func (a *AdminAuth) branchSelector(r *http.Request) pages.PanelBranch {
	id := httpx.AdminOf(r)
	if !id.Live() || a.prefs == nil {
		return pages.PanelBranch{}
	}
	actor := reviewActor(id.Admin)
	if !permission.Branch(actor) || len(actor.Scope.Locations) < 2 {
		return pages.PanelBranch{}
	}
	screen, err := a.venues.Screen(r.Context(), id.TenantID(), permission.ViewOf(actor.Scope.Locations...))
	if err != nil {
		a.log.Error("panel: could not read the branches for the selector", "class", logErrClass(err))
		return pages.PanelBranch{}
	}
	view, err := a.viewOf(r)
	if err != nil {
		a.log.Error("panel: could not decide the request's scope for the selector", "err", err)
		return pages.PanelBranch{}
	}
	b := pages.PanelBranch{Action: panelBranchHref, Back: r.URL.Path, Chosen: !view.Empty()}
	for _, v := range screen.Venues {
		b.Options = append(b.Options, pages.PanelBranchOption{ID: v.ID.String(), Name: v.Name, Selected: view.Shows(v.ID)})
	}
	return b
}

// branchBack is where the selector's press returns: the page it was pressed on when that is a panel read the
// inventory names (an exact path, never a pattern), else the panel's home.
func branchBack(raw string) string {
	if c := panelRouteScopes[routeKey(http.MethodGet, raw)]; c == scopeScoped || c == scopeFree {
		return raw
	}
	return transactionsHref
}

// handleBranch stores a branch manager's selected branch (M17-04; M17-10's panel.branch). The preference service
// refuses a branch outside the scope (ErrPreferenceRefused) -- answered as an unreadable choice, with nothing
// written. A choice is a suggestion the reads check again (viewOf), never a widening.
func (a *AdminAuth) handleBranch(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if a.prefs == nil || !permission.Branch(reviewActor(id.Admin)) {
		http.Redirect(w, r, transactionsHref, http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := branchBack(r.PostForm.Get("back"))
	loc, err := uuid.Parse(r.PostForm.Get("location"))
	if err != nil {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	err = a.prefs.SetUnit(r.Context(), id.Admin, adminauth.PrefPanelBranch, adminauth.PanelUnit{LocationID: loc})
	switch {
	case err == nil, errors.Is(err, adminauth.ErrPreferenceRefused), errors.Is(err, adminauth.ErrPreferenceInvalid):
		// A refused choice changes nothing; the page shows what the stored choice shows.
	default:
		a.log.Error("panel: could not store the branch choice", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelWriteFailed)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// withoutHeadOfficeControls takes off a branch manager's Locations page every control whose write is head office's
// (M17-04, ADR 0052 Ç1: venues, departments, plaques and live QR screens are class 1): "Add venue", "Edit venue",
// the department links, a plaque's "Open" (its card is where it is mounted, replaced or taken down) and the live QR
// screen's add and remove. The page draws no button the server would refuse; the rows themselves stay.
func withoutHeadOfficeControls(v *pages.LocationsView) {
	// "Add venue" and "Add a department" are never set for a branch manager (locationsShell).
	if v.VenueSide != nil {
		for i := range v.VenueSide.Departments {
			v.VenueSide.Departments[i].EditHref = ""
		}
	}
	for i := range v.Venues {
		v.Venues[i].EditHref = ""
	}
	for _, rows := range [][]components.PlaqueRowView{v.Stock, v.Elsewhere, v.OutOfService} {
		for i := range rows {
			rows[i].OpenHref = ""
		}
	}
	if d := v.Detail; d != nil {
		d.Venue.EditHref = ""
		for i := range d.Departments {
			d.Departments[i].EditHref = ""
		}
		for i := range d.Plaques {
			d.Plaques[i].OpenHref = ""
		}
		if d.LiveQR != nil {
			d.LiveQR.AddAction = ""
			for i := range d.LiveQR.Screens {
				d.LiveQR.Screens[i].CanRemove = false
			}
		}
	}
}
