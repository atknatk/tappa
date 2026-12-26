package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leave"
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
//
// THE LABEL ARM (M17-23): the same press with a `label` field (one of the six codes) and no slice writes the dates'
// day label as planned leave (internal/domain/leave's half). Its refusals are leave's sentinels; their sentences may
// name a leave type (another unit's label, in the reader's view) or the annual counter, so THE LOG NEVER CARRIES THE
// SENTENCE, THE LABEL OR A REASON KEY -- only the status (M17-20's log rule, CLAUDE.md §7).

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
	// The label arm's (M17-23). The source's meaning in our own words; its text is not copied.
	shiftSentenceLabelOutOfView = "You can't mark this day for a person from another branch."
	// Neutral on purpose: the record may be a Work Hours record or a label already submitted (pending) or confirmed.
	shiftSentenceRealLeave = "This day already has leave that is approved or waiting for approval."
	shiftSentenceNoLabels  = "Day labels are not available right now. Nothing was saved."
	// M17-44b choice 5: the panel's slice arm, a copy and a template's application at a business connected to its
	// connected system (shifts.ErrPlanFromRMS). USER 2026-12-26: yes.
	shiftSentencePlanFromConnected = "This business takes its shift plan from its connected system."
)

// M17-44b (choice 15, choice 5) -- the connected business's two texts on the Shifts page.
const (
	// shiftLogConnectedSystem is the plan log's writer for an entry the connected system wrote through /v1.
	// USER 2026-12-26: yes. Shared label: M17-47's constant ("Connected system") replaces this one at the merge.
	shiftLogConnectedSystem = "Connected system"
	// shiftsConnectedNote is the Shifts page's note at a connected business. UNPUBLISHED: the USER has not seen it yet
	// (the coordinator's placeholder, 2026-12-26); no template draws it until the USER approves it
	// (TestShiftsConnectedNote_IsUnpublished).
	shiftsConnectedNote = "Your connected system plans the shifts for this business. Leave and days off are still set here."
)

// shiftLabelClash is the 409 for another unit's label on a date (Q85 (a); M17-23 choice 2): the date, the unit and --
// only when the record is in the reader's view -- the label. Never logged.
func shiftLabelClash(c *leave.LabelClashError) string {
	unit := c.Venue
	if c.Department != "" {
		unit += " · " + c.Department
	}
	if word, ok := shiftLabelWords[shifts.LabelKind(c.Code)]; ok && c.Code != "" {
		return fmt.Sprintf("%s already has %s at %s.", c.Date, word, unit)
	}
	return fmt.Sprintf("%s is already marked at %s.", c.Date, unit)
}

// shiftAnswer is a write's outcome as (status, sentence): the card's statuses -- the boundary 400, the lock 403, a
// clash 409, the unknown unit (an out-of-scope one too) and the unknown person 404, a scope that cannot be read 503.
func shiftAnswer(err error) (int, string) {
	var clash *shifts.ClashError
	var locked *shifts.WeekLockedError
	var outside *shifts.EmploymentError
	var labelClash *leave.LabelClashError
	var annual *leave.AnnualPlanError
	var gate *leave.GateError
	switch {
	// The label arm's (M17-23) first: none of them is a shifts sentinel.
	case errors.As(err, &labelClash):
		return http.StatusConflict, shiftLabelClash(labelClash)
	case errors.Is(err, leave.ErrRealLeaveOnDay), errors.Is(err, leave.ErrOverlap):
		// ErrOverlap is 00144's commit-time belt (TL001): a writer that skipped the lock. One sentence.
		return http.StatusConflict, shiftSentenceRealLeave
	case errors.Is(err, leave.ErrLabelOutOfView):
		return http.StatusForbidden, shiftSentenceLabelOutOfView
	case errors.As(err, &annual):
		// LL-12: the year's most days and how many it holds (the annual counter is typed for every reader -- the
		// card's named cost).
		return http.StatusBadRequest, fmt.Sprintf("Annual leave can be planned for at most %d days in %d, and %d are already planned or used.",
			annual.Allowance, annual.Year, annual.Used)
	case errors.As(err, &gate):
		sentence, ok := leaveGateSentences[gate.Reason]
		if !ok {
			sentence = leaveSentenceLimit
		}
		return http.StatusBadRequest, sentence
	case errors.Is(err, leave.ErrGateWithheld):
		return http.StatusBadRequest, leaveSentenceWithheld
	case errors.Is(err, shifts.ErrNoLabels):
		return http.StatusServiceUnavailable, shiftSentenceNoLabels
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
	case errors.Is(err, shifts.ErrPlanFromRMS):
		return http.StatusConflict, shiftSentencePlanFromConnected
	case errors.Is(err, shifts.ErrConnectionUnavailable):
		// The mark could not be read: never "not connected" (M17-43's EmploymentOpen rule).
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
		Dates: r.PostForm["date"], Starts: r.PostForm["start"], Ends: r.PostForm["end"], Label: r.PostForm.Get("label"),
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
		"removed", len(got.Removed), "created", len(got.Created), "labelled", len(got.Labelled), "unlabelled", len(got.Unlabelled))
	a.render(w, r, http.StatusOK, components.ShiftWriteResult(components.ShiftWriteView{Saved: true}))
}
