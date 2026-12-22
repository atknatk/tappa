// Package review records a manager's decision on a FLAGGED record (M6-04).
//
// 🔴 §4.3 IS THE WHOLE SHAPE OF THIS PACKAGE. A flagged tap is evidence and may
// become a legal one; the manager's approval does not edit it, argue with it or
// replace it. There is no UPDATE and no DELETE anywhere below, and there could not
// be: tappa_app holds SELECT + INSERT only on transactions, transaction_reviews and
// audit_log (measured with has_table_privilege), and migration 00005 adds a BEFORE
// UPDATE OR DELETE trigger that refuses even tappa_owner. A decision is TWO NEW
// ROWS -- one in transaction_reviews, one in audit_log -- and the tap record goes
// on saying exactly what the engine decided at the time.
//
// WHY IT IS NOT internal/domain/ledger. That package is the reading half of the
// immutable record and says so in its first paragraph; keeping the one INSERT out
// of it means "no store call in ledger is not a SELECT" stays a fact somebody can
// check with grep rather than a sentence somebody has to trust.
//
// WHAT THIS PACKAGE DOES NOT DECIDE. Whether a record is reviewable at all is the
// DATABASE's answer, in three places that do not depend on this code being right:
// the INSERT's own SELECT (it can only build a row from a verdict='flag' record in
// this tenant), migration 00005's tappa_check_transaction_review trigger (same
// rule, plus no self-review), and the composite FK (transaction_id, tenant_id) ->
// transactions, which makes a cross-tenant review structurally impossible.
package review

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Outcome is the closed vocabulary migration 00005's CHECK constrains.
//
// IT IS A NAMED TYPE so a caller cannot post an arbitrary string into the column by
// passing it through; Parse below is the only way to make one from user input.
type Outcome string

const (
	Approved Outcome = "approved"
	Rejected Outcome = "rejected"
)

// Action is the audit_log action name this flow writes.
//
// ONE NAME FOR BOTH OUTCOMES, with the outcome in `detail`, because an investigator
// asking "what has been reviewed here" should not have to know every verb the
// product might add later. It is also what makes `action LIKE 'review%'` a complete
// answer -- measured before this task: that query returned 0 rows, i.e. no review
// had ever been recorded by anything.
const Action = "review.recorded"

// Errors a caller must be able to tell apart, because each one is a different
// sentence to a manager.
var (
	// ErrNotReviewable means the id names nothing this tenant may decide on: it
	// does not exist, it belongs to somebody else, or its verdict is not 'flag'.
	//
	// 🔴 THE THREE COLLAPSE INTO ONE ERROR ON PURPOSE. Telling a caller which of
	// them it was would answer "does this id exist in another tenant?" for anyone
	// who can post a form -- the same enumeration oracle the sign-in flow refuses
	// to be. The distinction that matters for an investigation is in the process
	// log, not in the response.
	ErrNotReviewable = errors.New("review: not a reviewable record")
	// ErrAlreadyDecided means the record already carries a decision.
	// UNIQUE (transaction_id).
	//
	// 🔴 AND THERE IS NO WAY BACK — see docs/adr/0009-onay-karari-geri-alinamaz.md.
	// A decision cannot be superseded (UNIQUE), changed (REVOKE UPDATE) or removed
	// (REVOKE DELETE + a trigger that refuses tappa_owner too, measured). So §4.3's
	// own remedy — "a correction is a NEW ROW plus audit_log" — is structurally
	// unavailable on this table, deliberately: 00005 closed it so a manager could
	// not flip the effective outcome at will. A manager who presses Approve by
	// mistake has no route to undo it inside the product.
	//
	// ⚠️ IT DOES NOT SAY WHOSE. A caller that needs to know unwraps a
	// *DecidedError, which Record returns whenever it could read the existing row;
	// errors.Is(err, ErrAlreadyDecided) is true for both.
	ErrAlreadyDecided = errors.New("review: this record has already been decided")
	// ErrSelfReview is the trigger's third rule surfacing: a reviewer may not
	// decide their own record. It is unreachable today (a reviewer is an
	// admin_users id and the reviewed party an employees id) and is mapped anyway,
	// because M6-05 and M7 bring the two identity spaces closer together and a
	// bare 500 at that point would be indistinguishable from an outage.
	ErrSelfReview = errors.New("review: a reviewer may not decide their own record")
	// ErrManualNeedsHeadOffice: the record is a MANUAL one and the caller may not decide manual records
	// (ADR 0052 Ç1/Ç2 "şube ekler, merkez onaylar": only an owner or a manager of the whole business --
	// the matrix's ActManualFlagDecide). Nothing is written. InsertTransactionReview matches no manual row
	// without the authority; 00133's manual_review_needs_head_office belts it.
	ErrManualNeedsHeadOffice = errors.New("review: only an owner or a manager of the whole business decides a manual record")
	// ErrFourEyes: the caller WROTE this manual record and so does not decide it (M17-50, ADR 0052 Ç2) --
	// unless they are an owner and nobody else could (no other owner who can sign in, no other active
	// manager of the whole business). Nothing is written; one trail row is left. 00134:
	// manual_review_four_eyes.
	ErrFourEyes = errors.New("review: a manual record is decided by somebody other than its writer")
	// ErrNotAReviewer: the reviewer is no ACTIVE manager login of the record's business (00134:
	// review_needs_active_reviewer). The panel's session makes it unreachable; it is mapped so a disabled
	// membership racing its own decision reads as a sentence, not a 500.
	ErrNotAReviewer = errors.New("review: the reviewer is not an active manager login of this business")
	// ErrVoided: the record was voided (M17-29, ADR 0052 Ç3) -- a void is its decision, so it takes no other. A
	// sub-class of ErrNotReviewable (errors.Is holds for both), read after the scope: another branch's voided record
	// answers as one that does not exist. 00147's review_of_voided_record is the belt.
	ErrVoided = fmt.Errorf("%w: the record was voided", ErrNotReviewable)
)

// ActionRefused is the trail row of a refused attempt to decide one's OWN record or one's own manual entry
// (ADR 0037 §4 "Ret izi", §10 criterion 5; M17-50's four eyes): written after the refused transaction
// rolled back, in its own.
const ActionRefused = "review.refused"

// DecidedError is ErrAlreadyDecided WITH the two facts a screen needs in order to
// say something true: who decided the record, and what they decided.
//
// 🔴 IT EXISTS BECAUSE THE SCREEN WAS FABRICATING A SUBJECT. A bare
// ErrAlreadyDecided renders as "somebody else decided that record first", and a
// manager who double-clicks Approve is shown exactly that about a decision they had
// just made themselves — their own click reported as another person's, with "yours
// was not written" attached to it. The sentence was true about the WRITE and false
// about the WHO, and nothing in the system had measured the who.
//
// ByYou IS COMPUTED HERE rather than in the handler so the comparison happens in
// the one place that holds both ids at once.
type DecidedError struct {
	// ByYou is true when the existing decision's reviewer is the caller.
	ByYou bool
	// Outcome is what was recorded, so the screen can say WHICH decision it was.
	Outcome Outcome
}

func (e *DecidedError) Error() string {
	if e.ByYou {
		return "review: you have already decided this record"
	}
	return ErrAlreadyDecided.Error()
}

// Unwrap makes errors.Is(err, ErrAlreadyDecided) true for both shapes, so a caller
// that does not care who decided it keeps working unchanged.
func (e *DecidedError) Unwrap() error { return ErrAlreadyDecided }

// Parse turns posted text into an Outcome. Anything else is refused rather than
// defaulted: a mistyped outcome must not silently become an approval.
func Parse(s string) (Outcome, bool) {
	switch Outcome(s) {
	case Approved:
		return Approved, true
	case Rejected:
		return Rejected, true
	default:
		return "", false
	}
}

// Database is the slice of the store this package needs, declared HERE at the
// consumer (CLAUDE.md §7). One method: the tenant-scoped transaction. Nothing here
// can reach an unscoped pool.
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Trail is the slice of internal/audit this package needs.
//
// 🔴 IT IS RecordTx AND NOT Record, AND THAT IS THE OPPOSITE OF WHAT MOST CALLERS
// WANT. internal/audit's Record opens its OWN transaction, and its doc explains why
// that is normally right: the caller who most needs an audit row is the one whose
// main transaction FAILED, and a row written inside that transaction would roll
// back with it.
//
// HERE THE TWO ROWS MUST SHARE A FATE, and both directions are a lie if they do not:
//
//	review row written, audit row missing  -> a decision with no trail, which is
//	                                          exactly the half of §4.3 ("a
//	                                          correction is a new row PLUS
//	                                          audit_log") that had never been built.
//	audit row written, review row missing  -> the trail says a decision was recorded
//	                                          when the queue still shows the record
//	                                          waiting. A trail that says something
//	                                          untrue is worse than no trail.
//
// So the audit write rides in the caller's transaction and a failure on either side
// rolls both back. Measured in both directions -- see
// internal/handler/review_db_test.go.
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// Decision is what a manager submitted.
type Decision struct {
	TenantID      uuid.UUID
	TransactionID uuid.UUID
	// ReviewerID is the ADMIN making the decision, taken from the signed panel
	// session by the handler -- never from the request.
	ReviewerID uuid.UUID
	Outcome    Outcome
	// Note is the manager's optional sentence.
	//
	// IT IS STORED AND IT IS READ BACK (user decision, 2026-08-06): the panel's
	// transactions list renders it on the docket of the record it decided, beside
	// the decision itself. It was write-only for one round, and the reason that
	// changed is not that showing it is useful — it is that a field nothing reads
	// can be TRUNCATED IN SILENCE, and the boundary does truncate it (see
	// internal/handler's maxReviewNote and the clip signal beside it).
	//
	// The handler bounds and cleans it before it gets here (§7); this package
	// stores what it is given and makes no claim about how it is encoded on the way
	// out, because that depends on the renderer — templ escapes, a CSV does not.
	Note string
	// MayDecideManual is the permission matrix's ActManualFlagDecide for the signed-in admin (an owner or
	// a manager in 'all' mode), given by the handler from the session (M17-50, ADR 0052 Ç1 "Kanal
	// ayrımı"). It is the statement's parameter: without it a manual record matches no row.
	MayDecideManual bool
}

// detail is the audit row's jsonb payload.
//
// 🔴 IT IS A PURPOSE-BUILT STRUCT WITH KNOWN KEYS, which is the rule internal/audit
// states and the reason §4.7 survives a jsonb column: nothing here is a dump of a
// request, a params struct or a map of whatever was in scope. The fields are the
// four facts an investigator needs -- what was decided, on what, by whom, and
// whether a sentence was attached.
//
// THE NOTE'S TEXT IS NOT COPIED IN, only whether there was one. It is a manager's
// free text about an employee and it is already stored, once, in
// transaction_reviews.note; putting a second copy in an append-only jsonb column
// doubles the surface for no investigative gain.
type detail struct {
	Outcome  string `json:"outcome"`
	Verdict  string `json:"reviewed_verdict"`
	ReviewID string `json:"review_id"`
	HasNote  bool   `json:"has_note"`
	// SelfDecided: an owner decided a record of their own linked employee row (ADR 0037 §4, §10 criterion
	// 2); absent otherwise.
	SelfDecided bool `json:"self_decided,omitempty"`
	// SelfReviewedOwnEntry: an owner decided a manual record they wrote themselves, because no other
	// eligible approver existed (ADR 0052 Ç2's narrow exception, M17-50); absent otherwise. A separate
	// stamp from self_decided: two facts.
	SelfReviewedOwnEntry bool `json:"self_reviewed_own_entry,omitempty"`
}

// refusalDetail is ActionRefused's detail (ADR 0037 §4: employee_id, the direction, occurred_at, the path;
// no note): ids, closed words and the record's instant.
type refusalDetail struct {
	RecordID   string `json:"record_id"`
	EmployeeID string `json:"employee_id,omitempty"`
	Direction  string `json:"direction,omitempty"`
	OccurredAt string `json:"occurred_at,omitempty"`
	Path       string `json:"path"`
	Outcome    string `json:"outcome"`
	Reason     string `json:"reason"`
	Layer      string `json:"layer"`
}

// Reviewer records decisions. Dependencies are injected as struct fields (§7).
type Reviewer struct {
	data  Database
	trail Trail
	log   *slog.Logger
	// work is K-19's set of tenants with work (ADR 0028 §6; internal/webhook's worker): an APPROVAL
	// writes the punch's feed events and webhook deliveries (00049's review triggers), so after its
	// commit it puts the business -- and, for a record on a holding peer's plaque, the site's business
	// too -- into the set. nil until NoticeWorkTo.
	work WorkNoticer
	// afterGate is injectable for tests only: it runs inside Record's transaction after the domain's gate
	// passed and before the INSERT -- the one place a test can change the facts the gate read (a link written
	// meanwhile) and so reach the database's own refusal (ADR 0037 §4: "iki ret yolu").
	afterGate func()
}

// WorkNoticer is K-19's "tenants with work" set (internal/webhook.Worker), declared at the consumer
// (§7). Notice must not block.
type WorkNoticer interface {
	Notice(tenant uuid.UUID)
}

// NoticeWorkTo makes every committed APPROVAL notice its business and its record's site business
// (M11 API-10, ADR 0028 §6: "Bir tenant kümeye, o tenant'ta bir dokunuş ya da onay commit
// edildiğinde (holding punch'ında iki tenant da) ... girer"). A rejection writes no event and notices
// nobody. cmd/tappa wires it once.
func (r *Reviewer) NoticeWorkTo(n WorkNoticer) { r.work = n }

// NewReviewer wires it. A nil database or a nil trail is REFUSED rather than
// tolerated: a reviewer that cannot write the trail would record decisions with no
// audit row, which is the state this task exists to end. The failure has to be
// impossible to construct, not merely unlikely -- the M5-04 lesson, where a
// capability was delivered, approved and dead in production because two halves were
// never assembled.
func NewReviewer(data Database, trail Trail, log *slog.Logger) (*Reviewer, error) {
	switch {
	case data == nil:
		return nil, errors.New("review: nil database")
	case trail == nil:
		return nil, errors.New("review: nil audit trail")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Reviewer{data: data, trail: trail, log: log}, nil
}

// Record writes the decision and its trail in ONE transaction.
func (r *Reviewer) Record(ctx context.Context, d Decision) error {
	return r.decide(ctx, d, false)
}

// Decidable is the decision's gate as the day modal's question (M17-30 choice 7): for each id, nil when a Record of
// that record by reviewerID would pass now, else the refusal Record would give (ErrNotReviewable for a record out of
// view or none, ErrVoided, ErrSelfReview, ErrManualNeedsHeadOffice, ErrFourEyes, ErrNotAReviewer, tenant.ErrWeekLocked,
// ErrAlreadyDecided). It is Record's own path, every step in Record's order (the record's unit key, its decision key,
// the gate, the week lock), stopped before the INSERT: nothing is written, no refusal is trailed, nothing is logged,
// and each transaction is rolled back. So a drawn button is one Record accepts and an undrawn one Record refuses --
// one definition, not a copy. "Already decided" is the one fact Record learns only from the INSERT's unique key; the
// question reads the review row instead and answers the same error.
//
// One step is not Record's: the unit keys. The question takes none (worklock.Peek) and reads the committed lock state,
// so a page's GET never waits behind a head-office lock -- named cost: a lock committed after the read is not seen,
// and Record then refuses the press.
//
// NAMED COST: one transaction per id (Record's own unit is one record) -- a day's pending records are a handful.
// outcome is irrelevant to the gate (approve and reject pass the same checks) and is not asked. The answer is
// advisory: Record judges again.
func (r *Reviewer) Decidable(ctx context.Context, tenantID, reviewerID uuid.UUID, mayDecideManual bool, ids []uuid.UUID) (map[uuid.UUID]error, error) {
	out := make(map[uuid.UUID]error, len(ids))
	for _, id := range ids {
		err := r.decide(ctx, Decision{TenantID: tenantID, TransactionID: id, ReviewerID: reviewerID, Outcome: Approved, MayDecideManual: mayDecideManual}, true)
		switch {
		case errors.Is(err, errAsked):
			out[id] = nil
		case isRefusal(err):
			out[id] = err
		default:
			return nil, err
		}
	}
	return out, nil
}

// errAsked rolls a question's transaction back once the gate and the lock passed: it never leaves Decidable.
var errAsked = errors.New("review: asked")

// isRefusal is the closed set Record returns as itself rather than wrapped (its own switch).
func isRefusal(err error) bool {
	return errors.Is(err, ErrNotReviewable) || errors.Is(err, ErrSelfReview) || errors.Is(err, ErrFourEyes) ||
		errors.Is(err, ErrManualNeedsHeadOffice) || errors.Is(err, ErrNotAReviewer) || errors.Is(err, ErrVoided) ||
		errors.Is(err, ErrAlreadyDecided) ||
		errors.Is(err, tenant.ErrWeekLocked) || errors.Is(err, tenant.ErrUnitChanged) || errors.Is(err, tenant.ErrUnitBusy)
}

// decide is Record, or with ask its question (Decidable).
func (r *Reviewer) decide(ctx context.Context, d Decision, ask bool) error {
	switch {
	case d.TenantID == uuid.Nil:
		return errors.New("review: tenant id is required")
	case d.TransactionID == uuid.Nil:
		return ErrNotReviewable
	case d.ReviewerID == uuid.Nil:
		return errors.New("review: reviewer id is required")
	}
	if _, ok := Parse(string(d.Outcome)); !ok {
		return fmt.Errorf("review: %q is not an outcome", d.Outcome)
	}

	var site *uuid.UUID
	var refused *refusalDetail
	// THE RECORD'S UNIT KEY FIRST (M17-31 choice 9): the week lock's key on the record's unit-week, shared, as the
	// transaction's first statement (worklock.Hold, through tenant.HeldWrite), then the record's decision key.
	// THE QUESTION TAKES NO UNIT KEY (worklock.Peek; the M17-35 final gate's LOW, void's twin): Decidable is asked from
	// the day modal's GET, which must not wait behind a head-office lock; it reads the committed lock state, and Record
	// judges again under Hold's keys.
	var holder tenant.WeekHolder = worklock.Holder{}
	if ask {
		holder = worklock.Peek{}
	}
	err := tenant.HeldWrite(ctx, r.data, holder, d.TenantID, tenant.InScope(d.TenantID, d.ReviewerID, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return recordWeeks(ctx, q, d.TenantID, d.TransactionID)
	}), func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		refused = nil
		q := store.New(tx)
		// THE RECORD'S DECISION KEY (M17-29 choice 4, ADR 0053 §2.4): a void of the same record takes it too, so neither
		// reads the other's absence and commits beside it.
		if err := q.LockPunchDecision(ctx, store.LockPunchDecisionParams{TenantID: d.TenantID, TransactionID: d.TransactionID}); err != nil {
			return fmt.Errorf("lock the record's decision: %w", err)
		}
		g, err := gate(ctx, tx, q, d)
		refused = g.refused
		if err != nil {
			return err
		}
		// THE WEEK LOCK, AFTER THE RECORD'S SCOPE (choice 9): out of view a record in a locked week is the gate's "gone".
		// The set is the record's own unit-week, so any locked entry is it.
		if len(locked) > 0 {
			refused = nil
			return tenant.Locked(locked[0])
		}
		if ask {
			refused = nil
			_, err := q.GetTransactionReview(ctx, store.GetTransactionReviewParams{TenantID: d.TenantID, TransactionID: d.TransactionID})
			switch {
			case err == nil:
				return ErrAlreadyDecided
			case !errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("read the record's review: %w", err)
			}
			return errAsked
		}
		if r.afterGate != nil {
			r.afterGate()
		}
		params := store.InsertTransactionReviewParams{
			TenantID:        d.TenantID,
			TransactionID:   d.TransactionID,
			ReviewerID:      d.ReviewerID,
			Outcome:         string(d.Outcome),
			MayDecideManual: d.MayDecideManual,
		}
		if d.Note != "" {
			n := d.Note
			params.Note = &n
		}
		row, err := q.InsertTransactionReview(ctx, params)
		if err != nil {
			if belt, ok := tenant.WeekBelt(err); ok {
				refused = nil
				return belt
			}
			err = classify(err)
			if refused != nil && (errors.Is(err, ErrSelfReview) || errors.Is(err, ErrFourEyes)) {
				refused.Layer = "database"
				refused.Reason = reasonOf(err)
			}
			return err
		}
		// THE TRAIL IS WRITTEN SECOND AND INSIDE THE SAME TRANSACTION. If it fails,
		// the review row above is rolled back with it -- see Trail's comment for why
		// that is the right direction here and the wrong one almost everywhere else.
		if _, err := r.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: d.TenantID,
			ActorID:  &d.ReviewerID,
			Action:   Action,
			Target:   d.TransactionID.String(),
			Detail: detail{
				Outcome: string(d.Outcome),
				// The record being reviewed is a flag by construction: the INSERT
				// above could not have produced a row otherwise. Stating it in the
				// trail means an investigator reading audit_log alone can see WHICH
				// engine verdict a human overrode without joining back.
				Verdict:              "flag",
				ReviewID:             row.ID.String(),
				HasNote:              d.Note != "",
				SelfDecided:          g.selfDecided,
				SelfReviewedOwnEntry: g.selfReviewed,
			},
		}); err != nil {
			return err
		}
		if d.Outcome == Approved && r.work != nil {
			// The second tenant K-19 needs: read in this transaction, used after the commit.
			if site, err = q.GetReviewedPunchSite(ctx, store.GetReviewedPunchSiteParams{TenantID: d.TenantID, ID: d.TransactionID}); err != nil {
				return fmt.Errorf("read the record's site: %w", err)
			}
		}
		return nil
	})
	if ask {
		return err
	}
	if err != nil {
		if errors.Is(err, ErrAlreadyDecided) {
			// 🔴 A SECOND TRANSACTION, NOT THE SAME ONE. The unique violation has
			// aborted the transaction above, so no further statement can run inside
			// it; PostgreSQL answers "current transaction is aborted" to anything
			// else. The read below therefore runs on its own, AFTER the rollback.
			return r.describeExisting(ctx, d)
		}
		if (errors.Is(err, ErrSelfReview) || errors.Is(err, ErrFourEyes)) && refused != nil {
			r.trailRefusal(ctx, d, *refused)
		}
		if errors.Is(err, ErrNotReviewable) || errors.Is(err, ErrSelfReview) || errors.Is(err, ErrFourEyes) ||
			errors.Is(err, ErrManualNeedsHeadOffice) || errors.Is(err, ErrNotAReviewer) ||
			errors.Is(err, tenant.ErrWeekLocked) || errors.Is(err, tenant.ErrUnitChanged) || errors.Is(err, tenant.ErrUnitBusy) {
			return err
		}
		return fmt.Errorf("review: record decision: %w", err)
	}
	// 🔴 THE NOTE IS NOT LOGGED. It is a manager's free text about a named person,
	// so it stays in the row it was written into; the ids below are opaque handles
	// and the outcome is a two-value vocabulary (§4.7, §7).
	r.log.Info("flagged record decided",
		"transaction_id", d.TransactionID, "reviewer_id", d.ReviewerID,
		"outcome", string(d.Outcome))
	if d.Outcome == Approved && r.work != nil {
		r.work.Notice(d.TenantID)
		if site != nil {
			r.work.Notice(*site)
		}
	}
	return nil
}

// describeExisting answers "who decided it, and what did they decide" after a
// unique violation.
//
// 🔴 IT DEGRADES TO THE BARE ERROR RATHER THAN TO A FAILURE. If the read cannot be
// made, the caller still learns the true thing — the record is already decided —
// and simply does not learn whose it was. The alternative, turning a successful
// refusal into a 500 because a follow-up read failed, would report an outage the
// manager does not have and would hide the fact that their decision was not
// recorded. The failure is logged rather than swallowed (§7).
//
// IT CLAIMS NOTHING ABOUT A RACE IT DID NOT SEE. Between the failed INSERT and this
// read the row cannot change — transaction_reviews is append-only and UNIQUE on
// transaction_id, so there is exactly one row and it never moves.
func (r *Reviewer) describeExisting(ctx context.Context, d Decision) error {
	var existing store.GetTransactionReviewRow
	err := r.data.WithTenant(ctx, d.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		row, e := store.New(tx).GetTransactionReview(ctx, store.GetTransactionReviewParams{
			TenantID:      d.TenantID,
			TransactionID: d.TransactionID,
		})
		existing = row
		return e
	})
	if err != nil {
		r.log.Error("review: the record is already decided and the existing decision "+
			"could not be read; the caller is told it is decided but not by whom",
			"transaction_id", d.TransactionID, "err", err)
		return ErrAlreadyDecided
	}
	return &DecidedError{
		ByYou:   existing.ReviewerID == d.ReviewerID,
		Outcome: Outcome(existing.Outcome),
	}
}

// classify turns the database's refusals into the errors a caller can act on.
//
// 🔴 pgx.ErrNoRows IS A REFUSAL HERE, NOT AN ABSENCE, and it is the query's design
// rather than an accident: InsertTransactionReview is an INSERT ... SELECT whose
// SELECT carries the tenant and the verdict='flag' predicate, so "no row was
// inserted" means "you may not decide that". Treating it as success would make this
// endpoint report decisions it never recorded.
//
// EVERY OTHER ERROR IS PASSED THROUGH UNWRAPPED-BY-NAME so it reaches the caller as
// a server failure. Guessing at an unknown SQLSTATE is how a real outage gets
// rendered as "already decided" and quietly dropped.
func classify(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotReviewable
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch {
		case pg.Code == "23505":
			// unique_violation on transaction_reviews_txn_key: somebody decided this
			// record first. 00005 makes that a ONE-TIME event on purpose.
			return ErrAlreadyDecided
		case pg.Code == "23514" && pg.ConstraintName == "manual_review_four_eyes":
			return ErrFourEyes
		case pg.Code == "23514" && pg.ConstraintName == "manual_review_needs_head_office":
			return ErrManualNeedsHeadOffice
		case pg.Code == "23514" && pg.ConstraintName == "review_needs_active_reviewer":
			return ErrNotAReviewer
		case pg.Code == "23514" && pg.ConstraintName == "review_of_voided_record":
			return ErrVoided
		case pg.Code == "23514" && containsSelfReview(pg.Message):

			// check_violation raised by tappa_check_transaction_review. The trigger
			// raises the same SQLSTATE for "not a flag", but that branch is
			// unreachable through this query (the SELECT already filtered it), so
			// the message is what separates them.
			return ErrSelfReview
		}
	}
	return err
}

// selfReviewMessage is the prefix migration 00005's trigger raises. Matching on the
// MESSAGE is a stated weakness: the migration owns the sentence and this reads it.
// A mismatch costs a 500 rather than a wrong answer, which is the safe direction --
// and the alternative, a SQLSTATE of its own, is a migration.
const selfReviewMessage = "self-review forbidden"

func containsSelfReview(msg string) bool {
	return strings.HasPrefix(msg, selfReviewMessage)
}

// recordWeeks is a record's unit-week (its read-time business day's week, the person's home unit on its Monday): the set
// a decision of it holds. A record that is not there, or has no person, holds nothing (the gate answers it).
func recordWeeks(ctx context.Context, q *store.Queries, tenantID, recordID uuid.UUID) ([]tenant.UnitWeek, error) {
	t, err := q.ReadReviewTarget(ctx, store.ReadReviewTargetParams{TenantID: tenantID, ID: recordID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.EmployeeID == nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the record's week: %w", err)
	}
	return tenant.RecordWeeks(ctx, q, tenantID, tenant.Punch{EmployeeID: *t.EmployeeID, At: t.OccurredAt})
}

// gated is what gate learned for the decision's trail row.
type gated struct {
	selfDecided  bool
	selfReviewed bool
	// refused is the refusal row's detail, set once the record was read (a refusal before it leaves none).
	refused *refusalDetail
}

// gate is the decision's domain gate on WHO decides WHICH record (M17-50; ADR 0037 §4; ADR 0052 Ç1, Ç2),
// read in the decision's transaction. The database re-checks every arm (00133, 00134); this read names the
// refusal and computes the trail's stamps.
//
//	the record this business's flag                               else ErrNotReviewable
//	the reviewer an active membership of this business            else ErrNotAReviewer
//	not the reviewer's OWN record (a linked manager; an owner
//	  passes, stamped self_decided -- ADR 0037 §4)                else ErrSelfReview (+ one trail row)
//	a manual record: the caller may decide manual records         else ErrManualNeedsHeadOffice
//	  (the handler's matrix answer AND the membership read here)
//	a manual record: not its writer (four eyes), save the owner
//	  with no other eligible approver (self_reviewed_own_entry)   else ErrFourEyes (+ one trail row)
func gate(ctx context.Context, tx pgx.Tx, q *store.Queries, d Decision) (gated, error) {
	var g gated
	t, err := q.ReadReviewTarget(ctx, store.ReadReviewTargetParams{TenantID: d.TenantID, ID: d.TransactionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotReviewable
	}
	if err != nil {
		return g, fmt.Errorf("read the record: %w", err)
	}
	if t.Verdict != "flag" {
		return g, ErrNotReviewable
	}
	employee := uuid.Nil
	if t.EmployeeID != nil {
		employee = *t.EmployeeID
	}
	g.refused = &refusalDetail{RecordID: d.TransactionID.String(), Path: "review", Outcome: string(d.Outcome), Layer: "domain"}
	if t.EmployeeID != nil {
		g.refused.EmployeeID = employee.String()
	}
	if t.Type != nil {
		g.refused.Direction = *t.Type
	}
	g.refused.OccurredAt = t.OccurredAt.UTC().Format(time.RFC3339)
	m, err := q.ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{
		TenantID: d.TenantID, EmployeeID: employee, AdminUserID: d.ReviewerID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotAReviewer
	}
	if err != nil {
		return g, fmt.Errorf("read the reviewer: %w", err)
	}
	if m.Status != "active" {
		return g, ErrNotAReviewer
	}
	// THE SCOPE, IN THIS TRANSACTION (M17-04, ADR 0052 Ç1's one rule): the punch's venue and the person's unit on the
	// Monday of its week must both be in a branch manager's scope. Out of scope answers EXACTLY as a record that does
	// not exist (ErrNotReviewable -- "gone"): no row, no trail row, nothing that says another branch has a record.
	scope, err := adminauth.ReadScope(ctx, tx, d.TenantID, d.ReviewerID)
	if err != nil {
		return g, fmt.Errorf("read the reviewer: %w", adminauth.ScopeUnavailable(err))
	}
	actor := permission.Actor{Role: permission.Role(m.Role), Scope: scope}
	if !permission.HeadOffice(actor) {
		target, err := tenant.PunchTargetAt(ctx, q, d.TenantID, t.EmployeeID, t.LocationID, t.PeerVenue, t.BusinessDayStart, t.OccurredAt)
		if err != nil {
			return g, err
		}
		if !permission.Decide(actor, permission.ActTapFlagDecide, target).Allow {
			g.refused = nil
			return g, ErrNotReviewable
		}
	}
	// A VOIDED RECORD TAKES NO DECISION (M17-29 choice 5), said after the scope so it reveals nothing out of view.
	if t.Voided {
		g.refused = nil
		return g, ErrVoided
	}
	owner := m.Role == string(permission.RoleOwner)
	if m.OwnRecord && !owner {
		g.refused.Reason = reasonOf(ErrSelfReview)
		return g, ErrSelfReview
	}
	g.selfDecided = m.OwnRecord && owner
	if t.Channel != "manual" {
		return g, nil
	}
	if !d.MayDecideManual || !permission.Decide(actor, permission.ActManualFlagDecide, permission.Target{}).Allow {
		return g, ErrManualNeedsHeadOffice
	}
	own := t.EnteredBy != nil && *t.EnteredBy == d.ReviewerID
	other := false
	if own && owner {
		if other, err = otherApprover(ctx, tx, q, d, employee); err != nil {
			return g, err
		}
	}
	dec := permission.Decide(actor, permission.ActManualFlagDecide, permission.Target{OwnEntry: own, OtherApprover: other})
	if !dec.Allow {
		g.refused.Reason = reasonOf(ErrFourEyes)
		return g, ErrFourEyes
	}
	g.selfReviewed = dec.SelfReviewed
	return g, nil
}

// Check is the decision's gate as a question, in the caller's transaction (M17-29 choice 12): may reviewerID decide the
// pending flag transactionID? nil when gate would let the decision through. A void of a pending flag is its decision, so
// the void asks exactly this -- the same function, with the same refusals (ErrNotReviewable, ErrNotAReviewer,
// ErrSelfReview, ErrManualNeedsHeadOffice, ErrFourEyes, ErrVoided) -- and writes no review row and no refusal trail row.
// mayDecideManual is the matrix's ActManualFlagDecide for the caller, as Decision.MayDecideManual. The caller holds the
// record's decision key (LockPunchDecision).
func Check(ctx context.Context, tx pgx.Tx, tenantID, transactionID, reviewerID uuid.UUID, mayDecideManual bool) error {
	_, err := gate(ctx, tx, store.New(tx), Decision{
		TenantID: tenantID, TransactionID: transactionID, ReviewerID: reviewerID,
		Outcome: Rejected, MayDecideManual: mayDecideManual,
	})
	return err
}

// otherApprover reports whether an eligible approver other than the reviewer exists (ADR 0052 Ç2's narrow
// exception): an owner who can sign in (resolve_admin_owners_by_tenant, 00081 -- a refused owner does not
// count) or an active manager in 'all' mode (unlinked_at unread, R16 -- a refused one counts, the named
// cost) whose login is not linked to the record's person (that one cannot decide this record, so is no
// approver of it -- the card's correction of 2026-12-13). An owner linked to the person stays in the set: an
// owner decides their own record (self_decided). The trigger reads the same set again after the owners'
// lock (00134).
func otherApprover(ctx context.Context, tx pgx.Tx, q *store.Queries, d Decision, person uuid.UUID) (bool, error) {
	owners, err := db.SignInOwners(ctx, tx, d.TenantID)
	if err != nil {
		return false, err
	}
	for _, o := range owners {
		if o != d.ReviewerID {
			return true, nil
		}
	}
	managers, err := q.ListOtherActiveManagers(ctx, store.ListOtherActiveManagersParams{TenantID: d.TenantID, AdminUserID: d.ReviewerID, EmployeeID: person})
	if err != nil {
		return false, fmt.Errorf("read the other approvers: %w", err)
	}
	// Each one's mode through the one scope reader: a business has a handful of managers, and this runs only
	// for an owner deciding a manual record they wrote.
	for _, m := range managers {
		scope, err := adminauth.ReadScope(ctx, tx, d.TenantID, m)
		if err != nil {
			return false, fmt.Errorf("read the other approvers: %w", adminauth.ScopeUnavailable(err))
		}
		if scope.Mode == permission.ModeAll {
			return true, nil
		}
	}
	return false, nil
}

// reasonOf is the refusal row's closed word.
func reasonOf(err error) string {
	switch {
	case errors.Is(err, ErrFourEyes):
		return "own_entry"
	case errors.Is(err, ErrSelfReview):
		return "own_record"
	}
	return ""
}

// trailRefusal writes ONE trail row for a refused attempt at one's own record or own manual entry, in its
// own transaction after the refused one rolled back (ADR 0037 §4). A failure is logged, never swallowed;
// the answer stays the refusal.
func (r *Reviewer) trailRefusal(ctx context.Context, d Decision, detail refusalDetail) {
	err := r.data.WithTenant(ctx, d.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := r.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: d.TenantID, ActorID: &d.ReviewerID, Action: ActionRefused, Target: d.TransactionID.String(), Detail: detail,
		})
		return err
	})
	if err != nil {
		r.log.Error("review: the refused decision's trail row could not be written", "err", err,
			"transaction_id", d.TransactionID, "reviewer_id", d.ReviewerID)
	}
}
