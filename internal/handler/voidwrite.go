package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/components"
)

// THE VOID OF A RECORD (M17-29; docs/plan/m17-ik.md M17-29, ADR 0052 Ç3): internal/domain/void's one write, one POST
// route. Phase D has no screen that sends it (the day modal's bin is M17-35's); the handler tests drive it.
//
// WHERE IT IS MOUNTED: mountWriting's MAIN group (ProtectWriting: the Origin check and the suspension's refusal -- ADR
// 0025 §3's exception list is not widened). Its class in the scope inventory is scopeScoped: the domain decides each
// record's view inside the write's own transaction, and a record out of view answers exactly as one that does not exist.
//
// THE FORM: `id` (repeated) and `reason`. One id is a single void (a refusal is its sentence and status); more than one
// is a batch (the rows' classes; one unknown or out-of-view id drops the whole batch with the same 404).
//
// LOGS (CLAUDE.md §7): a refusal is logged by its status and closed class word, never its sentence; never the reason.

var voidsHref = transactionsHref + "/voids"

// maxVoidWriteBody bounds a press: 100 ids and a 500-character reason are far below it.
const maxVoidWriteBody = 32 << 10

// panelVoid is the slice of internal/domain/void the panel writes through.
type panelVoid interface {
	Void(ctx context.Context, actor void.Actor, id uuid.UUID, reason string) (void.Row, error)
	VoidMany(ctx context.Context, actor void.Actor, req void.Request) ([]void.Row, error)
	Voids(ctx context.Context, tenantID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]void.Line, error)
}

// voidLines puts each docket's void line on it (choice 10). dockets are index-aligned with recs (fillTransactionsView).
// Without the service no line is read and the page is today's; the switch is not asked -- a void that exists is shown
// (M17-29 security review), and a business that never voided has none.
func (a *AdminAuth) voidLines(ctx context.Context, tenantID uuid.UUID, recs []ledger.Record, zone *time.Location, dockets []components.DocketView) error {
	if a.voids == nil || len(recs) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(recs))
	for i, rec := range recs {
		ids[i] = rec.ID
	}
	lines, err := a.voids.Voids(ctx, tenantID, ids)
	if err != nil {
		return err
	}
	if zone == nil {
		zone = time.UTC
	}
	for i, rec := range recs {
		if l, ok := lines[rec.ID]; ok && i < len(dockets) {
			d := &dockets[i]
			d.Voided, d.VoidBy, d.VoidAt, d.VoidReason = true, l.By, l.At.In(zone).Format("2 Jan 2006 15:04"), l.Reason
		}
	}
	return nil
}

// PunchVoids gives the panel the void's write path (M17-29). Without it the route answers 503 and writes nothing.
func PunchVoids(s panelVoid) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(s) {
			a.voids = s
		}
	}
}

// The sentences, in our own words.
const (
	voidSentenceUnreadable  = "The void could not be read. Choose the record and give a reason of up to 500 characters."
	voidSentenceOff         = "Voiding records is not available for this business yet."
	voidSentenceUnknown     = "This record is not available."
	voidSentenceAlready     = "This record was already voided."
	voidSentenceNotVoidable = "This record can't be voided."
	voidSentenceOwn         = "You can't void your own record."
	voidSentenceDecision    = "This record is waiting for a decision that isn't yours to make, and voiding it would decide it."
	voidSentenceFourEyes    = "You entered this record yourself, so somebody else decides it. Voiding it would decide it."
	voidSentenceHeadOffice  = "Only the owner or a manager of the whole business decides a manually entered record. Voiding it would decide it."
	voidSentenceNotAWriter  = "Your sign-in can't void records in this business."
	voidSentenceChanged     = "Some records changed while you were voiding them. Nothing was voided."
	voidSentenceUnavailable = "Voiding is not available right now. Nothing was voided."
	voidSentenceFailed      = "The void could not be saved. Nothing was changed; try again."
)

// voidClassSentences word a batch's classes.
var voidClassSentences = map[void.Class]string{
	void.ClassAlreadyVoided: voidSentenceAlready,
	void.ClassNotVoidable:   voidSentenceNotVoidable,
	void.ClassOwnRecord:     voidSentenceOwn,
	void.ClassNeedsDecision: voidSentenceDecision,
	void.ClassWeekLocked:    "This record's week is locked.",
}

// voidAnswer is a refusal as (status, class, sentence). class is the closed word the log carries.
func voidAnswer(err error, unit string) (int, string, string) {
	if status, class, sentence, ok := weekLockAnswer(err, unit); ok {
		return status, class, sentence
	}
	switch {
	case errors.Is(err, void.ErrInvalid):
		return http.StatusBadRequest, "invalid", voidSentenceUnreadable
	case errors.Is(err, void.ErrNotAvailable):
		// FD-1: the switch is off -- the route answers 404 and no void can be born.
		return http.StatusNotFound, "not_available", voidSentenceOff
	case errors.Is(err, void.ErrUnknownRecord):
		return http.StatusNotFound, "unknown_record", voidSentenceUnknown
	case errors.Is(err, void.ErrAlreadyVoided):
		return http.StatusConflict, "already_voided", voidSentenceAlready
	case errors.Is(err, void.ErrNotVoidable):
		return http.StatusConflict, "not_voidable", voidSentenceNotVoidable
	case errors.Is(err, void.ErrOwnRecord):
		return http.StatusForbidden, "own_record", voidSentenceOwn
	case errors.Is(err, void.ErrNeedsDecision):
		// The decision's own refusal, worded as the decision words it (choice 12: the same sentence).
		switch {
		case errors.Is(err, review.ErrFourEyes):
			return http.StatusForbidden, "needs_decision", voidSentenceFourEyes
		case errors.Is(err, review.ErrManualNeedsHeadOffice):
			return http.StatusForbidden, "needs_decision", voidSentenceHeadOffice
		}
		return http.StatusForbidden, "needs_decision", voidSentenceDecision
	case errors.Is(err, void.ErrNotAWriter):
		return http.StatusForbidden, "not_a_writer", voidSentenceNotAWriter
	case errors.Is(err, void.ErrChanged):
		return http.StatusConflict, "changed", voidSentenceChanged
	case errors.Is(err, adminauth.ErrScopeUnavailable), errors.Is(err, void.ErrRefused):
		return http.StatusServiceUnavailable, "unavailable", voidSentenceUnavailable
	case db.LockWaitExpired(err):
		// A lock wait that ran out outside the INSERT (the decision keys, the trail) never reaches the belt, whose
		// ErrRefused answers one inside it. The transaction is aborted, so nothing was written: "not right now", the
		// belt's own answer, not "could not be saved" (M17-46 Kabul 6).
		return http.StatusServiceUnavailable, "unavailable", voidSentenceUnavailable
	}
	return http.StatusInternalServerError, "failed", voidSentenceFailed
}

func (a *AdminAuth) voidRefuse(w http.ResponseWriter, r *http.Request, status int, sentence string) {
	a.render(w, r, status, components.VoidWriteResult(components.VoidWriteView{Problem: sentence}))
}

// voidFailed answers a refusal and logs its status and class -- never the sentence, never the reason.
func (a *AdminAuth) voidFailed(w http.ResponseWriter, r *http.Request, err error) {
	status, class, sentence := voidAnswer(err, a.lockedUnitName(r.Context(), httpx.AdminOf(r), err))
	if status >= http.StatusInternalServerError {
		// The domain's errors carry no reason and no database message (void's belt), so err is safe to log.
		a.log.Error("panel: could not void a record", "class", class, "status", status, "err", err)
	} else {
		a.log.Info("panel void refused", "class", class, "status", status)
	}
	a.voidRefuse(w, r, status, sentence)
}

// punchVoid is the void press: one or more `id`s and the `reason`.
func (a *AdminAuth) punchVoid(w http.ResponseWriter, r *http.Request) {
	if a.voids == nil {
		a.voidRefuse(w, r, http.StatusServiceUnavailable, voidSentenceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxVoidWriteBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel void refused: the form could not be read")
		a.voidRefuse(w, r, http.StatusBadRequest, voidSentenceUnreadable)
		return
	}
	if len(r.PostForm["reason"]) > 1 {
		a.voidFailed(w, r, void.ErrInvalid)
		return
	}
	req, err := void.Parse(r.PostForm["id"], r.PostForm.Get("reason"))
	if err != nil {
		a.voidFailed(w, r, err)
		return
	}
	actor := httpx.AdminOf(r).Admin.Actor()
	if len(req.IDs) == 1 {
		got, err := a.voids.Void(r.Context(), actor, req.IDs[0], req.Reason)
		if err != nil {
			a.voidFailed(w, r, err)
			return
		}
		a.log.Info("panel: voided a record", "record_id", got.ID, "void_id", got.VoidID)
		a.render(w, r, http.StatusOK, components.VoidWriteResult(components.VoidWriteView{Done: "Voided."}))
		return
	}
	rows, err := a.voids.VoidMany(r.Context(), actor, req)
	if err != nil {
		a.voidFailed(w, r, err)
		return
	}
	voided := 0
	view := components.VoidWriteView{}
	for _, row := range rows {
		if row.Class == void.ClassVoided {
			voided++
			continue
		}
		sentence, ok := voidClassSentences[row.Class]
		if !ok {
			sentence = voidSentenceFailed
		}
		view.Failed = append(view.Failed, components.VoidWriteFailure{ID: row.ID.String(), Class: string(row.Class), Sentence: sentence})
	}
	view.Done = fmt.Sprintf("Voided %d of %d.", voided, len(rows))
	a.log.Info("panel: voided records", "voided", voided, "failed", len(rows)-voided)
	a.render(w, r, http.StatusOK, components.VoidWriteResult(view))
}
