package handler

// routewalk_test.go -- M17-26's route inventory check (docs/plan/m17-ik.md M17-26, "Rota envanteri: Faz C'nin her rotası
// sınıflı"). Two walks already cover every route without a list of their own: cmd/tappa's
// TestRouteInventory_EveryPanelRouteIsInExactlyOneClass (every route the application serves is in one class of
// routeScopes, and every class entry is served) and TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException (every
// write the option-less panel serves is stopped by a suspension or named). What neither sees is a write mounted only
// when an option is wired: the inventory lists it, cmd/tappa serves it, and the suspension walk -- which wires no
// option -- never drives it. This test closes that seam for every write, today's and the next card's: an inventoried
// write the option-less panel does not serve is a named deployment option or red.

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// optionOnlyWrites are the inventoried writes mounted only under a deployment option, each with why. Their
// suspension is proved by their own tests.
var optionOnlyWrites = map[string]string{
	routeKey(http.MethodPost, liveQRCreateHref): "the live QR screens (M16-20): mounted only while the live QR is configured",
	routeKey(http.MethodPost, liveQRRevokeHref): "the live QR screens (M16-20): mounted only while the live QR is configured",
}

// phaseCWrites are Faz C's writes as the cards wrote them -- the ANTI-VACUITY of the walk below: each is served by the
// option-less panel, so the suspension walk drives it. A later card's write needs no entry here: the inventory
// check above covers it.
var phaseCWrites = []string{shiftDaysHref, shiftsCopyHref, leaveMarkHref, leaveConfirmHref, leaveCancelHref, leaveDecideHref}

func TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk(t *testing.T) {
	// Both flag states, as the suspension walk (TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException) runs them:
	// the account and Managers writes mount only with the identity flag on. The flag is the panel's mode, which that walk
	// covers both ways -- not a deployment option it leaves unwired.
	walked := map[string]bool{}
	for _, identity := range []bool{false, true} {
		panel := tripwirePanelUnder(t, identity, suspendedIdentity(uuid.New(), uuid.New(), uuid.New(), nil),
			&fakeTrail{}, discardLogger())
		for _, mr := range walkedRoutes(t, panel) {
			walked[mr] = true
		}
	}
	inventory := PanelRouteInventory()
	writes := 0
	for mr := range inventory {
		if isRead(mr) {
			continue
		}
		writes++
		_, optional := optionOnlyWrites[mr]
		switch {
		case walked[mr] && optional:
			t.Errorf("%s is named as mounted only under an option, and the option-less panel serves it (stale)", mr)
		case !walked[mr] && !optional:
			t.Errorf("%s is an inventoried write the option-less panel does not serve: the suspension walk never drives "+
				"it -- mount it in mountWriting unconditionally, or name its option here", mr)
		}
	}
	for mr := range optionOnlyWrites {
		if _, ok := inventory[mr]; !ok {
			t.Errorf("optionOnlyWrites names %s, which is not in the inventory (stale)", mr)
		}
	}
	for _, href := range phaseCWrites {
		if mr := routeKey(http.MethodPost, href); !walked[mr] {
			t.Errorf("ANTI-VACUITY: Faz C's write %s is not served by the option-less panel", mr)
		}
	}
	if writes < 30 {
		t.Fatalf("PREMISE: the inventory names %d writes", writes)
	}
}
