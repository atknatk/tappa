package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/atknatk/tappa/internal/domain/tenant"
)

// weeklock.go -- the week lock's three refusals in our own words (M17-31 choices 6, 9, 11; ADR 0053 §2.4), one place for
// every writer the lock stops. The unit's name is the page's (M17-34 draws the lock); a refusal names the week.
const (
	weekSentenceChanged = "This person's unit changed while saving. Try again."
	weekSentenceBusy    = "Someone is locking this week. Try again in a moment."
)

// weekLockedSentence is "Week of 2 Nov is locked." for the first locked unit-week the refusal names.
func weekLockedSentence(err error) string {
	var wl *tenant.WeekLockedError
	if errors.As(err, &wl) && wl.At.Week.Monday().Valid() {
		m := wl.At.Week.Monday()
		return "Week of " + time.Date(m.Year, m.Month, m.Day, 0, 0, 0, 0, time.UTC).Format("2 Jan") + " is locked."
	}
	return "This week is locked."
}

// weekLockAnswer is the week lock's (status, class, sentence) when err is one of its refusals.
func weekLockAnswer(err error) (int, string, string, bool) {
	switch {
	case errors.Is(err, tenant.ErrWeekLocked):
		return http.StatusConflict, "week_locked", weekLockedSentence(err), true
	case errors.Is(err, tenant.ErrUnitChanged):
		return http.StatusConflict, "unit_changed", weekSentenceChanged, true
	case errors.Is(err, tenant.ErrUnitBusy):
		return http.StatusServiceUnavailable, "unit_busy", weekSentenceBusy, true
	}
	return 0, "", "", false
}
