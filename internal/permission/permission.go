// Package permission is the panel's fixed permission matrix (M17-03, ADR 0052 Ç1): who may do what,
// as ONE pure function of the actor (role, scope mode, scope locations), the act and its target.
//
// It reads no database, no request and no clock; it decides nothing about a tap (internal/policy and
// internal/domain/tap do that). The matrix is written in code and is not configurable: no per-person
// grant (HR-REF §4.7/14), no per-business edit in M17. Its source is the card's table
// (docs/plan/m17-ik.md M17-03); every cell is a row of permission_test.go.
//
// 🔴 FAIL-CLOSED IN EVERY DIRECTION. An unknown role, an unknown mode, an owner whose mode is not
// 'all', an unknown act, a branch manager's act on a target that names no location, or a location
// outside the scope: each is a refusal. A branch manager with an empty scope ('locations' and no row)
// is refused every scoped act -- the absence of a row is never "everything".
//
// WHAT IS NOT HERE, ON PURPOSE:
//   - ADR 0037's self-decision rule (a linked manager deciding, voiding or editing their OWN record)
//     stands ABOVE this matrix (M17-49): an "allow" here is still refused on one's own record there.
//     The matrix carries only the cells the card's table itself writes about oneself (a peer venue's
//     manual punch, four eyes on a manual flag, the protected fields of one's own card).
//   - Today's owner-only gates (the account's editor, API keys, billing, the external refs, the address
//     change, the memberships page) stay where they are (the card: "aynen kalır").
//   - Applying the matrix to the panel's handlers is M17-04's; in M17-03 nothing calls it but its test.
package permission

import (
	"slices"

	"github.com/google/uuid"
)

// Role is a panel membership's role (admin_users.role).
type Role string

// The two roles (00006's CHECK). There is no third: a new role would touch ADR 0031's identity
// surface and its owner count.
const (
	RoleOwner   Role = "owner"
	RoleManager Role = "manager"
)

// Mode is a membership's scope mode (admin_users.scope_mode, migration 00122).
type Mode string

// The two modes (00122's CHECK).
const (
	ModeAll       Mode = "all"
	ModeLocations Mode = "locations"
)

// Scope is what a membership's one reader returned (internal/adminauth.ReadScope): its mode and, for
// 'locations', the locations of its current scope generation.
type Scope struct {
	Mode      Mode
	Locations []uuid.UUID
}

// Contains reports whether location is in the scope's location list (the mode is not consulted).
func (s Scope) Contains(location uuid.UUID) bool {
	return location != uuid.Nil && slices.Contains(s.Locations, location)
}

// Actor is who acts: the membership's role and scope.
type Actor struct {
	Role  Role
	Scope Scope
}

// Act is one panel act. The set is CLOSED: an act this package does not name is refused.
type Act string

// The acts, one per row (or half-row) of the card's table.
const (
	ActEmployeeRead      Act = "employee.read"       // the employee list and card
	ActEmployeeAdd       Act = "employee.add"        // add an employee
	ActEmployeeEdit      Act = "employee.edit"       // edit, move (a unit change), archive, unarchive
	ActPayTypeRead       Act = "paytype.read"        // read the pay type
	ActPayTypeWrite      Act = "paytype.write"       // write the pay type periods
	ActDictionaries      Act = "dictionaries.manage" // positions, company tags, employment-type labels
	ActManagerScope      Act = "manager.scope"       // set a manager's scope mode and locations
	ActShiftRead         Act = "shift.read"          // read the shift plan
	ActShiftPlan         Act = "shift.plan"          // plan, templates, copy a week
	ActCoverSearch       Act = "shift.cover_search"  // look for a person of another branch for a cover shift
	ActLeaveRead         Act = "leave.read"          // read leave
	ActLeaveMark         Act = "leave.mark"          // mark and cancel leave
	ActLeaveDecide       Act = "leave.decide"        // approve and reject leave
	ActLeaveSettings     Act = "leave.settings"      // leave types, entitlements, holidays
	ActManualPunchAdd    Act = "punch.manual_add"    // add a manual punch (a peer venue's too)
	ActTapFlagDecide     Act = "punch.tap_flag"      // decide a flagged nfc / qr / qr_live record
	ActManualFlagDecide  Act = "punch.manual_flag"   // decide a flagged manual record
	ActClaimApprove      Act = "claim.approve"       // approve an employee's claim of a missing half
	ActClaimReject       Act = "claim.reject"        // reject it
	ActPunchVoid         Act = "punch.void"          // void a punch
	ActWeekLock          Act = "week.lock"           // lock a week
	ActBusinessDayWrite  Act = "businessday.write"   // business-day history, exceptions and the cutoff tiers
	ActVenueEvidence     Act = "venue.evidence"      // static IP ranges, GPS and radius, Wi-Fi
	ActPlaques           Act = "plaques.manage"      // mount, replace, unmount, lost / retired
	ActLiveQRScreens     Act = "liveqr.screens"      // add and remove a live QR screen
	ActVenuesDepartments Act = "venues.manage"       // create, rename, delete a location or a department
	ActOwnCardFields     Act = "card.own_fields"     // a linked admin's OWN protected card fields (ADR 0037)
	ActWorkHours         Act = "workhours.read"      // the Work Hours export and the Overtime page
	ActManagerLink       Act = "manager.link"        // link a panel login to its person's employee row (ADR 0037, M17-51)
	ActEmployeeAnonymise Act = "employee.anonymise"  // anonymise an archived person (Q13 S6): the owner alone
)

// Acts returns the closed set, in the table's order (a fresh slice: no package-level state to mutate).
func Acts() []Act {
	return []Act{
		ActEmployeeRead, ActEmployeeAdd, ActEmployeeEdit, ActPayTypeRead, ActPayTypeWrite, ActDictionaries,
		ActManagerScope, ActShiftRead, ActShiftPlan, ActCoverSearch, ActLeaveRead, ActLeaveMark, ActLeaveDecide,
		ActLeaveSettings, ActManualPunchAdd, ActTapFlagDecide, ActManualFlagDecide, ActClaimApprove, ActClaimReject,
		ActPunchVoid, ActWeekLock, ActBusinessDayWrite, ActVenueEvidence, ActPlaques, ActLiveQRScreens,
		ActVenuesDepartments, ActOwnCardFields, ActWorkHours, ActManagerLink, ActEmployeeAnonymise,
	}
}

// Target is what an act touches.
type Target struct {
	// Locations are the locations the act's data belongs to; EVERY one must be in a branch manager's
	// scope. For a punch write, both halves of ADR 0052 Ç1's one rule: the punch's location and the
	// location of the employee's unit in the week of the punch (the profile location until M17-08).
	// For a cover search, the location of the shift being planned. Empty: the act names no location,
	// and a branch manager is refused any scoped act on it.
	Locations []uuid.UUID
	// PeerVenue: a holding peer venue's record (transactions.location_id NULL, site_* set). No branch
	// scope contains it, so only head office touches it.
	PeerVenue bool
	// OwnRecord: the act is on the actor's OWN linked employee record (ADR 0037's link, M17-49).
	OwnRecord bool
	// OwnEntry: the manual record being decided was entered by the actor (four eyes).
	OwnEntry bool
	// OtherApprover: at the moment of the decision another eligible approver exists -- an owner other
	// than the writer, or an active manager whose mode is 'all' (ADR 0052's acceptance note, #24).
	OtherApprover bool
	// SelfMember: the act is on the actor's own membership (a scope change).
	SelfMember bool
	// OwnerMember: the act is on an owner's membership (a scope change).
	OwnerMember bool
}

// ManualVerdict is the verdict a manual punch is written with (ADR 0052 Ç2).
type ManualVerdict string

// The two verdicts a manual punch can carry.
const (
	ManualOK   ManualVerdict = "ok"
	ManualFlag ManualVerdict = "flag"
)

// Decision is the matrix's answer. The zero value is a refusal.
type Decision struct {
	Allow bool
	// ManualVerdict is set for an allowed ActManualPunchAdd: "ok" for an owner and head office,
	// "flag" for a branch manager (Ç2: "the branch adds, head office approves").
	ManualVerdict ManualVerdict
	// ProbationOnly: a branch manager adds an employee only in probation, with the add form's fields
	// required (HR-REF §1.3.5).
	ProbationOnly bool
	// LimitedFields: a branch manager's cover search answers a person's name, code and department
	// name alone (HR-REF §1.2.11's exception).
	LimitedFields bool
	// SelfDecided: an owner acting on their own protected card fields -- the trail carries
	// self_decided (ADR 0037).
	SelfDecided bool
	// SelfReviewed: an owner deciding their own manual entry because no other eligible approver
	// exists -- the trail carries self_reviewed_own_entry (the user's decision of 2026-12-09, #24).
	SelfReviewed bool
}

// kind is the actor's class once its role and scope are read: the three columns of the table.
type kind int

const (
	kindNone   kind = iota // unknown or inconsistent: refused everything
	kindOwner              // owner (always unscoped)
	kindHead               // manager + 'all': head office
	kindBranch             // manager + 'locations': a branch manager
)

func classify(a Actor) kind {
	switch a.Role {
	case RoleOwner:
		// The database holds an owner to 'all' (00122's trigger and CHECK); anything else is a row
		// this code does not trust.
		if a.Scope.Mode == ModeAll {
			return kindOwner
		}
	case RoleManager:
		switch a.Scope.Mode {
		case ModeAll:
			return kindHead
		case ModeLocations:
			return kindBranch
		}
	}
	return kindNone
}

// inScope reports whether every location of the target is in the branch manager's scope and the
// target is not a peer venue's: the "own branch" of the table. An empty target is outside.
func inScope(a Actor, t Target) bool {
	if t.PeerVenue || len(t.Locations) == 0 {
		return false
	}
	for _, l := range t.Locations {
		if !a.Scope.Contains(l) {
			return false
		}
	}
	return true
}

var allow = Decision{Allow: true}

// Decide answers whether actor may take act on target.
func Decide(actor Actor, act Act, target Target) Decision {
	k := classify(actor)
	if k == kindNone {
		return Decision{}
	}
	head := k == kindOwner || k == kindHead
	switch act {
	// Rows where head office may and a branch manager may within its branch.
	case ActEmployeeRead, ActPayTypeRead, ActShiftRead, ActShiftPlan, ActLeaveRead, ActLeaveMark,
		ActTapFlagDecide, ActClaimReject, ActWorkHours:
		if head || inScope(actor, target) {
			return allow
		}
		return Decision{}

	// Rows a branch manager may never take.
	case ActEmployeeEdit, ActPayTypeWrite, ActDictionaries, ActLeaveDecide, ActLeaveSettings,
		ActClaimApprove, ActWeekLock, ActBusinessDayWrite, ActVenueEvidence, ActPlaques, ActLiveQRScreens,
		ActVenuesDepartments:
		if head {
			return allow
		}
		return Decision{}

	case ActEmployeeAdd:
		if head {
			return allow
		}
		if inScope(actor, target) {
			return Decision{Allow: true, ProbationOnly: true}
		}
		return Decision{}

	case ActCoverSearch:
		// The planning location is in scope; the people found may be of any branch, with three fields.
		if head {
			return allow
		}
		if inScope(actor, target) {
			return Decision{Allow: true, LimitedFields: true}
		}
		return Decision{}

	case ActManagerScope:
		// The owner alone (the user's decision of 2026-12-09: widening a membership stays an owner's),
		// never on itself or on another owner.
		if k == kindOwner && !target.SelfMember && !target.OwnerMember {
			return allow
		}
		return Decision{}

	case ActManualPunchAdd:
		switch {
		case k == kindOwner:
			return Decision{Allow: true, ManualVerdict: ManualOK}
		case k == kindHead:
			// A linked head-office manager never enters their OWN record at a peer venue (#6 -> (a)).
			if target.PeerVenue && target.OwnRecord {
				return Decision{}
			}
			return Decision{Allow: true, ManualVerdict: ManualOK}
		case inScope(actor, target):
			// A branch manager's manual punch waits for head office (Ç2); a peer venue is never in scope.
			return Decision{Allow: true, ManualVerdict: ManualFlag}
		}
		return Decision{}

	case ActManualFlagDecide:
		switch k {
		case kindOwner:
			if !target.OwnEntry {
				return allow
			}
			if !target.OtherApprover {
				return Decision{Allow: true, SelfReviewed: true}
			}
		case kindHead:
			if !target.OwnEntry {
				return allow
			}
		}
		return Decision{}

	case ActPunchVoid:
		// A holding row (a peer venue's) cannot be voided in M17 (the user's decision of 2026-12-09,
		// M17-29).
		if target.PeerVenue {
			return Decision{}
		}
		if head || inScope(actor, target) {
			return allow
		}
		return Decision{}

	case ActOwnCardFields:
		if k == kindOwner {
			return Decision{Allow: true, SelfDecided: true}
		}
		return Decision{}

	case ActManagerLink:
		// The owner alone, on any membership and any row (ADR 0037 §4: the link is the owner's statement; a
		// scoped manager -- and head office -- never links, M17-51). The owner's own row too: an owner linked to
		// their own row decides it with self_decided (ADR 0037 §4's table), so linking narrows nothing for them
		// and widens nothing either. The database's belt is 00135.
		if k == kindOwner {
			return allow
		}
		return Decision{}

	case ActEmployeeAnonymise:
		// The owner alone (Q13 S6): the step is irreversible and it is the controller's decision -- an Art. 17 answer,
		// not an HR edit. Head office edits and archives the card (ActEmployeeEdit) but does not erase a person; and
		// clearing a linked row's ADR 0037 link needs an owner in the database too (00135), so an 'all' manager's press
		// would be refused there for a linked row and pass for an unlinked one -- one rule for every row is the owner's.
		// The target is not read: a branch manager never reaches the route (class 1), and the domain re-reads the actor.
		if k == kindOwner {
			return allow
		}
		return Decision{}
	}
	return Decision{}
}
