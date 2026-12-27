package permission

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// permission_test.go -- the card's matrix (docs/plan/m17-ik.md M17-03), every cell a row. The expected
// table below is written out by hand from the card, not derived from Decide: flipping one cell of
// Decide turns exactly that row red.

var (
	locA = uuid.MustParse("0a000000-0000-4000-8000-00000000000a")
	locB = uuid.MustParse("0b000000-0000-4000-8000-00000000000b")
)

// The actors of the table's three columns, and the branch manager's scope states.
var (
	owner       = Actor{Role: RoleOwner, Scope: Scope{Mode: ModeAll}}
	head        = Actor{Role: RoleManager, Scope: Scope{Mode: ModeAll}}
	branch      = Actor{Role: RoleManager, Scope: Scope{Mode: ModeLocations, Locations: []uuid.UUID{locA}}}
	branchEmpty = Actor{Role: RoleManager, Scope: Scope{Mode: ModeLocations}}
)

// The targets each act is asked about.
var (
	atA    = Target{Locations: []uuid.UUID{locA}}
	atB    = Target{Locations: []uuid.UUID{locB}}
	atAB   = Target{Locations: []uuid.UUID{locA, locB}} // a punch at A of an employee whose unit is at B
	atPeer = Target{PeerVenue: true}
	atNone = Target{}
)

// cell is one expected answer: "-" refused, "Y" allowed, and the allowed answers that carry a flag.
type cell string

const (
	no        cell = "-"
	yes       cell = "Y"
	okVerdict cell = "ok"   // allowed, the manual punch written ok
	flag      cell = "flag" // allowed, the manual punch written flag
	probation cell = "probation"
	limited   cell = "limited"
	selfDec   cell = "self_decided"
	selfRev   cell = "self_reviewed"
)

func answer(d Decision) cell {
	switch {
	case !d.Allow:
		return no
	case d.ManualVerdict == ManualOK:
		return okVerdict
	case d.ManualVerdict == ManualFlag:
		return flag
	case d.ProbationOnly:
		return probation
	case d.LimitedFields:
		return limited
	case d.SelfDecided:
		return selfDec
	case d.SelfReviewed:
		return selfRev
	}
	return yes
}

// matrixRow is one act across the columns: the owner and head office (both asked about a target at A),
// then the branch manager scoped to A asked about A, about B, about A-and-B, about a peer venue's row
// and about a target naming no location, then a branch manager with an EMPTY scope asked about A.
type matrixRow struct {
	act                                                       Act
	owner, head, branchA, branchB, branchAB, peer, none, empt cell
}

// expected is the card's table. Columns: owner, head office, branch@A, branch@B, branch@A+B,
// branch@peer, branch@no-location, empty-scope branch@A.
var expected = []matrixRow{
	{ActEmployeeRead, yes, yes, yes, no, no, no, no, no},
	{ActEmployeeAdd, yes, yes, probation, no, no, no, no, no},
	{ActEmployeeEdit, yes, yes, no, no, no, no, no, no},
	{ActPayTypeRead, yes, yes, yes, no, no, no, no, no},
	{ActPayTypeWrite, yes, yes, no, no, no, no, no, no},
	{ActDictionaries, yes, yes, no, no, no, no, no, no},
	{ActManagerScope, yes, no, no, no, no, no, no, no},
	{ActShiftRead, yes, yes, yes, no, no, no, no, no},
	{ActShiftPlan, yes, yes, yes, no, no, no, no, no},
	{ActCoverSearch, yes, yes, limited, no, no, no, no, no},
	{ActLeaveRead, yes, yes, yes, no, no, no, no, no},
	{ActLeaveMark, yes, yes, yes, no, no, no, no, no},
	{ActLeaveDecide, yes, yes, no, no, no, no, no, no},
	{ActLeaveSettings, yes, yes, no, no, no, no, no, no},
	{ActManualPunchAdd, okVerdict, okVerdict, flag, no, no, no, no, no},
	{ActTapFlagDecide, yes, yes, yes, no, no, no, no, no},
	{ActManualFlagDecide, yes, yes, no, no, no, no, no, no},
	{ActClaimApprove, yes, yes, no, no, no, no, no, no},
	{ActClaimReject, yes, yes, yes, no, no, no, no, no},
	{ActPunchVoid, yes, yes, yes, no, no, no, no, no},
	{ActWeekLock, yes, yes, no, no, no, no, no, no},
	{ActBusinessDayWrite, yes, yes, no, no, no, no, no, no},
	{ActVenueEvidence, yes, yes, no, no, no, no, no, no},
	{ActPlaques, yes, yes, no, no, no, no, no, no},
	{ActLiveQRScreens, yes, yes, no, no, no, no, no, no},
	{ActVenuesDepartments, yes, yes, no, no, no, no, no, no},
	{ActOwnCardFields, selfDec, no, no, no, no, no, no, no},
	{ActWorkHours, yes, yes, yes, no, no, no, no, no},
	{ActManagerLink, yes, no, no, no, no, no, no, no},
	// Q13 S6: anonymising an archived person is the owner's alone -- head office archives, it does not erase.
	{ActEmployeeAnonymise, yes, no, no, no, no, no, no, no},
}

// TestMatrix_IsTheCardsTable: every act in every column. MUTATION (measured): moving
// ActWeekLock into the branch-scoped group of Decide, or giving head office ActManagerScope, turns its
// row red.
func TestMatrix_IsTheCardsTable(t *testing.T) {
	for _, r := range expected {
		t.Run(string(r.act), func(t *testing.T) {
			for _, c := range []struct {
				column string
				actor  Actor
				target Target
				want   cell
			}{
				{"owner", owner, atA, r.owner},
				{"head office", head, atA, r.head},
				{"branch at A", branch, atA, r.branchA},
				{"branch at B", branch, atB, r.branchB},
				{"branch at A and B", branch, atAB, r.branchAB},
				{"branch at a peer venue", branch, atPeer, r.peer},
				{"branch at no location", branch, atNone, r.none},
				{"empty-scope branch at A", branchEmpty, atA, r.empt},
			} {
				if got := answer(Decide(c.actor, r.act, c.target)); got != c.want {
					t.Errorf("%s: %s, want %s", c.column, got, c.want)
				}
			}
		})
	}
}

// TestMatrix_EveryActIsInTheTable: the closed set and the table are the same set, with no repeat.
func TestMatrix_EveryActIsInTheTable(t *testing.T) {
	var inTable []Act
	for _, r := range expected {
		inTable = append(inTable, r.act)
	}
	if len(slices.Compact(slices.Sorted(slices.Values(inTable)))) != len(inTable) {
		t.Error("the expected table repeats an act")
	}
	acts := Acts()
	if len(slices.Compact(slices.Sorted(slices.Values(acts)))) != len(acts) {
		t.Error("Acts repeats an act")
	}
	for _, a := range acts {
		if !slices.Contains(inTable, a) {
			t.Errorf("%s is an act with no row in the expected table", a)
		}
	}
	for _, a := range inTable {
		if !slices.Contains(acts, a) {
			t.Errorf("%s has a row but is not in Acts", a)
		}
	}
}

// TestMatrix_TheCellsAboutOneselfAndPeerVenues: the table's cells that read more than the location --
// the scope page on oneself or on another owner, a peer venue's manual punch and void, four eyes on a
// manual flag with and without another approver.
func TestMatrix_TheCellsAboutOneselfAndPeerVenues(t *testing.T) {
	for _, c := range []struct {
		name   string
		actor  Actor
		act    Act
		target Target
		want   cell
	}{
		{"an owner on a manager's scope", owner, ActManagerScope, Target{}, yes},
		{"an owner on its own scope", owner, ActManagerScope, Target{SelfMember: true}, no},
		{"an owner on another owner's scope", owner, ActManagerScope, Target{OwnerMember: true}, no},
		{"head office on a manager's scope", head, ActManagerScope, Target{}, no},

		{"an owner's manual punch at a peer venue", owner, ActManualPunchAdd, atPeer, okVerdict},
		{"an owner's own manual punch at a peer venue", owner, ActManualPunchAdd, Target{PeerVenue: true, OwnRecord: true}, okVerdict},
		{"head office's manual punch at a peer venue", head, ActManualPunchAdd, atPeer, okVerdict},
		{"head office's OWN manual punch at a peer venue (#6 -> (a))", head, ActManualPunchAdd, Target{PeerVenue: true, OwnRecord: true}, no},
		{"head office's own manual punch at its own venue", head, ActManualPunchAdd, Target{Locations: []uuid.UUID{locA}, OwnRecord: true}, okVerdict},

		{"an owner on a flagged manual entry of another", owner, ActManualFlagDecide, Target{OtherApprover: true}, yes},
		{"an owner on its own entry, another approver exists", owner, ActManualFlagDecide, Target{OwnEntry: true, OtherApprover: true}, no},
		{"an owner on its own entry, no other approver (#24)", owner, ActManualFlagDecide, Target{OwnEntry: true}, selfRev},
		{"head office on its own entry", head, ActManualFlagDecide, Target{OwnEntry: true}, no},
		{"head office on its own entry, no other approver", head, ActManualFlagDecide, Target{OwnEntry: true, OtherApprover: false}, no},
		{"a branch manager on a flagged manual entry in scope", branch, ActManualFlagDecide, atA, no},

		{"an owner voiding a peer venue's row", owner, ActPunchVoid, atPeer, no},
		{"head office voiding a peer venue's row", head, ActPunchVoid, atPeer, no},
		{"head office deciding a peer venue's flagged tap", head, ActTapFlagDecide, atPeer, yes},
		{"head office rejecting a claim at a peer venue", head, ActClaimReject, atPeer, yes},
		{"head office approving a claim", head, ActClaimApprove, atA, yes},
		{"a branch manager approving a claim in scope (#7 -> (a))", branch, ActClaimApprove, atA, no},

		{"a branch manager's own card fields", branch, ActOwnCardFields, atA, no},
		{"head office's own card fields", head, ActOwnCardFields, atA, no},

		// M17-51: the link is the owner's alone -- on itself, on another owner, on a manager.
		{"an owner linking a manager", owner, ActManagerLink, Target{}, yes},
		{"an owner linking itself", owner, ActManagerLink, Target{SelfMember: true, OwnRecord: true}, yes},
		{"an owner linking another owner", owner, ActManagerLink, Target{OwnerMember: true}, yes},
		{"head office linking itself", head, ActManagerLink, Target{SelfMember: true, OwnRecord: true}, no},
		{"a branch manager linking in scope", branch, ActManagerLink, atA, no},
		// Q13 S6: the owner anonymises whatever the target says about them; nobody else ever does.
		{"an owner anonymising an archived person", owner, ActEmployeeAnonymise, Target{}, yes},
		{"an owner anonymising their own linked row", owner, ActEmployeeAnonymise, Target{OwnRecord: true}, yes},
		{"head office anonymising", head, ActEmployeeAnonymise, Target{}, no},
		{"head office anonymising its own linked row", head, ActEmployeeAnonymise, Target{OwnRecord: true}, no},
		{"a branch manager anonymising in scope", branch, ActEmployeeAnonymise, atA, no},
	} {
		if got := answer(Decide(c.actor, c.act, c.target)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// TestMatrix_AnUnknownOrInconsistentActorIsRefusedEverything: an unknown role, an unknown or missing
// mode, an owner that is not 'all' (the database's CHECK forbids it; the code does not trust it), and an
// act outside the closed set are refused -- none of them falls back to "everything".
func TestMatrix_AnUnknownOrInconsistentActorIsRefusedEverything(t *testing.T) {
	for _, c := range []struct {
		name  string
		actor Actor
	}{
		{"an unknown role", Actor{Role: "admin", Scope: Scope{Mode: ModeAll}}},
		{"no role", Actor{Scope: Scope{Mode: ModeAll}}},
		{"a manager with no mode", Actor{Role: RoleManager}},
		{"a manager with an unknown mode", Actor{Role: RoleManager, Scope: Scope{Mode: "everything"}}},
		{"an owner scoped to locations", Actor{Role: RoleOwner, Scope: Scope{Mode: ModeLocations, Locations: []uuid.UUID{locA}}}},
		{"an owner with no mode", Actor{Role: RoleOwner}},
	} {
		for _, act := range Acts() {
			if d := Decide(c.actor, act, atA); d.Allow {
				t.Errorf("%s: %s allowed", c.name, act)
			}
		}
	}
	for _, a := range []Actor{owner, head, branch} {
		if d := Decide(a, Act("employee.delete"), atA); d.Allow || d != (Decision{}) {
			t.Errorf("an act outside the closed set answered %+v for %s", d, a.Role)
		}
	}
}

// TestScope_Contains: membership in the location list; the zero id is never in a scope.
func TestScope_Contains(t *testing.T) {
	s := Scope{Mode: ModeLocations, Locations: []uuid.UUID{locA, uuid.Nil}}
	if !s.Contains(locA) || s.Contains(locB) || s.Contains(uuid.Nil) {
		t.Errorf("Contains: A=%v B=%v nil=%v, want true false false", s.Contains(locA), s.Contains(locB), s.Contains(uuid.Nil))
	}
}
