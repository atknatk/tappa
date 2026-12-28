package handler

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// staffmailqueue.go -- the bounded background queue the staff app password's two e-mails ride (M16-51,
// ADR 0051 §2.3): the link outbox (one worker) and the person notices (two). The reset outbox's and the
// owners' notices' shape (adminresetoutbox.go, ownernotice.go), made one type for both:
//
//   - a request OFFERS a job and never waits: a full or closed queue answers at once, and the request
//     writes that job's one row itself (dropped);
//   - a worker runs each job inside its own grace and the drain's send phase; a panic ends the job, never
//     the worker (this goroutine is under no Recoverer -- re-raising would kill the process and the queue);
//   - the drain stops taking jobs, lets sends continue until ResetDrainWriteReserve before its deadline,
//     then ends the sends in flight and gives every job not started its row (dropped) inside the reserve;
//     when its budget is spent it RETURNS, abandoning a row still being written (the owners' notices' rule).
//
// COUNTED LIMIT (the reset outbox's accepted gap): a process that DIES loses the queue and what is in
// flight with no row.

// mailJob is one queued send. run does the send and writes its outcome row; dropped writes the job's row
// when it never ran (the queue full or closing, the drain ending before it started), with fixed words.
type mailJob struct {
	// base is the request's context WITHOUT its cancellation (its values -- the request id -- kept).
	base    context.Context
	run     func(sendCtx context.Context)
	dropped func(reason string)
}

// The fixed reasons a dropped job's row carries.
const (
	mailReasonQueueFull  = "the queue was full, so nothing was sent"
	mailReasonQueueShut  = "the queue was closed for shutdown, so nothing was sent"
	mailReasonNotStarted = "the process stopped before the e-mail was sent"
)

// mailJobQueue is the queue and its workers.
type mailJobQueue struct {
	name  string
	log   *slog.Logger
	grace time.Duration

	jobs chan mailJob
	// mu guards closed and the close of jobs, so an offer never sends on a closed channel.
	mu     sync.Mutex
	closed bool

	sendsStopped context.Context
	stopSending  context.CancelFunc
	budgetSpent  context.Context
	spendBudget  context.CancelFunc
	done         chan struct{}
}

func newMailJobQueue(name string, size, workers int, grace time.Duration, log *slog.Logger) *mailJobQueue {
	q := &mailJobQueue{name: name, log: log, grace: grace, jobs: make(chan mailJob, size), done: make(chan struct{})}
	q.sendsStopped, q.stopSending = context.WithCancel(context.Background())
	q.budgetSpent, q.spendBudget = context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range q.jobs {
				q.handle(j)
			}
		}()
	}
	go func() { wg.Wait(); close(q.done) }()
	return q
}

// offer hands one job over without blocking. When the queue will not take it, the job's dropped row is
// written here, by the caller's goroutine.
func (q *mailJobQueue) offer(j mailJob) bool {
	accepted, closing := q.tryOffer(j)
	if accepted {
		return true
	}
	reason := mailReasonQueueFull
	if closing {
		reason = mailReasonQueueShut
	}
	q.log.WarnContext(j.base, "staff mail: the queue did not take the e-mail", "queue", q.name, "closing", closing)
	q.contain(j, func() { j.dropped(reason) })
	return false
}

func (q *mailJobQueue) tryOffer(j mailJob) (accepted, closing bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false, true
	}
	select {
	case q.jobs <- j:
		return true, false
	default:
		return false, false
	}
}

// handle runs one job, contained.
func (q *mailJobQueue) handle(j mailJob) {
	if q.sendsStopped.Err() != nil {
		q.contain(j, func() { j.dropped(mailReasonNotStarted) })
		return
	}
	ctx, cancel := boundedBy(j.base, q.grace, q.sendsStopped)
	defer cancel()
	q.contain(j, func() { j.run(ctx) })
}

// contain runs f; a panic is logged with a fixed sentence (never its value) and swallowed.
func (q *mailJobQueue) contain(j mailJob, f func()) {
	defer func() {
		if recover() != nil {
			q.log.ErrorContext(j.base, "staff mail: a job panicked; the request stands", "queue", q.name)
		}
	}()
	f()
}

// rowContext is the bounded context an outcome row is written on: its own grace, never the send's, and
// ended when the drain's budget is spent.
func (q *mailJobQueue) rowContext(base context.Context) (context.Context, context.CancelFunc) {
	return boundedBy(base, ownerNoticeRecordGrace, q.budgetSpent)
}

// drain stops the queue taking jobs and waits for the workers inside ctx's deadline (the owners'
// notices' two phases).
func (q *mailJobQueue) drain(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.jobs)
	}
	q.mu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		cut := time.AfterFunc(time.Until(deadline)-ResetDrainWriteReserve, q.stopSending)
		defer cut.Stop()
	}
	select {
	case <-q.done:
		return nil
	case <-ctx.Done():
		q.stopSending()
		q.spendBudget()
		q.log.ErrorContext(ctx, "staff mail: the queue did not drain within its budget; its remaining rows are lost",
			"queue", q.name, "queued", len(q.jobs))
		return fmt.Errorf("handler: the %s queue did not drain within its budget: %w", q.name, ctx.Err())
	}
}
