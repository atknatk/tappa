package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// weeklock.go -- the week lock's three refusals in our own words (M17-31 choices 6, 9, 11; ADR 0053 §2.4), one place for
// every writer the lock stops. A refusal names the week and the unit (M17-31 Kabul 7f), the unit as the session's own
// unit list spells it.
const (
	weekSentenceChanged = "This person's unit changed while saving. Try again."
	weekSentenceBusy    = "Someone is locking this week. Try again in a moment."
)

// weekLockedSentence is "Week of 2 Nov at {unit} is locked." for the first locked unit-week the refusal names (M17-31
// Kabul 7f). unit is lockedUnitName's: "" when the unit cannot be named in the reader's view, and then the sentence names
// the week alone.
func weekLockedSentence(err error, unit string) string {
	var wl *tenant.WeekLockedError
	if errors.As(err, &wl) && wl.At.Week.Monday().Valid() {
		m := wl.At.Week.Monday()
		s := "Week of " + time.Date(m.Year, m.Month, m.Day, 0, 0, 0, 0, time.UTC).Format("2 Jan")
		if unit != "" {
			s += " at " + unit
		}
		return s + " is locked."
	}
	return "This week is locked."
}

// lockedUnitName is the name of the unit a week-lock refusal names, as the session's own unit list spells it ("Venue" or
// "Venue · Department"). It is "" when err names no unit-week, no unit list is wired, the list does not read, or the
// unit is outside the session's view: a refusal never names a unit its reader could not open.
func (a *AdminAuth) lockedUnitName(ctx context.Context, id httpx.AdminIdentity, err error) string {
	var wl *tenant.WeekLockedError
	if !errors.As(err, &wl) || wl.At.Unit.LocationID == uuid.Nil || a.workHours.units == nil {
		return ""
	}
	view, verr := shiftsScope(id)
	if verr != nil {
		return ""
	}
	units, uerr := a.workHours.units.Units(ctx, id.TenantID(), view)
	if uerr != nil {
		a.log.WarnContext(ctx, "panel: could not name the locked unit", "err", uerr)
		return ""
	}
	for _, u := range units {
		if u.ID() == wl.At.Unit.Key() {
			return u.Name()
		}
	}
	return ""
}

// weekLockAnswer is the week lock's (status, class, sentence) when err is one of its refusals; unit names a locked week's
// unit (lockedUnitName).
func weekLockAnswer(err error, unit string) (int, string, string, bool) {
	switch {
	case errors.Is(err, tenant.ErrWeekLocked):
		return http.StatusConflict, "week_locked", weekLockedSentence(err, unit), true
	case errors.Is(err, tenant.ErrUnitChanged):
		return http.StatusConflict, "unit_changed", weekSentenceChanged, true
	case errors.Is(err, tenant.ErrUnitBusy):
		return http.StatusServiceUnavailable, "unit_busy", weekSentenceBusy, true
	}
	return 0, "", "", false
}

// The locked week's next step, by who can take it (M17-30 choice 6's two sentences; M17-47 choice 5's third).
const (
	weekHintHeadOffice = "Unlock it in Work Hours first."
	weekHintBranch     = "Ask head office to unlock it."
	// weekHintConnected is the step when the connected system made the lock and the business is connected: the panel
	// cannot unlock it (M17-47 choice 5). USER-approved 2026-12-26 (text page).
	weekHintConnected = "Ask the connected system to unlock it."
)

// The open week's band for a branch manager, who has no press: who locks the week. A connected business's weeks are its
// connected system's (M17-47 choice 6); the connected sentence is USER-approved 2026-12-26 (text page).
const (
	weekBandBranch          = "This week is not locked yet. Head office locks it when the hours are final."
	weekBandBranchConnected = "This week is not locked yet. The connected system locks it when the hours are final."
)

// weekLockProblem is the week lock's refusal as a full page, for a writer whose press is a form post rather than a
// fragment (the business-day settings, M17-31 B2's gap): weekLockAnswer's status and sentence, and the next step for
// this session's role. ok is false when err is none of the lock's refusals.
func weekLockProblem(admin adminauth.Resolved, err error, unit string) (int, pages.ProblemView, string, bool) {
	status, class, sentence, ok := weekLockAnswer(err, unit)
	if !ok {
		return 0, pages.ProblemView{}, "", false
	}
	// The message IS the lock's sentence (weekLockedSentence for a locked week: it names the week and the unit, "Week of
	// 2 Nov at Valletta is locked."), so every writer the lock stops says the same words; this page adds only the next
	// step.
	v := pages.ProblemView{Title: "Not saved", Message: sentence, Hint: "Nothing was changed."}
	if class == "week_locked" {
		v.Hint = "Nothing was changed. " + weekHintBranch
		if permission.HeadOffice(reviewActor(admin)) {
			v.Hint = "Nothing was changed. " + weekHintHeadOffice
		}
	}
	return status, v, class, true
}

// The week lock's ?problem= words on the two queues and the manual form's problem keys (M17-47q choice 1): one word per
// refusal of weekLockAnswer, so the page drawn after the redirect says the lock's own sentence and next step.
var weekLockWords = []string{"week-locked", "unit-changed", "unit-busy"}

// weekLockWord is err's word when it is one of the lock's refusals, "" otherwise.
func weekLockWord(err error) string {
	switch {
	case errors.Is(err, tenant.ErrWeekLocked):
		return "week-locked"
	case errors.Is(err, tenant.ErrUnitChanged):
		return "unit-changed"
	case errors.Is(err, tenant.ErrUnitBusy):
		return "unit-busy"
	}
	return ""
}

// weekLockNotice is a lock word's notice for this session: weekLockProblem's title, sentence and next step, the words
// every writer the lock stops already says (a word carries no week or unit, so a locked week reads "This week is
// locked."). ok is false for any other word.
func weekLockNotice(admin adminauth.Resolved, word string) (pages.ProblemView, bool) {
	var err error
	switch word {
	case "week-locked":
		err = tenant.ErrWeekLocked
	case "unit-changed":
		err = tenant.ErrUnitChanged
	case "unit-busy":
		err = tenant.ErrUnitBusy
	default:
		return pages.ProblemView{}, false
	}
	_, v, _, ok := weekLockProblem(admin, err, "")
	return v, ok
}
