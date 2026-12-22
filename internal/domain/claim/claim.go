// Package claim is the employee's claim of the missing half of a punch and the manager's decision
// on it (M15-16; ADR 0032 Faz C, §C.1–§C.5): "Yesterday you clocked in at 09:12 but there's no
// clock-out. What time did you leave?" on the result screen, and a manual record when a manager
// approves the answer.
//
// 🔴 A CLAIM IS NOT A RECORD (§C.1). Submit writes a punch_claims row and an audit_log row, never a
// transactions row: it moves no hour. Only an approval does, through the ONE writer of manual
// records (internal/domain/manual, its Within variant) -- the same statement narrowing, the same
// person's lock, the same race retry, the same trail row -- plus the decision row and its own trail
// row, in that one transaction. A rejection writes the decision and the trail row. Nothing here
// updates or deletes: both tables are append-only (migration 00068), transactions too (§4.3).
//
// 🔴 EVERY ANSWER ABOUT THE CHAIN IS THE READER'S, NOT THE TAP'S. Whether the anchor still misses
// its half, where the window ends and which two taps show the card are computed from the person's
// stored chain with tap.ClassifyCheckout (chain.go) -- the Go half of tappa_checkout_class, the
// classification the report and the anomaly lists read -- never from Decision.LeftOpen or
// Decision.MissingIn, which say what one tap did when it was decided. They are computed again under
// the person's lock at every Submit and every Decide, and the decision checks the pair it would
// write a second time by classifying it (Chain.Closes), so a window arithmetic error cannot become
// hours on its own.
//
// THE PREFILL IS THE SERVER'S (§C.2, the M15-15 security lens's handover): Submit computes it from
// the anchor's shift and the window under the lock, whatever the form showed, so "default not
// changed" (prefilled_at IS NOT NULL AND claimed_at = prefilled_at) is a statement about the shift,
// never about a value a client posted.
//
// 🔴 SELF-DECISION -- AN HONEST LIMIT, NOT A GUARANTEE (§C.4, G-O1). Decide compares the decider (an
// admin_users id) with the claimant (an employees id), and migration 00068's trigger compares them
// again; the two are separate id spaces, so today the comparison NEVER holds -- one person with a
// manager login and an employee session can approve their own claim. It is written so that M14's
// single identity (ADR 0031) has a line to make true; until then every decision names its decider in
// audit_log, and that is all.
//
// SUSPENSION (ADR 0025, §C.4): Decide is a panel write and belongs in mountWriting's main group,
// where a suspended business is refused; Submit is a tap surface (POST /api/claim, Tap.Mount) and
// does not know suspension. Neither is this package's to enforce -- the routes are M15-17's and
// M15-18's -- and nothing here reads the suspension.
//
// LOGGING: opaque ids, a kind, an outcome. Never the note, a name, an e-mail or a coordinate
// (CLAUDE.md §7, ADR 0032 §C.3).
package claim

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Kind is the missing half a claim names -- migration 00068's punch_claims_kind_is_a_direction.
type Kind string

const (
	// KindIn: "What time did you come in?" -- the anchor is an orphan out ((b) or (c)).
	KindIn Kind = "in"
	// KindOut: "What time did you leave?" -- the anchor is an open in.
	KindOut Kind = "out"
)

// ParseKind reads a kind from the closed list; anything else is refused, never defaulted.
func ParseKind(s string) (Kind, bool) {
	switch k := Kind(s); k {
	case KindIn, KindOut:
		return k, true
	}
	return "", false
}

// direction is the transactions type of the claimed half.
func (k Kind) direction() manual.Direction { return manual.Direction(k) }

// Outcome is a decision's outcome -- migration 00068's punch_claim_decisions_outcome_is_known.
type Outcome string

const (
	Approved Outcome = "approved"
	Rejected Outcome = "rejected"
)

// The audit_log actions (the trail's "<noun>.<past participle>"). One name for both outcomes, with
// the outcome in detail -- internal/domain/review's reasoning: `action LIKE 'claim.%'` is the whole
// answer to "what was claimed and decided here". An approval ALSO writes manual.Action
// (record.entered) for the record it appends: that row is about the record, this one about the claim.
const (
	ActionSubmitted = "claim.submitted"
	ActionDecided   = "claim.decided"
)

// ClaimApprovedNote is the note on the manual record an approval writes: where the record came from,
// in the record itself, for the transactions list and the export. No secret, no free text -- the
// manager's own note is the decision's (punch_claim_decisions.note), stored once.
const ClaimApprovedNote = "approved from the employee's claim"

// The refusals a caller tells apart -- each is a different sentence (§4.6: nothing fails silently).
var (
	// ErrUnknownAnchor: no record with that id of this person's in this tenant (another tenant's,
	// another person's, none) -- one sentinel, the enumeration-oracle collapse manual and review make.
	ErrUnknownAnchor = errors.New("claim: no such record of yours")
	// ErrUnknownClaim: no claim with that id in this tenant.
	ErrUnknownClaim = errors.New("claim: no such claim")
	// ErrAnchorVoided: the record the claim answers was voided (M17-29 choice 5) -- an approval would answer a record that
	// no longer counts. Read under the anchor's 'punch-decision:' key; a rejection stays possible.
	ErrAnchorVoided = errors.New("claim: the record this claim answers was voided")
	// ErrNotActive: the claimant is not active (deactivated -- §C.5 -- or not yet activated): no new
	// claim. A pending claim stays decidable.
	ErrNotActive = errors.New("claim: only an active employee can send a claim")
	// ErrResolved: the anchor no longer misses that half (another record closed it, or it never did,
	// or it has no business day -- Ü-Y2), or the pair an approval would write does not close it.
	// "Already resolved" -- only Reject is left.
	ErrResolved = errors.New("claim: that record no longer misses this half")
	// ErrOutsideWindow: the moment is outside the claim's window (§C.3), or no window exists.
	ErrOutsideWindow = errors.New("claim: that time is outside what can be claimed for this record")
	// ErrExpired: the moment is further back than manual.MaxBackdate (§C.5): no record can be written
	// for it any more; the queue says "expired" and offers Reject.
	ErrExpired = errors.New("claim: that time is too far in the past to be recorded")
	// ErrAlreadySent: this record already carries a claim (23505 punch_claims_one_per_anchor). The
	// handler answers it with the "Sent" screen, never a 500 (§C.5).
	ErrAlreadySent = errors.New("claim: a claim for this record was already sent")
	// ErrStillOpen: the check-in is still the person's open one and the next tap would close it
	// (M16-43, ADR 0050 (i), Y1) -- "not yet", never a refusal of the record. Only the app's list
	// can reach it: the browser's card shows only after a later record.
	ErrStillOpen = errors.New("claim: that check-in is still open; the next tap closes it")
	// ErrAlreadyDecided: the claim already carries a decision (ADR 0009: final).
	ErrAlreadyDecided = errors.New("claim: already decided")
	// ErrSelfDecision: the decider is the claimant -- their panel login is linked to the claimant's
	// employee row (ADR 0037, M17-49's link) and they are not an owner; an approval and a rejection alike.
	// Nothing is written; the refused attempt leaves one trail row (ActionDecideRefused).
	ErrSelfDecision = errors.New("claim: a claim cannot be decided by its claimant")
	// ErrApprovalNeedsHeadOffice: an approval is head office's -- an owner or a manager of the whole
	// business (ADR 0052 open topic 17 -> (a), the user's decision of 2026-12-09). A branch manager
	// rejects or leaves the claim to head office; their approval POST is refused and nothing is written
	// (00134: claim_approval_needs_head_office; the approval's manual row: 00133's manual_record_ok_writer).
	ErrApprovalNeedsHeadOffice = errors.New("claim: only an owner or a manager of the whole business approves a claim")

	// ErrNeedsConfirmation: the approval's moment is outside the shift's band, or there is no shift
	// (§C.4, K3, G-Y1): nothing was written; the decision must be posted again with this assessment's Confirmation.
	ErrNeedsConfirmation = errors.New("claim: this approval needs the confirmation step")
	// ErrPartnershipEnded: the anchor was taken at a holding peer's venue and that partnership has
	// ended (or the venue is no longer the peer's): the approval's record cannot be filed there and
	// nothing was written (manual's strict site gate, ADR 0027 §6). Only Reject is left. It replaces
	// manual.ErrVenue on this path, whose sentence ("no home venue; choose the venue") is a manager's
	// form instruction that does not fit a claim.
	ErrPartnershipEnded = errors.New("claim: the partnership the record was taken in has ended")
	// ErrNoVenue: the anchor names no venue (a plaque on no wall) and the person has no home venue,
	// so the approval's record has nowhere to be filed; nothing was written.
	ErrNoVenue = errors.New("claim: there is no venue to file the answer at")
	// ErrRefused: the database refused the row (a trigger of migration 00068). The domain's checks
	// make it unreachable; it is a 500's sentence, not a manager's.
	ErrRefused = errors.New("claim: the database refused the row")
)

// errChainTooLong: the chain read reached its row limit. A truncated chain is not judged.
var errChainTooLong = errors.New("claim: the person's chain around the record is longer than this read allows")

// chainRowLimit bounds ListPunchClaimChain. A read spans about two business days of one person; a
// person taps at most once a minute past the debounce, and the limit is far above any real day.
const chainRowLimit = 1000

// chainBefore is how far before the anchor (or the tap) the chain read reaches: a business day is at
// most 26 hours long (the M15-03 property test), so the anchor's day start and the 18 hours before
// it -- every bound the window and the classification read -- are inside it; the record right before
// the range comes with it (ListPunchClaimChain's before_range row).
const chainBefore = 27 * time.Hour

// Database is the slice of *db.DB this package needs, declared at the consumer (§7).
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Trail is the slice of internal/audit this package needs: RecordTx, because a claim and its trail
// row are one act -- manual.Trail's reasoning.
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// Recorder is the slice of internal/domain/manual a decision needs: the person's transaction (lock,
// race retry) with the manual record's write inside it.
type Recorder interface {
	// WithinWeeks is manual.Recorder.WithinWeeks: the unit keys of weeks first (M17-31), then first (an approval's anchor
	// key, M17-29), then the person's lock.
	WithinWeeks(ctx context.Context, tenantID, employeeID uuid.UUID, weeks manual.WeeksOf, first func(ctx context.Context, tx pgx.Tx) error, fn manual.TxFunc) error
}

// Service submits and decides claims. Dependencies are struct fields (§7).
type Service struct {
	data  Database
	trail Trail
	rec   Recorder
	log   *slog.Logger
	// businessDayFrom is the business-day switch (config.BusinessDayFrom, ADR 0032 §A.8): the
	// person's cutoff applies through tap.SwitchedDayCutoff -- the one gate -- at the server's now.
	businessDayFrom *time.Time
	// now is injectable for tests only.
	now func() time.Time
	// afterCheck is injectable for tests only: it runs inside Submit's and Decide's transaction
	// after every check and before the first write -- the one place a test can hold a claim or a
	// decision whose checks passed while somebody else acts on the person.
	afterCheck func()
	// widen is injectable for tests only (M15-19, ORTA-1): it replaces the window the DECISION judges
	// with a wider one, so a test can hand Decide an instant the window admits and the classification
	// refuses -- the only way to show that the second check (Chain.Closes) refuses on its own, since a
	// correct WindowOf never admits such an instant. Production leaves it nil; Submit and Offer never
	// read it.
	widen func(Window) Window
	// parity is the parity release switch (UseParity); only parityFor calls it.
	parity func(uuid.UUID) bool
}

// windowOf is the decision's window: Chain.WindowOf, widened only by a test (widen).
func (s *Service) windowOf(c Chain, i int, cutoff *tap.DayCutoff, now time.Time) (Window, bool) {
	w, ok := c.WindowOf(i, cutoff, now)
	if ok && s.widen != nil {
		w = s.widen(w)
	}
	return w, ok
}

// New wires a Service. A nil database, trail or recorder is refused: a claim service that could
// not write its trail would leave claims nobody can account for.
func New(data Database, trail Trail, rec Recorder, businessDayFrom *time.Time, log *slog.Logger) (*Service, error) {
	switch {
	case data == nil:
		return nil, errors.New("claim: nil database")
	case trail == nil:
		return nil, errors.New("claim: nil audit trail")
	case rec == nil:
		return nil, errors.New("claim: nil manual recorder")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{data: data, trail: trail, rec: rec, log: log, businessDayFrom: businessDayFrom}, nil
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// person is what a claim reads about the person: their lifecycle and their business day.
type person struct {
	status string
	zone   string
	cutoff *tap.DayCutoff
}

// readPerson reads the person through GetEmployeeForTap -- the tap's own read of the status, the
// zone and the resolved cutoff -- and gates the cutoff through the switch at now.
func (s *Service) readPerson(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, now time.Time) (person, error) {
	emp, err := q.GetEmployeeForTap(ctx, store.GetEmployeeForTapParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return person{}, err
	}
	p := person{status: emp.Status, zone: emp.TenantTimezone}
	// The tap's own resolver (internal/domain/dayread, M17-28), read around now over the claim's
	// span: an anchor's frozen start is a past day's, so the claim reads a year back (dayread.Claim).
	p.cutoff, err = dayread.Cutoff(ctx, q, tenantID, employeeID, emp.TenantTimezone, s.businessDayFrom, now, now, dayread.Claim)
	if err != nil {
		return person{}, err
	}
	return p, nil
}

// anchorRecord is GetPunchClaimAnchor's row in domain terms.
type anchorRecord struct {
	id        uuid.UUID
	direction *tap.Type
	channel   tap.Channel
	// source is who chose the anchor's direction, read through tap.RecordedDirectionSource (ADR 0032
	// §B.4's one reader rule); sourceKnown is its ok -- false on a manual row (whatever is stored
	// there is not believed) and on an unknown value.
	source         tap.DirectionSource
	sourceKnown    bool
	at             time.Time
	dayStart       *time.Time
	practice       bool
	locationID     *uuid.UUID
	siteLocationID *uuid.UUID
	shift          *tap.Shift
}

func (s *Service) readAnchor(ctx context.Context, q *store.Queries, tenantID, employeeID, id uuid.UUID, zone string) (anchorRecord, error) {
	row, err := q.GetPunchClaimAnchor(ctx, store.GetPunchClaimAnchorParams{TenantID: tenantID, ID: id, EmployeeID: employeeID})
	if err != nil {
		return anchorRecord{}, err
	}
	return anchorOf(row, zone), nil
}

// chosen reports whether the person chose the anchor's direction -- the one reading the queue's mark
// and the step rule share (WithAnchorChosen).
func (a anchorRecord) chosen() bool { return a.sourceKnown && a.source == tap.DirectionEmployee }

// anchorOf maps the row. The direction's source goes through tap.RecordedDirectionSource and
// nowhere else (M15-18, the card's step 4): the stored column is never compared raw, so a manual
// row carrying 'employee' (no code path writes one; the schema does not refuse it) is no mark.
func anchorOf(row store.GetPunchClaimAnchorRow, zone string) anchorRecord {
	a := anchorRecord{id: row.ID, channel: tap.Channel(row.Channel), at: row.OccurredAt, dayStart: row.BusinessDayStart,
		practice: row.Practice, locationID: row.LocationID, siteLocationID: row.SiteLocationID,
		shift: shiftOf(row.ShiftStart, row.ShiftEnd, row.ShiftOvernight, zone)}
	if row.Type != nil {
		d := tap.Type(*row.Type)
		a.direction = &d
	}
	a.source, a.sourceKnown = tap.RecordedDirectionSource(a.channel, a.direction, (*tap.DirectionSource)(row.DirectionSource))
	return a
}

// shiftOf is internal/domain/checkin's shiftOf: a stored shift in the domain shape, nil without one.
func shiftOf(start, end pgtype.Time, overnight bool, zone string) *tap.Shift {
	if !start.Valid || !end.Valid {
		return nil
	}
	return &tap.Shift{
		Start:     time.Duration(start.Microseconds) * time.Microsecond,
		End:       time.Duration(end.Microseconds) * time.Microsecond,
		Overnight: overnight,
		Timezone:  zone,
	}
}

// readChain reads the person's chain in [from, to] and the record right before it, of the records the view shows:
// every judgement reads the whole business's (permission.ViewAll); only a branch's claim focus reads its own (M17-04
// audit round 5: the neighbours it draws).
func readChain(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, from, to time.Time, view permission.View) (Chain, error) {
	rows, err := q.ListPunchClaimChain(ctx, store.ListPunchClaimChainParams{
		TenantID: tenantID, EmployeeID: employeeID, FromAt: from, ToAt: to, RowLimit: chainRowLimit,
		ScopeAll: view.All(), ScopeLocations: view.Locations(),
	})
	if err != nil {
		return Chain{}, fmt.Errorf("read the chain: %w", err)
	}
	complete, inRange := true, 0
	events := make([]Event, 0, len(rows))
	for _, r := range rows {
		if r.BeforeRange {
			complete = false
		} else {
			inRange++
		}
		if r.Type == nil {
			continue // the statement selects directed rows only; a NULL here is no event
		}
		events = append(events, Event{ID: r.ID, Direction: tap.Type(*r.Type), At: r.OccurredAt, WrittenAt: r.CreatedAt,
			DayStart: r.BusinessDayStart, Channel: tap.Channel(r.Channel)})
	}
	if inRange >= chainRowLimit {
		return Chain{}, errChainTooLong
	}
	return NewChain(events, complete), nil
}

// chainAround is the chain a claim on the record at `at` is judged on: the anchor's business day and
// the 18 hours on either side (WindowOf and Closes read nothing further).
func chainAround(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, at time.Time, view permission.View) (Chain, error) {
	return readChain(ctx, q, tenantID, employeeID, at.Add(-chainBefore), at.Add(tap.StaleOpenIn), view)
}

// pgCode is the SQLSTATE and constraint of a database error, or "".
func pgCode(err error) (code, constraint, message string) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code, pg.ConstraintName, pg.Message
	}
	return "", "", ""
}

// rfc3339 renders an instant for an audit detail: UTC, seconds.
func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// parityBefore is how far before the earliest record a parity read reaches: the anchor of a card lies at most a
// business day and K4's T1 before the tap, and the engine needs the 24 hours before the anchor's day (M17-27's widened
// read). A business day under dated cutoffs is under 48 hours (one day may open at 00:00 and the next at 23:59), so
// four days hold the common case; a day the read does not cover is said (ParityDays.covered), never judged.
const parityBefore = 4 * 24 * time.Hour

// parityAhead is how far past now a parity read reaches: a tap's declared instant may run a little ahead of the
// server's clock (the freshness guardrail's skew), and such a record is in the set.
const parityAhead = time.Hour

// UseParity hands the service the parity release switch (M17-33 choice 1; ADR 0053 §2.6): cmd/tappa's wiring passes
// config.ParitySwitch.On. Nil -- tests, and every business until a switch is on -- is the chain for all.
func (s *Service) UseParity(on func(uuid.UUID) bool) { s.parity = on }

// parityFor is the one question (choice 1): does this business judge its claims on the parity day? Asked by the four
// entry points (Offer, Open, Submit and evaluate) and nowhere else; the switch field has no other caller
// (TestParityKey_TheClaimAsksInTheFourEntryPoints).
func (s *Service) parityFor(tenantID uuid.UUID) bool {
	return s.parity != nil && s.parity(tenantID)
}

// readParity is the claim's one parity read (Q101 (a)): the person's countable records from `from` up to now, in the
// caller's transaction -- under the person's lock at Submit and Decide, as the chain is read. The set is Q107 (b)'s
// (ledger.ClaimClass, FD-10's named variant), the statement M17-32's (ListCountablePunches: no voided, no practice, no undirected record), the view
// the whole business's: every judgement reads it all (permission.ViewAll). A person with no resolvable cutoff gives a
// set whose every record misses nothing.
//
// THE DAY IS THE REPORT'S (gate 8, M17-37): each record's business day is read through ledger.ParityCutoffs -- the
// single path's own function, M17-28's dated resolver day by day over the read's dates -- never the one cutoff
// readPerson resolved at now. A person whose cutoff changed inside the read would otherwise see a claim on a day the
// report does not draw. readPerson's cutoff stays the gate: nil (the business-day switch off, or no day today) is no
// day at all, as before; a read error fails the claim, never a guessed day.
func readParity(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, from, now time.Time, p person) (ParityDays, error) {
	unscoped := permission.ViewAll()
	rows, err := q.ListCountablePunches(ctx, store.ListCountablePunchesParams{
		TenantID: tenantID, FromAt: from, UntilAt: now.Add(parityAhead), EmployeeIds: []uuid.UUID{employeeID},
		ScopeAll: unscoped.All(), ScopeLocations: unscoped.Locations(), RowLimit: chainRowLimit + 1,
	})
	if err != nil {
		return ParityDays{}, fmt.Errorf("read the parity day: %w", err)
	}
	if len(rows) > chainRowLimit {
		return ParityDays{}, errChainTooLong
	}
	events := make([]Event, 0, len(rows))
	for _, r := range rows {
		review := ""
		if r.ReviewOutcome != nil {
			review = *r.ReviewOutcome
		}
		if r.Type == nil || ledger.ClaimClass(r.Verdict, review) != parity.Counted {
			continue
		}
		events = append(events, Event{ID: r.ID, Direction: tap.Type(*r.Type), At: r.OccurredAt, WrittenAt: r.CreatedAt,
			DayStart: r.BusinessDayStart, Channel: tap.Channel(r.Channel)})
	}
	var (
		zone   *time.Location
		cutoff workweek.CutoffOf
	)
	if p.cutoff != nil {
		if loc, err := time.LoadLocation(p.zone); p.zone != "" && err == nil {
			rng := workweek.Range{From: workweek.DateIn(from, loc), Through: workweek.DateIn(now.Add(parityAhead), loc)}
			days, err := ledger.ParityCutoffs(ctx, q, tenantID, []uuid.UUID{employeeID}, rng)
			if err != nil {
				return ParityDays{}, fmt.Errorf("read the parity day's cutoffs: %w", err)
			}
			zone, cutoff = loc, days[employeeID]
		}
	}
	return NewParityDays(events, zone, cutoff, from), nil
}
