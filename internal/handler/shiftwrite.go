package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/components"
)

// THE SHIFT PLAN'S ONE WRITE (M17-14; docs/plan/m17-ik.md M17-14, ADR 0052 "M17-14 uygulama notu"): a replace of a
// person's days at one unit (internal/domain/shifts). The single-row acts -- create, edit the times, delete -- are a
// one-date replace and have no route of their own.
//
// WHERE IT IS MOUNTED: mountWriting's MAIN group (ProtectWriting: the Origin check before the resolver, and the
// suspension's refusal -- ADR 0025 §3's exception list is not widened). Its class in the scope inventory is
// scopeScoped: the domain reads the actor's scope inside the write's own transaction, and a unit outside it answers
// exactly as a unit that does not exist.
//
// THE ANSWER IS AN HTMX FRAGMENT (components.ShiftWriteResult): "Saved." or the one sentence the refusal names, with
// the status the card gives it. The modal that sends it and its red slot are M17-17's.

// shiftDaysHref is the replace-of-days POST.
const shiftDaysHref = "/admin/shifts/days"

// maxShiftWriteBody bounds the press: seven dates, eight slices and three ids are far below it.
const maxShiftWriteBody = 16 << 10

// panelShifts is the slice of internal/domain/shifts the panel writes through.
type panelShifts interface {
	ReplaceDays(ctx context.Context, actor shifts.Actor, cmd shifts.ReplaceDays) (shifts.Written, error)
}

// ShiftPlan gives the panel the plan's write path (M17-14). Without it the route answers 503 and writes nothing.
func ShiftPlan(s panelShifts) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(s) {
			a.shifts = s
		}
	}
}

// The sentences (the card writes them; HR-REF §2.5 and PAGES §A.7.1 name their beginnings).
const (
	shiftSentenceUnreadable  = "The shift could not be read. Check the days and the times, then save again."
	shiftSentenceSameEnds    = "Each shift must have different start and end times."
	shiftSentenceUnknownUnit = "This unit is not available."
	shiftSentenceMismatch    = "This department is not part of that location."
	shiftSentenceNoPerson    = "This person cannot be planned."
	shiftSentenceSelfOverlap = "Shift rows overlap each other. Change the times so that no two of them meet."
	shiftSentenceUnavailable = "The shift plan is not available right now. Nothing was saved."
	shiftSentenceFailed      = "The shift could not be saved. Nothing was changed; try again."
)

// shiftAnswer is a write's outcome as (status, sentence): the card's statuses -- the boundary 400, the lock 403, a
// clash 409, the unknown unit (an out-of-scope one too) and the unknown person 404, a scope that cannot be read 503.
func shiftAnswer(err error) (int, string) {
	var clash *shifts.ClashError
	var locked *shifts.WeekLockedError
	var outside *shifts.EmploymentError
	switch {
	case errors.As(err, &locked):
		return http.StatusForbidden, fmt.Sprintf("The schedule for the week of %s is locked. A week's plan cannot change once its Monday has begun.", locked.Week)
	case errors.As(err, &clash):
		// Q85 (a), 2026-12-20: the person being edited, the week being written -- the date, the unit's name and the time.
		unit := clash.Venue
		if clash.Department != "" {
			unit += " · " + clash.Department
		}
		return http.StatusConflict, fmt.Sprintf("This employee already has a shift at %s from %s to %s on %s.",
			unit, clash.Shift.Start, clash.Shift.End, clash.Date)
	case errors.As(err, &outside):
		return http.StatusConflict, fmt.Sprintf("%s is outside this person's employment.", outside.Date)
	case errors.Is(err, shifts.ErrSameStartEnd):
		return http.StatusBadRequest, shiftSentenceSameEnds
	case errors.Is(err, shifts.ErrInvalid):
		return http.StatusBadRequest, shiftSentenceUnreadable
	case errors.Is(err, shifts.ErrUnitMismatch):
		return http.StatusBadRequest, shiftSentenceMismatch
	case errors.Is(err, shifts.ErrUnknownUnit):
		return http.StatusNotFound, shiftSentenceUnknownUnit
	case errors.Is(err, shifts.ErrUnknownPerson):
		return http.StatusNotFound, shiftSentenceNoPerson
	case errors.Is(err, shifts.ErrSelfOverlap):
		return http.StatusConflict, shiftSentenceSelfOverlap
	case errors.Is(err, adminauth.ErrScopeUnavailable):
		return http.StatusServiceUnavailable, shiftSentenceUnavailable
	}
	return http.StatusInternalServerError, shiftSentenceFailed
}

// shiftDaysSave is the replace-of-days press: parse (step 0, the domain's boundary), write, answer.
func (a *AdminAuth) shiftDaysSave(w http.ResponseWriter, r *http.Request) {
	refuse := func(status int, sentence string) {
		a.render(w, r, status, components.ShiftWriteResult(components.ShiftWriteView{Problem: sentence}))
	}
	if a.shifts == nil {
		refuse(http.StatusServiceUnavailable, shiftSentenceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftWriteBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel shift write refused: the form could not be read")
		refuse(http.StatusBadRequest, shiftSentenceUnreadable)
		return
	}
	cmd, err := shifts.ParseReplaceDays(shifts.RawReplaceDays{
		Employee: r.PostForm.Get("employee"), Location: r.PostForm.Get("location"), Department: r.PostForm.Get("department"),
		Dates: r.PostForm["date"], Starts: r.PostForm["start"], Ends: r.PostForm["end"],
	})
	if err != nil {
		status, sentence := shiftAnswer(err)
		a.log.Info("panel shift write refused at the boundary", "status", status)
		refuse(status, sentence)
		return
	}
	got, err := a.shifts.ReplaceDays(r.Context(), httpx.AdminOf(r).Admin.Actor(), cmd)
	if err != nil {
		status, sentence := shiftAnswer(err)
		if status >= http.StatusInternalServerError {
			a.log.Error("panel: could not write the shift plan", "err", err, "employee_id", cmd.EmployeeID, "status", status)
		} else {
			a.log.Info("panel shift write refused", "employee_id", cmd.EmployeeID, "status", status)
		}
		refuse(status, sentence)
		return
	}
	a.log.Info("panel: wrote a person's days", "employee_id", cmd.EmployeeID, "entry_id", got.Entry,
		"removed", len(got.Removed), "created", len(got.Created))
	a.render(w, r, http.StatusOK, components.ShiftWriteResult(components.ShiftWriteView{Saved: true}))
}
