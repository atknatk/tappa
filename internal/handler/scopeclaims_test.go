package handler

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/claim"
	"github.com/atknatk/tappa/internal/permission"
)

// TestClaimQueue_AnotherBranchsClaimIsReadNowhere (M17-04 audit D2): a branch manager of panelTestLocation, with it
// selected, is told nothing about a claim at another branch -- not by the decision banner (`?done=rejected&claim=`),
// not by the Edit's window ("Pick a time ..."), not by the confirmation step's press: each answers as a claim that
// does not exist. CONTROLS: the same three for a claim of the manager's own branch say what they say; head office
// is confirmed the other branch's decided claim. Every claim read is asked in the request's view.
func TestClaimQueue_AnotherBranchsClaimIsReadNowhere(t *testing.T) {
	who := func(scope permission.Scope) *fakeAdmins {
		return &fakeAdmins{verify: func() (adminauth.Resolved, error) {
			return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
				Role: "manager", FullName: "KF Admin", Scope: scope}, nil
		}}
	}
	selected := PanelPreferences(&fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: panelTestLocation}}})
	branchScope := permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}

	theirs := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
	theirs.venue = branchOther
	ours := outClaim(claimDay(1, 9, 5), claimDay(1, 17, 0), nil)
	for _, c := range []*fakeClaim{theirs, ours} {
		q := newFakeClaimQueue(time.UTC, theirs, ours)
		q.decided[c.in.ClaimID] = claim.Rejected
		branch := claimPanelWith(t, who(branchScope), q, newFakeLedger(), selected)
		page := htmlOf(t, branch.do(http.MethodGet, claimsHref+"?done=rejected&claim="+c.in.ClaimID.String(), nil))
		if says := strings.Contains(page, "Claim rejected"); says != (c == ours) {
			t.Errorf("the banner for the %s claim drawn: %v, want %v", map[bool]string{true: "own branch's", false: "other branch's"}[c == ours], says, c == ours)
		}
		for _, v := range q.views {
			if v.All() || !v.Shows(panelTestLocation) || v.Shows(branchOther) {
				t.Errorf("a claim was read in the view %+v, want the selected branch's", v)
			}
		}
		if c == theirs {
			head := claimPanel(t, who(permission.Scope{Mode: permission.ModeAll}), q)
			if !strings.Contains(htmlOf(t, head.do(http.MethodGet, claimsHref+"?done=rejected&claim="+c.in.ClaimID.String(), nil)), "Claim rejected") {
				t.Error("CONTROL: head office is not confirmed the other branch's decided claim")
			}
		}
	}

	theirs.in.Window = &claim.Window{From: claim.Bound{At: theirs.in.Anchor.At}, To: claim.Bound{At: claimDay(1, 3, 5), Inclusive: true}}
	ours.in.Window = &claim.Window{From: claim.Bound{At: ours.in.Anchor.At}, To: claim.Bound{At: claimDay(2, 3, 5), Inclusive: true}}
	// The Edit and the step, on a pending claim (M17-04 audit round 3): a branch manager's approval is refused before
	// anything is read, with ONE answer -- whichever claim, whichever time, inside the window or outside it. Before
	// this, the Edit's in/outside answer was an oracle on the window's bound (another branch's record, when the
	// neighbour is hidden). Head office's Edit outside the window still says the window (CONTROL).
	for _, c := range []*fakeClaim{theirs, ours} {
		for _, form := range []struct {
			what  string
			extra []string
		}{
			{"the Edit inside the window", []string{"at", "16:00"}},
			{"the Edit outside the window", []string{"at", "08:00"}},
			{"the step's press", []string{claimShownField, claimDay(0, 17, 0).Format(time.RFC3339Nano)}},
		} {
			q := newFakeClaimQueue(time.UTC, theirs, ours)
			branch := claimPanelWith(t, who(branchScope), q, newFakeLedger(), selected)
			rec := branch.do(http.MethodPost, claimsHref, decisionForm(c.in.ClaimID, "approved", form.extra...))
			want := claimsHref + "?problem=head-office&focus=" + c.in.ClaimID.String()
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
				t.Errorf("%s on the %s claim: %d %q, want 303 %q", form.what,
					map[bool]string{true: "other branch's", false: "own branch's"}[c == theirs], rec.Code, rec.Header().Get("Location"), want)
			}
			if len(q.views) != 0 {
				t.Errorf("%s: the claim was read %d time(s) before the approval was refused", form.what, len(q.views))
			}
		}
	}
	q := newFakeClaimQueue(time.UTC, ours)
	head := claimPanel(t, who(permission.Scope{Mode: permission.ModeAll}), q)
	if rec := head.do(http.MethodPost, claimsHref, decisionForm(ours.in.ClaimID, "approved", "at", "08:00")); !strings.Contains(rec.Body.String(), "Pick a time") {
		t.Errorf("CONTROL: head office's Edit outside the window answered %d without the window", rec.Code)
	}

	// The Reject (M17-04 audit round 4): what a branch decides. On its own branch's claim it reaches Decide and is
	// recorded; on another branch's claim the answer is a non-existent claim's, word for word.
	view := permission.ViewOf(panelTestLocation)
	reject := func(id uuid.UUID) (string, *fakeClaimQueue) {
		q := newFakeClaimQueue(time.UTC, theirs, ours)
		q.decideIn = &view
		branch := claimPanelWith(t, who(branchScope), q, newFakeLedger(), selected)
		rec := branch.do(http.MethodPost, claimsHref, decisionForm(id, "rejected"))
		if rec.Code != http.StatusSeeOther {
			t.Errorf("a branch's Reject: %d, want 303", rec.Code)
		}
		return rec.Header().Get("Location"), q
	}
	loc, q := reject(ours.in.ClaimID)
	if want := claimsHref + "?done=rejected&claim=" + ours.in.ClaimID.String(); loc != want {
		t.Errorf("the branch's Reject on its own branch's claim went to %q, want %q", loc, want)
	}
	if w := q.writes(); len(w) != 1 || w[0].Outcome != claim.Rejected || w[0].ClaimID != ours.in.ClaimID {
		t.Errorf("the branch's Reject wrote %+v, want one rejection of its own branch's claim", w)
	}
	theirsAt, q := reject(theirs.in.ClaimID)
	noneAt, _ := reject(uuid.New())
	if theirsAt != noneAt || len(q.writes()) != 0 {
		t.Errorf("the branch's Reject on another branch's claim went to %q and wrote %d, want %q (no such claim) and nothing",
			theirsAt, len(q.writes()), noneAt)
	}
}
