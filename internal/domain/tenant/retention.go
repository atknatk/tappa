package tenant

// retention.go -- Q13 step S7 (docs/plan/open-questions.md Q13; the coordinator's S7 brief, U6/U7, 2026-12-26): the
// owner's "anonymise people past retention". Every archived person whose last working day is more than the retention
// period ago is anonymised through the card's own write (anonymise.go's anonymisePerson): the same five statements
// (the employee row, the personal row, the old bonds, the app password and its links -- S6b), the same per-person trail
// row -- reused, not re-implemented. So the same guarantees hold (CLAUDE.md section 4.3, U4, U5): transactions,
// punch_events, site_punches, the leave records and their steps are not read for a value and never written;
// admin_users is not touched; no time or leave record is deleted (the app password and link rows are, as on the card).
//
// 🔴 THE EMPLOYER DECIDES (U6 (a)): the owner's press (AnonymisePastRetention). The period is the deployment's
// (config.Retention, TAPPA_RETENTION_DAYS) and arrives as the caller's afterDays; nothing here names one. A day count
// below one is refused: "off" read as zero days would reach everyone already archived (retentionread_scan_test's
// reason, and its belt here).
//
// 🔴 THE AUTOMATIC JOB (U6 (b), option A, coordinator 2026-12-27): RetentionJobBusiness, run by cmd/tappa only for the
// businesses an operator named in TAPPA_RETENTION_AUTO_TENANTS and only while the period is set
// (config.RetentionJob). It writes WITHOUT an actor: no mark, no new actor source, no migration. That is why it never
// picks a row linked to a panel sign-in (LockRetentionBatch, include_linked false): clearing a link needs an owner's
// mark (00135) and refuses any source marker, so those rows wait for the owner's press and the job's summary counts
// them. Everything else is the press's path: the same eligibility, the same per-person write, the same batches. A
// SUSPENDED business (ADR 0025, tenants.suspended_at) is skipped, read in each batch's own transaction as /v1's
// checkpoint reads it (WriteSuspension), as the owner's press is refused by the panel's suspension gate: nothing is
// taken while it is suspended, and the first run after the suspension is lifted catches up.
//
// 🔴 UNDATED ARCHIVES ARE NEVER REACHED (U7): a person with no termination_date (archived before 00137) is counted apart
// for the page's sentence and is anonymised one by one from the card (Staff.Anonymise) -- no date is inferred.
//
// "TODAY" is the business's own date: workweek.DateIn(now, tenants.timezone), the cutoff that date minus afterDays, and
// an eligible person's termination_date is before the cutoff ("termination_date + days < today"; the dry run's
// left_people, retention.sql). A zone the runtime cannot load is a refusal, never UTC: a destructive step does not
// guess its day.
//
// THE CONFIRMATION is the owner typing the number of people the page showed. It is compared, in the transaction, with
// the count read there: a page whose number changed (someone archived, unarchived or anonymised meanwhile) is refused
// and nothing is written; a swap that keeps the number (one archived, another unarchived) is not seen -- the owner
// confirms a number, not people. 🔴 THE COUNT IS READ AFTER THE LOCK, never before it (security review, 2026-12-27):
// under READ COMMITTED a count read first and a lock taken by a second statement could take a row that became eligible
// between the two, outside the count compared. Locked first, every taken row is in the count that follows (it cannot
// change under the lock), so the press takes no row the compared count left out.
//
// BATCHES AND LOCKS: one press is one transaction of at most RetentionBatch people (LockRetentionBatch: id order, FOR
// NO KEY UPDATE, SKIP LOCKED), then the page says how many remain. "Remaining" is the count after the lock minus the
// people taken, as this transaction sees it: rows another transaction holds at that moment are in it, so it is an
// upper bound of what is left once that one commits (a re-read in this transaction after the writes would give the
// same figure). The order inside is the card's: the actor's mark
// first (00135's owner arm reads it when a linked row's link is cleared), then the employee rows, and only then
// admin_users by a plain read (ADR 0052's M17-50 note (c)). A deadlock is retried as the card's step retries it.
//
// THE TRAIL: each person's own row (ActionEmployeeAnonymised, with Trigger RetentionTriggerOwner), and ONE summary row
// per press (ActionRetentionAnonymised) holding counts only -- no name, no id of a person (CLAUDE.md section 7, ADR
// 0052 K6). Logs: ids and counts; the job's: a business's position in the operator's list and counts, never an id.
//
// NOT CLOSED BY DESIGN: deleting the nameless records when the period ends is the lawyer's question (Q13). This step
// writes no deletion and adds no constraint or trigger that would refuse one; its marker is 00181's anonymised_at.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// RetentionBatch is the most people one press anonymises: one transaction holds that many employee row locks and
// writes about ten statements each. The rest wait for the next press; the page says how many.
const RetentionBatch = 100

// ActionRetentionAnonymised is the press's summary trail row: counts only.
const ActionRetentionAnonymised = "employees.retention_anonymised"

// RetentionTriggerOwner names the owner's press on each person's trail row (anonymiseDetail.Trigger) and on the summary.
const RetentionTriggerOwner = "retention_owner"

// RetentionTriggerJob names the automatic job's batch on each person's trail row and on the summary; both rows carry no
// actor.
const RetentionTriggerJob = "retention_job"

// retentionAttempts bounds the 40P01 retry, as the card's step does.
const retentionAttempts = anonymiseAttempts

var (
	// ErrRetentionPeriod: the day count is below one or past the switch's ceiling. A programming error: the panel
	// offers the step only while the period is set.
	ErrRetentionPeriod = errors.New("tenant: the retention period is not a valid day count")
	// ErrRetentionZone: the business's zone cannot be loaded, so its "today" is unknown. Nothing was written.
	ErrRetentionZone = errors.New("tenant: the business's time zone cannot be read")
	// ErrRetentionNobody: nobody is past the period. Nothing was written.
	ErrRetentionNobody = errors.New("tenant: nobody is past the retention period")
	// ErrRetentionCountMismatch: the typed number is not the number of people past the period now. Nothing was written.
	ErrRetentionCountMismatch = errors.New("tenant: the confirmation does not match the number of people")
	// ErrRetentionBusy: every eligible row is held by another transaction (a second press in flight). Nothing was
	// written.
	ErrRetentionBusy = errors.New("tenant: the people past retention are being anonymised by another request")
)

// RetentionReach is the page's facts: how many people the period has reached, how many archived people are undated
// and left out, and the facts behind the two conditional costs (AnonymiseCosts' sentences, over the eligible set).
type RetentionReach struct {
	Eligible       int64
	Undated        int64
	AtPartnerSites bool
	InFeed         bool
	EverConnected  bool
}

// Connected is the connected-system sentence's condition (AnonymiseCosts.Connected's rule).
func (r RetentionReach) Connected() bool { return r.EverConnected || r.InFeed }

// RetentionCommand is one press.
type RetentionCommand struct {
	TenantID uuid.UUID
	// ActorID is the admin of the verified panel session; Actor is the same admin (adminauth.Actor in production).
	ActorID uuid.UUID
	Actor   CardActor
	// AfterDays is the configured period (config.Retention); at least one.
	AfterDays int
	// ConfirmCount is what the owner typed: the number of people the page showed.
	ConfirmCount string
	// Placeholder is the card's fixed name (pages.AnonymisedName).
	Placeholder string
}

// RetentionDone is what one press did: how many people it anonymised, how many past the period remain for the next
// press, and how many undated archives it left out.
type RetentionDone struct {
	Anonymised int
	Remaining  int64
	Undated    int64
}

// retentionDetail is the summary trail row's payload: counts and the fixed trigger word, never a person.
type retentionDetail struct {
	Trigger    string `json:"trigger"`
	Anonymised int    `json:"anonymised"`
	Remaining  int64  `json:"remaining"`
	Undated    int64  `json:"undated_left_out"`
	// The batch's app passwords and password links removed (S6b's deletes, summed over its people): counts only.
	StaffPasswordsRemoved     int `json:"staff_passwords_removed"`
	StaffPasswordLinksRemoved int `json:"staff_password_links_removed"`
}

// RetentionJobDone is what one batch of the automatic job did: how many people it anonymised, how many past the period
// remain (the linked ones among them, left for the owner's press), and how many undated archives it left out. A batch
// that found no row it could take (nobody, only linked rows, or every row held by another replica) is the zero value
// with Remaining, LinkedLeftOut and Undated as read, and it wrote nothing.
type RetentionJobDone struct {
	Anonymised    int
	Remaining     int64
	LinkedLeftOut int64
	Undated       int64
	// Suspended: the business is suspended; nothing was read past that or written.
	Suspended bool
}

// RetentionJobRun is one run of the job for one business: its batches, how many people they took, and the last
// batch's counts. Suspended: a batch found the business suspended and the run stopped there -- at the first batch it
// took nobody; later (a suspension during the run) Batches and Anonymised are what the run took before it.
type RetentionJobRun struct {
	Batches       int
	Anonymised    int
	Remaining     int64
	LinkedLeftOut int64
	Undated       int64
	Suspended     bool
}

// RetentionJobMaxBatches bounds one run for one business: at most this many batches of RetentionBatch people. The rest
// wait for the next run.
const RetentionJobMaxBatches = 50

// retentionJobDetail is the job's summary row: counts and the fixed trigger word, never a person.
type retentionJobDetail struct {
	Trigger                   string `json:"trigger"`
	Anonymised                int    `json:"anonymised"`
	Remaining                 int64  `json:"remaining"`
	Linked                    int64  `json:"linked_left_out"`
	Undated                   int64  `json:"undated_left_out"`
	StaffPasswordsRemoved     int    `json:"staff_passwords_removed"`
	StaffPasswordLinksRemoved int    `json:"staff_password_links_removed"`
}

// validRetentionDays is the switch's range: [1, 36500] (config.RetentionDaysMax; not imported -- a figure, not a rule).
func validRetentionDays(d int) bool { return d >= 1 && d <= 36500 }

// remainingAfter is the count after the lock minus the people taken, never below zero.
func remainingAfter(eligible int64, taken int) int64 {
	if r := eligible - int64(taken); r > 0 {
		return r
	}
	return 0
}

// RetentionReach reads the page's facts for a period of afterDays, in one transaction. A failed read is an error,
// never "nobody": the page does not guess a count.
func (s *Staff) RetentionReach(ctx context.Context, tenantID uuid.UUID, afterDays int) (RetentionReach, error) {
	if tenantID == uuid.Nil {
		return RetentionReach{}, errors.New("tenant: tenant id is required")
	}
	if !validRetentionDays(afterDays) {
		return RetentionReach{}, ErrRetentionPeriod
	}
	var out RetentionReach
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		cutoff, err := s.retentionCutoff(ctx, q, tenantID, afterDays)
		if err != nil {
			return err
		}
		n, err := q.CountRetentionEligible(ctx, store.CountRetentionEligibleParams{TenantID: tenantID, Cutoff: cutoff})
		if err != nil {
			return fmt.Errorf("count the people past retention: %w", err)
		}
		ever, err := q.GetTenantEverConnected(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the connected systems: %w", err)
		}
		out = RetentionReach{Eligible: n.Eligible, Undated: n.Undated, AtPartnerSites: n.AtPartnerSites, InFeed: n.InFeed,
			EverConnected: ever}
		return nil
	})
	if err != nil {
		return RetentionReach{}, wrap("retention reach", err)
	}
	return out, nil
}

// AnonymisePastRetention runs one press (see the file's head), retrying a deadlock as the card's step does.
func (s *Staff) AnonymisePastRetention(ctx context.Context, c RetentionCommand) (RetentionDone, error) {
	if c.TenantID == uuid.Nil || c.ActorID == uuid.Nil {
		return RetentionDone{}, errors.New("tenant: tenant and actor ids are required")
	}
	if err := unitActor(c.Actor, c.TenantID, c.ActorID); err != nil {
		return RetentionDone{}, err
	}
	if !validRetentionDays(c.AfterDays) {
		return RetentionDone{}, ErrRetentionPeriod
	}
	if !validPlaceholder(c.Placeholder) {
		return RetentionDone{}, ErrAnonymisePlaceholder
	}
	typed, ok := parseCount(c.ConfirmCount)
	if !ok {
		return RetentionDone{}, ErrRetentionCountMismatch
	}
	var (
		out RetentionDone
		err error
	)
	for attempt := 1; ; attempt++ {
		out, err = s.retentionOnce(ctx, c, typed)
		if !isDeadlock(err) || attempt == retentionAttempts {
			break
		}
		s.log.Warn("retention anonymisation deadlocked; retrying", "tenant_id", c.TenantID, "attempt", attempt)
	}
	if err != nil {
		return RetentionDone{}, wrap("anonymise past retention", err)
	}
	// Ids and counts only (section 7).
	s.log.Info("people past retention anonymised", "tenant_id", c.TenantID, "actor_id", c.ActorID,
		"anonymised", out.Anonymised, "remaining", out.Remaining, "undated_left_out", out.Undated)
	return out, nil
}

func (s *Staff) retentionOnce(ctx context.Context, c RetentionCommand, typed int64) (RetentionDone, error) {
	var out RetentionDone
	err := s.data.WithTenant(ctx, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		// THE ACTOR FIRST: 00135's owner arm reads the mark when a linked row's link is cleared.
		if err := c.Actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		q := store.New(tx)
		cutoff, err := s.retentionCutoff(ctx, q, c.TenantID, c.AfterDays)
		if err != nil {
			return err
		}
		// The employee rows first, in id order (LockRetentionBatch) -- before the count, and before any read of
		// admin_users.
		ids, err := q.LockRetentionBatch(ctx, store.LockRetentionBatchParams{
			TenantID: c.TenantID, Cutoff: cutoff, IncludeLinked: true, BatchSize: RetentionBatch,
		})
		if err != nil {
			return fmt.Errorf("lock the people past retention: %w", err)
		}
		if s.afterRetentionLock != nil {
			s.afterRetentionLock(ctx)
		}
		// AFTER the lock (the file's head): every taken row is in this count.
		n, err := q.CountRetentionEligible(ctx, store.CountRetentionEligibleParams{TenantID: c.TenantID, Cutoff: cutoff})
		if err != nil {
			return fmt.Errorf("count the people past retention: %w", err)
		}
		switch {
		case n.Eligible == 0:
			return ErrRetentionNobody
		case n.Eligible != typed:
			return ErrRetentionCountMismatch
		case len(ids) == 0:
			return ErrRetentionBusy
		}
		actor, err := q.GetLinkMember(ctx, store.GetLinkMemberParams{TenantID: c.TenantID, ID: c.ActorID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAnonymiseNotPermitted
		}
		if err != nil {
			return fmt.Errorf("read the actor: %w", err)
		}
		if actor.Role != "owner" || actor.Status != "active" {
			return ErrAnonymiseNotPermitted
		}
		var passwords, links int
		for _, id := range ids {
			// The card's rule for each person (ADR 0037, M17-49): an active owner passes; the row is already locked.
			if err := refuseOwnLinkedRow(ctx, q, c.TenantID, c.ActorID, id); err != nil {
				return err
			}
			one, err := s.anonymisePerson(ctx, tx, q, c.TenantID, id, &c.ActorID, c.Placeholder, RetentionTriggerOwner)
			if err != nil {
				return err
			}
			passwords, links = passwords+one.Bonds.StaffAppSignIns, links+one.Bonds.StaffAppLinks
		}
		out = RetentionDone{Anonymised: len(ids), Remaining: remainingAfter(n.Eligible, len(ids)), Undated: n.Undated}
		// The summary shares the press's fate: counts only.
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: c.TenantID,
			ActorID:  &c.ActorID,
			Action:   ActionRetentionAnonymised,
			Detail: retentionDetail{Trigger: RetentionTriggerOwner, Anonymised: out.Anonymised, Remaining: out.Remaining,
				Undated: out.Undated, StaffPasswordsRemoved: passwords, StaffPasswordLinksRemoved: links},
		})
		return err
	})
	return out, err
}

// RetentionJobBusiness is one run of the automatic job for one business: batch after batch (RetentionJobBatch) until a
// batch finds the business suspended, comes back short of a full one (nothing more it may take now), fails, or the run
// has done maxBatches. entry is the business's position in the operator's list, for the log alone. On a failure the
// run so far is returned beside the error; the batch that failed wrote nothing.
func (s *Staff) RetentionJobBusiness(ctx context.Context, tenantID uuid.UUID, afterDays int, placeholder string, entry,
	maxBatches int) (RetentionJobRun, error) {
	var run RetentionJobRun
	if maxBatches < 1 {
		return run, errors.New("tenant: the retention job's batch bound is below one")
	}
	for run.Batches < maxBatches {
		if err := ctx.Err(); err != nil {
			return run, err
		}
		done, err := s.RetentionJobBatch(ctx, tenantID, afterDays, placeholder, entry)
		if err != nil {
			return run, err
		}
		if done.Suspended {
			run.Suspended = true
			return run, nil
		}
		run.Batches++
		run.Anonymised += done.Anonymised
		run.Remaining, run.LinkedLeftOut, run.Undated = done.Remaining, done.LinkedLeftOut, done.Undated
		if done.Anonymised < RetentionBatch {
			break
		}
	}
	return run, nil
}

// RetentionJobBatch is one batch of the automatic job for one business: one transaction of at most RetentionBatch
// unlinked people past the period, each anonymised by the card's own write (trigger RetentionTriggerJob, no actor), and
// one summary row of counts. It takes no mark: the caller is the deployment, not a person. A suspended business is read
// first, in the batch's own transaction, and nothing more is done (Suspended). Rows another transaction holds are
// skipped (SKIP LOCKED), and a row another replica anonymised meanwhile no longer matches the predicate, so two replicas
// running at once never take one person twice. A deadlock is retried as the press retries it; the log names the
// business by entry, its position in the operator's list, never by id.
func (s *Staff) RetentionJobBatch(ctx context.Context, tenantID uuid.UUID, afterDays int, placeholder string, entry int) (RetentionJobDone, error) {
	if tenantID == uuid.Nil {
		return RetentionJobDone{}, errors.New("tenant: tenant id is required")
	}
	if !validRetentionDays(afterDays) {
		return RetentionJobDone{}, ErrRetentionPeriod
	}
	if !validPlaceholder(placeholder) {
		return RetentionJobDone{}, ErrAnonymisePlaceholder
	}
	var (
		out RetentionJobDone
		err error
	)
	for attempt := 1; ; attempt++ {
		out, err = s.retentionJobOnce(ctx, tenantID, afterDays, placeholder)
		if !isDeadlock(err) || attempt == retentionAttempts {
			break
		}
		s.log.Warn("retention job deadlocked; retrying", "entry", entry, "attempt", attempt)
	}
	if err != nil {
		return RetentionJobDone{}, wrap("retention job", err)
	}
	return out, nil
}

func (s *Staff) retentionJobOnce(ctx context.Context, tenantID uuid.UUID, afterDays int, placeholder string) (RetentionJobDone, error) {
	var out RetentionJobDone
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		// A suspended business first: nothing is read past it, nothing is written (ADR 0025).
		suspended, err := (WriteSuspension{}).Suspended(ctx, tx, tenantID)
		if err != nil {
			return err
		}
		if suspended {
			out.Suspended = true
			return nil
		}
		q := store.New(tx)
		cutoff, err := s.retentionCutoff(ctx, q, tenantID, afterDays)
		if err != nil {
			return err
		}
		// Never a linked row: the job has no owner's mark for 00135. The lock before the count, as the press's.
		ids, err := q.LockRetentionBatch(ctx, store.LockRetentionBatchParams{
			TenantID: tenantID, Cutoff: cutoff, IncludeLinked: false, BatchSize: RetentionBatch,
		})
		if err != nil {
			return fmt.Errorf("lock the people past retention: %w", err)
		}
		if s.afterRetentionLock != nil {
			s.afterRetentionLock(ctx)
		}
		n, err := q.CountRetentionEligible(ctx, store.CountRetentionEligibleParams{TenantID: tenantID, Cutoff: cutoff})
		if err != nil {
			return fmt.Errorf("count the people past retention: %w", err)
		}
		out = RetentionJobDone{Remaining: n.Eligible, LinkedLeftOut: n.Linked, Undated: n.Undated}
		if len(ids) == 0 {
			return nil
		}
		var passwords, links int
		for _, id := range ids {
			one, err := s.anonymisePerson(ctx, tx, q, tenantID, id, nil, placeholder, RetentionTriggerJob)
			if err != nil {
				return err
			}
			passwords, links = passwords+one.Bonds.StaffAppSignIns, links+one.Bonds.StaffAppLinks
		}
		out.Anonymised = len(ids)
		out.Remaining = remainingAfter(n.Eligible, len(ids))
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID,
			Action:   ActionRetentionAnonymised,
			Detail: retentionJobDetail{Trigger: RetentionTriggerJob, Anonymised: out.Anonymised, Remaining: out.Remaining,
				Linked: out.LinkedLeftOut, Undated: out.Undated, StaffPasswordsRemoved: passwords, StaffPasswordLinksRemoved: links},
		})
		return err
	})
	if err != nil {
		return RetentionJobDone{}, err
	}
	return out, nil
}

// retentionCutoff is the business's own date today minus afterDays, as the driver carries a DATE.
func (s *Staff) retentionCutoff(ctx context.Context, q *store.Queries, tenantID uuid.UUID, afterDays int) (pgtype.Date, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.Date{}, ErrRetentionZone
	}
	if err != nil {
		return pgtype.Date{}, fmt.Errorf("read the business's zone: %w", err)
	}
	loc, err := retentionZone(clock.Timezone)
	if err != nil {
		return pgtype.Date{}, err
	}
	return pgDay(workweek.DateIn(s.now(), loc).AddDays(-afterDays)), nil
}

// retentionZone loads a business's zone for the retention step, refusing what card.go's zoneOf turns into UTC.
func retentionZone(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, ErrRetentionZone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRetentionZone, err)
	}
	return loc, nil
}

// parseCount reads the typed number: ASCII digits only (blanks around it trimmed), no sign, at most nine digits.
func parseCount(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}
