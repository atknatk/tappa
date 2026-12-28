package handler

// daycutoffdated.go -- the DATED business day's three presses (M17-28 choice 8; ADR 0052 K2): a person's history
// "from this day on", a person's one-day exception, and its withdrawal. They write through
// tenant.DayCutoffs.SetPersonFrom / SetException; this card draws no screen for them (the day modal's editor is
// M17-35), so each answers with the person's business-day block and a closed word (businessDayWords).
//
// THE ROUTES ARE IN mountWriting's MAIN GROUP (a suspension refuses them, ADR 0025) and HEAD OFFICE's class of the
// scope inventory (scope.go; ActBusinessDayWrite, M17-03): a branch manager's request never reaches here, and
// mayChangeBusinessDay is the second lock.
//
// §4.7: nothing secret passes through -- an id, a day and a time of day.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
)

var (
	businessDayHistoryHref           = businessDayHref + "/history"
	businessDayExceptionHref         = businessDayHref + "/exception"
	businessDayExceptionWithdrawHref = businessDayExceptionHref + "/withdraw"
)

// datedForm is one posted dated press, validated at the boundary (§7).
type datedForm struct {
	businessDayForm
	day workweek.Date
}

// readDatedForm bounds, parses and validates a dated press: the person (id), the day (dayField, YYYY-MM-DD) and,
// unless withdraw, the time (cutoff; "" = back to the cascade for a history, refused for an exception).
func (a *AdminAuth) readDatedForm(w http.ResponseWriter, r *http.Request, dayField string, needValue, withdraw bool) (datedForm, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBusinessDayBody)
	if err := r.ParseForm(); err != nil {
		reason := "malformed form"
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			reason = "body over the limit"
		}
		a.log.Warn("panel dated business day refused: the form could not be read",
			"limit_bytes", maxBusinessDayBody, "reason", reason)
		a.redirect(w, accountReturn("", "unreadable"))
		return datedForm{}, false
	}
	subject, err := uuid.Parse(strings.TrimSpace(r.PostFormValue("id")))
	if err != nil || subject == uuid.Nil {
		a.log.Warn("panel dated business day refused: the person id is not a uuid")
		a.redirect(w, businessDayUnreadable(tenant.CutoffPerson))
		return datedForm{}, false
	}
	f := datedForm{businessDayForm: businessDayForm{level: tenant.CutoffPerson, subject: subject, roster: rosterFilterFrom(r.PostForm)}}
	day, err := parseDay(r.PostFormValue(dayField))
	if err != nil || day == nil {
		a.redirect(w, businessDayReturn(f.businessDayForm, "bad-day"))
		return datedForm{}, false
	}
	f.day = workweek.DateIn(*day, time.UTC)
	if withdraw {
		return f, true
	}
	value, ok := parseCutoffValue(r.PostFormValue("cutoff"))
	if !ok || (needValue && value == nil) {
		a.redirect(w, businessDayReturn(f.businessDayForm, "bad-time"))
		return datedForm{}, false
	}
	f.value = value
	return f, true
}

// datedGate is the role gate and the service's presence; it answers and reports false when the press stops here.
func (a *AdminAuth) datedGate(w http.ResponseWriter, r *http.Request) bool {
	id := httpx.AdminOf(r)
	if !mayChangeBusinessDay(id, tenant.CutoffPerson) {
		a.refuseBusinessDay(r, id, "write")
		a.redirect(w, accountReturn("", "not-permitted"))
		return false
	}
	if a.businessDays == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemBusinessDayUnavailable)
		return false
	}
	return true
}

// businessDayHistory writes the person's value from the posted day on (from: today or a past day).
func (a *AdminAuth) businessDayHistory(w http.ResponseWriter, r *http.Request) {
	if !a.datedGate(w, r) {
		return
	}
	f, ok := a.readDatedForm(w, r, "from", false, false)
	if !ok {
		return
	}
	id := httpx.AdminOf(r)
	_, err := a.businessDays.SetPersonFrom(r.Context(), tenant.PersonCutoffCommand{
		TenantID: id.TenantID(), ActorID: id.Admin.AdminUserID, Actor: id.Admin.Actor(),
		EmployeeID: f.subject, From: f.day, Value: f.value,
	})
	a.datedAnswer(w, r, f, err)
}

// businessDayException writes the person's exception on the posted day.
func (a *AdminAuth) businessDayException(w http.ResponseWriter, r *http.Request) {
	if !a.datedGate(w, r) {
		return
	}
	f, ok := a.readDatedForm(w, r, "day", true, false)
	if !ok {
		return
	}
	id := httpx.AdminOf(r)
	_, err := a.businessDays.SetException(r.Context(), tenant.ExceptionCutoffCommand{
		TenantID: id.TenantID(), ActorID: id.Admin.AdminUserID, Actor: id.Admin.Actor(),
		EmployeeID: f.subject, Day: f.day, Value: f.value,
	})
	a.datedAnswer(w, r, f, err)
}

// businessDayExceptionWithdraw withdraws the person's exception on the posted day (a tombstone row).
func (a *AdminAuth) businessDayExceptionWithdraw(w http.ResponseWriter, r *http.Request) {
	if !a.datedGate(w, r) {
		return
	}
	f, ok := a.readDatedForm(w, r, "day", false, true)
	if !ok {
		return
	}
	id := httpx.AdminOf(r)
	_, err := a.businessDays.SetException(r.Context(), tenant.ExceptionCutoffCommand{
		TenantID: id.TenantID(), ActorID: id.Admin.AdminUserID, Actor: id.Admin.Actor(),
		EmployeeID: f.subject, Day: f.day,
	})
	a.datedAnswer(w, r, f, err)
}

// datedAnswer turns a dated write's outcome into the person's block and a word.
func (a *AdminAuth) datedAnswer(w http.ResponseWriter, r *http.Request, f datedForm, err error) {
	switch {
	case err == nil:
		a.log.Info("panel dated business day saved", "subject_id", f.subject, "actor_id", httpx.AdminOf(r).Admin.AdminUserID,
			"day", f.day.String())
		a.redirect(w, businessDayReturn(f.businessDayForm, "saved"))
	case errors.Is(err, tenant.ErrSameDayCutoff):
		a.redirect(w, businessDayReturn(f.businessDayForm, "same"))
	case errors.Is(err, tenant.ErrCutoffFromFuture):
		a.redirect(w, businessDayReturn(f.businessDayForm, "future"))
	default:
		a.businessDayRefusal(w, r, f.businessDayForm, err)
	}
}
