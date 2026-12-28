package claim

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Decision is what a manager posted on one claim, after the handler validated it (§7).
type Decision struct {
	TenantID uuid.UUID
	ClaimID  uuid.UUID
	// DecidedBy is the administrator, from the signed panel session -- never from the request.
	DecidedBy uuid.UUID
	Outcome   Outcome
	// At is the manager's Edit: the moment to record instead of the claimed one (nil approves the
	// claimed moment). Read on an approval only. It is held to the same window, the same closing
	// check and the same band as the claimed moment (ADR 0032 §C.4, ürün N8: "Edit'le gir, adımı
	// atla" must not be a shortcut).
	At *time.Time
	// Confirmation is what the confirmation step was shown for: ConfirmationSubject of the claim, the
	// moment and the shift instance it was judged against (M15-18 review round, security DÜŞÜK-1). An
	// approval outside the band (or with no shift) writes only when it EQUALS the subject of the
	// assessment Decide makes itself, under the person's lock -- so a shift that changed between the
	// step and the write asks the step again instead of writing against what nobody was shown. ""
	// (the first press) never writes outside the band.
	Confirmation string
	// Note is the manager's optional sentence, already bounded by the handler. Stored on the
	// decision once; never logged, never in audit_log.
	Note string
}

// Decided is a decision as written -- or, with ErrNeedsConfirmation, the assessment the
// confirmation step repeats (nothing written).
type Decided struct {
	ID         uuid.UUID
	Outcome    Outcome
	RecordID   *uuid.UUID
	ApprovedAt *time.Time
	// Assessment is the approval's (nil on a rejection).
	Assessment *Assessment
	AuditID    uuid.UUID
}

// decideDetail is claim.decided's audit detail: ids, an outcome, the server's instants, booleans. The
// manager's note is NOT copied (only whether there was one -- manual's and review's rule).
type decideDetail struct {
	ClaimID              string `json:"claim_id"`
	AnchorID             string `json:"anchor_id"`
	Kind                 string `json:"kind"`
	Outcome              string `json:"outcome"`
	ClaimedAt            string `json:"claimed_at"`
	ApprovedAt           string `json:"approved_at,omitempty"`
	RecordID             string `json:"record_id,omitempty"`
	Edited               bool   `json:"edited"`
	RequiredConfirmation bool   `json:"required_confirmation"`
	HasNote              bool   `json:"has_note"`
	// SelfDecided: an owner decided a claim of their own linked employee row (ADR 0037 §4, §10 criterion
	// 2); absent otherwise.
	SelfDecided bool `json:"self_decided,omitempty"`
}

// ActionDecideRefused is the trail row of a refused attempt to decide one's OWN claim (ADR 0037 §4 "Ret
// izi", §10 criterion 5): written after the refused transaction rolled back, in its own.
const ActionDecideRefused = "claim.decide_refused"

// refusalDetail is ActionDecideRefused's detail (ADR 0037 §4: employee_id, the direction, occurred_at, the
// path; no note): ids, closed words and the claim's instant.
type refusalDetail struct {
	ClaimID    string `json:"claim_id"`
	EmployeeID string `json:"employee_id"`
	Direction  string `json:"direction"`
	OccurredAt string `json:"occurred_at"`
	Path       string `json:"path"`
	Outcome    string `json:"outcome"`
	Layer      string `json:"layer"`
}

// State is where a claim stands for its decision.
type State string

const (
	// StatePending: undecided, and an approval at the assessed moment would write.
	StatePending State = "pending"
	// StateDecided: a decision exists (ADR 0009: final).
	StateDecided State = "decided"
	// StateResolved: the anchor no longer misses the half, or the pair would not close it -- "already
	// resolved", only Reject (§C.5).
	StateResolved State = "resolved"
	// StateOutsideWindow: the assessed moment is outside the window (an Edit, or a window a later
	// record narrowed) -- Reject, or an Edit inside it.
	StateOutsideWindow State = "outside_window"
	// StateExpired: the moment is further back than manual.MaxBackdate -- "expired", only Reject.
	StateExpired State = "expired"
)

// evaluation is the chain's answer about one claim at one moment -- the same function behind
// Inspect and Decide, so the queue cannot show one thing and the decision do another.
type evaluation struct {
	state      State
	anchor     anchorRecord
	chain      Chain
	index      int
	window     *Window
	assessment Assessment
}

// evaluate judges an approval of claim c at `at`, read in the person's tenant (Decide: under the lock).
func (s *Service) evaluate(ctx context.Context, q *store.Queries, tenantID uuid.UUID, c store.GetPunchClaimForDecisionRow, at, now time.Time) (evaluation, error) {
	ev, p, err := s.assessAnchor(ctx, q, tenantID, c, at, now)
	if err != nil || ev.state == StateDecided {
		return ev, err
	}
	kind := Kind(c.Kind)
	ev.chain, err = chainAround(ctx, q, tenantID, c.EmployeeID, ev.anchor.at, permission.ViewAll())
	if err != nil {
		return ev, err
	}
	ev.index = ev.chain.Index(ev.anchor.id)
	if s.parityFor(tenantID) {
		// The chain above stays the focus's neighbours (Q106 (a)): a picture, not the judgement.
		return s.evaluateParity(ctx, q, tenantID, c, ev, p, at, now)
	}
	if ev.index < 0 {
		ev.state = StateResolved
		return ev, nil
	}
	if k, ok := ev.chain.Missing(ev.index); !ok || k != kind || ev.chain.DayCutShort(ev.index, p.cutoff) {
		ev.state = StateResolved
		return ev, nil
	}
	w, ok := s.windowOf(ev.chain, ev.index, p.cutoff, now)
	if ok {
		ev.window = &w
	}
	switch {
	case !ok || !w.Contains(at):
		ev.state = StateOutsideWindow
	case !ev.chain.Closes(ev.index, at, p.cutoff):
		ev.state = StateResolved
	case now.Sub(at) > manual.MaxBackdate:
		ev.state = StateExpired
	default:
		ev.state = StatePending
	}
	return ev, nil
}

// evaluateParity is evaluate on the parity day (M17-33 choice 6): the path live at the decision judges, whatever path
// the claim was sent on. An anchor that no longer takes this claim -- the day became even, the business moved paths
// and the chain's anchor is no open punch here -- is StateResolved ("no longer applies"; the class the chain's
// resolution already has), and Decide writes nothing.
func (s *Service) evaluateParity(ctx context.Context, q *store.Queries, tenantID uuid.UUID, c store.GetPunchClaimForDecisionRow, ev evaluation, p person, at, now time.Time) (evaluation, error) {
	days, err := readParity(ctx, q, tenantID, c.EmployeeID, ev.anchor.at.Add(-parityBefore), now, p)
	if err != nil {
		return ev, err
	}
	i := days.Index(ev.anchor.id)
	if i < 0 {
		ev.state = StateResolved
		return ev, nil
	}
	if k, ok := days.Missing(i); !ok || k != Kind(c.Kind) {
		ev.state = StateResolved
		return ev, nil
	}
	w, ok := days.WindowOf(i, now)
	if ok && s.widen != nil {
		w = s.widen(w)
	}
	if ok {
		ev.window = &w
	}
	switch {
	case !ok || !w.Contains(at):
		ev.state = StateOutsideWindow
	case !days.Closes(i, at):
		ev.state = StateResolved
	case now.Sub(at) > manual.MaxBackdate:
		ev.state = StateExpired
	default:
		ev.state = StatePending
	}
	return ev, nil
}

// assessAnchor is the part of evaluate that reads no chain: the person, the anchor and the assessment of approving
// at `at`, and StateDecided for a decided claim (any other state is evaluate's, from the chain). A branch's focus reads
// only this (M17-04 audit round 5 follow-up): nothing it shows comes from the whole business's chain.
func (s *Service) assessAnchor(ctx context.Context, q *store.Queries, tenantID uuid.UUID, c store.GetPunchClaimForDecisionRow, at, now time.Time) (evaluation, person, error) {
	ev := evaluation{index: -1}
	p, err := s.readPerson(ctx, q, tenantID, c.EmployeeID, now)
	if err != nil {
		return ev, p, fmt.Errorf("read the person: %w", err)
	}
	ev.anchor, err = s.readAnchor(ctx, q, tenantID, c.EmployeeID, c.AnchorTransactionID, p.zone)
	if err != nil {
		return ev, p, fmt.Errorf("read the anchor: %w", err)
	}
	ev.assessment = Assess(Kind(c.Kind), ev.anchor.at, at, ev.anchor.shift, c.PrefilledAt).WithAnchorChosen(ev.anchor.chosen())
	if c.DecidedOutcome != nil {
		ev.state = StateDecided
	}
	return ev, p, nil
}

// Inspection is what the queue's focus shows about one claim (ADR 0032 §C.4): the claim, its anchor
// and the anchor's neighbours, where it stands, and the assessment of approving it at the assessed
// moment -- computed here, rendered there.
type Inspection struct {
	ClaimID    uuid.UUID
	EmployeeID uuid.UUID
	Kind       Kind
	ClaimedAt  time.Time
	Prefilled  *time.Time
	CreatedAt  time.Time
	// Anchor is the record the claim names; Before and After are the directed records right before
	// and after it in the chain -- After only within the StaleOpenIn the claim is judged in (a record
	// later than that bounds no window). nil for none, and when the claim is decided (not read then).
	// In a branch view both come from the chain of the records the view shows: a record it does not show is skipped,
	// and the nearest shown one is the neighbour (M17-04 audit round 5).
	Anchor        Event
	Before, After *Event
	// BranchView: the claim was read in a branch's view (M17-04 audit rounds 3-5). Window is then nil, State is the
	// claim row's own -- decided, expired by the claimed moment, else pending -- never the chain's, and the focus does
	// not say what the form offered (the offer followed the window at the claim's sending, over the whole chain).
	BranchView bool
	// AnchorChose is true when the PERSON chose the anchor's direction ("Not right?" -- ADR 0032
	// §B.4: direction_source = employee), read through tap.RecordedDirectionSource; false for the
	// engine's choice, a manual row (whose stored value is not believed) and a pre-M15 NULL.
	AnchorChose bool
	Decided     *Outcome
	State       State
	Window      *Window
	Assessment  Assessment
}

// Inspect reads one claim for the queue, assessed at `at` (nil: the claimed moment). It writes
// nothing and takes no lock -- Decide judges again under it. It is InspectIn with the whole business's view.
func (s *Service) Inspect(ctx context.Context, tenantID, claimID uuid.UUID, at *time.Time) (Inspection, error) {
	return s.InspectIn(ctx, tenantID, claimID, permission.ViewAll(), at)
}

// InspectIn is Inspect inside a panel view (M17-04 audit D2): a claim the view does not show -- its anchor punch at
// a venue outside it, or a person whose home is outside it (the read side's punch rule, the claim queue's own) --
// is ErrUnknownClaim, exactly a claim that does not exist. The panel reads every claim through it: the focus, the
// decision banner, the Edit and the confirmation step.
func (s *Service) InspectIn(ctx context.Context, tenantID, claimID uuid.UUID, view permission.View, at *time.Time) (Inspection, error) {
	if tenantID == uuid.Nil || claimID == uuid.Nil {
		return Inspection{}, ErrUnknownClaim
	}
	now := s.clock()
	var out Inspection
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		c, err := q.GetPunchClaimForDecision(ctx, store.GetPunchClaimForDecisionParams{TenantID: tenantID, ID: claimID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownClaim
		}
		if err != nil {
			return fmt.Errorf("read the claim: %w", err)
		}
		if !view.All() {
			shown, err := claimShown(ctx, q, tenantID, c.EmployeeID, c.AnchorTransactionID, view)
			if err != nil {
				return err
			}
			if !shown {
				return ErrUnknownClaim
			}
		}
		moment := c.ClaimedAt
		if at != nil {
			moment = *at
		}
		// A BRANCH VIEW NEVER READS THE WHOLE CHAIN (M17-04 audit round 5 follow-up): its state is the claim's own row's
		// and its neighbours the view's chain's (below), so the whole business's chain would decide nothing it shows --
		// and reading it, the chain's row limit (errChainTooLong) would be reached by records the view does not show.
		var ev evaluation
		if view.All() {
			ev, err = s.evaluate(ctx, q, tenantID, c, moment, now)
		} else {
			ev, _, err = s.assessAnchor(ctx, q, tenantID, c, moment, now)
		}
		if err != nil {
			return err
		}
		out = Inspection{ClaimID: c.ID, EmployeeID: c.EmployeeID, Kind: Kind(c.Kind), ClaimedAt: c.ClaimedAt,
			Prefilled: c.PrefilledAt, CreatedAt: c.CreatedAt, State: ev.state, Window: ev.window, Assessment: ev.assessment,
			Anchor:      Event{ID: ev.anchor.id, At: ev.anchor.at, DayStart: ev.anchor.dayStart, Channel: ev.anchor.channel},
			AnchorChose: ev.anchor.chosen()}
		if ev.anchor.direction != nil {
			out.Anchor.Direction = *ev.anchor.direction
		}
		if c.DecidedOutcome != nil {
			o := Outcome(*c.DecidedOutcome)
			out.Decided = &o
		}
		if ev.index >= 0 {
			events := ev.chain.events
			out.Anchor = events[ev.index]
			if ev.index > 0 {
				b := events[ev.index-1]
				out.Before = &b
			}
			if ev.index+1 < len(events) {
				a := events[ev.index+1]
				out.After = &a
			}
		}
		if !view.All() {
			// THE NEIGHBOURS ARE THE VIEW'S CHAIN'S (M17-04 audit round 5): a record the view does not show is skipped,
			// not masked -- masked, its place between two records the branch can write (its own manual entries) was a
			// line search for its time. The chain is read again in the view, over the same hours; the anchor is shown
			// (claimShown), so it is in it.
			// A decided claim reads no neighbours, as for head office (evaluate stops before the chain).
			out.Before, out.After, out.BranchView = nil, nil, true
			vc := Chain{}
			if out.Decided == nil {
				vc, err = chainAround(ctx, q, tenantID, c.EmployeeID, ev.anchor.at, view)
				if err != nil {
					return err
				}
			}
			if i := vc.Index(ev.anchor.id); i >= 0 {
				out.Anchor = vc.events[i]
				if i > 0 {
					b := vc.events[i-1]
					out.Before = &b
				}
				if i+1 < len(vc.events) {
					a := vc.events[i+1]
					out.After = &a
				}
			}
			// IN A BRANCH VIEW THE STATE NEVER COMES FROM THE CHAIN (M17-04 audit round 4): the chain holds records the
			// view does not show -- a neighbour, an earlier check-in of the business day (dayHasIn), a record that moves
			// the window and with it whether the moment is checked for expiry at all -- and any state read from it
			// would say something of them. A branch only rejects, which reads no state; so the state is what the
			// claim's own row says: decided, or expired by its claimed moment, or pending. No window either.
			out.Window = nil
			switch {
			case out.Decided != nil:
				out.State = StateDecided
			case now.Sub(c.ClaimedAt) > manual.MaxBackdate:
				out.State = StateExpired
			default:
				out.State = StatePending
			}
		}
		return nil
	})
	if err != nil {
		if isTyped(err) {
			return Inspection{}, err
		}
		return Inspection{}, fmt.Errorf("claim: inspect: %w", err)
	}
	return out, nil
}

// Decide records the manager's decision on a claim (ADR 0032 §C.3–§C.5), in ONE transaction of the
// person's -- manual.Recorder.Within: the person's tap lock first, the race retry, then:
//
//	the claim undecided (ADR 0009)                                else ErrAlreadyDecided
//	the decider an active membership of this business             else ErrRefused
//	the decider not the claimant (their linked row; an owner
//	  passes, stamped self_decided -- ADR 0037 §4)                else ErrSelfDecision (+ one trail row)
//	an approval's decider is head office (owner or 'all')         else ErrApprovalNeedsHeadOffice
//	reject: the decision row and its trail row.
//	approve, at the claimed moment or the Edit:
//	  the anchor still misses that half (the reader's class)      else ErrResolved
//	  the moment is inside the window                             else ErrOutsideWindow
//	  the pair the record would make truly closes (Chain.Closes)  else ErrResolved
//	  the moment within manual.MaxBackdate                        else ErrExpired
//	  inside the band, or Confirmation is this assessment's       else ErrNeedsConfirmation
//	  the manual record at the anchor's venue (manual's write: its trail row, record.entered; a
//	  peer's venue through the partner path, ErrPartnershipEnded when the membership ended), the decision row,
//	  its trail row.
//
// Every refusal writes nothing; a failure at any later step rolls the record back with it -- an
// approval half done is no row at all. A pending claim of a deactivated person stays decidable
// (§C.5): nothing here reads the status.
func (s *Service) Decide(ctx context.Context, d Decision) (Decided, error) {
	switch {
	case d.TenantID == uuid.Nil:
		return Decided{}, errors.New("claim: tenant id is required")
	case d.ClaimID == uuid.Nil:
		return Decided{}, ErrUnknownClaim
	case d.DecidedBy == uuid.Nil:
		return Decided{}, errors.New("claim: the deciding administrator is required")
	case d.Outcome != Approved && d.Outcome != Rejected:
		return Decided{}, errors.New("claim: an outcome is approved or rejected")
	}
	// The claim names the person whose lock the decision takes. It is read before the lock -- a claim
	// row never changes (§4.3) -- and read again under it, where its decision is the answer.
	var employeeID, anchorID uuid.UUID
	if err := s.data.WithTenant(ctx, d.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		c, err := store.New(tx).GetPunchClaimForDecision(ctx, store.GetPunchClaimForDecisionParams{TenantID: d.TenantID, ID: d.ClaimID})
		if err != nil {
			return err
		}
		employeeID, anchorID = c.EmployeeID, c.AnchorTransactionID
		return nil
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Decided{}, ErrUnknownClaim
		}
		return Decided{}, fmt.Errorf("claim: decide: read the claim: %w", err)
	}

	var out Decided
	var refused *refusalDetail
	// AN APPROVAL TAKES ITS ANCHOR'S DECISION KEY FIRST (M17-29 choices 4 and 5; ADR 0053 §2.4: before the tap person
	// lock): a void of the anchor takes the same key, so the approval's "not voided" read below and the void are serial.
	// A rejection answers no record and takes no key.
	var first func(ctx context.Context, tx pgx.Tx) error
	if d.Outcome == Approved {
		first = func(ctx context.Context, tx pgx.Tx) error {
			if err := store.New(tx).LockPunchDecision(ctx, store.LockPunchDecisionParams{TenantID: d.TenantID, TransactionID: anchorID}); err != nil {
				return fmt.Errorf("lock the anchor's decision: %w", err)
			}
			return nil
		}
	}
	// THE UNIT KEYS BEFORE EVERY OTHER (M17-31 choices 6, 9): the anchor's unit-week, and an approval's record's.
	weeks := tenant.InScope(d.TenantID, d.DecidedBy, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return claimWeeks(ctx, q, d, anchorID)
	})
	err := s.rec.WithinWeeks(ctx, d.TenantID, employeeID, weeks, first, func(ctx context.Context, tx pgx.Tx, write manual.Write) error {
		out, refused = Decided{}, nil
		now := s.clock()
		q := store.New(tx)
		c, err := q.GetPunchClaimForDecision(ctx, store.GetPunchClaimForDecisionParams{TenantID: d.TenantID, ID: d.ClaimID})
		if err != nil {
			return fmt.Errorf("read the claim again: %w", err)
		}
		// THE SCOPE BEFORE "ALREADY DECIDED" (M17-04 audit D2): another branch's claim answers exactly as a claim that
		// does not exist, decided or not -- "already decided" would say there is one.
		if err := deciderInScope(ctx, tx, d, c.EmployeeID, c.AnchorTransactionID); err != nil {
			return err
		}
		if c.DecidedOutcome != nil {
			return ErrAlreadyDecided
		}
		refused = &refusalDetail{ClaimID: c.ID.String(), EmployeeID: c.EmployeeID.String(),
			Direction: string(Kind(c.Kind).direction()), OccurredAt: rfc3339(c.ClaimedAt), Path: "claim",
			Outcome: string(d.Outcome), Layer: "domain"}
		// 🔴 NOT A GUARANTEE (the package doc, G-O1): an admin_users id is never an employees id
		// today, so this never holds; the link below is what can.
		if d.DecidedBy == c.EmployeeID {
			return ErrSelfDecision
		}
		// THE DECIDER, READ UNDER THE PERSON'S LOCK (M17-50; ADR 0037 §4; open topic 17 -> (a)): their
		// membership and whether the claimant's employee row is linked to it. The database re-reads both
		// under the person's FOR SHARE (00133, 00134); this read names the refusal.
		selfDecided, err := gateDecider(ctx, tx, d, c.EmployeeID)
		if err != nil {
			return err
		}
		// THE WEEK LOCK, AFTER THE SCOPE AND THE DECIDER (M17-31 choice 9): the anchor's week and, for an approval, the
		// record's -- a decision is refused, the claim stays pending. Read under the unit keys WithinWeeks holds.
		if err := claimWeekOpen(ctx, q, d, c.AnchorTransactionID); err != nil {
			refused = nil
			return err
		}
		detail := decideDetail{ClaimID: c.ID.String(), AnchorID: c.AnchorTransactionID.String(), Kind: c.Kind,
			Outcome: string(d.Outcome), ClaimedAt: rfc3339(c.ClaimedAt), HasNote: d.Note != "", SelfDecided: selfDecided}
		params := store.InsertPunchClaimDecisionParams{Outcome: string(d.Outcome), DecidedBy: d.DecidedBy,
			ClaimID: c.ID, TenantID: d.TenantID}
		if d.Note != "" {
			n := d.Note
			params.Note = &n
		}
		if d.Outcome == Approved {
			// The anchor's void, under its key (taken by first): an approval of a voided record's claim is refused.
			voided, err := q.IsTransactionVoided(ctx, store.IsTransactionVoidedParams{TenantID: d.TenantID, TransactionID: c.AnchorTransactionID})
			if err != nil {
				return fmt.Errorf("read the anchor's void: %w", err)
			}
			if voided {
				return ErrAnchorVoided
			}
			at := c.ClaimedAt
			if d.At != nil {
				at = *d.At
				detail.Edited = !at.Equal(c.ClaimedAt)
			}
			ev, err := s.evaluate(ctx, q, d.TenantID, c, at, now)
			if err != nil {
				return err
			}
			a := ev.assessment
			out.Assessment = &a
			switch ev.state {
			case StateResolved:
				return ErrResolved
			case StateOutsideWindow:
				return ErrOutsideWindow
			case StateExpired:
				return ErrExpired
			case StateDecided:
				return ErrAlreadyDecided
			}
			if a.RequiresConfirmation && (d.Confirmation == "" ||
				subtle.ConstantTimeCompare([]byte(d.Confirmation), []byte(ConfirmationSubject(c.ID, a))) != 1) {
				return ErrNeedsConfirmation
			}
			detail.RequiredConfirmation = a.RequiresConfirmation
			if s.afterCheck != nil {
				s.afterCheck()
			}
			// MustApprove: an approval's record is 'ok' or nothing (open topic 17 -> (a)) -- never pending.
			entry := manual.Entry{TenantID: d.TenantID, EmployeeID: c.EmployeeID, EnteredBy: d.DecidedBy,
				Direction: Kind(c.Kind).direction(), At: at.UTC(), Note: ClaimApprovedNote, MustApprove: true}
			switch {
			case ev.anchor.siteLocationID != nil:
				entry.SiteLocationID = *ev.anchor.siteLocationID
			case ev.anchor.locationID != nil:
				entry.AnchorID = ev.anchor.id
			}
			rec, err := write(entry)
			switch {
			case errors.Is(err, manual.ErrVenue) && entry.SiteLocationID != uuid.Nil:
				return ErrPartnershipEnded
			case errors.Is(err, manual.ErrVenue):
				return ErrNoVenue
			case errors.Is(err, manual.ErrTooOld):
				return ErrExpired
			case errors.Is(err, manual.ErrFuture):
				return ErrOutsideWindow
			case err != nil:
				return approvalRecordError(err, refused)
			}
			id, approvedAt := rec.ID, rec.At
			params.TransactionID, params.ApprovedAt = &id, &approvedAt
			out.RecordID, out.ApprovedAt = &id, &approvedAt
			detail.RecordID, detail.ApprovedAt = id.String(), rfc3339(approvedAt)
		} else if s.afterCheck != nil {
			s.afterCheck()
		}
		row, err := q.InsertPunchClaimDecision(ctx, params)
		if err != nil {
			err = insertDecisionError(err)
			if errors.Is(err, ErrSelfDecision) {
				refused.Layer = "database"
			}
			return err
		}
		out.ID, out.Outcome = row.ID, d.Outcome
		out.AuditID, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: d.TenantID, ActorID: &d.DecidedBy, Action: ActionDecided, Target: c.EmployeeID.String(), Detail: detail,
		})
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNeedsConfirmation) {
			return Decided{Assessment: out.Assessment}, ErrNeedsConfirmation
		}
		if errors.Is(err, ErrSelfDecision) && refused != nil {
			s.trailRefusal(ctx, d, *refused)
		}
		if isTyped(err) {
			return Decided{}, err
		}
		return Decided{}, fmt.Errorf("claim: decide: %w", err)
	}
	s.log.Info("punch claim decided", "claim_id", d.ClaimID, "employee_id", employeeID, "decided_by", d.DecidedBy,
		"outcome", string(d.Outcome), "record_id", out.RecordID)
	return out, nil
}

// claimWeeks is a decision's unit-weeks: the anchor's (its read-time business day's week, the person's home unit on its
// Monday) and, for an approval, the record's at its moment (the Edit's, else the claimed one). An unknown claim holds
// nothing (the decision answers it).
func claimWeeks(ctx context.Context, q *store.Queries, d Decision, anchorID uuid.UUID) ([]tenant.UnitWeek, error) {
	c, err := q.GetPunchClaimForDecision(ctx, store.GetPunchClaimForDecisionParams{TenantID: d.TenantID, ID: d.ClaimID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the claim's weeks: %w", err)
	}
	a, err := q.ReadReviewTarget(ctx, store.ReadReviewTargetParams{TenantID: d.TenantID, ID: anchorID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("read the anchor's week: %w", err)
	}
	var punches []tenant.Punch
	if err == nil {
		punches = append(punches, tenant.Punch{EmployeeID: c.EmployeeID, At: a.OccurredAt})
	}
	if d.Outcome == Approved {
		at := c.ClaimedAt
		if d.At != nil {
			at = *d.At
		}
		punches = append(punches, tenant.Punch{EmployeeID: c.EmployeeID, At: at})
	}
	return tenant.RecordWeeks(ctx, q, d.TenantID, punches...)
}

// claimWeekOpen refuses a decision whose unit-weeks hold a locked one (tenant.ErrWeekLocked). The set is read again
// here, under the keys; worklock's state read is the same statement Hold ran.
func claimWeekOpen(ctx context.Context, q *store.Queries, d Decision, anchorID uuid.UUID) error {
	ws, err := claimWeeks(ctx, q, d, anchorID)
	if err != nil || len(ws) == 0 {
		return err
	}
	locked, err := worklock.LockedOf(ctx, q, d.TenantID, ws)
	if err != nil {
		return err
	}
	if len(locked) > 0 {
		return tenant.Locked(locked[0])
	}
	return nil
}

// insertDecisionError maps InsertPunchClaimDecision's refusals. The trigger's newer arms are mapped by
// CONSTRAINT name (00134: claim_approval_needs_head_office, claim_decision_needs_active_decider -- the latter
// is the domain gate's belt, refused as any other refusal); 00068's and 00133's self-decision arms keep
// their message prefix (they carry no name).
func insertDecisionError(err error) error {
	if week, ok := tenant.WeekBelt(err); ok {
		return week
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownClaim
	}
	switch code, constraint, msg := pgCode(err); {
	case code == "23505" && constraint == "punch_claim_decisions_one_per_claim":
		return ErrAlreadyDecided
	case code == "23514" && constraint == "claim_approval_needs_head_office":
		return ErrApprovalNeedsHeadOffice
	case code == "23514" && constraint == "claim_decision_needs_active_decider":
		return ErrRefused
	case code == "23514" && strings.Contains(msg, "the decider is the claimant"):
		return ErrSelfDecision
	case code == "23514":
		return ErrRefused
	}
	return err
}

// gateDecider is the decision's gate on WHO decides (M17-50): an active membership of this business; not
// the claimant (a linked manager deciding their own claim -- ADR 0037: an owner passes, stamped
// self_decided); and, for an approval, head office (the matrix's ActClaimApprove: an owner or an 'all'
// manager). A rejection passes in every mode (ActClaimReject's scope filter is M17-04's). It answers
// whether the decision is an owner's own (self_decided). The scope is deciderInScope's, asked before it.
func gateDecider(ctx context.Context, tx pgx.Tx, d Decision, claimant uuid.UUID) (bool, error) {
	q := store.New(tx)
	m, err := q.ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{
		TenantID: d.TenantID, EmployeeID: claimant, AdminUserID: d.DecidedBy,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrRefused
	}
	if err != nil {
		return false, fmt.Errorf("read the decider: %w", err)
	}
	if m.Status != "active" {
		return false, ErrRefused
	}
	scope, err := adminauth.ReadScope(ctx, tx, d.TenantID, d.DecidedBy)
	if err != nil {
		return false, fmt.Errorf("read the decider: %w", adminauth.ScopeUnavailable(err))
	}
	actor := permission.Actor{Role: permission.Role(m.Role), Scope: scope}
	owner := m.Role == string(permission.RoleOwner)
	if m.OwnRecord && !owner {
		return false, ErrSelfDecision
	}
	if d.Outcome == Approved {
		if !permission.Decide(actor, permission.ActClaimApprove, permission.Target{}).Allow {
			return false, ErrApprovalNeedsHeadOffice
		}
	}
	return m.OwnRecord && owner, nil
}

// claimShown is the read side's punch rule for one claim: its anchor punch at a venue of the view AND its person's
// home venue in the view. A peer venue's anchor, an anchor with no venue or a person with none is not shown.
func claimShown(ctx context.Context, q *store.Queries, tenantID, person, anchor uuid.UUID, view permission.View) (bool, error) {
	if shown, err := recordShown(ctx, q, tenantID, anchor, view); err != nil || !shown {
		return false, err
	}
	who, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{TenantID: tenantID, ID: person})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the claim's person: %w", err)
	}
	return who.LocationID != nil && view.Shows(*who.LocationID), nil
}

// recordShown is the place half of the punch rule for one record of a person the view already shows: its venue is the
// view's (a peer's venue, or none, is not).
func recordShown(ctx context.Context, q *store.Queries, tenantID, id uuid.UUID, view permission.View) (bool, error) {
	t, err := q.ReadReviewTarget(ctx, store.ReadReviewTargetParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read a record of the claim's person: %w", err)
	}
	return targetShown(t, view), nil
}

// targetShown is recordShown's rule on the row read. A peer's venue is head office's; 00043's
// transactions_site_excludes_the_local_venue already gives such a row no local venue, so `!PeerVenue` is the belt
// that holds if that CHECK ever went.
func targetShown(t store.ReadReviewTargetRow, view permission.View) bool {
	return !t.PeerVenue && t.LocationID != nil && view.Shows(*t.LocationID)
}

// deciderInScope is ADR 0052 Ç1's one rule for a claim's decision (M17-04): a branch manager decides only a claim
// whose anchor's venue AND whose person's unit on the Monday of the anchor's week are in its scope; any other claim
// answers ErrUnknownClaim -- exactly a claim that does not exist: no decision, no trail row. It is asked before
// anything else the claim's row could reveal (already decided, the claimant). A decider with no active membership
// passes here: gateDecider refuses it next.
func deciderInScope(ctx context.Context, tx pgx.Tx, d Decision, claimant, anchor uuid.UUID) error {
	q := store.New(tx)
	m, err := q.ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{
		TenantID: d.TenantID, EmployeeID: claimant, AdminUserID: d.DecidedBy,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the decider: %w", err)
	}
	if m.Status != "active" {
		return nil
	}
	scope, err := adminauth.ReadScope(ctx, tx, d.TenantID, d.DecidedBy)
	if err != nil {
		return fmt.Errorf("read the decider: %w", adminauth.ScopeUnavailable(err))
	}
	actor := permission.Actor{Role: permission.Role(m.Role), Scope: scope}
	if permission.HeadOffice(actor) {
		return nil
	}
	t, err := q.ReadReviewTarget(ctx, store.ReadReviewTargetParams{TenantID: d.TenantID, ID: anchor})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownClaim
	}
	if err != nil {
		return fmt.Errorf("read the claim's record: %w", err)
	}
	target, err := tenant.PunchTargetAt(ctx, q, d.TenantID, t.EmployeeID, t.LocationID, t.PeerVenue, t.BusinessDayStart, t.OccurredAt)
	if err != nil {
		return err
	}
	if !permission.Decide(actor, permission.ActClaimReject, target).Allow {
		return ErrUnknownClaim
	}
	return nil
}

// approvalRecordError maps the approval's manual record's refusals (internal/domain/manual's writer
// gates and 00133's manual trigger, by name there) to this package's sentences. They are reachable only
// in a race with the decider's membership or link (gateDecider read them first under the same lock).
func approvalRecordError(err error, refused *refusalDetail) error {
	switch {
	case errors.Is(err, manual.ErrOwnRecord), errors.Is(err, manual.ErrOwnRecordAtPartnerVenue):
		// The manual writer's own read (same transaction) or the trigger: only the latter is the database's.
		if refused != nil && manual.RefusedByDatabase(err) {
			refused.Layer = "database"
		}
		return ErrSelfDecision
	case errors.Is(err, manual.ErrNotApprover), errors.Is(err, manual.ErrBranchAtPartnerVenue):
		return ErrApprovalNeedsHeadOffice
	case errors.Is(err, manual.ErrWriterUnresolved), errors.Is(err, manual.ErrNoHoldAtPartnerVenue):
		return ErrRefused
	}
	return err
}

// trailRefusal writes ONE trail row for a refused attempt at one's own claim, in its own transaction after
// the refused one rolled back (ADR 0037 §4). A failure is logged, never swallowed; the answer stays the
// refusal.
func (s *Service) trailRefusal(ctx context.Context, d Decision, detail refusalDetail) {
	err := s.data.WithTenant(ctx, d.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: d.TenantID, ActorID: &d.DecidedBy, Action: ActionDecideRefused, Target: detail.EmployeeID, Detail: detail,
		})
		return err
	})
	if err != nil {
		s.log.Error("claim: the refused decision's trail row could not be written", "err", err,
			"claim_id", d.ClaimID, "decided_by", d.DecidedBy)
	}
}

// ConfirmationSubject is what a confirmation step binds (M15-18): the claim, the moment it shows and
// the shift instance the assessment judged it against ("none" without one). The panel signs it when it
// draws the step and Decide recomputes it from its own assessment under the lock; the two must be
// equal for an out-of-band approval to write. No field can carry "|" (the panel signature's separator):
// a uuid, decimal microseconds and "none".
func ConfirmationSubject(claimID uuid.UUID, a Assessment) string {
	shift := "none"
	if a.Shift != nil {
		shift = strconv.FormatInt(a.Shift.Start.UnixMicro(), 10) + "-" + strconv.FormatInt(a.Shift.End.UnixMicro(), 10)
	}
	return claimID.String() + "@" + strconv.FormatInt(a.At.UnixMicro(), 10) + "@" + shift
}
