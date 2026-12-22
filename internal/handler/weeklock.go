package handler

import (
	"errors"
	"net/http"
	"time"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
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

// The locked week's next step, by who can take it (M17-30 choice 6's two sentences).
const (
	weekHintHeadOffice = "Unlock it in Work Hours first."
	weekHintBranch     = "Ask head office to unlock it."
)

// weekLockProblem is the week lock's refusal as a full page, for a writer whose press is a form post rather than a
// fragment (the business-day settings, M17-31 B2's gap): weekLockAnswer's status and sentence, and the next step for
// this session's role. ok is false when err is none of the lock's refusals.
func weekLockProblem(admin adminauth.Resolved, err error) (int, pages.ProblemView, string, bool) {
	status, class, sentence, ok := weekLockAnswer(err)
	if !ok {
		return 0, pages.ProblemView{}, "", false
	}
	// The message IS the lock's sentence (weekLockedSentence for a locked week: it names the week, "Week of 2 Nov is
	// locked."; the unit is the page's to name -- SDH-10, as above), so every writer the lock stops says the same words;
	// this page adds only the next step.
	v := pages.ProblemView{Title: "Not saved", Message: sentence, Hint: "Nothing was changed."}
	if class == "week_locked" {
		v.Hint = "Nothing was changed. " + weekHintBranch
		if permission.HeadOffice(reviewActor(admin)) {
			v.Hint = "Nothing was changed. " + weekHintHeadOffice
		}
	}
	return status, v, class, true
}
