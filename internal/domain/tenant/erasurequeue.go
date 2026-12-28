package tenant

// erasurequeue.go -- Q13-S5 / M16-61 (ADR 0051 §2.9.7): the in-process queue behind the operator surface's
// ErasureNotice. The operator handler hands it ONE id pair after an approval or a "Run the erasure" and returns at
// once; the queue's one worker runs the erasure on the application's pool (BusinessEraser). The operator surface gets
// no pool and no write (ADR 0021 §3.6) -- it holds this queue only through the two-method interface it declares.
//
// THE PRICE (ADR 0051 §2.9.7, K-19's "pending work sleeps until the next event"): the queue lives in memory. A full
// queue drops the pair and a stopped process loses what it held; the operator's list keeps showing the request as
// "approved, not completed" and "Run the erasure" hands the pair again. The eraser re-reads the request under its own
// lock every time, so a pair handed twice, or to two pods, erases once.
//
// CONFIRM -- the completion e-mail of the send-only path (A5-N11) -- IS NOT BUILT HERE: its text waits for the
// lawyer's answer and the user's approval (Q13, K-A, K-D). The call is logged and nothing is sent; confirm_to stays
// on the request (ADR 0051 bedel 21) until that card ships.
// 🔴 THE SENDER'S OBLIGATION (ADR 0051 §2.9.10, op-deletion-no-address): every send is counted, the successful one
// too -- a successful send increments confirm_attempts in the SAME UPDATE that sets confirm_to = NULL, so a success
// leaves confirm_attempts >= 1. The operator's list reads a completed request with confirm_to NULL and 0 attempts as
// one that never held an address (db.DeletionRequestRow.CompletedWithoutAddress); a success left at 0 would read so.
// Named ambiguity: a success on the 5th attempt leaves confirm_attempts = 5 AND confirm_to IS NULL, which the list
// reads as "confirmation failed". No trigger enforces the count yet (docs/backlog.md T342).
//
// THE LOG carries the two ids, counts and a closed class (erasureErrorClass) -- never an error's text.

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

const (
	// erasureQueueDepth is how many pairs wait; the next one is dropped (the operator's button hands it again).
	erasureQueueDepth = 64
	// erasureRunTimeout bounds one run: a business of thousands of rows in one transaction, at most erasureMemberCap
	// membership rows (~250 ms of bcrypt each), erasureAttempts attempts and the retries' waits.
	erasureRunTimeout = 10 * time.Minute
)

// ErasureRunner is the queue's worker side, declared at the consumer (§7): *BusinessEraser in production.
type ErasureRunner interface {
	Erase(ctx context.Context, tenantID, requestID uuid.UUID) (BusinessErasure, error)
}

type erasureJob struct {
	tenantID, requestID uuid.UUID
}

// ErasureQueue implements the operator surface's ErasureNotice (internal/handler/operator) without importing it.
type ErasureQueue struct {
	jobs chan erasureJob
	log  *slog.Logger
}

// NewErasureQueue makes an empty queue; Run starts its worker.
func NewErasureQueue(log *slog.Logger) *ErasureQueue {
	if log == nil {
		log = slog.Default()
	}
	return &ErasureQueue{jobs: make(chan erasureJob, erasureQueueDepth), log: log}
}

// Erase asks for the erasure of an approved, open request. It never blocks: a full queue drops the pair.
func (q *ErasureQueue) Erase(tenantID, requestID uuid.UUID) {
	select {
	case q.jobs <- erasureJob{tenantID: tenantID, requestID: requestID}:
	default:
		q.log.Warn("business erasure: the queue is full; the request waits for the operator's next run",
			"tenant_id", tenantID, "request_id", requestID)
	}
}

// Confirm asks for the completion e-mail of a completed request -- not built yet (the file's head). When it is built,
// its successful send increments confirm_attempts in the same UPDATE that sets confirm_to = NULL (the file's head).
func (q *ErasureQueue) Confirm(tenantID, requestID uuid.UUID) {
	q.log.Info("business erasure: the completion e-mail is not built yet; nothing was sent",
		"tenant_id", tenantID, "request_id", requestID)
}

// Run is the worker: one pair at a time, until ctx ends.
func (q *ErasureQueue) Run(ctx context.Context, r ErasureRunner) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-q.jobs:
			q.runOne(ctx, r, j)
		}
	}
}

func (q *ErasureQueue) runOne(ctx context.Context, r ErasureRunner, j erasureJob) {
	ctx, cancel := context.WithTimeout(ctx, erasureRunTimeout)
	defer cancel()
	out, err := r.Erase(ctx, j.tenantID, j.requestID)
	if err == nil {
		return // the eraser logged the completion with its counts
	}
	class := erasureErrorClass(err)
	if class == "no_open_request" {
		q.log.Info("business erasure: no approved, open request (cancelled, completed or not approved); nothing more was written",
			"tenant_id", j.tenantID, "request_id", j.requestID)
		return
	}
	if class == "member_cap" {
		// Not silent: the operator's deletions list keeps the request "approved, not completed", the business's trail
		// has tenant.deletion_refused, and this line names the escalation (runbook §4).
		q.log.Error("business erasure refused: more membership rows than one erasure erases; nothing was erased, escalate",
			"tenant_id", j.tenantID, "request_id", j.requestID, "class", class, "cap", erasureMemberCap)
		return
	}
	q.log.Error("business erasure failed; the request stays approved and not completed",
		"tenant_id", j.tenantID, "request_id", j.requestID, "class", class, "attempts", out.Attempts,
		"commits", out.Transactions)
}
