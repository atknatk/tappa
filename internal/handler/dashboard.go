package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The PANEL SHELL — M6-02. One layout over every section; the sections themselves
// are M6-03 (shipped), M6-04 (shipped), M6-05, M6-06, M6-07 and M6-09.
//
// 🔴 WHY THIS IS A METHOD ON AdminAuth RATHER THAN ITS OWN TYPE, because "the
// dashboard is not authentication" is the obvious objection and it was weighed.
// The shell needs exactly two things and AdminAuth already owns both:
//
//	a.render     which sets adminCSP, Cache-Control: no-store and nosniff. A second
//	             type would either duplicate that header block — two CSPs to keep
//	             in step, the "second representation" failure class this repo has
//	             paid for three times — or need render exported, which makes the
//	             headers optional for whoever calls it next.
//	the identity from httpx.AdminOf, which the Protect chain has already resolved.
//
// ✅ M6-03 BROUGHT THE STORE, AND THE PREDICTION ABOVE WAS RE-WEIGHED RATHER THAN
// FOLLOWED. This comment used to end "when M6-03 brings a store ... the section
// handlers should move to their own type with the store as a field". The store
// arrived (internal/domain/ledger, reached through AdminAuth.ledger) and the split
// was NOT made, because the two reasons in the paragraph above did not change: the
// transactions handlers still need a.render — which is the ONE place the panel's
// policy, cache header and nosniff are set, and which now chooses between two
// policies — and they still need the identity the Protect chain resolved. A second
// type could reach neither without either exporting render (making the headers
// optional for the next caller) or copying the header block (two policies to keep
// in step). The section handlers live in transactions.go; only the receiver is
// shared.
//
// EVERY ROUTE IS REGISTERED BY RANGING OVER pages.PanelSections, so the navigation
// and the routing table cannot disagree. A tab whose link 404s is not a bug that
// can be introduced here — it would need a section removed from the slice that
// renders the nav, which removes the link in the same edit.

// mountSections registers one GET per panel section. It is called from INSIDE
// Mount's protected group, so every route inherits the whole Protect chain
// (address shield -> identity -> session budget) rather than restating it.
//
// 🔴 M6-03 GAVE ONE SECTION A BODY, AND THE RANGE IS STILL THE ROUTING TABLE. The
// loop below has one branch in it now, and the property it existed for is
// untouched: every row of PanelSections gets a route, so a tab whose link 404s is
// still not a thing that can be introduced here. What changed is WHICH handler a
// row is bound to, not whether it is bound.
//
// THE FRAGMENT ROUTE IS REGISTERED IN THE SAME PLACE, deliberately. It is not a
// section — it has no tab and appears in no navigation — but it reads the same
// records, so it must inherit the same chain. Registering it here rather than in
// Mount is what makes that structural: anything added to this function is inside
// the protected group by construction.
func (a *AdminAuth) mountSections(r chi.Router) {
	for _, s := range pages.PanelSections {
		switch s.Tab {
		case pages.TabTransactions:
			r.Get(s.Href, a.transactionsSection)
		case pages.TabReview:
			r.Get(s.Href, a.reviewSection)
			// M15-18: the Spike's second queue, "Time claims" -- a read under the Spike's own URL.
			r.Get(claimsHref, a.claimsSection)
		// THE TWO SECTIONS WHOSE GETs MINT A CONFIRMATION carry mintGate (fetchsite.go,
		// backlog T14): a minting request started by another site is refused.
		case pages.TabEmployees:
			r.With(a.mintGate(armsRosterConfirmation)).Get(s.Href, a.employeesSection)
			// M17-06: the person card (a scoped read), its edit page and the business's lists (head office).
			r.Get(employeeCardHref, a.employeeCardPage)
			// M17-36: the person's work hours as a spreadsheet and as a PDF (the card's gate, then the range).
			r.Get(employeeCardWorkHoursXLSXHref, a.employeeCardWorkHoursXLSX)
			r.Get(employeeCardWorkHoursPDFHref, a.employeeCardWorkHoursPDF)
			r.Get(employeeCardEditHref, a.employeeCardEdit)
			// Q13 S6: the anonymisation's confirmation page -- 404 while the retention switch is off (anonymise.go).
			r.Get(employeeCardAnonymiseHref, a.employeeAnonymisePage)
			// Q13 S7: the retention action's confirmation page -- 404 while the retention switch is off (retention.go).
			r.Get(employeesRetentionHref, a.employeesRetentionPage)
			r.Get(employeeListsHref, a.employeeLists)
		case pages.TabLocations:
			r.With(a.mintGate(armsLocationsConfirmation)).Get(s.Href, a.locationsSection)
		case pages.TabReports:
			r.Get(s.Href, a.reportsSection)
		case pages.TabAnomalies:
			r.Get(s.Href, a.anomaliesSection)
		case pages.TabPolicies:
			r.Get(s.Href, a.policiesSection)
		case pages.TabBilling:
			r.Get(s.Href, a.billingSection)
		// THE ACCOUNT SECTION'S READ IS OPEN TO BOTH ROLES (M7-05), which is why it is
		// an ordinary row here with no gate ahead of it. Its SAVE is owner-only and is
		// in mountWriting; account.go carries the argument for the asymmetry.
		case pages.TabAccount:
			r.Get(s.Href, a.accountSection)
		// M11 API-3: owner-only, read included (apikeys.go).
		case pages.TabAPIKeys:
			r.Get(s.Href, a.apiKeysSection)
			// Issue #37 (ADR 0047 §12): the "Connected apps" card's old page -- the card is drawn on the
			// section itself since 2026-11-15, and this address 303s the owner to it (connectedapps.go).
			r.Get(connectedAppsHref, a.connectedAppsSection)
		// GRP-1: both roles; a business in no group reads the empty state (group.go).
		case pages.TabGroup:
			r.Get(s.Href, a.groupSection)
		// M17-16: one unit's week of the plan, and the plan's log (shifts.go) -- scoped reads.
		case pages.TabShifts:
			r.Get(s.Href, a.shiftsSection)
			r.Get(shiftsLogHref, a.shiftsLog)
			// M17-18: the unit's week as a PDF (shiftspdf.go) -- a scoped read.
			r.Get(shiftsPDFHref, a.shiftsPDF)
			// M17-17: the cell editor's fragment and the cover search (shiftedit.go) -- scoped reads.
			r.Get(shiftsEditorHref, a.shiftsEditor)
			r.Get(shiftsCoverHref, a.shiftsCover)
		// M17-24: head office's HR settings (hrsettings.go) -- class 1, a branch manager is refused before it.
		case pages.TabHR:
			r.Get(s.Href, a.hrSection)
		default:
			r.Get(s.Href, a.section(s.Tab))
		}
	}
	// M17-34: the Work Hours grid (workhours.go) -- the one switch section (pages.SwitchSections), mounted by hand
	// because it is not a PanelSections row: a scoped read that answers 404 while the parity switch is off; the
	// week lock's confirmation is head office's (scope.go).
	r.Get(workHoursHref, a.workHoursSection)
	r.Get(workHoursLockHref, a.workHoursLockConfirm)
	// M17-36: the unit's range as a spreadsheet (workhoursexport.go) -- a scoped read, 404 while the switch is off.
	r.Get(workHoursExportHref, a.workHoursExport)
	// M17-40: the Overtime page (overtime.go) -- the second switch section, mounted by hand for Work Hours' reason: a
	// scoped read that answers 404 while the parity switch is off.
	r.Get(overtimeHref, a.overtimeSection)
	r.Get(workDayHref, a.workDaySection)
	r.Get(workDayManualHref, a.workDayManualDialog)
	r.Get(docketFragmentPath, a.transactionDockets)
	// 🔴 THE CSV EXPORT IS REGISTERED HERE FOR THE SAME REASON THE FRAGMENT IS, AND
	// ITS ONE SIDE EFFECT WAS WEIGHED RATHER THAN OVERLOOKED. It is not a section —
	// it has no tab — but it reads the same week the reports section does, so it must
	// inherit the same chain, and putting it inside this function makes that
	// structural. It DOES write one audit_log row, which is the only thing in
	// mountSections that writes anything; reportsExport carries the measurement of
	// what a GET with that side effect leaves open and what bounds it. Since backlog
	// T19 a cross-site navigation cannot cause that row: mintGate refuses it first.
	r.Group(func(r chi.Router) {
		r.Use(a.mintGate(armsAlways))
		r.Get(reportsCSVHref, a.reportsExport)
	})
	// 🔴 THE MANUAL-ENTRY FORM IS A GET AND IT BELONGS HERE; ITS TWO POSTs DO NOT
	// (M6-08). This route reads one employee and the tenant's clock and renders a
	// form — no record, no audit row, no confirmation minted, so a crawler following
	// the roster's link to it changes nothing. The POST that mints the confirmation
	// and the POST that appends the record are in mountWriting, because both need the
	// Origin check AHEAD of the resolver and neither can get it here.
	r.Get(manualEntryHref, a.manualEntryForm)
	// 🔴 ONE STORED POLICY VERSION, READ IN FULL (M6-09 phase B). It is a GET and it
	// belongs here: it reads one row and renders it — no policy row written, no
	// baseline materialised, no confirmation minted — so a crawler following the link
	// from a rule's history strip changes nothing. The two POSTs that change a
	// rulebook are in mountWriting, because both need the Origin check AHEAD of the
	// resolver and neither can get it here.
	r.Get(policyVersionHref, a.policyVersionPage)
	// 🔴 THE BILLING EXPORT IS REGISTERED HERE AND IT WRITES ONE ROW, LIKE THE HOURS
	// EXPORT ABOVE: every file it serves appends a billing.exported audit row
	// (billingExport), which §4.3 never takes back. This comment said it "WRITES
	// NOTHING AT ALL" until an audit drove a cross-site navigation through it (200, a
	// file and one row, while the hours export answered 403). So it carries the same
	// mintGate (fetchsite.go, backlog T19). It is not a section (it has no tab) but it
	// reads the same month the billing section does, so it must inherit the same chain,
	// and putting it inside this function makes that structural. The two POSTs that
	// FREEZE a month are in mountWriting, because both need the Origin check AHEAD of
	// the resolver and neither can get it here.
	r.Group(func(r chi.Router) {
		r.Use(a.mintGate(armsAlways))
		r.Get(billingCSVHref, a.billingExport)
	})
	// THE SWITCH PAGE (M14-10): the person's businesses, each with its switch form. A read --
	// it lists and mints the form's token, it writes nothing -- mounted only while
	// TAPPA_ADMIN_IDENTITY is on (ADR 0031 §8); its POST is in mountWriting's sibling group.
	a.mountGated(r, adminauth.SurfaceSwitch, func(r chi.Router) {
		r.Get(adminSwitchHref, a.adminSwitchPage)
	})
	// THE MANAGERS PAGE (M14-15): the owner's invitations -- a read (it lists, it mints nothing),
	// owner-only by the policy engine inside the handler, mounted only while TAPPA_ADMIN_IDENTITY is on.
	a.mountGated(r, adminauth.SurfaceAdminInvites, func(r chi.Router) {
		r.Get(managersHref, a.managersPage)
	})
	// THE LINK SCREEN (M17-51, ADR 0037 §4): a read -- the pick list and the confirmation; owner-only inside the
	// handler. Mounted with the membership list it hangs off (SurfaceMembershipManagement).
	a.mountGated(r, adminauth.SurfaceMembershipManagement, func(r chi.Router) {
		r.Get(managersLinkHref, a.managerLinkPage)
	})
	// THE LINK BY E-MAIL'S PAGE (M14-22): a read -- the state, and in the browser holding the mailed
	// link the one press; it spends nothing. Mounted only while TAPPA_ADMIN_IDENTITY is on.
	a.mountGated(r, adminauth.SurfaceAccountIdentity, func(r chi.Router) {
		r.Get(accountLinkBusinessesHref, a.linkBusinessesPage)
	})
}

// mountWriting registers the panel's state-changing routes: the review decision
// (M6-04), the employees section's (M6-05 phase B), the locations section's saves,
// removals and plaque acts (M6-06), and manual record entry (M6-08).
//
// 🔴 NO COUNT APPEARS IN THIS COMMENT ANY MORE, AND THAT IS THE RULE RATHER THAN A
// TIDY-UP. The numbers here went stale THREE times — "eight and four" before phase B,
// then "eleven" until M6-08 added two, and the opening sentence's own breakdown each
// time with them. A bare integer describing a set the code below OWNS is a second
// representation, and this one proved it by drifting on every single change. The
// function body is the list; read it there.
//
// 🔴 THEY SHARE ONE CHAIN AND THAT IS THE POINT OF THE FUNCTION. Every mutating
// panel route needs the Origin check ahead of the resolver, and a route registered
// anywhere else would silently get the READ chain instead — which is exactly the
// defect an audit measured on POST /admin/review (a cross-origin flood spending a
// signed-in manager's session budget, 301 unbudgeted lookups). Adding a route here
// inherits the order; adding one outside is a visible edit somewhere else.
//
// ⚠️ SINCE OP-15 PHASE B THE CHAIN HAS TWO SPELLINGS, AND THEY DIFFER BY ONE RING.
// The main group mounts ProtectWriting, whose last stage refuses a suspended
// business (ADR 0025 §3); the sibling group at the end mounts the same chain without
// that stage, for a closed list of routes a suspension must not stop. Everything said
// above about the Origin check and the order holds for both.
//
// 🔴 IT IS A SEPARATE FUNCTION FROM mountSections BECAUSE IT NEEDS A DIFFERENT
// CHAIN, NOT A LONGER ONE. mountSections is called from inside Mount's protected
// group and everything in it inherits Protect(); a mutating route needs the Origin
// check to run BEFORE the resolver, which cannot be expressed by adding middleware
// inside that group — anything added there runs after. AdminAuth.ProtectWriting
// carries the whole chain and the argument for its order.
//
// WHAT THE GATE IS AND IS NOT. It refuses a cross-origin request before any
// database work happens, which is what a state-changing endpoint behind a cookie
// needs and a GET does not: every panel read is idempotent, so a cross-origin GET
// buys an attacker nothing their own browser would not. It is defence in depth
// rather than a bound — a caller who is not a browser sets an Origin header
// trivially — and it does not pretend to stop somebody who already holds the
// session cookie, who could fetch the form and read a synchronizer token too.
func (a *AdminAuth) mountWriting(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(a.ProtectWriting())
		r.Post(reviewHref, a.reviewDecision)
		// 🔴 THE CLAIM DECISION (M15-18, ADR 0032 §C.4): beside the flagged decision, on the MAIN group
		// -- a suspended business is refused it (ADR 0025 §3; the exception list is not widened). An
		// approval appends a manual record, so it is a write in the heaviest sense this panel has.
		r.Post(claimsHref, a.claimDecision)
		// (Adding a person and re-inviting one are in the sibling group at the end of
		// this function: a suspension does not stop them — ADR 0025 §3.)
		r.Post(employeeDeactivateHref, a.employeeDeactivate)
		// M17-07: bringing an archived person back WIDENS who can tap as somebody, so a suspension stops it
		// (ADR 0025 §3's exception list is not widened).
		r.Post(employeeUnarchiveHref, a.employeeUnarchive)
		// THE PHONE APPROVAL (M16-23, employeeapproval.go): both roles, one way, and stopped by a
		// suspension -- ADR 0025 §3's exception list names no approval.
		r.Post(employeeApprovalHref, a.employeeApproval)
		// THE HEADER'S BRANCH CHOICE (M17-04): a preference inside the scope, stopped by a suspension like every
		// write of this group (ADR 0025 §3's exception list is not widened).
		r.Post(panelBranchHref, a.handleBranch)
		// (Signing a person's phones out, T59, is in the sibling group at the end of this
		// function: a suspension does not stop it -- ADR 0025 §3, user decision 2026-11-09.)
		r.Post(employeeMoveHref, a.employeeMove)
		// M17-06: the person card's edits and the business's lists -- head office (class 1), stopped by a
		// suspension like the move beside them (ADR 0025 §3's exception list is not widened).
		r.Post(employeeCardNameHref, a.employeeCardName)
		r.Post(employeeCardEmploymentHref, a.employeeCardEmployment)
		r.Post(employeeCardPersonalHref, a.employeeCardPersonal)
		r.Post(employeeCardPayHref, a.employeeCardPay)
		// Q13 S6: anonymising an archived person -- the owner's, irreversible and not a defence, so a suspension stops
		// it (ADR 0025 §3's exception list is not widened); 404 while the retention switch is off (anonymise.go).
		r.Post(employeeCardAnonymiseHref, a.employeeAnonymise)
		// Q13 S7: anonymising the people past retention -- the owner's, as the card's step; a suspension stops it (ADR
		// 0025 §3's exception list is not widened); 404 while the retention switch is off (retention.go).
		r.Post(employeesRetentionHref, a.employeesRetention)
		r.Post(employeeListsHref, a.employeeListsSave)
		// M17-14: the shift plan's one write (a replace of a person's days at one unit) -- scoped, checked inside the
		// write's transaction, and stopped by a suspension (ADR 0025 §3's exception list is not widened).
		r.Post(shiftDaysHref, a.shiftDaysSave)
		// M17-15: copying a week and the unit's templates -- scoped and checked inside the write like the replace of days, and
		// stopped by a suspension (ADR 0025 §3's exception list is not widened).
		r.Post(shiftsCopyHref, a.shiftsCopy)
		r.Post(shiftsTemplatesHref, a.shiftsTemplateSave)
		r.Post(shiftsTemplateApplyHref, a.shiftsTemplateApply)
		r.Post(shiftsTemplateDeleteHref, a.shiftsTemplateDelete)
		// Leave's four writes (M17-22): suspended like every write here.
		r.Post(leaveMarkHref, a.leaveMark)
		r.Post(leaveConfirmHref, a.leaveConfirm)
		r.Post(leaveCancelHref, a.leaveCancel)
		r.Post(leaveDecideHref, a.leaveDecide)
		// M17-29: voiding a record -- scoped, checked inside the write, and stopped by a suspension (ADR 0025 §3's
		// exception list is not widened).
		r.Post(voidsHref, a.punchVoid)
		// M17-25: the person card's annual allowance rows -- head office's (class 1), stopped by a suspension like the
		// card's other edits (ADR 0025 §3's exception list is not widened).
		r.Post(employeeCardAnnualHref, a.employeeCardAnnualAdd)
		r.Post(employeeCardAnnualDeleteHref, a.employeeCardAnnualDelete)
		// M17-24: head office's HR settings -- the parameters, a type's numbers and the holidays -- suspended like every
		// write here (ADR 0025 §3's exception list is not widened).
		r.Post(hrSettingsSaveHref, a.hrSettingsSave)
		r.Post(hrTypesHref, a.hrTypeSave)
		r.Post(hrHolidayAddHref, a.hrHolidayAdd)
		r.Post(hrHolidayEditHref, a.hrHolidayEdit)
		r.Post(hrHolidayRemoveHref, a.hrHolidayRemove)
		r.Post(hrHolidaySeedHref, a.hrHolidaySeed)
		// M17-16: the Shifts page's two preferences -- the unit (scoped) and the columns (one's own) -- stopped by a
		// suspension like the header's branch choice (ADR 0025 §3's exception list is not widened).
		r.Post(shiftsUnitHref, a.shiftsUnitSave)
		r.Post(shiftsColumnsHref, a.shiftsColumnsSave)
		// M17-34: the Work Hours page's unit (a preference, scoped) and head office's lock and unlock of a unit's week --
		// stopped by a suspension like every write here (ADR 0025 §3's exception list is not widened).
		r.Post(workHoursUnitHref, a.workHoursUnitSave)
		r.Post(workHoursColumnsHref, a.workHoursColumnsSave)
		// T21: dismissing the overtime announcement -- one's own preference, stopped by a suspension like the column menus
		// beside it (ADR 0025 §3's exception list is not widened).
		r.Post(overtimeAnnouncementHref, a.overtimeAnnouncementDismiss)
		r.Post(workHoursLockHref, a.workHoursLock)
		r.Post(workHoursUnlockHref, a.workHoursUnlock)
		// M17-35: the day modal's bin (scoped) and its two "Day starts at" presses (head office) -- stopped by a
		// suspension like every write here.
		r.Post(workDayVoidHref, a.workDayVoid)
		r.Post(workDayStartOnlyHref, a.workDayStartOnly)
		r.Post(workDayStartOnwardHref, a.workDayStartOnward)
		// M17-30: the day modal's manual record (the dialog and the suggestion's Accept) and a pending record's Approve and
		// Reject -- both scoped, stopped by a suspension like every write here.
		r.Post(workDayManualHref, a.workDayManualWrite)
		r.Post(workDayDecideHref, a.workDayDecide)
		// 🔴 THE ADDRESS CHANGE (M10 EM-6). Here for the ordinary reason — the Origin
		// check must run AHEAD of the resolver — and owner-only inside the handler.
		r.Post(employeeEmailHref, a.employeeEmail)
		// M11 API-1: the integration identity, owner-only inside the handler.
		r.Post(employeeExternalRefHref, a.employeeExternalRef)
		r.Post(venueSaveHref, a.saveVenue)
		r.Post(venueExternalRefHref, a.saveVenueExternalRef)
		r.Post(departmentSaveHref, a.saveDepartment)
		// 🔴 THE TWO REMOVALS ARE POSTs AND THEY LIVE HERE, WHICH IS THE WHOLE OF T3.
		// A delete reachable by GET is one a link, a prefetch or a crawler can fire;
		// and a POST registered in mountSections would silently take the READ chain,
		// running the resolver before the Origin check.
		r.Post(venueDeleteHref, a.deleteVenue)
		r.Post(departmentDeleteHref, a.deleteDepartment)
		// 🔴 THE PLAQUE ACTS BELONG HERE FOR THE SAME REASON THE REMOVALS DO, and
		// one of them is the heaviest write in the panel: replacing a plaque retires
		// the thing every tap at that entrance is authenticated by (§5 row 1). A POST
		// registered in mountSections would silently take the READ chain, running the
		// resolver before the Origin check.
		r.Post(plaqueMountHref, a.mountPlaque)
		r.Post(plaqueReplaceHref, a.replacePlaque)
		r.Post(plaqueUnmountHref, a.unmountPlaque)
		// THE LIVE QR SCREENS' TWO WRITES (M16-20, liveqrpanel.go): adding a screen and removing one,
		// both roles, mounted only while the live QR is configured. Here, in the group a suspension
		// stops: ADR 0025 §3's exception list names no screen (liveqrpanel.go's header).
		if a.liveQR != nil {
			r.Post(liveQRCreateHref, a.liveQRCreate)
			r.Post(liveQRRevokeHref, a.liveQRRevoke)
		}
		// (The manual record's two steps are in the sibling group at the end of this
		// function: a suspension does not stop them — ADR 0025 §3.)
		// 🔴 THE TWO POLICY POSTs (M6-09 phase B), AND THE FIRST OF THEM WRITES NO
		// POLICY ROW. It is here anyway for the reason the manual-entry review step is:
		// it mints a confirmation and sets its twin cookie, which is state — and it can
		// write an audit_log row when the engine REFUSES the actor, which is a write in
		// the one direction that matters most. The second changes a customer's rulebook,
		// which decides how every later tap in that business is judged.
		r.Post(policyChangeHref, a.policyChangeReview)
		r.Post(policyApplyHref, a.policyChangeApply)
		// 🔴 THE TWO BILLING POSTs (M6-12 phase B), AND THE SECOND IS THE MOST PERMANENT
		// WRITE IN THIS PRODUCT. `transactions` is immutable but §4.3 names its remedy —
		// a correction is a new row — and internal/domain/manual implements it;
		// billing_periods has none: migration 0016 revokes UPDATE and DELETE from
		// tappa_app, binds the table owner with a trigger, AND refuses a second row for
		// the same month. So a month frozen wrongly cannot be edited, removed or
		// superseded. The first POST writes no billing row — it mints a confirmation and
		// sets its twin cookie, which is state — and it is here for the reason the
		// manual-entry and policy review steps are: a POST registered in mountSections
		// would silently take the READ chain, running the resolver before the Origin
		// check.
		r.Post(billingCloseHref, a.billingCloseReview)
		r.Post(billingFreezeHref, a.billingCloseApply)
		// 🔴 THE ONE POST THAT REWRITES THE BUSINESS'S OWN ROW (M7-05). It needs this
		// chain for the ordinary reason — the Origin check has to run AHEAD of the
		// resolver, which mountSections cannot express — and one of its three fields
		// reaches further than any other panel edit: `tenants.timezone` is the wall
		// clock every shift and every lateness verdict is resolved against, and it moves
		// both ends of every billing month that has not been frozen yet.
		r.Post(accountHref, a.accountSave)
		// M16-45: the owner's "these are my staff's real shifts" switch -- a write to `tenants`,
		// owner-only, stopped by a suspension like the details save beside it.
		r.Post(accountStaffShiftHref, a.accountStaffShiftSave)
		r.Post(accountStaffHoursHref, a.accountStaffHoursSave)
		// M16-51: the owner's "staff may sign in to the app with a password" switch -- the same class.
		r.Post(accountStaffPasswordHref, a.accountStaffPasswordSave)
		// 🔴 THE BUSINESS DAY'S TWO PRESSES (M15-07): the review mints a confirmation and
		// sets its twin cookie -- state -- and the apply rewrites a cutoff that decides how
		// every later tap of the people it reaches is paired. The business level is
		// owner-only inside the handler; a suspension stops both (ADR 0025 §3).
		r.Post(businessDayHref, a.businessDayReview)
		r.Post(businessDayApplyHref, a.businessDayApply)
		// M17-28: the dated presses -- a person's history from a day on, a one-day exception and its withdrawal
		// (daycutoffdated.go). Head office's, stopped by a suspension like the two above.
		r.Post(businessDayHistoryHref, a.businessDayHistory)
		r.Post(businessDayExceptionHref, a.businessDayException)
		r.Post(businessDayExceptionWithdrawHref, a.businessDayExceptionWithdraw)
		// (Changing one's own password is in the sibling group at the end of this
		// function: a suspension does not stop it — ADR 0025 §3.)
		// 🔴 THE INTEGRATION KEYS' WRITES (M11 API-3). Here for the ordinary reason -- the
		// Origin check runs AHEAD of the resolver -- and owner-only inside the handlers. The
		// one here answers with the one page that shows a raw key; the two revocations are in
		// the sibling group at the end of this function (K-26: a suspension does not stop a
		// defence).
		r.Post(apiKeysHref, a.apiKeyCreate)
		// 🔴 THE APP CONSENT'S APPROVAL (issue #37, ADR 0047 §4.5): a new grant is a write, so a
		// suspended business is refused it here (route class 1). It answers a 303 to the app's
		// REGISTERED redirect URI -- S14's named exception (oauthconsent.go).
		r.Post(oauthAuthorizeHref, a.oauthApprove)
		// 🔴 THE WEBHOOK'S WRITES (M11 API-9, API-10). Here for the ordinary reason -- the
		// Origin check runs AHEAD of the resolver (GATE-1) -- and owner-only inside the
		// handlers. The test ping and the resend are the panel writes that make an outbound
		// request: a cross-site POST must never reach them. Which of them a suspension
		// stops is internal/webhook/endpoints' decision (OpenWhileSuspended), not a list
		// here: the closed ones mount in this group, the open one in the sibling below.
		a.mountWebhookWrites(r, false)
		// 🔴 INVITING AND UN-INVITING A MANAGER (M14-15). Here, in the group a suspension stops: ADR
		// 0025's closed list of exceptions names no invitation. Owner-only by the policy engine inside
		// the handlers; mounted only while TAPPA_ADMIN_IDENTITY is on (ADR 0031 §8).
		a.mountGated(r, adminauth.SurfaceAdminInvites, func(r chi.Router) {
			r.Post(managersInviteHref, a.managersInvite)
			r.Post(managersCancelHref, a.managersCancel)
		})
		// 🔴 ENABLING A MEMBERSHIP AND MAKING SOMEONE AN OWNER (M14-16). Here, in the group a suspension
		// stops: both WIDEN who can act for the business, like an invitation (ADR 0025's M14 note).
		// Owner-only by the policy engine inside the handler; mounted only while TAPPA_ADMIN_IDENTITY is
		// on (ADR 0031 §8). Their two narrowing twins are in the sibling group below.
		a.mountGated(r, adminauth.SurfaceMembershipManagement, func(r chi.Router) {
			r.Post(membersEnableHref, a.membersChange(adminauth.MemberEnable))
			r.Post(membersMakeOwnerHref, a.membersChange(adminauth.MemberMakeOwner))
			// M17-51 (ADR 0037 §4: "çözmek durur"): unlinking gives a manager their own decisions back -- it
			// widens, so a suspension stops it. Its narrowing twin, linking, is in the sibling group below.
			r.Post(managersUnlinkHref, a.managerUnlink)
			// M17-04: a manager's mode and branches -- it can widen ('all', a branch added), so a suspension stops
			// it; one press for both directions (adminauth.Scopes.Set is one transaction, the mode first).
			r.Post(managersScopeHref, a.managersScope)
		})
		// 🔴 THE SIGN-IN ADDRESS CHANGE'S REQUEST AND PRESS (T173), HERE in the group a suspension stops
		// (K-E15 (a), the user's decision of 2026-11-12): ADR 0025's closed list of exceptions does not
		// grow; a person whose business is suspended changes the address from another business of theirs.
		// The undo is sessionless and mounted in Mount (ADR 0044 §5.3).
		a.mountGated(r, adminauth.SurfaceAccountIdentity, func(r chi.Router) {
			r.Post(accountEmailHref, a.accountEmailRequest)
			r.Post(accountEmailConfirmHref, a.accountEmailConfirm)
		})
		// 🔴 THE ACCOUNT SECTION'S BRAND EDITOR (M10 WL-7): the colour and taking a logo
		// or a colour back are two ordinary writes on this chain. The LOGO UPLOAD is a
		// nested group for the encode relay's reason below: its gate (brandupload.go)
		// keys a per-business budget and an admission place on the resolved identity, so
		// it has to run after requireAdmin, and it is the only thing between the
		// resolver and the one multipart body this product reads.
		r.Post(brandAccentHref, a.brandAccentSave)
		r.Post(brandResetHref, a.brandReset)
		r.Group(func(r chi.Router) {
			r.Use(a.brandUploadGate)
			r.Post(brandLogoHref, a.brandLogoSave)
		})

		// 🔴 THE PLAQUE ENCODE RELAY (M8-05 FAZ B2c-2b) — A NESTED GROUP INSIDE THIS
		// ONE, AND THE NESTING IS THE WHOLE REASON IT IS NOT THREE MORE r.Post LINES
		// ABOVE. These routes need EVERYTHING ProtectWriting carries — the Origin
		// check ahead of the resolver, the address shield, the identity, the session
		// budget — AND ONE MORE STAGE that can only run once the identity exists:
		// their own per-session ceiling, keyed on the panel session id. A per-session
		// budget cannot be keyed before the session is resolved (adminSessionLimit's
		// comment makes the same point), so encodeGate has to come AFTER requireAdmin,
		// which is what an inner group expresses and what an extra r.Use on this one
		// cannot. Nesting keeps this function's own promise literally true: every
		// mutating panel route still shares one chain, and this one adds to it.
		//
		// 🔴 THEY ARE WRITES IN THE HEAVIEST SENSE THIS PANEL HAS. One round appends a
		// row to `tags` whose uid is a GLOBAL primary key (ADR 0017 §6 md. 12): the
		// row squats that uid for every business at once, tappa_app cannot delete it,
		// and its aes_key_ref can never be rewritten (migration 00013 — cleanup is
		// manual, as tappa_owner, and deploy/README.md says so where an operator will
		// find it). It also drives ten irreversible commands at a physical chip.
		// Everything above is recoverable by comparison.
		r.Group(func(r chi.Router) {
			r.Use(a.encodeGate)
			r.Post(plaqueEncodeHref, a.plaqueEncodeBegin)
			r.Post(plaqueEncodeStepHref, a.plaqueEncodeStep)
			r.Post(plaqueEncodeAbortHref, a.plaqueEncodeAbort)
		})
	})

	// 🔴 THE SUSPENSION-EXEMPT SIBLING (ADR 0025 §3, OP-15 phase B). The same chain as
	// the group above minus its last ring — protectWritingThroughSuspension — and it
	// lives INSIDE this function on purpose: every mutating panel route is still
	// registered here, so the census that derives the write routes from this function
	// (TestPanelProblemPages_CountTheWriteRoutesStillTellingReadersTheirPageIsEmpty)
	// still sees all of them. The list is CLOSED; ADR 0025 §3 names each route and its
	// reason, and with the three sign-in routes that were never behind the chain it is
	// the whole exception list. A route added here is an edit to that decision, and
	// TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException turns red on it
	// until the decision is made.
	//
	// The routes, each still owner- or role-checked inside its own handler as before:
	//
	//	the admin's own password  a legitimate admin can rotate their own credential while
	//	                          suspended; it changes no business data and signs the
	//	                          same admin out everywhere else (adminauth.ChangeOwnPassword)
	//	adding a person           the PRECONDITION of any record for somebody who starts
	//	                          work during a suspension: an invitation and a manual
	//	                          record need an existing row (K-B1, orchestrator, 6th round)
	//	re-inviting               how an employee whose session was lost gets back out of
	//	                          §5 row 3 (K-B1 = (i), user decision 2026-10-08)
	//	the manual record's two   how a shift that could not be tapped gets written at all
	//	steps                     before it ages past MaxBackdate (K-B1 = (i))
	//	revoking API keys, one    K-26 (user decision 2026-10-10; ADR 0025's M11 note, plan
	//	or all of them            §4.7): a write that NARROWS what the business exposes; a
	//	                          suspended business that cannot shut a leaked key is the
	//	                          opposite of what a suspension is for
	//	switching the webhook     K-26 likewise -- the act internal/webhook/endpoints names
	//	off                       open (OpenWhileSuspended), mounted here by that answer
	//	signing yourself out      ADR 0025's M14 note (M14-11): personal, like the password;
	//	everywhere                mounted only while TAPPA_ADMIN_IDENTITY is on
	//	switching businesses      ADR 0025's M14 note (M14-10): moving between one's own
	//	                          businesses changes no business data, and a suspension keeps
	//	                          sign-in open; mounted only while TAPPA_ADMIN_IDENTITY is on
	//	disabling a membership;   ADR 0025's M14 note (M14-16): K-26's defence applied to people --
	//	making an owner a manager both narrow who can act for the business; mounted only while
	//	                          TAPPA_ADMIN_IDENTITY is on
	//	signing a person's        T59 (user decision 2026-11-09): K-26's defence applied to tap
	//	phones out                sessions -- records nothing, narrows who can tap as somebody
	r.Group(func(r chi.Router) {
		r.Use(a.protectWritingThroughSuspension())
		// 🔴 CHANGE-MY-OWN-PASSWORD (M7-05, T73). It shares this chain for the ordinary
		// reason — the Origin check must run AHEAD of the resolver — but its gate is the
		// OPPOSITE of accountSave's: any live admin may rotate their OWN credential
		// (K-A), so it is NOT owner-only. It is a separate route from accountSave for
		// exactly that reason: the two must never share a gate.
		r.Post(accountPasswordHref, a.accountPasswordSave)
		// THE APP CONSENT'S REFUSAL (issue #37, ADR 0047 §4.5, DÜŞÜK-1): it writes no row -- only the
		// pending request cookie is cleared -- so a suspension does not stop it, and the app hears
		// access_denied from a suspended business too (ADR 0025's exception list, by name).
		r.Post(oauthDenyHref, a.oauthDeny)
		// SIGN OUT EVERYWHERE (M14-11): the person's own sessions, beside their own password
		// (ADR 0025's M14 note). Mounted only while TAPPA_ADMIN_IDENTITY is on (ADR 0031 §8);
		// any live admin, like the password.
		a.mountGated(r, adminauth.SurfaceAccountIdentity, func(r chi.Router) {
			r.Post(accountSignOutEverywhereHref, a.accountSignOutEverywhere)
			// M14-18 (ADR 0025's M14 note): the person's own address and the confirmation window --
			// personal acts, beside the password; any live admin.
			r.Post(accountVerifyHref, a.accountVerifyRequest)
			r.Post(accountVerifyConfirmHref, a.accountVerifyConfirm)
			r.Post(accountKeepAllHref, a.accountKeepAll)
			r.Post(accountUnlinkHref, a.accountUnlink)
			r.Post(accountUndoHref, a.accountUndo)
			// M14-22: adding the person's other businesses by e-mail proof -- the request ("Add it")
			// and the press that spends the mailed link. (M14-18's two-password "Link a business" is
			// gone.)
			r.Post(accountLinkBusinessesHref, a.accountLinkRequest)
			r.Post(accountLinkBusinessesConfirmHref, a.accountLinkConfirm)
		})
		// SWITCHING BUSINESSES (M14-10): moving into or out of a suspended business stays open
		// (ADR 0031 §5.4, ADR 0025's M14 note -- sign-in and reading are open during a
		// suspension); the business entered is read-only afterwards through its own next write.
		// Mounted only while TAPPA_ADMIN_IDENTITY is on; any live admin, with its own
		// synchronizer token and person-keyed budget (adminswitch.go).
		a.mountGated(r, adminauth.SurfaceSwitch, func(r chi.Router) {
			r.Post(adminSwitchHref, a.adminSwitch)
		})
		// 🔴 THE ROUTE THAT CREATES A PERSON (M6-13). It belongs on a writing chain for
		// the reason every other write does — the Origin check must run AHEAD of the
		// resolver — and it is the first one in this section whose absence was a
		// PRODUCT gap rather than a security one: until it existed the panel managed
		// employees it had no way to bring into existence.
		r.Post(employeeAddHref, a.employeeAdd)
		r.Post(employeeInviteHref, a.employeeInvite)
		// 🔴 SIGNING A PERSON'S PHONES OUT (T59; ADR 0025 §3, user decision 2026-11-09). K-26's
		// reasoning applied to tap sessions: it records nothing and NARROWS who can tap as
		// somebody, so a suspended business -- security_hold above all -- must be able to cut off
		// a stolen phone. Its own confirmation gate runs inside the handler as before.
		r.Post(employeeSignOutHref, a.employeeSignOutPhones)
		// 🔴 THE TWO MANUAL-ENTRY POSTs (M6-08), AND THE FIRST OF THEM WRITES NO ROW.
		// It is on a writing chain anyway: it mints a confirmation and sets its twin
		// cookie, which is state, and a POST registered in mountSections would silently
		// take the READ chain — running the resolver before the Origin check, which is
		// the defect an audit measured on POST /admin/review. The second appends a
		// permanent, undeletable attendance record, which is the heaviest write this
		// panel has.
		r.Post(manualEntryHref, a.manualEntryReview)
		r.Post(manualRecordHref, a.manualEntryRecord)
		// 🔴 THE DEFENCES (K-26). Revoking a key and revoking every key take away what an
		// integration may do; neither consults the business's API gate either
		// (internal/apikey's Revoke). Owner-only inside the handlers, as before.
		r.Post(apiKeyRevokeHref, a.apiKeyRevoke)
		r.Post(apiKeyRevokeAllHref, a.apiKeyRevokeAll)
		// 🔴 DISCONNECTING A CONNECTED APP (issue #37, ADR 0047 §11.2, §12) -- K-26 again: it ends an
		// OAuth grant, taking away what an app may do for the business. Owner-only inside the handler
		// and again in the domain.
		r.Post(appDisconnectHref, a.appDisconnect)
		a.mountWebhookWrites(r, true)
		// 🔴 DISABLING A MEMBERSHIP AND MAKING AN OWNER A MANAGER (M14-16) -- K-26's reasoning applied to
		// people: both NARROW who can act for the business, and a suspended business that could not shut
		// out a compromised manager is the opposite of what a suspension is for (ADR 0025's M14 note).
		// Owner-only by the policy engine inside the handler; mounted only while TAPPA_ADMIN_IDENTITY is on.
		a.mountGated(r, adminauth.SurfaceMembershipManagement, func(r chi.Router) {
			r.Post(membersDisableHref, a.membersChange(adminauth.MemberDisable))
			r.Post(membersMakeManagerHref, a.membersChange(adminauth.MemberMakeManager))
			// M17-51 (ADR 0037 §4: "Bağ kurmak daraltır, K-26 zinciriyle askıda da geçer"): linking takes a
			// manager's own decisions away -- a defence, like disabling them.
			r.Post(managersLinkHref, a.managerLink)
		})
	})
}

// transactionsHref is the transactions section's own URL, READ FROM THE SECTION
// TABLE rather than written out again.
//
// A SECOND LITERAL "/admin" WOULD BE A SECOND REPRESENTATION of the fact
// pages.PanelSections already owns — and this one has teeth, because it is what
// the filter form posts to and what every "show more" link is built from. If the
// section ever moves, the form and the paging links move with it; if the tab is
// removed altogether, this panics at startup rather than silently building links
// to nowhere.
var transactionsHref = mustSectionHref(pages.TabTransactions)

func mustSectionHref(tab pages.PanelTab) string {
	if s, ok := pages.SectionOf(tab); ok {
		return s.Href
	}
	panic("handler: no panel section for tab " + string(tab))
}

// section serves one panel section.
//
// THE TAB IS BOUND AT MOUNT TIME, not read from the URL. A section that parsed its
// own path would be a section that can be asked for one that does not exist, and
// would need an error branch for it; here the only tabs reachable are the ones
// PanelSections named, and the compiler carries that from the table to the view.
func (a *AdminAuth) section(tab pages.PanelTab) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := pages.AdminDashboardView{
			// a.chrome (review.go) reads the queue badge as well as the identity, so
			// an unbuilt section shows the same backlog number as a built one. It is
			// the one place that count is taken; see the cost measured there.
			PanelChrome: a.chrome(r, tab),
		}
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminDashboard(v))
	}
}
