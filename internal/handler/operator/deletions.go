package operator

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/operatorauth"
	"github.com/atknatk/tappa/web/templates/operatorpages"
)

// THE BUSINESS DELETION REQUESTS (M16-55, migration 00185, ADR 0051 §2.9.6-§2.9.7).
//
//	GET  /operator/deletions                 the list: one ticketed op_read_deletion_requests
//	POST /operator/deletions/{id}/approve    op_approve_business_deletion, then the ERASURE NOTICE
//	POST /operator/deletions/{id}/cancel     op_cancel_business_deletion
//	POST /operator/deletions/{id}/renotify   "Run the erasure" ("Send the confirmation again" on a completed
//	                                         request): op_renotify_business_deletion, then the notice the
//	                                         READ's state chooses
//
// 🔴 THE (tenant, request) PAIR COMES FROM A TICKETED READ, EVERY TIME (B6-M1): the path names a request id,
// and each POST first reads the list (op_begin_read + op_read_deletion_requests) and takes the tenant from
// the row with that id. An id the read does not return is a 404, and nothing is written. The writes are
// void (ADR 0021): what changed is read back by the list the POST redirects to.
//
// 🔴 THE OPERATOR SURFACE GAINS NO WRITE ON TENANT DATA (ADR 0051 §2.9.7; ADR 0021 §3.6): after an approval,
// and on "Run the erasure", the handler hands the application side ONE id pair through ErasureNotice -- a
// consumer-side interface the application implements as an in-process queue (M16-61). No pool reaches this
// package; until M16-61 the notice is a no-op (nil-safe default).

// DeletionRequestStore is the operator database's half of the business deletion requests (internal/db's
// *OperatorDB), declared at the consumer (§7).
type DeletionRequestStore interface {
	DeletionRequests(ctx context.Context, sessionHash string) ([]db.DeletionRequestRow, error)
	ApproveBusinessDeletion(ctx context.Context, sessionHash string, tenantID, requestID uuid.UUID) error
	CancelBusinessDeletion(ctx context.Context, sessionHash string, tenantID, requestID uuid.UUID) error
	RenotifyBusinessDeletion(ctx context.Context, sessionHash string, tenantID, requestID uuid.UUID) error
}

// ErasureNotice is the one thing the operator surface hands the application side (ADR 0051 §2.9.7): an id
// pair, never a pool, never a write. Erase asks for the erasure of an approved, open request; Confirm asks
// only for the completion e-mail of a completed request whose confirmation is pending (the send-only path,
// A5-N11). Both return at once (a queue); the application re-reads the request under its own lock and does
// nothing for a request in any other state. M16-61 gives the implementation.
type ErasureNotice interface {
	Erase(tenantID, requestID uuid.UUID)
	Confirm(tenantID, requestID uuid.UUID)
}

// noErasure is the nil-safe default: until M16-61 wires the eraser, an approval suspends and records, and
// the erasure waits -- the list keeps showing "approved, not completed".
type noErasure struct{}

func (noErasure) Erase(uuid.UUID, uuid.UUID)   {}
func (noErasure) Confirm(uuid.UUID, uuid.UUID) {}

// erasureOrNone is New's rule for the notice: only a nil INTERFACE becomes the no-op. A typed nil inside
// the interface (a nil *T) is passed through as given -- this package imports no reflect (its import pins,
// refusedImports), and cmd/tappa hands either the interface nil or M16-61's built eraser (review S4: the
// comment states the rule rather than promising more).
func erasureOrNone(e ErasureNotice) ErasureNotice {
	if e == nil {
		return noErasure{}
	}
	return e
}

const (
	pathDeletions = Prefix + "/deletions"
	// deletionsReadTimeout / deletionWriteTimeout: holdings.go's bounds, for the same reasons.
	deletionsReadTimeout = 5 * time.Second
	deletionWriteTimeout = 10 * time.Second
)

// deletionDone is the closed word a write redirects with (?done=); deletionNotices are the sentences
// they draw. ⚠️ DRAFT WORDING, pending the user's approval.
type deletionDone string

const (
	deletionDoneApproved   deletionDone = "approved"
	deletionDoneCancelled  deletionDone = "cancelled"
	deletionDoneRenotified deletionDone = "renotified"
	deletionDoneNothing    deletionDone = "nothing"
)

// deletionResultPath is the list with a write's closed word.
func deletionResultPath(done deletionDone) string {
	return pathDeletions + "?done=" + string(done)
}

var deletionNotices = map[deletionDone]string{
	deletionDoneApproved: "Approved. The business is suspended (unless it was suspended already) and the erasure was asked for. " +
		"The list shows when it is completed.",
	deletionDoneCancelled: "Cancelled. If the approval had suspended the business, the suspension was lifted — unless the " +
		"business was suspended again for another reason since, in which case it stays suspended: check its overview.",
	deletionDoneRenotified: "Asked again. The list shows when the erasure or its confirmation e-mail is done.",
	deletionDoneNothing:    "Nothing to run for this request in its current state.",
}

// deletionsPage is GET /operator/deletions.
func (s *Surface) deletionsPage(w http.ResponseWriter, r *http.Request) {
	id, hash, ok := s.storeSession(w, r)
	if !ok {
		return
	}
	rows, ok := s.readDeletions(w, r, id, hash)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, operatorpages.DeletionRequests(deletionsView(rows, deletionNotices[deletionDone(r.URL.Query().Get("done"))])))
}

// approveDeletion is POST /operator/deletions/{id}/approve.
//
// The approval suspends the business, so it carries the suspension's confirmation box (suspension.go):
// a request without confirm=yes is 400 and nothing is read or written (review S1).
func (s *Surface) approveDeletion(w http.ResponseWriter, r *http.Request) {
	confirmed := func(r *http.Request) bool { return r.PostForm.Get("confirm") == suspensionConfirmed }
	s.writeDeletion(w, r, "approve", confirmed, &problemDeletionUnconfirmed, func(ctx context.Context, hash string, row db.DeletionRequestRow) (deletionDone, error) {
		if err := s.deletionStore.ApproveBusinessDeletion(ctx, hash, row.TenantID, row.ID); err != nil {
			return "", err
		}
		// The silici re-reads the request under its own lock: an approval that found the request already
		// approved, cancelled or completed changed nothing, and the notice then does nothing either.
		s.erasure.Erase(row.TenantID, row.ID)
		return deletionDoneApproved, nil
	})
}

// cancelDeletion is POST /operator/deletions/{id}/cancel.
//
// The cancellation can lift the approval's suspension, so it carries the approval's confirmation box: a request
// without confirm=yes is 400 and nothing is read or written (M16-55's final review, Q13-S2).
func (s *Surface) cancelDeletion(w http.ResponseWriter, r *http.Request) {
	confirmed := func(r *http.Request) bool { return r.PostForm.Get("confirm") == suspensionConfirmed }
	s.writeDeletion(w, r, "cancel", confirmed, &problemDeletionCancelUnconfirmed, func(ctx context.Context, hash string, row db.DeletionRequestRow) (deletionDone, error) {
		if err := s.deletionStore.CancelBusinessDeletion(ctx, hash, row.TenantID, row.ID); err != nil {
			return "", err
		}
		return deletionDoneCancelled, nil
	})
}

// renotifyDeletion is POST /operator/deletions/{id}/renotify -- "Run the erasure" (B7-M1): the operator's row
// on every call, the effect by the read's state.
func (s *Surface) renotifyDeletion(w http.ResponseWriter, r *http.Request) {
	s.writeDeletion(w, r, "renotify", nil, nil, func(ctx context.Context, hash string, row db.DeletionRequestRow) (deletionDone, error) {
		if err := s.deletionStore.RenotifyBusinessDeletion(ctx, hash, row.TenantID, row.ID); err != nil {
			return "", err
		}
		switch {
		case row.ApprovedNotCompleted():
			s.erasure.Erase(row.TenantID, row.ID)
		case row.ConfirmationNotSent():
			s.erasure.Confirm(row.TenantID, row.ID)
		default:
			return deletionDoneNothing, nil
		}
		return deletionDoneRenotified, nil
	})
}

// writeDeletion is the three POSTs' shape: the session, the path's id, the ticketed read that yields the pair,
// the write (detached, bounded), and a 303 to the list. A POST with a box passes confirmed and the page its
// refusal answers with (unconfirmed); renotify has no box and passes nil for both.
func (s *Surface) writeDeletion(w http.ResponseWriter, r *http.Request, what string, confirmed func(*http.Request) bool,
	unconfirmed *operatorpages.ProblemView, write func(ctx context.Context, hash string, row db.DeletionRequestRow) (deletionDone, error)) {
	id, hash, ok := s.storeSession(w, r)
	if !ok {
		return
	}
	requestID, ok := tenantID(chi.URLParam(r, "id"))
	if !ok {
		s.problem(w, r, http.StatusNotFound, problemDeletionUnknown)
		return
	}
	if !s.readForm(w, r, maxFormBytes, problemFormTooLarge) {
		return
	}
	r = answered(r)
	if confirmed != nil && !confirmed(r) {
		s.problem(w, r, http.StatusBadRequest, *unconfirmed)
		return
	}
	rows, ok := s.readDeletions(w, r, id, hash)
	if !ok {
		return
	}
	var row db.DeletionRequestRow
	found := false
	for _, x := range rows {
		if x.ID == requestID {
			row, found = x, true
		}
	}
	if !found {
		s.problem(w, r, http.StatusNotFound, problemDeletionUnknown)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), deletionWriteTimeout)
	defer cancel()
	done, err := write(ctx, hash, row)
	switch {
	case errors.Is(err, db.ErrOperatorRefused):
		s.redirect(w, pathSignIn)
		return
	case err != nil:
		s.log.ErrorContext(r.Context(), "operator: a business deletion request change was not confirmed",
			"action", what, "tenant_id", row.TenantID.String(), "request_id", row.ID.String(), "err", err)
		s.problem(w, r, http.StatusServiceUnavailable, problemDeletionNotConfirmed)
		return
	}
	s.log.InfoContext(r.Context(), "operator acted on a business deletion request", "action", what,
		"tenant_id", row.TenantID.String(), "request_id", row.ID.String(), "admin_id", id.AdminID.String())
	s.redirect(w, deletionResultPath(done))
}

// readDeletions is the ticketed read, charged to the session's read budget.
func (s *Surface) readDeletions(w http.ResponseWriter, r *http.Request, id operatorauth.Identity, hash string) ([]db.DeletionRequestRow, bool) {
	if !s.spendRead(w, r, id) {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), deletionsReadTimeout)
	defer cancel()
	rows, err := s.deletionStore.DeletionRequests(ctx, hash)
	switch {
	case errors.Is(err, db.ErrOperatorRefused):
		s.redirect(w, pathSignIn)
		return nil, false
	case err != nil:
		s.log.ErrorContext(r.Context(), "operator: the deletion requests could not be read", "err", err)
		s.problem(w, r, http.StatusServiceUnavailable, problemDeletionsUnreadable)
		return nil, false
	}
	return rows, true
}

// deletionBadge is the console's badge. It does not spend the read budget (spendRead): the console is where
// every sign-in lands and must open while that budget is spent; the request itself is charged to the session
// budget by sessionGate, and the read writes its two audit rows like any other.
//
// The badge (ADR 0051 §2.9.6, B6-low7, A7-G2): the open requests (waiting for
// approval, or approved and not completed) and the oldest open one's age in whole days. ok false: the read
// failed (the console draws the link without numbers -- a console that cannot open is worse than a badge
// that cannot count).
func (s *Surface) deletionBadge(r *http.Request, hash string) operatorpages.HomeView {
	ctx, cancel := context.WithTimeout(r.Context(), deletionsReadTimeout)
	defer cancel()
	rows, err := s.deletionStore.DeletionRequests(ctx, hash)
	if err != nil {
		s.log.WarnContext(r.Context(), "operator: the deletion requests' badge could not be read", "err", err)
		return operatorpages.HomeView{}
	}
	return homeView(rows, time.Now())
}

// homeView counts the badge from the read's rows.
func homeView(rows []db.DeletionRequestRow, now time.Time) operatorpages.HomeView {
	v := operatorpages.HomeView{DeletionsKnown: true}
	var oldest time.Time
	for _, row := range rows {
		if !row.Open() {
			continue
		}
		v.DeletionsOpen++
		if oldest.IsZero() || row.RequestedAt.Before(oldest) {
			oldest = row.RequestedAt
		}
	}
	if !oldest.IsZero() {
		v.OldestDays = int(now.Sub(oldest) / (24 * time.Hour))
	}
	return v
}

// deletionsView draws the read's rows.
func deletionsView(rows []db.DeletionRequestRow, notice string) operatorpages.DeletionRequestsView {
	v := operatorpages.DeletionRequestsView{Notice: notice}
	for _, row := range rows {
		name := shownName(row.TenantName)
		if name == "" {
			name = row.TenantID.String()
		}
		out := operatorpages.DeletionRequestRow{
			ID: row.ID.String(), TenantID: row.TenantID.String(), TenantName: name,
			RequestedOn: row.RequestedAt.UTC().Format("2 January 2006"),
		}
		base := pathDeletions + "/" + row.ID.String()
		switch {
		case row.AwaitingApproval():
			out.Status = "Waiting for approval — " + daysLeft(row.DaysLeft)
			out.Overdue = row.DaysLeft != nil && *row.DaysLeft < 0
			out.ApprovePath, out.CancelPath = base+"/approve", base+"/cancel"
		case row.ApprovedNotCompleted():
			out.Status = "Approved, not completed — " + daysLeft(row.DaysLeft)
			out.Overdue = row.DaysLeft != nil && *row.DaysLeft < 0
			out.RenotifyPath, out.RenotifyLabel, out.CancelPath = base+"/renotify", "Run the erasure", base+"/cancel"
		case row.ConfirmationNotSent():
			out.Status = "Completed, confirmation not sent (" + strconv.Itoa(int(row.ConfirmAttempts)) + " of " +
				strconv.Itoa(db.MaxDeletionConfirmAttempts) + " tries)"
			// ADR 0051 §2.9.10: the same renotify button; on a completed request it only retries the
			// confirmation e-mail, so it says that (coordinator decision for the user, 2026-12-28).
			out.RenotifyPath, out.RenotifyLabel = base+"/renotify", "Send the confirmation again"
		case row.ConfirmationFailed():
			out.Status = "Completed, confirmation failed"
		case row.CompletedWithoutAddress():
			out.Status = "Completed, no confirmation sent (no address)"
		case row.CompletedAt != nil:
			out.Status = "Completed " + row.CompletedAt.UTC().Format("2 January 2006")
		default:
			out.Status = "Cancelled"
		}
		if row.NoAddressOnFile() {
			out.AddressNote = "No email address on file"
		}
		v.Rows = append(v.Rows, out)
	}
	return v
}

// daysLeft is the 30 days' remainder in words.
func daysLeft(n *int32) string {
	switch {
	case n == nil:
		return "no deadline"
	case *n < 0:
		return strconv.Itoa(int(-*n)) + " days overdue"
	case *n == 1:
		return "1 day left"
	}
	return strconv.Itoa(int(*n)) + " days left"
}
