package handler

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
)

// The Work Hours page in a business connected to its RMS (M17-47 choices 5-7): the connected system's lock is named in
// the band, head office has no press on it while connected and is told the next step, a connected business's open
// week has no Lock press, and a lock made in the panel keeps its Unlock press. Each with its CONTROL.

// TestWorkHours_TheConnectedSystemsLockIsNamedAndHasNoPress: a lock from the connected system is named in the band ("by
// the connected system"); while connected head office has no Unlock press and the band says whom to ask. CONTROL: the
// same lock once the connection is gone keeps the name and draws the press (the escape route), without the hint.
func TestWorkHours_TheConnectedSystemsLockIsNamedAndHasNoPress(t *testing.T) {
	at := time.Date(2026, 6, 22, 7, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		name      string
		connected bool
	}{{"connected", true}, {"CONTROL: the connection taken away", false}} {
		t.Run(c.name, func(t *testing.T) {
			g := whWeek()
			g.Lock = workhours.Lock{Locked: true, At: at, ActorName: tenant.ConnectedSystemLabel, Source: worklock.SourceAPI, Connected: c.connected}
			body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
			if !strings.Contains(body, "This week is locked by the connected system since Mon 22 Jun 2026, 07:30.") {
				t.Error("the band does not name the connected system")
			}
			pressed := strings.Contains(body, `aria-pressed="true"`) && strings.Contains(body, workHoursUnlockHref)
			if pressed == c.connected {
				t.Errorf("the Unlock press drawn = %v while connected = %v", pressed, c.connected)
			}
			if hint := strings.Contains(body, weekHintConnected); hint != c.connected {
				t.Errorf("the hint drawn = %v while connected = %v", hint, c.connected)
			}
		})
	}
}

// TestWorkHours_AConnectedBusinessHasNoLockPress: an open week of a connected business draws no Lock press for head
// office; a lock made in the panel still draws its Unlock press. CONTROL: the unconnected open week draws the Lock press.
func TestWorkHours_AConnectedBusinessHasNoLockPress(t *testing.T) {
	g := whWeek()
	g.Lock = workhours.Lock{Connected: true}
	open := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
	if strings.Contains(open, `aria-pressed="false">Lock</button>`) {
		t.Error("a connected business's open week draws the Lock press")
	}
	g.Lock = workhours.Lock{Locked: true, At: time.Date(2026, 6, 22, 7, 30, 0, 0, time.UTC), ActorName: "Anna Vella", Source: worklock.SourcePanel, Connected: true}
	panel := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
	if !strings.Contains(panel, `aria-pressed="true"`) || strings.Contains(panel, weekHintConnected) {
		t.Error("a panel lock in a connected business does not keep its Unlock press, or draws the connected hint")
	}
	g.Lock = workhours.Lock{}
	control := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
	if !strings.Contains(control, `aria-pressed="false">Lock</button>`) {
		t.Error("CONTROL: the unconnected open week does not draw the Lock press")
	}
}

// TestWorkHours_TheConnectedRefusalsAre409WithTheirWords: the two domain refusals a hand-posted form can reach answer
// 409 -- the unlock's page says whom to ask. CONTROL: the same press with no refusal redirects to the week.
func TestWorkHours_TheConnectedRefusalsAre409WithTheirWords(t *testing.T) {
	form := url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}}
	lock := &fakeWeekLock{}
	b := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, lock, true)
	if rec := b.do(http.MethodPost, workHoursUnlockHref, form); rec.Code != http.StatusSeeOther {
		t.Fatalf("CONTROL: the unlock press answered %d, want 303", rec.Code)
	}
	lock.err = worklock.ErrLockedByConnectedSystem
	rec := b.do(http.MethodPost, workHoursUnlockHref, form)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "This week was locked by the connected system. Nothing was changed.") ||
		!strings.Contains(rec.Body.String(), weekHintConnected) {
		t.Errorf("the unlock of the connected system's lock answered %d without its sentence and the hint", rec.Code)
	}
	lock.err = worklock.ErrConnectedLocks
	rec = b.do(http.MethodPost, workHoursLockHref, form)
	if body := rec.Body.String(); rec.Code != http.StatusConflict || !strings.Contains(body, "locked by its connected system") ||
		!strings.Contains(body, "Lock the week from the connected system.") || strings.Contains(body, "Nothing was locked.") {
		t.Errorf("a connected business's lock press answered %d without its sentence and its next step", rec.Code)
	}
}

// TestWorkHours_OnlyTheConnectedSystemsLockNamesIt (the coordinator's rule, 2026-12-26): the band names the connected
// system only when the newest lock event is that system's (source api); a panel lock in the same connected business
// keeps its member's name and draws neither the system nor its hint. Each arm is the other's CONTROL -- the words one
// must not draw are the words the other draws -- and a panel lock whose member's name does not read says no name.
func TestWorkHours_OnlyTheConnectedSystemsLockNamesIt(t *testing.T) {
	at := time.Date(2026, 6, 22, 7, 30, 0, 0, time.UTC)
	byTheSystem := "This week is locked by the connected system since Mon 22 Jun 2026, 07:30."
	byTheMember := "This week is locked by Anna Vella since Mon 22 Jun 2026, 07:30."
	for _, c := range []struct {
		name      string
		lock      workhours.Lock
		want      string
		wantHint  bool
		mustNotBe []string
	}{
		{"the connected system's lock", workhours.Lock{Locked: true, At: at, ActorName: tenant.ConnectedSystemLabel, Source: worklock.SourceAPI, Connected: true},
			byTheSystem, true, []string{byTheMember}},
		{"a panel lock in the connected business", workhours.Lock{Locked: true, At: at, ActorName: "Anna Vella", Source: worklock.SourcePanel, Connected: true},
			byTheMember, false, []string{byTheSystem, "by the connected system", "by " + tenant.ConnectedSystemLabel}},
		{"a panel lock whose member's name does not read", workhours.Lock{Locked: true, At: at, Source: worklock.SourcePanel, Connected: true},
			"This week is locked since Mon 22 Jun 2026, 07:30.", false, []string{"by the connected system", "by " + tenant.ConnectedSystemLabel}},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := whWeek()
			g.Lock = c.lock
			body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
			if !strings.Contains(body, c.want) {
				t.Errorf("the band does not say %q", c.want)
			}
			for _, not := range c.mustNotBe {
				if strings.Contains(body, not) {
					t.Errorf("the band says %q", not)
				}
			}
			if hint := strings.Contains(body, weekHintConnected); hint != c.wantHint {
				t.Errorf("the connected hint drawn = %v, want %v", hint, c.wantHint)
			}
		})
	}
}

// TestWorkHours_TheBranchBandSaysWhoLocksTheWeek (M17-47 choice 6; the text page, USER-approved 2026-12-26): a branch
// manager's open week in a connected business says the connected system locks it; in an unconnected business it says
// head office does, as before. Each arm is the other's CONTROL -- the sentence one must not draw is the one the other
// draws -- and a third CONTROL: head office (who has the press) in the connected business is drawn no branch band.
func TestWorkHours_TheBranchBandSaysWhoLocksTheWeek(t *testing.T) {
	for _, c := range []struct {
		name      string
		connected bool
		want, not string
	}{
		{"the connected business", true, weekBandBranchConnected, weekBandBranch},
		{"CONTROL: the unconnected business", false, weekBandBranch, weekBandBranchConnected},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := whWeek()
			g.Lock = workhours.Lock{Connected: c.connected}
			body := whGET(t, whBrowser(t, "manager", branchScope(gridVenue), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
			if !strings.Contains(body, c.want) {
				t.Errorf("the branch band does not say %q", c.want)
			}
			if strings.Contains(body, c.not) {
				t.Errorf("the branch band says %q", c.not)
			}
		})
	}
	g := whWeek()
	g.Lock = workhours.Lock{Connected: true}
	head := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
	if strings.Contains(head, weekBandBranchConnected) || strings.Contains(head, weekBandBranch) {
		t.Error("CONTROL: head office in the connected business is drawn the branch band")
	}
}
