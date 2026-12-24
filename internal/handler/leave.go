package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/components"
)

// LEAVE'S FOUR WRITES (M17-22; docs/plan/m17-ik.md M17-22, ADR 0052 Ç4): mark real leave, confirm a roster label,
// cancel, and decide pending leave -- internal/domain/leave's one write path. Phase C has no screen that sends them
// (the day modal is M17-35's, the pending block M17-25's); the handler tests drive them.
//
// WHERE THEY ARE MOUNTED: mountWriting's MAIN group (ProtectWriting: the Origin check, and the suspension's refusal --
// ADR 0025 §3's exception list is not widened). Their classes in the scope inventory: mark, confirm and cancel are
// scopeScoped (the domain decides every day's view inside the write's own transaction, and a record out of view
// answers exactly as one that does not exist); the decision is scopeHeadOffice (ActLeaveDecide), so a branch manager
// meets the gate's one head-office page before this handler.
//
// THE PATHS: the record's id is a form field, as on every panel write (no panel route carries a path parameter); the
// card leaves the names to the builder.
//
// LOGS (M17-20's rule, CLAUDE.md §7): a refusal is logged by its status and closed class word, never its sentence --
// the overlap's sentence may name a leave type -- and never the type, the code or a rejection's reason.

const (
	leaveMarkHref    = "/admin/leave"
	leaveConfirmHref = "/admin/leave/confirm"
	leaveCancelHref  = "/admin/leave/cancel"
	leaveDecideHref  = "/admin/leave/decide"
)

// maxLeaveWriteBody bounds a press: 100 ids and a 1000-character reason are far below it.
const maxLeaveWriteBody = 32 << 10

// panelLeave is the slice of internal/domain/leave the panel writes through.
type panelLeave interface {
	Mark(ctx context.Context, actor leave.Actor, cmd leave.MarkCmd) (leave.Marked, error)
	Confirm(ctx context.Context, actor leave.Actor, recordID uuid.UUID) (leaverules.Status, error)
	Cancel(ctx context.Context, actor leave.Actor, recordID uuid.UUID) error
	Decide(ctx context.Context, actor leave.Actor, cmd leave.DecideCmd) (leave.Decided, error)
}

// LeaveWrites gives the panel leave's write path (M17-22). Without it the four routes answer 503 and write nothing.
func LeaveWrites(s panelLeave) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(s) {
			a.leave = s
		}
	}
}

// The sentences. The source's meaning in our own words; the source text is not copied.
const (
	leaveSentenceUnreadable = "The leave could not be read. Check the day and the type, then try again."
	leaveSentenceTypeOff    = "This leave type is turned off."
	leaveSentenceNoPerson   = "This person is not available."
	leaveSentenceArchived   = "This person is archived."
	leaveSentenceOutOfView  = "You can't record leave for this person on these dates."
	leaveSentenceOwnRow     = "You can't record your own leave."
	leaveSentencePunches    = "This day has punches, so it can't be marked as leave."
	leaveSentenceOverlap    = "This day already has leave recorded: it has to be removed first."
	leaveSentenceNoRecord   = "This leave is not available."
	leaveSentenceNotPlanned = "This day label was already confirmed or removed."
	leaveSentenceNotLive    = "This leave was already removed or rejected."
	leaveSentenceNotPending = "This leave is no longer waiting for a decision."
	leaveSentenceHeadOffice = "Pending leave is decided by an owner or head office."
	leaveSentenceNeedsHead  = "This leave needs head office's approval."
	leaveSentenceWrittenBy  = "You put this leave up for approval, so someone else decides it."
	leaveSentenceLimit      = "The leave rules no longer allow this leave."
	// leaveSentenceWithheld is a sick, maternity or unpaid refusal as every non-head-office reader is told it (leave.RefusalFor,
	// M17-22 rounds 2 and 3): no type, count, date or remaining allowance, whatever the person's records are.
	leaveSentenceWithheld    = "This leave can't be recorded here. Ask head office."
	leaveSentenceEmployment  = "This leave falls outside the person's employment."
	leaveSentenceUnavailable = "Leave is not available right now. Nothing was saved."
	leaveSentenceFailed      = "The leave could not be saved. Nothing was changed; try again."
)

// leaveGateSentences word the gate's reasons (leaverules.Reason keys).
var leaveGateSentences = map[leaverules.Reason]string{
	leaverules.ReasonWeekLocked:          "This week is locked, so its leave can't change.",
	leaverules.ReasonPunched:             leaveSentencePunches,
	leaverules.ReasonTypeOff:             leaveSentenceTypeOff,
	leaverules.ReasonNoEmploymentType:    "Set this person's employment type before recording leave.",
	leaverules.ReasonOnlyDayOff:          "Only Day Off can be recorded for someone who isn't full time.",
	leaverules.ReasonNoDayOffForFullTime: "Day Off isn't used for full-time staff.",
	leaverules.ReasonWeeklyOffCap:        "This week already has as many weekly offs as allowed.",
	leaverules.ReasonAnnualUsedUp:        "There isn't enough annual leave left for these days.",
	leaverules.ReasonUnpaidLocked:        "Unpaid leave opens once annual leave is used up or a sick or maternity limit is reached.",
	leaverules.ReasonSickLimit:           "These days go past the sick leave limit.",
	leaverules.ReasonMaternityLimit:      "These days go past the maternity leave limit.",
}

// leaveFailureSentences word a decision's failure classes.
var leaveFailureSentences = map[leave.Failure]string{
	leave.FailNotPending:   leaveSentenceNotPending,
	leave.FailOwnRow:       "You can't decide your own leave.",
	leave.FailWrittenByYou: leaveSentenceWrittenBy,
	leave.FailLimit:        leaveSentenceLimit,
	leave.FailEmployment:   leaveSentenceEmployment,
	leave.FailWeekLocked:   "This leave's week is locked.",
}

// leaveAnswer is a write's outcome as (status, class, sentence). class is the closed word the log carries.
func leaveAnswer(err error, unit string) (int, string, string) {
	if status, class, sentence, ok := weekLockAnswer(err, unit); ok {
		return status, class, sentence
	}
	var outside *leave.EmploymentError
	var overlap *leave.OverlapError
	var gate *leave.GateError
	switch {
	case errors.As(err, &outside):
		return http.StatusConflict, "outside_employment", fmt.Sprintf("%s is outside this person's employment.", outside.Date)
	case errors.As(err, &overlap):
		// The overlapping record is in the reader's view: its type may be named (M17-22 step 8, second round D2).
		if word, ok := shiftLabelWords[shifts.LabelKind(overlap.Code)]; ok {
			return http.StatusConflict, "overlap", fmt.Sprintf("This day already has %s: confirm or remove it first.", word)
		}
		return http.StatusConflict, "overlap", leaveSentenceOverlap
	case errors.As(err, &gate):
		sentence, ok := leaveGateSentences[gate.Reason]
		if !ok {
			sentence = leaveSentenceLimit
		}
		// The class is the bare word: a reason key ("sick_limit") names the type, which no log carries.
		return http.StatusBadRequest, "gate", sentence
	case errors.Is(err, leave.ErrGateWithheld):
		return http.StatusBadRequest, "gate", leaveSentenceWithheld
	case errors.Is(err, leave.ErrInvalid):
		return http.StatusBadRequest, "invalid", leaveSentenceUnreadable
	case errors.Is(err, leave.ErrTypeOff):
		return http.StatusBadRequest, "type_off", leaveSentenceTypeOff
	case errors.Is(err, leave.ErrUnknownPerson):
		return http.StatusNotFound, "unknown_person", leaveSentenceNoPerson
	case errors.Is(err, leave.ErrArchived):
		return http.StatusConflict, "archived", leaveSentenceArchived
	case errors.Is(err, leave.ErrDaysOutOfView):
		return http.StatusForbidden, "out_of_view", leaveSentenceOutOfView
	case errors.Is(err, leave.ErrOwnRow):
		return http.StatusForbidden, "own_row", leaveSentenceOwnRow
	case errors.Is(err, leave.ErrPunchesOnDay):
		return http.StatusConflict, "punches", leaveSentencePunches
	case errors.Is(err, leave.ErrOverlap):
		return http.StatusConflict, "overlap", leaveSentenceOverlap
	case errors.Is(err, leave.ErrUnknownRecord):
		return http.StatusNotFound, "unknown_record", leaveSentenceNoRecord
	case errors.Is(err, leave.ErrNotPlanned):
		return http.StatusConflict, "not_planned", leaveSentenceNotPlanned
	case errors.Is(err, leave.ErrNotLive):
		return http.StatusConflict, "not_live", leaveSentenceNotLive
	case errors.Is(err, leave.ErrNotPending):
		return http.StatusConflict, "not_pending", leaveSentenceNotPending
	case errors.Is(err, leave.ErrHeadOfficeOnly), errors.Is(err, leave.ErrInactiveDecider):
		return http.StatusForbidden, "head_office_only", leaveSentenceHeadOffice
	case errors.Is(err, leave.ErrNeedsHeadOffice):
		return http.StatusForbidden, "needs_head_office", leaveSentenceNeedsHead
	case errors.Is(err, leave.ErrWrittenByYou):
		return http.StatusForbidden, "written_by_you", leaveSentenceWrittenBy
	case errors.Is(err, adminauth.ErrScopeUnavailable):
		return http.StatusServiceUnavailable, "scope_unavailable", leaveSentenceUnavailable
	}
	return http.StatusInternalServerError, "failed", leaveSentenceFailed
}

// leaveForm opens a press: the service present, the body bounded and parsed. false: the answer is written.
func (a *AdminAuth) leaveForm(w http.ResponseWriter, r *http.Request) bool {
	if a.leave == nil {
		a.leaveRefuse(w, r, http.StatusServiceUnavailable, leaveSentenceUnavailable)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLeaveWriteBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel leave write refused: the form could not be read")
		a.leaveRefuse(w, r, http.StatusBadRequest, leaveSentenceUnreadable)
		return false
	}
	return true
}

func (a *AdminAuth) leaveRefuse(w http.ResponseWriter, r *http.Request, status int, sentence string) {
	a.render(w, r, status, components.LeaveWriteResult(components.LeaveWriteView{Problem: sentence}))
}

// leaveFailed answers a refusal and logs its status and class -- never the sentence.
func (a *AdminAuth) leaveFailed(w http.ResponseWriter, r *http.Request, act string, err error) {
	status, class, sentence := leaveAnswer(err, a.lockedUnitName(r.Context(), httpx.AdminOf(r), err))
	if status >= http.StatusInternalServerError {
		a.log.Error("panel: could not write leave", "act", act, "class", class, "status", status, "err", err)
	} else {
		a.log.Info("panel leave write refused", "act", act, "class", class, "status", status)
	}
	a.leaveRefuse(w, r, status, sentence)
}

// leaveMark is the mark press: employee, code, from (and an optional through).
func (a *AdminAuth) leaveMark(w http.ResponseWriter, r *http.Request) {
	if !a.leaveForm(w, r) {
		return
	}
	cmd, err := leave.ParseMark(r.PostForm.Get("employee"), r.PostForm.Get("code"), r.PostForm.Get("from"), r.PostForm.Get("through"))
	if err == nil && (cmd.Through != cmd.From || len(r.PostForm["from"]) != 1 || len(r.PostForm["through"]) > 1) {
		// The panel sends one day (the card: "panel tek gün gönderir"); a range is the domain's, for later callers. A
		// range here is a 400 with no echo -- and it closes the counted limits' shrinking-range probe at the door.
		err = leave.ErrInvalid
	}
	if err != nil {
		a.leaveFailed(w, r, "mark", err)
		return
	}
	got, err := a.leave.Mark(r.Context(), httpx.AdminOf(r).Admin.Actor(), cmd)
	if err != nil {
		a.leaveFailed(w, r, "mark", err)
		return
	}
	a.log.Info("panel: marked leave", "record_id", got.RecordID, "employee_id", cmd.EmployeeID)
	done := "Saved."
	if got.Status == leaverules.Pending {
		// M17-25 chose one sentence for a record born pending; the quick component says the same constant.
		done = components.LeaveSentForApproval
	}
	a.render(w, r, http.StatusOK, components.LeaveWriteResult(components.LeaveWriteView{Done: done}))
}

// leaveConfirm is the confirm press: one record id.
func (a *AdminAuth) leaveConfirm(w http.ResponseWriter, r *http.Request) {
	if !a.leaveForm(w, r) {
		return
	}
	id, err := leave.ParseID(r.PostForm.Get("record"))
	if err != nil {
		a.leaveFailed(w, r, "confirm", err)
		return
	}
	status, err := a.leave.Confirm(r.Context(), httpx.AdminOf(r).Admin.Actor(), id)
	if err != nil {
		a.leaveFailed(w, r, "confirm", err)
		return
	}
	a.log.Info("panel: confirmed leave", "record_id", id)
	done := "Confirmed."
	if status == leaverules.Pending {
		done = components.LeaveSentForApproval
	}
	a.render(w, r, http.StatusOK, components.LeaveWriteResult(components.LeaveWriteView{Done: done}))
}

// leaveCancel is the cancel press: one record id.
func (a *AdminAuth) leaveCancel(w http.ResponseWriter, r *http.Request) {
	if !a.leaveForm(w, r) {
		return
	}
	id, err := leave.ParseID(r.PostForm.Get("record"))
	if err != nil {
		a.leaveFailed(w, r, "cancel", err)
		return
	}
	if err := a.leave.Cancel(r.Context(), httpx.AdminOf(r).Admin.Actor(), id); err != nil {
		a.leaveFailed(w, r, "cancel", err)
		return
	}
	a.log.Info("panel: cancelled leave", "record_id", id)
	a.render(w, r, http.StatusOK, components.LeaveWriteResult(components.LeaveWriteView{Done: "Removed."}))
}

// leaveDecide is the decision press: one or more record ids, "approve" or "reject", and a rejection's reason.
//
// THE PENDING BLOCK'S FORM (M17-25) sends view=pending: its answer is the review page itself, drawn by this request
// with the block's outcome -- the summary, each failed row's sentence beside the row -- so no outcome travels in an
// address (the review page's own rule: a banner printed from a query string is a claim). The block is one script-free
// form, so its reason box travels with an approval too: an approval from the block drops it.
func (a *AdminAuth) leaveDecide(w http.ResponseWriter, r *http.Request) {
	if !a.leaveForm(w, r) {
		return
	}
	block := r.PostForm.Get("view") == "pending" && a.leaveScreens != nil
	reason := r.PostForm.Get("reason")
	if block && strings.TrimSpace(r.PostForm.Get("decision")) == "approve" {
		reason = ""
	}
	cmd, err := leave.ParseDecide(r.PostForm["record"], r.PostForm.Get("decision"), reason)
	if err == nil {
		var got leave.Decided
		if got, err = a.leave.Decide(r.Context(), httpx.AdminOf(r).Admin.Actor(), cmd); err == nil {
			a.leaveDecided(w, r, cmd, got, block)
			return
		}
	}
	if !block {
		a.leaveFailed(w, r, "decide", err)
		return
	}
	status, class, sentence := leaveAnswer(err, a.lockedUnitName(r.Context(), httpx.AdminOf(r), err))
	if errors.Is(err, leave.ErrInvalid) {
		sentence = pendingInvalid(r.PostForm)
	}
	if status >= http.StatusInternalServerError {
		a.log.Error("panel: could not write leave", "act", "decide", "class", class, "status", status, "err", err)
	} else {
		a.log.Info("panel leave write refused", "act", "decide", "class", class, "status", status)
	}
	a.renderReview(w, r, status, &pendingResult{problem: sentence})
}

// leaveDecided answers a decision that ran: the fragment, or -- from the pending block -- the review page.
func (a *AdminAuth) leaveDecided(w http.ResponseWriter, r *http.Request, cmd leave.DecideCmd, got leave.Decided, block bool) {
	a.log.Info("panel: decided leave", "succeeded", len(got.Succeeded), "failed", len(got.Failed))
	if block {
		res := &pendingResult{done: fmt.Sprintf("Decided %d of %d.", len(got.Succeeded), len(cmd.IDs)), failed: map[uuid.UUID]string{}}
		for _, f := range got.Failed {
			sentence, ok := leaveFailureSentences[f.Reason]
			if !ok {
				sentence = leaveSentenceFailed
			}
			res.failed[f.ID] = sentence
			res.order = append(res.order, f.ID)
		}
		a.renderReview(w, r, http.StatusOK, res)
		return
	}
	view := components.LeaveWriteView{Done: fmt.Sprintf("Decided %d of %d.", len(got.Succeeded), len(cmd.IDs))}
	for _, f := range got.Failed {
		sentence, ok := leaveFailureSentences[f.Reason]
		if !ok {
			sentence = leaveSentenceFailed
		}
		view.Failed = append(view.Failed, components.LeaveWriteFailure{ID: f.ID.String(), Sentence: sentence})
	}
	a.render(w, r, http.StatusOK, components.LeaveWriteResult(view))
}
