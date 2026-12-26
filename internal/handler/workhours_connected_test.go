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

// The Work Hours page in a business connected to its RMS (M17-47 choices 5-7): the connected system's lock is named by
// the one label, head office has no press on it while connected and is told the next step, a connected business's open
// week has no Lock press, and a lock made in the panel keeps its Unlock press. Each with its CONTROL.

// TestWorkHours_TheConnectedSystemsLockIsNamedAndHasNoPress: a lock from the connected system draws the label in the
// band; while connected head office has no Unlock press and the band says whom to ask. CONTROL: the same lock once the
// connection is gone keeps the label and draws the press (the escape route), without the hint.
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
			if !strings.Contains(body, "This week is locked by "+tenant.ConnectedSystemLabel+" since Mon 22 Jun 2026, 07:30.") {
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
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), weekHintConnected) {
		t.Errorf("the unlock of the connected system's lock answered %d without the hint", rec.Code)
	}
	lock.err = worklock.ErrConnectedLocks
	rec = b.do(http.MethodPost, workHoursLockHref, form)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "locked by its connected payroll system") {
		t.Errorf("a connected business's lock press answered %d without its sentence", rec.Code)
	}
}
