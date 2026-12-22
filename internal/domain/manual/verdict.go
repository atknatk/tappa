package manual

// verdict.go -- WHO MAY WRITE A MANUAL RECORD 'ok' (M17-50; ADR 0052 Ç2 "şube ekler, merkez onaylar"; ADR 0037
// §4 and §9 question 2 (a); the user's decisions of 2026-12-09 on open topics 16 and 17).
//
// Until M17-50 a manual record was the literal 'ok' (db/queries/transactions.sql said why). Now the verdict is
// ONE pure function of the writer's membership, read in the record's own transaction, and of one choice the
// writer makes ("send it for review"):
//
//	'ok'   <=> the writer is an ACTIVE membership of this business
//	           AND holds the matrix's manual-punch approval (an owner, or a manager in 'all' mode --
//	               internal/permission's ActManualFlagDecide on no particular record)
//	           AND the record is not a linked manager's OWN (ADR 0037: an owner's own is 'ok', stamped
//	               self_decided)
//	           AND the writer did not choose to send it for review (Entry.HoldForReview)
//	'flag' otherwise -- it waits in the queue for somebody else (four eyes, 00134)
//	refused when the writer resolves to no active membership of this business ("entered_by çözülmezse ret")
//
// A record at a holding partner's venue is never 'flag' (a pending holding manual row's decision would reach the
// site's projection -- ADR 0052 Ç2, open topic 16 -> (a)): there the same facts refuse instead (PartnerGate).
//
// The database belts every one of these (00133's transactions_manual_names_its_writer, each arm by CONSTRAINT
// name); manualRefusal maps those names to the same errors, so a race the domain lost still reads as a sentence.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// The refusals of a writer, each a different sentence to a manager (§4.6). Nothing is written for any of them.
var (
	// ErrWriterUnresolved: entered_by is no ACTIVE membership of this business (none, another business's, a
	// disabled one, an unknown role or mode). 00133: manual_record_writer.
	ErrWriterUnresolved = errors.New("manual: the writer is not an active manager login of this business")
	// ErrBranchAtPartnerVenue: a branch manager ('locations') writes no record at a holding partner's venue.
	// 00133: manual_record_branch_site.
	ErrBranchAtPartnerVenue = errors.New("manual: a branch manager writes no record at a partner's venue")
	// ErrOwnRecordAtPartnerVenue: a linked head-office manager writes no record of their OWN at a partner's
	// venue, 'ok' or pending (open topic 16 -> (a), the user's decision of 2026-12-09). 00133:
	// manual_record_self_site. A refused attempt leaves one trail row (ActionEntryRefused).
	ErrOwnRecordAtPartnerVenue = errors.New("manual: a manager writes no record of their own at a partner's venue")
	// ErrNoHoldAtPartnerVenue: "send for review" does not exist at a partner's venue. 00133:
	// manual_record_site_pending.
	ErrNoHoldAtPartnerVenue = errors.New("manual: a record at a partner's venue is never sent for review")
	// ErrNotApprover: the record had to be written 'ok' (Entry.MustApprove: a claim's approval) and the writer
	// may not approve, or the database found the writer could not approve an 'ok' record (their mode changed
	// meanwhile -- 00133: manual_record_ok_writer).
	ErrNotApprover = errors.New("manual: the writer may not approve this record")
	// ErrOwnRecord: a linked manager's own record had to be written 'ok' (Entry.MustApprove: their approval of
	// their own claim, a link written after the claim's gate), or reached the database as 'ok' -- a link written
	// between this package's read and the INSERT (00133: manual_record_self_ok). Nothing was written; entered
	// again from the panel it is written pending. A refused attempt leaves one trail row.
	ErrOwnRecord = errors.New("manual: a manager's own record is written pending, never approved")
)

// Writer is what VerdictFor reads about the administrator typing a record, from ReadMembershipOnPerson in the
// record's transaction.
type Writer struct {
	Role   string // admin_users.role
	Mode   string // admin_users.scope_mode
	Active bool   // status = 'active'
	// OwnRecord: the record's person's employee row is linked to this membership (ADR 0037's link, 00129).
	OwnRecord bool
	// Locations is a 'locations' membership's scope (M17-04), from the same scope read as Mode.
	Locations []uuid.UUID
}

func (w Writer) actor() permission.Actor {
	return permission.Actor{Role: permission.Role(w.Role), Scope: permission.Scope{Mode: permission.Mode(w.Mode), Locations: w.Locations}}
}

// resolved: an active membership whose role and mode the matrix knows (an owner in 'all', a manager in either).
func (w Writer) resolved() bool {
	if !w.Active {
		return false
	}
	a := w.actor()
	return permission.Decide(a, permission.ActManualFlagDecide, permission.Target{}).Allow ||
		(a.Role == permission.RoleManager && a.Scope.Mode == permission.ModeLocations)
}

// Verdict is VerdictFor's answer.
type Verdict struct {
	// Value is "ok" or "flag".
	Value string
	// SelfDecided: an OWNER's own record, written 'ok' (ADR 0037 §4: the owner passes, stamped).
	SelfDecided bool
}

// Approved reports whether the record is written 'ok'.
func (v Verdict) Approved() bool { return v.Value == string(permission.ManualOK) }

// VerdictFor is the ONE rule that chooses a local manual record's verdict (the package's header). hold is the
// writer's "send it for review" (PAGES §B.14/5; the control is M17-30's).
func VerdictFor(w Writer, hold bool) (Verdict, error) {
	if !w.resolved() {
		return Verdict{}, ErrWriterUnresolved
	}
	approver := permission.Decide(w.actor(), permission.ActManualFlagDecide, permission.Target{}).Allow
	owner := w.Role == string(permission.RoleOwner)
	self := w.OwnRecord && !owner
	if approver && !self && !hold {
		return Verdict{Value: string(permission.ManualOK), SelfDecided: w.OwnRecord && owner}, nil
	}
	return Verdict{Value: string(permission.ManualFlag)}, nil
}

// PartnerGate is the rule for a record at a holding partner's venue: it is written 'ok' or not at all. A linked
// head-office manager's own record, a branch manager's record and a "send for review" are refused, in the order
// the database's arms take them (00133). An owner's own record passes, stamped self_decided.
func PartnerGate(w Writer, hold bool) (Verdict, error) {
	if !w.resolved() {
		return Verdict{}, ErrWriterUnresolved
	}
	owner := w.Role == string(permission.RoleOwner)
	d := permission.Decide(w.actor(), permission.ActManualPunchAdd, permission.Target{PeerVenue: true, OwnRecord: w.OwnRecord})
	switch {
	case w.OwnRecord && !owner:
		return Verdict{}, ErrOwnRecordAtPartnerVenue
	case !d.Allow:
		return Verdict{}, ErrBranchAtPartnerVenue
	case hold:
		return Verdict{}, ErrNoHoldAtPartnerVenue
	}
	return Verdict{Value: string(permission.ManualOK), SelfDecided: w.OwnRecord && owner}, nil
}

// readWriter reads the writer's membership and whether the person is their own, in tx; an active membership's
// mode comes from the one scope reader (adminauth.ReadScope).
func readWriter(ctx context.Context, tx pgx.Tx, e Entry) (Writer, error) {
	row, err := store.New(tx).ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{
		TenantID: e.TenantID, EmployeeID: e.EmployeeID, AdminUserID: e.EnteredBy,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Writer{}, ErrWriterUnresolved
	}
	if err != nil {
		return Writer{}, fmt.Errorf("read the writer: %w", err)
	}
	w := Writer{Role: row.Role, Active: row.Status == "active", OwnRecord: row.OwnRecord}
	if w.Active {
		scope, err := adminauth.ReadScope(ctx, tx, e.TenantID, e.EnteredBy)
		if err != nil {
			return Writer{}, fmt.Errorf("read the writer: %w", adminauth.ScopeUnavailable(err))
		}
		w.Mode = string(scope.Mode)
		w.Locations = scope.Locations
	}
	return w, nil
}

// refusedByDatabase marks a refusal the database made (a trigger arm) rather than this package's gate: the
// trail row says which layer refused (ADR 0037 §4: "iki ret yolu aynı sonuca iner").
type refusedByDatabase struct{ err error }

func (e refusedByDatabase) Error() string { return e.err.Error() }
func (e refusedByDatabase) Unwrap() error { return e.err }

// RefusedByDatabase reports whether err is a refusal the manual trigger raised (mapped by manualRefusal), as
// opposed to this package's own gate -- the refusal trail's "layer".
func RefusedByDatabase(err error) bool {
	var db refusedByDatabase
	return errors.As(err, &db)
}

// manualRefusal maps the manual trigger's arms (00133, transactions_manual_names_its_writer) to this package's
// errors BY CONSTRAINT NAME -- never by the message, which the migration owns. Anything else passes through.
func manualRefusal(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23514" {
		return err
	}
	var to error
	switch pg.ConstraintName {
	case "manual_record_writer":
		to = ErrWriterUnresolved
	case "manual_record_self_site":
		to = ErrOwnRecordAtPartnerVenue
	case "manual_record_branch_site":
		to = ErrBranchAtPartnerVenue
	case "manual_record_site_pending":
		to = ErrNoHoldAtPartnerVenue
	case "manual_record_ok_writer":
		to = ErrNotApprover
	case "manual_record_self_ok":
		to = ErrOwnRecord
	default:
		return err
	}
	return refusedByDatabase{to}
}

// isWriterRefusal reports whether err is one of this file's refusals.
func isWriterRefusal(err error) bool {
	for _, s := range []error{ErrWriterUnresolved, ErrBranchAtPartnerVenue, ErrOwnRecordAtPartnerVenue,
		ErrNoHoldAtPartnerVenue, ErrNotApprover, ErrOwnRecord} {
		if errors.Is(err, s) {
			return true
		}
	}
	return false
}

// ActionEntryRefused is the trail row of a refused attempt at one's OWN record (ADR 0037 §4 "Ret izi", §10
// acceptance criterion 5): the `<subject>.<verb>_refused` shape the trail uses for acts that did not happen.
const ActionEntryRefused = "record.entry_refused"

// refusalDetail is the refusal row's detail: the person, the direction, the instant, the path, why and which
// layer refused -- ids, closed words and an instant the caller declared; never the note (ADR 0037 §4: "Not
// metni yok").
type refusalDetail struct {
	EmployeeID string `json:"employee_id"`
	Direction  string `json:"direction"`
	OccurredAt string `json:"occurred_at"`
	Path       string `json:"path"`
	Reason     string `json:"reason"`
	Layer      string `json:"layer"`
}

// trailRefusal writes ONE trail row for a refused attempt at one's own record, in its OWN transaction AFTER
// the refused one rolled back (the refused transaction cannot carry it: a failure rolls everything back --
// ADR 0037 §4). Only the own-record refusals leave one; a failure to write it is logged, never swallowed, and
// does not change the answer (the attempt was refused either way).
func (r *Recorder) trailRefusal(ctx context.Context, e Entry, refusal error) {
	reason := ""
	switch {
	case errors.Is(refusal, ErrOwnRecordAtPartnerVenue):
		reason = "own_record_partner_venue"
	case errors.Is(refusal, ErrOwnRecord):
		reason = "own_record"
	default:
		return
	}
	layer := "domain"
	var db refusedByDatabase
	if errors.As(refusal, &db) {
		layer = "database"
	}
	err := r.data.WithTenant(ctx, e.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := r.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: e.TenantID,
			ActorID:  &e.EnteredBy,
			Action:   ActionEntryRefused,
			Target:   e.EmployeeID.String(),
			Detail: refusalDetail{
				EmployeeID: e.EmployeeID.String(),
				Direction:  string(e.Direction),
				OccurredAt: e.At.UTC().Format(time.RFC3339),
				Path:       "manual",
				Reason:     reason,
				Layer:      layer,
			},
		})
		return err
	})
	if err != nil {
		r.log.Error("manual: the refused attempt's trail row could not be written", "err", err,
			"employee_id", e.EmployeeID, "entered_by", e.EnteredBy, "reason", reason)
	}
}

// Preview answers the verdict a record by enteredBy for the person would be written with -- VerdictFor's or,
// at a partner's venue, PartnerGate's -- or the refusal, read in its own transaction (M17-50). The panel's
// review step draws the docket it will write and refuses BEFORE a confirmation is minted, so a manager is
// never offered a button that can only fail. It writes nothing but, for an attempt at one's OWN record at a
// partner's venue, the attempt's one trail row (the record step is never reached; ADR 0037 §4). The write
// reads every fact again under the person's lock: this answer is a forecast.
func (r *Recorder) Preview(ctx context.Context, e Entry) (Verdict, error) {
	var v Verdict
	err := r.data.WithTenant(ctx, e.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		w, err := readWriter(ctx, tx, e)
		if err != nil {
			return err
		}
		if e.SiteLocationID != uuid.Nil {
			v, err = PartnerGate(w, e.HoldForReview)
		} else {
			v, err = VerdictFor(w, e.HoldForReview)
		}
		return err
	})
	switch {
	case err == nil:
		return v, nil
	case isWriterRefusal(err):
		r.trailRefusal(ctx, e, err)
		return Verdict{}, err
	default:
		return Verdict{}, fmt.Errorf("manual: preview: %w", err)
	}
}

// writerInScope is ADR 0052 Ç1's one rule for a branch manager's manual record (M17-04), in the write's transaction:
// the venue the record is filed at AND the person's unit on the Monday of the record's week must both be in the
// writer's scope. Anything else answers ErrUnknownEmployee -- exactly a person who does not exist: no row, no trail
// row. Head office passes untouched; a peer venue's record is PartnerGate's (ErrBranchAtPartnerVenue, M17-49).
func writerInScope(ctx context.Context, q *store.Queries, e Entry, w Writer, home *uuid.UUID) error {
	actor := w.actor()
	if !w.Active || permission.HeadOffice(actor) || e.SiteLocationID != uuid.Nil {
		return nil
	}
	venue := home
	switch {
	case e.AtVenue:
		// The dialog's venue is the record's (M17-30 choice 3). Asked on its own first: a venue outside the scope is
		// the answer a venue that does not exist gets (ErrVenue), and it needs no knowledge of the person.
		l := e.LocationID
		if !permission.Decide(actor, permission.ActManualPunchAdd, permission.Target{Locations: []uuid.UUID{l}}).Allow {
			return ErrVenue
		}
		venue = &l
	case e.AnchorID != uuid.Nil:
		t, err := q.ReadReviewTarget(ctx, store.ReadReviewTargetParams{TenantID: e.TenantID, ID: e.AnchorID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownEmployee
		}
		if err != nil {
			return fmt.Errorf("read the anchor's venue: %w", err)
		}
		venue = t.LocationID
	case home == nil && e.LocationID != uuid.Nil:
		l := e.LocationID
		venue = &l
	}
	person := e.EmployeeID
	var target permission.Target
	var err error
	if !e.WorkDay.Zero() {
		// THE DIALOG'S RECORD IS ON ITS WORK DAY (M17-30's review, security LOW-1): the person's half reads the unit on
		// the Monday of the BUSINESS day the write and the week lock read (RecordDay; the readback below holds
		// e.At to it), not of the calendar day -- a Monday 03:00 on Sunday's work day is Sunday's week, as void reads
		// t.BusinessDayStart.
		target, err = tenant.PunchTarget(ctx, q, e.TenantID, &person, venue, false, e.WorkDay)
	} else {
		target, err = tenant.PunchTargetAt(ctx, q, e.TenantID, &person, venue, false, nil, e.At)
	}
	if err != nil {
		return err
	}
	if !permission.Decide(actor, permission.ActManualPunchAdd, target).Allow {
		return ErrUnknownEmployee
	}
	return nil
}
