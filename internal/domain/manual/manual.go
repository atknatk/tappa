// Package manual records the ONE attendance record a human types rather than taps
// (M6-08): a shift supervisor entering time for somebody with no phone, and the
// checkout Q18 says the system will never invent for itself.
//
// 🔴 IT IS THE SECOND WRITER OF `transactions` IN THE WHOLE PRODUCT, and until
// 2026-08-10 there was exactly one (internal/domain/checkin, the tap orchestrator).
// That is the fact everything below is arranged around, because the barriers that
// protect an immutable, monetary, legally-usable record were built when there was one
// writer and several of them were CODE INVARIANTS rather than schema constraints.
// Measured before this package existed, on the development database:
//
//	transactions rows                                              319 067
//	rows with verdict IN ('reject','ignored') AND type IS NOT NULL        0
//
// i.e. "a refused record carries no direction" is TRUE of every row ever written.
// Migration 00005's transactions_ok_has_direction runs the other way only (ok => a
// direction), so before M6-08 there was no CHECK for the converse at all.
//
// ⚠️ THE FIRST VERSION OF THIS PARAGRAPH SAID IT WAS "enforced by NOTHING" AND THAT A
// SUCH A ROW "would enter a report as worked hours". BOTH WERE WRONG, AND A SECURITY
// LENS MEASURED THE CORRECTION — the risk was real but SMALLER, and there are THREE
// barriers rather than one:
//
//  1. internal/domain/tap assigns a direction only on ok/flag (decide.go). It is NOT
//     a bare code invariant: TestDecide_DirectionNilForNonRecordVerdicts is its
//     subject, and a mutation is red in four separate sub-cases.
//
//  2. THIS package cannot express the shape at all — verdict is a SQL literal.
//
//  3. internal/domain/ledger's endpointState FAIL-SAFES an unrecognised verdict to
//     HoursAwaiting rather than to payable. Measured, on the real accumulate:
//
//     both ends ok                 worked 8h   awaiting 0
//     both ends reject + direction worked 0    awaiting 8h
//     both ends ignored + direction worked 0   awaiting 8h
//     in ok / out reject           worked 0    awaiting 8h
//     an unknown verdict "void"    worked 0    awaiting 8h
//
//     So a directed reject would be QUARANTINED and reported separately, never paid.
//
// Migration 00014 adds the missing CHECK anyway, which turns "a broken row that gets
// quarantined" into "no such row" — see its own header for the measurement.
//
// 🔴 SO THIS PACKAGE CANNOT PRODUCE THE SHAPE AT ALL, and the refusal is in SQL
// rather than here. db/queries/transactions.sql's InsertManualTransaction writes the
// literal 'ok' for verdict and the literal 'manual' for channel; there is no
// parameter for either. A future edit to this file cannot widen what it writes
// without editing the statement, and the statement says why in its own header.
//
// WHAT A RECORD FROM HERE LOOKS LIKE, exactly, so a reader does not have to
// reconstruct it: channel='manual', entered_by = the signed-in administrator,
// verdict='ok', type in/out, trust = tap.TrustBase, practice=false, queued=false, and
// NULL in every column that would claim machine evidence -- no tag uid, no counter,
// no sun_valid, no source ip, no ip/gps match, no coordinates, no policy decision.
//
// 🔴 WHAT THIS PACKAGE DOES NOT DO, in the order somebody would expect it to:
//
//   - It does NOT update or delete anything. `transactions` takes neither, by
//     privilege and by trigger (00005), and section 4.3's remedy is a NEW ROW.
//   - It does NOT decide a verdict. There is no policy evaluation here and no call
//     to internal/domain/tap: nothing was judged, somebody was told. See
//     Recorder.Record for what that costs and what it is measured against.
//   - It does NOT reconcile the record with the ones already there. Whether a second
//     record in the same direction supersedes an earlier one is the REPORT's
//     arithmetic, not this write's, and what it actually does was measured -- see
//     the CorrectionsOnlyShorten block below.
//   - It does NOT speak HTTP. The manager's wall-clock time is converted to UTC in
//     the render layer (section 6), so Entry.At arrives as an instant.
package manual

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// 🔴 CorrectionsOnlyShorten -- THE MEASURED LIMIT OF "A CORRECTION IS A NEW ROW".
//
// The M6-08 card's fifth criterion is "correcting an existing record = a new row +
// audit; no UPDATE". The no-UPDATE half is structural and holds. The other half --
// that appending a row CORRECTS anything -- was measured against the shipped report
// engine (internal/domain/ledger's accumulate) rather than assumed, and it holds in
// only half the directions:
//
//	the engine pairs a person's LATEST `in` with the EARLIEST `out` after it,
//	so an appended row can only ever make an interval SHORTER.
//
// Measured 2026-08-10, one person, truth = in 09:00 / out 17:00 = 8h:
//
//	mistake                     appended correction   report before   after
//	out too EARLY (12:00)       out 17:00             3h              3h   <- NOT applied
//	out too LATE  (20:00)       out 17:00             11h             8h   <- applied
//	in  too LATE  (10:00)       in  09:00             7h              7h   <- NOT applied
//	in  too EARLY (08:00)       in  09:00             9h              8h   <- applied
//
// The two that do not apply are exactly the two that would RESTORE pay. The surplus
// row is not lost -- a stranded `out` is counted as Report.StartedEarlier and a
// stranded `in` becomes an OpenEntry -- but neither is labelled as a correction, and
// StartedEarlier renders as "this shift began before the period", which is a false
// sentence about that row.
//
// 🔴 THE SURPLUS CHECKOUT HAS A NAME SINCE ADR 0032: (e), the EXTRA checkout (§A.6). When the
// engine's rows carry a business day (M15), the "out too LATE" row above leaves the 20:00
// checkout with a checkout before it that was WRITTEN LATER (this package's row: created_at is
// the moment the manager typed it) and a check-in of its business day before it -- I and W, so
// (e). It stays Report.StartedEarlier, exactly as above, and it is NOT a missing check-in: it is
// neither Totals.OutWithoutIn nor on Odd shapes' "Check-in missing" list (M15-06). Were it (c),
// every such correction would leave a permanent "check-in missing" behind it. Measured with the
// engine's rows carrying a business day and the corrections typed here (no business day): the
// four rows and the uncloseable chain below give the same figures
// (internal/domain/ledger's correction_test.go, the business-day variants). The behaviour did not
// change; only its name did.
//
// ⚠️ THERE IS A WORKING REMEDY AND IT IS UGLY: a compensating PAIR. After a wrongly
// early checkout at 12:00, entering in 12:01 + out 17:00 restores 7h59m (measured).
// It restores the money and writes a statement about the world that is not true.
//
// 🔴 AND THE CHECK-IN CASE IS WORSE THAN "NOT APPLIED" — THE ENTRY IT LEAVES BEHIND
// CANNOT BE CLOSED AT ALL. Two independent audits produced this separately. Correcting
// a check-in flushes the earlier one into an OpenEntry, and every later checkout then
// finds no open entry and is counted as StartedEarlier instead. Measured (truth
// 09:00-17:00, the check-in first typed as 10:00):
//
//	the wrong pair                      worked 7h   open 0   startedEarlier 0
//	+ the correcting check-in           worked 7h   open 1   startedEarlier 0
//	+ one attempt to close it           worked 7h   open 1   startedEarlier 1
//	+ a second attempt                  worked 7h   open 1   startedEarlier 2
//	+ a third attempt                   worked 7h   open 1   startedEarlier 3
//
// So the entry sits in the manager's "needs action" list permanently, and every attempt
// to clear it writes one more undeletable row plus one more wrong sentence on the
// report ("a shift that began before this week" — wrong twice: it began inside the
// week, and its hours are in no report at all).
//
// ✅ THE PRODUCT'S OWN SCENARIO IS UNAFFECTED, which is what keeps this a counted limit
// rather than a broken feature: Q18's forgotten checkout closes exactly as designed —
// an unclosed check-in reports 0 worked / 1 open, and the manager's checkout makes it
// 8h / 0 open (measured, same test). The trap needs a manager to have typed a CHECK-IN
// wrongly first. docs/adr/0011 records the decision and the three ways out.
//
// SO WHAT SHIPS: this package writes records, the screen calls them records, and
// nothing in the product claims that a later record supersedes an earlier one. A
// complete correction flow needs either supersede semantics on the report side or a
// third table (docs/adr/0009 lists the same three options for reviews); it is not
// this task's, and pretending otherwise on a payroll screen would be worse than the
// gap. The confirmation screen says the record is permanent before it is written.
const CorrectionsOnlyShorten = "a later record can shorten a shift but never lengthen it"

// Direction is the closed vocabulary migration 00005's transactions_type_check
// admits for a record that carries one.
//
// IT IS A NAMED TYPE so a caller cannot post an arbitrary string into the column by
// passing it through; ParseDirection is the only way to make one from user input.
// The same shape review.Outcome uses, for the same reason.
type Direction string

const (
	// In is a check-in: the person started work at Entry.At.
	In Direction = "in"
	// Out is a checkout: the person stopped work at Entry.At.
	Out Direction = "out"
)

// ParseDirection turns posted text into a Direction. Anything else is refused rather
// than defaulted -- a mistyped direction must not silently become a check-in, which
// is the one direction that opens an interval nobody closes.
func ParseDirection(s string) (Direction, bool) {
	switch Direction(s) {
	case In:
		return In, true
	case Out:
		return Out, true
	default:
		return "", false
	}
}

// Action is the audit_log action name this flow writes.
//
// THE NAME IS DERIVED FROM THE TRAIL'S OWN VOCABULARY rather than invented:
// "<noun>.<past participle>", as in review.recorded, employee.deactivated,
// plaque.mounted and report.exported. `action LIKE 'record.%'` is therefore the whole
// answer to "what has been typed into this business's attendance by hand", and it
// returned 0 rows before this task (measured).
//
// ONE NAME FOR BOTH DIRECTIONS, with the direction in `detail`, for the reason
// internal/domain/review gives: an investigator asking "what has been entered here"
// should not have to know every verb the product might add later.
const Action = "record.entered"

// MaxBackdate is how far into the past a manager may place a record.
//
// 🔴 IT IS NOT THE GUARDRAIL'S BOUND AND MUST NOT BE. internal/policy's
// sys:occurred-at-bound refuses a TAP whose declared time is more than
// OccurredAtSkewMax in the past, and its own comment exempts this path by name:
// manual entry "may legitimately backdate". That exemption is why a bound has to
// exist HERE instead -- an exemption from one rule is not an absence of all of them.
//
// NINETY DAYS, AND THE NUMBER IS CHOSEN AGAINST A FAILURE MODE RATHER THAN A FEELING.
// The realistic mistake on a date field is the YEAR: typing last year's, or next
// year's, while copying a date off a paper rota. Ninety days is long enough for a
// payroll cycle and a dispute about one, and short enough that a year typed wrong is
// refused rather than written into an immutable table. It is deliberately far LOOSER
// than the tap bound (72 h) because a manager reconstructing a month-old shift is the
// ordinary case here and impossible there.
const MaxBackdate = 90 * 24 * time.Hour

// FutureGrace is how far AHEAD of the server's clock a record may be placed.
//
// A record of work not yet done is not a record, so the answer is "essentially none".
// It is not zero because the manager types a WALL CLOCK and the two clocks are not
// the same one: somebody entering "the shift that is ending right now" at 17:00:00
// against a server a few seconds ahead would be refused for a reason no screen could
// explain. One minute absorbs that and nothing else.
const FutureGrace = time.Minute

// The refusals a caller must be able to tell apart, because each one is a different
// sentence to a manager (section 4.6: no silent failure).
var (
	// ErrUnknownEmployee: no employee with that id in this tenant. It covers "does
	// not exist" and "belongs to somebody else" together, deliberately -- telling
	// them apart would answer "does this id exist elsewhere?" for anybody who can
	// post a form, which is the enumeration oracle the sign-in flow refuses to be.
	// The same collapse internal/domain/tenant and internal/domain/review make.
	ErrUnknownEmployee = errors.New("manual: no such employee in this tenant")
	// ErrFuture: the instant is ahead of this server's clock by more than
	// FutureGrace.
	ErrFuture = errors.New("manual: that time has not happened yet")
	// ErrTooOld: the instant is further back than MaxBackdate.
	ErrTooOld = errors.New("manual: that time is too far in the past to enter here")
	// ErrDirection: the direction is neither of the two.
	ErrDirection = errors.New("manual: a record is either a check-in or a checkout")
	// ErrVenue: the person has no home venue (an employee the integration manages --
	// K-14, migration 00037) and no venue of THIS business was chosen. One sentinel for
	// "none chosen" and "not ours", ErrUnknownEmployee's collapse: both are the same
	// instruction to the manager.
	ErrVenue = errors.New("manual: this person has no home venue; choose the venue the shift was worked at")
	// ErrAlreadyRecorded: this author has already entered this person's record for this direction
	// at this instant (backlog T258). Record answers it as an *AlreadyRecordedError, which says
	// what the existing row holds.
	ErrAlreadyRecorded = errors.New("manual: that record was already entered")
)

// Existing is the manual row a press found already written for the same person, direction,
// instant and author: what it holds, set against what this press would have written.
type Existing struct {
	ID        uuid.UUID
	At        time.Time
	Direction Direction
	// LocationName is this business's venue the row is filed at, "" for none (a partner venue's
	// row); SiteLocationID is the partner venue, uuid.Nil for none.
	LocationName   string
	SiteLocationID uuid.UUID
	// AnswersAClaim: the row was written by approving the person's punch claim, not by a press.
	AnswersAClaim bool
	// SameVenue and SameNote compare the row with what this press would have written.
	SameVenue bool
	SameNote  bool
}

// Same reports whether this press asked for exactly what the row already holds -- the second
// press of the same record. Anything else (another venue, another note, a claim's row) is a
// different statement for a minute that already has one, and the screen says so.
func (x Existing) Same() bool { return x.SameVenue && x.SameNote && !x.AnswersAClaim }

// AlreadyRecordedError is ErrAlreadyRecorded with the row it found. Its text is the sentinel's:
// the note is a manager's free text about a named person and never reaches an error (§7).
type AlreadyRecordedError struct{ Existing Existing }

func (e *AlreadyRecordedError) Error() string { return ErrAlreadyRecorded.Error() }

// Is makes errors.Is(err, ErrAlreadyRecorded) true.
func (e *AlreadyRecordedError) Is(target error) bool { return target == ErrAlreadyRecorded }

// Database is the slice of the store this package needs, declared HERE at the
// consumer (section 7). One method: the tenant-scoped transaction. Nothing here can
// reach an unscoped pool.
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Trail is the slice of internal/audit this package needs.
//
// 🔴 IT IS RecordTx AND NOT Record, WHICH IS THE OPPOSITE OF WHAT MOST CALLERS OF
// THAT PACKAGE WANT, and internal/domain/review and internal/domain/tenant state the
// same reasoning for the same reason. audit.Record opens its OWN transaction because
// the caller who most needs a trail row is usually the one whose main transaction
// FAILED. Here the two writes are one act and either direction is a false statement:
//
//	record written, audit row missing  an attendance record that appeared from
//	                                   nowhere, in a table nobody can clean up. The
//	                                   card's criterion is "an audit_log row is
//	                                   mandatory", and a row that can be lost
//	                                   independently does not satisfy it.
//	audit row, record missing          the trail says somebody's hours were entered
//	                                   while the report still shows the entry open. A
//	                                   trail that says something untrue is worse than
//	                                   no trail.
//
// ⚠️ IT IS ALSO NOT M6-07's CHOICE, AND THE DIFFERENCE IS THE DIRECTION OF THE
// REQUEST. The CSV export uses Record (its own transaction) because it is a READ and
// the audit row records that a file was produced; nothing would be inconsistent if
// the read succeeded and the row did not. This is a WRITE.
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// Subject is who the record will be about, and the clock the manager is typing in.
//
// IT IS READ IN ONE TRANSACTION WITH TWO EXISTING STATEMENTS rather than through a
// new joined query: GetPanelEmployeeForAction (M6-05) already answers "who is this
// person and where do they work", and GetTenantClock (M6-03) already answers "what
// wall clock does this business keep". A third statement joining them would be a
// second representation of both.
type Subject struct {
	EmployeeID uuid.UUID
	Name       string
	// Status is the raw lifecycle value (invited | active | deactivated). It is NOT a
	// gate here -- see InsertManualTransaction's header for why a deactivated person
	// may still have a record typed for them -- it is what the screen says out loud.
	Status string
	// LocationName and DepartmentName are where the record will be filed, read from
	// the employee row. DepartmentName is "" for a business with no departments.
	LocationName   string
	DepartmentName string
	// NeedsVenue is true when the person has no home venue (K-14): the record is then
	// filed at the venue the manager chooses from Venues, and only then.
	NeedsVenue bool
	// LocationID is the person's home venue (nil: none) -- what the panel's view is asked about (M17-04).
	LocationID *uuid.UUID
	// Venues is this business's venues, loaded only when NeedsVenue.
	Venues []Venue
	// PartnerVenues are the venues of the OTHER members of this business's holding (M11 API-1c,
	// ADR 0027 §9 "Manuel kayıt"): a record may be filed at one of them, for anybody -- the
	// record stays this business's (K-1a) and the peer sees it as employer_manual. Read through
	// holding_site_locations, the one way into a peer's venue list (K-33: a peer's, nobody
	// else's); empty for a business in no holding.
	PartnerVenues []Venue
	// Zone is the tenant's IANA timezone name. The render layer converts the
	// manager's wall clock with it, and shows it, so nobody types 17:00 meaning one
	// zone into a field the server reads as another.
	Zone string
}

// Deactivated reports whether this person's taps are already being refused. The
// screen says so before the button is pressed; nothing here refuses on it.
func (s Subject) Deactivated() bool { return s.Status == "deactivated" }

// Venue is one of the business's venues, as the picker offers it.
type Venue struct {
	ID   uuid.UUID
	Name string
}

// PartnerVenueName names a venue of PartnerVenues, or "" when id is not one of them.
func (s Subject) PartnerVenueName(id uuid.UUID) string {
	for _, v := range s.PartnerVenues {
		if v.ID == id {
			return v.Name
		}
	}
	return ""
}

// VenueName names a venue of Venues, or "" when id is not one of them.
func (s Subject) VenueName(id uuid.UUID) string {
	for _, v := range s.Venues {
		if v.ID == id {
			return v.Name
		}
	}
	return ""
}

// Entry is what a manager submitted, after the boundary validated it (section 7).
type Entry struct {
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	// EnteredBy is the ADMINISTRATOR typing the record, taken from the signed panel
	// session by the handler -- NEVER from the request. It is required: the whole
	// argument for verdict='ok' rests on this column naming somebody answerable, so a
	// record with no administrator on it would be an unattributed declaration.
	EnteredBy uuid.UUID
	Direction Direction
	// At is the instant the record claims, in UTC. The manager typed a wall clock and
	// the render layer converted it against Subject.Zone (section 6).
	At time.Time
	// Note is the manager's optional sentence, already bounded and cleaned by the
	// handler.
	Note string
	// LocationID is the venue the manager chose, read ONLY for a person with no home
	// venue (K-14); for everybody else the record is filed at their home venue and the
	// statement itself never reads this (db/queries/transactions.sql).
	LocationID uuid.UUID
	// SiteLocationID is a holding PEER's venue the manager chose (M11 API-1c), uuid.Nil for
	// none. When set it decides where the record is filed -- LocationID is not read -- and Record
	// resolves it again, in its own transaction, through holding_site_locations: a venue that is
	// not a peer's is ErrVenue, and the database's site gate refuses a membership that ended
	// meanwhile (manual is strict -- ADR 0027 §6).
	SiteLocationID uuid.UUID
	// AnchorID is the record whose missing half this one answers -- an employee's punch claim the
	// manager approved (M15-16, internal/domain/claim; ADR 0032 §C.4: "mekân = çapanın mekânı").
	// When set (and SiteLocationID is not), the record is filed at THAT record's local venue by
	// InsertManualTransactionAtAnchor, which reads the venue from the anchor row under the tenant and
	// the person, and LocationID is not read; an anchor filed at no local venue writes nothing and is
	// ErrVenue. A claim whose anchor is at a holding peer's venue passes that venue as SiteLocationID
	// instead -- the partner path and its strict gate. uuid.Nil for every record a manager types.
	AnchorID uuid.UUID
	// HoldForReview is the writer's "send it for review" (M17-50; PAGES §B.14/5, ADR 0052 Ç2): an approver's
	// record is then written 'flag' and waits for somebody else. At a partner's venue it is refused
	// (ErrNoHoldAtPartnerVenue). The panel's control is M17-30's; today no form posts it.
	HoldForReview bool
	// AtVenue: LocationID is where the record is filed, for EVERY person, not only one with no home venue -- the day
	// modal's dialog (M17-30 choice 3), filed by InsertManualTransactionAtVenue at an active venue of this business
	// with the person's own department (the tap path's pair at another branch). A branch manager's venue must be in
	// their scope; one that is not answers ErrVenue, like a venue that does not exist. It names no partner venue and
	// no anchor (validate refuses the mix). The Transactions form leaves it false: its profile rule is unchanged.
	AtVenue bool
	// WorkDay is the work day the dialog's record was typed into (M17-30 choice 5), zero for none. When set the write
	// reads At back under the person's lock with M17-28's resolver and refuses an instant bucketed into another day
	// (ErrNotInWorkDay) -- the handler built At with WorkDayInstant, and the day start may have changed since.
	WorkDay workweek.Date
	// MustApprove: the record is written 'ok' or not at all (a punch claim's approval, ADR 0052 open topic
	// 17 -> (a): an approval's record is never pending). A writer VerdictFor would write 'flag' is
	// ErrNotApprover, nothing written.
	MustApprove bool
}

// Recorded is what was written, read back from the row itself.
//
// CreatedAt IS RETURNED BECAUSE THE CARD ASKS FOR IT: "backdating is possible but
// created_at shows the real moment of writing". It is the database's DEFAULT now(),
// never a value this package supplies, so the two timestamps cannot be made to agree
// by anything in Go.
type Recorded struct {
	ID         uuid.UUID
	At         time.Time
	CreatedAt  time.Time
	Direction  Direction
	Verdict    string
	Channel    string
	Trust      int16
	AuditID    uuid.UUID
	Backdated  bool
	EmployeeID uuid.UUID
	// SelfDecided: an owner's own record, written 'ok' (ADR 0037 §4); its trail row carries self_decided.
	SelfDecided bool
}

// detail is the audit row's jsonb payload.
//
// 🔴 IT IS A PURPOSE-BUILT STRUCT WITH KNOWN KEYS, which is internal/audit's rule and
// the reason section 4.7 survives a jsonb column: nothing here is a dump of a
// request, a params struct, or a map of whatever was in scope. Walk the fields: a
// direction from a two-value vocabulary, two RFC3339 instants the server itself
// produced, a verdict this path cannot vary, an opaque row id, and a boolean. There
// is no coordinate, no address, no token and no free text -- the manager's note is
// NOT copied in, only whether there was one, for internal/domain/review's reason
// (it is already stored once, on the record, and a second copy in an append-only
// jsonb column doubles the surface for no investigative gain).
//
// BOTH TIMESTAMPS ARE HERE ON PURPOSE. The gap between them is the whole of what a
// later investigation would ask about a manual record -- "how long after the shift
// was this typed" -- and an audit row that carried only one of them would need a join
// back to a table nobody may modify to answer it.
type detail struct {
	Direction  string `json:"direction"`
	OccurredAt string `json:"occurred_at"`
	CreatedAt  string `json:"created_at"`
	Verdict    string `json:"verdict"`
	Channel    string `json:"channel"`
	RecordID   string `json:"record_id"`
	Backdated  bool   `json:"backdated"`
	HasNote    bool   `json:"has_note"`
	// PartnerVenue is true for a record filed at a holding peer's venue (M11 API-1c); absent
	// otherwise, so every other record's trail row is what it was.
	PartnerVenue bool `json:"partner_venue,omitempty"`
	// SelfDecided is true for an owner's own record written 'ok' (ADR 0037 §4, §10 T148-3); absent
	// otherwise.
	SelfDecided bool `json:"self_decided,omitempty"`
	// HeldForReview is true when the writer chose "send it for review" (M17-50); absent otherwise.
	HeldForReview bool `json:"held_for_review,omitempty"`
}

// Recorder writes manager-entered records. Dependencies are injected as struct
// fields (section 7): no package-level state, no singleton.
type Recorder struct {
	data  Database
	trail Trail
	log   *slog.Logger
	// now is injectable for tests only; production leaves it nil. The bounds this
	// package enforces are against the SERVER's clock (ADR 0006's rule for the
	// debounce, applied to the one other place a client declares a time), and a test
	// that could not move that clock would have to sleep.
	now func() time.Time
	// beforeLock is injectable for tests only; production leaves it nil. It runs inside each
	// attempt's transaction, after BEGIN and before the person's tap lock -- the one place a
	// test can hold a correction whose transaction has begun while the person's tap commits
	// (the window retriesAfterATap closes), deterministically rather than by timing.
	beforeLock func(attempt int)
}

// retriesAfterATap is how many times Record starts its transaction again because one of the
// person's directed records committed after that transaction BEGAN (M15-05; see Record). Each
// new transaction's now() is after that commit, so one retry answers the race; the bound only
// stops a person tapping without pause from holding a manager's write off for ever. Past it the
// record is written anyway (§4.6: a record is never lost): its hours are right -- the pairing
// reads occurred_at -- and only the checkout classification's W may then lean to (c), the
// over-reporting side. TestManualRecord_WritesTheCorrectionAfterItsLastRetry pins that.
const retriesAfterATap = 3

// errBeganBeforeATap is the internal signal to start Record's transaction again.
var errBeganBeforeATap = errors.New("manual: the transaction began before a record that committed while it waited")

// NewRecorder wires it. A nil database or a nil trail is REFUSED rather than
// tolerated: a recorder that cannot write the trail would append attendance records
// with no audit row, which is the state the card's fourth criterion forbids. The
// failure has to be impossible to construct, not merely unlikely -- the M5-04 lesson,
// where a capability was delivered, approved and dead in production because two
// halves were never assembled.
func NewRecorder(data Database, trail Trail, log *slog.Logger) (*Recorder, error) {
	switch {
	case data == nil:
		return nil, errors.New("manual: nil database")
	case trail == nil:
		return nil, errors.New("manual: nil audit trail")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Recorder{data: data, trail: trail, log: log}, nil
}

func (r *Recorder) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// Subject loads who a record would be about and the clock it would be typed in.
//
// IT IS A READ AND ONLY A READ. The form needs it to name a person, the confirmation
// screen needs it to state the instant in the tenant's own zone, and neither may
// invent either.
func (r *Recorder) Subject(ctx context.Context, tenantID, employeeID uuid.UUID) (Subject, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return Subject{}, ErrUnknownEmployee
	}
	var out Subject
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{
			TenantID: tenantID, ID: employeeID,
		})
		if err != nil {
			return err
		}
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("load tenant clock: %w", err)
		}
		out = Subject{
			EmployeeID:     row.ID,
			Name:           row.FullName,
			Status:         row.Status,
			LocationName:   deref(row.LocationName),
			DepartmentName: deref(row.DepartmentName),
			NeedsVenue:     row.LocationID == nil,
			LocationID:     row.LocationID,
			Zone:           clock.Timezone,
		}
		partners, err := db.HoldingOn(tx).SiteLocations(ctx)
		if err != nil {
			return fmt.Errorf("list the partner venues: %w", err)
		}
		for _, v := range partners {
			out.PartnerVenues = append(out.PartnerVenues, Venue{ID: v.LocationID, Name: v.Name})
		}
		sort.Slice(out.PartnerVenues, func(i, j int) bool {
			if out.PartnerVenues[i].Name != out.PartnerVenues[j].Name {
				return out.PartnerVenues[i].Name < out.PartnerVenues[j].Name
			}
			return out.PartnerVenues[i].ID.String() < out.PartnerVenues[j].ID.String()
		})
		if !out.NeedsVenue {
			return nil
		}
		locs, err := q.ListLocationsForTenant(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("list venues: %w", err)
		}
		out.Venues = make([]Venue, 0, len(locs))
		for _, l := range locs {
			out.Venues = append(out.Venues, Venue{ID: l.ID, Name: l.Name})
		}
		return nil
	})
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, pgx.ErrNoRows):
		return Subject{}, ErrUnknownEmployee
	default:
		return Subject{}, fmt.Errorf("manual: load subject: %w", err)
	}
}

// Bounds checks the instant against the server's clock WITHOUT writing anything.
//
// 🔴 IT IS CALLED TWICE PER RECORD AND THAT IS THE DESIGN, NOT A DUPLICATE. The
// confirmation screen calls it so a manager is refused before being shown a warning
// about a record that could never be written; Record calls it again because a
// confirmation lasts ten minutes and the bound is measured against now. The two calls
// answer the same question at two instants, which is exactly what a time bound is
// for.
func (r *Recorder) Bounds(at time.Time) error {
	now := r.clock()
	switch {
	case at.After(now.Add(FutureGrace)):
		return ErrFuture
	case now.Sub(at) > MaxBackdate:
		return ErrTooOld
	}
	return nil
}

// Backdated reports whether this record is about a moment meaningfully before now.
//
// IT IS A PRESENTATION FACT AND A TRAIL FACT, not a gate: every value Bounds admits
// is writable. The threshold is FutureGrace's mirror -- anything inside a minute of
// now is "the shift that is ending right now" rather than a reconstruction.
func (r *Recorder) Backdated(at time.Time) bool {
	return r.clock().Sub(at) > FutureGrace
}

// Record appends the record and its trail in ONE transaction.
//
// 🔴 EVERY REFUSAL HAPPENS BEFORE THE WRITE, AND A REFUSAL WRITES NOTHING -- no
// record, no audit row. Section 4.6's question about a refused request ("what is the
// manager told, and what is left in the database") is answered by a typed error and
// by zero rows.
//
// 🔴 THE STATEMENT IS THE AUTHORITY ON SCOPE, NOT THIS FUNCTION. A foreign employee
// id produces no row, which arrives as pgx.ErrNoRows and becomes ErrUnknownEmployee
// -- so section 4.5's belt is the SELECT's own tenant predicate and the braces are
// the composite foreign key (employee_id, tenant_id). Nothing here compares tenants
// in Go.
//
// 🔴 THE SAME RECORD TWICE IS WRITTEN ONCE (backlog T258, user decision 2026-11-09). The panel
// confirmation is not single-use (T12, ADR 0005): a double press of "Record it" sends the same
// confirmed entry twice, and before this both became permanent rows. So under the person's tap lock
// -- Within's first statement, the lock the tap path and every manual write already take -- Record
// reads for a manual row with the same person, direction, instant and author, and if one exists it
// writes nothing and answers ErrAlreadyRecorded with that row. The read and the INSERT are in one
// transaction behind one lock, so two presses cannot both see "none" (the second waits for the
// first, then sees its row: the lock's race check starts it again after the first commits).
//
// §4.6 ("a record is never lost") holds: what is refused is not a fact the database lacks -- the
// row already states that this author recorded this person's check-in or checkout at this instant,
// with its own trail row. A second row would add no attendance and only a duplicate the report reads
// as a stranded record. A record that differs in person, direction or instant is written as before;
// so is a different author's (each administrator's statement is their own). Claim approvals (Within
// via internal/domain/claim) are not read here: their own defence is the decided claim.
func (r *Recorder) Record(ctx context.Context, e Entry) (Recorded, error) {
	if err := r.validate(e); err != nil {
		return Recorded{}, err
	}
	var out Recorded
	weeks := tenant.InScope(e.TenantID, e.EnteredBy, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return tenant.RecordWeeks(ctx, q, e.TenantID, tenant.Punch{EmployeeID: e.EmployeeID, At: e.At})
	})
	err := r.WithinWeeks(ctx, e.TenantID, e.EmployeeID, weeks, nil, func(ctx context.Context, tx pgx.Tx, write Write) error {
		q := store.New(tx)
		prior, err := q.ExistingManualRecord(ctx, store.ExistingManualRecordParams{
			TenantID:   e.TenantID,
			EmployeeID: e.EmployeeID,
			Type:       string(e.Direction),
			OccurredAt: e.At.UTC(),
			EnteredBy:  e.EnteredBy,
		})
		switch {
		case err == nil:
			x, err := existingOf(ctx, q, e, prior)
			if err != nil {
				return err
			}
			out = Recorded{ID: prior.ID, At: prior.OccurredAt, Direction: e.Direction, EmployeeID: e.EmployeeID}
			return &AlreadyRecordedError{Existing: x}
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("read for the same record: %w", err)
		}
		out, err = write(e)
		return err
	})
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, ErrAlreadyRecorded):
		var dup *AlreadyRecordedError
		same := errors.As(err, &dup) && dup.Existing.Same()
		r.log.Info("manual record not written: this minute already has the author's record",
			"record_id", out.ID, "employee_id", e.EmployeeID, "entered_by", e.EnteredBy, "same", same)
		return out, err
	case errors.Is(err, ErrVenue), errors.Is(err, ErrUnknownEmployee),
		errors.Is(err, ErrNotInWorkDay), errors.Is(err, ErrWorkDayUnresolved),
		errors.Is(err, tenant.ErrWeekLocked), errors.Is(err, tenant.ErrUnitChanged), errors.Is(err, tenant.ErrUnitBusy):
		return Recorded{}, err
	case isWriterRefusal(err):
		// Nothing was written. An attempt at one's OWN record leaves one trail row, after the rollback.
		r.trailRefusal(ctx, e, err)
		r.log.Info("manual record refused", "employee_id", e.EmployeeID, "entered_by", e.EnteredBy, "reason", err.Error())
		return Recorded{}, err
	default:
		return Recorded{}, fmt.Errorf("manual: record entry: %w", err)
	}
}

// existingOf sets the row a press found against what the press would have written: a partner
// venue is the posted one; otherwise this business's venue is the person's home venue, or the
// posted one for a person with none (write's rule, read again here in the same transaction).
func existingOf(ctx context.Context, q *store.Queries, e Entry, prior store.ExistingManualRecordRow) (Existing, error) {
	x := Existing{ID: prior.ID, At: prior.OccurredAt, Direction: e.Direction, AnswersAClaim: prior.AnswersAClaim}
	if prior.LocationName != nil {
		x.LocationName = *prior.LocationName
	}
	if prior.SiteLocationID != nil {
		x.SiteLocationID = *prior.SiteLocationID
	}
	x.SameNote = deref(prior.Note) == e.Note
	if e.SiteLocationID != uuid.Nil {
		x.SameVenue = x.SiteLocationID == e.SiteLocationID
		return x, nil
	}
	who, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{TenantID: e.TenantID, ID: e.EmployeeID})
	if err != nil {
		return Existing{}, fmt.Errorf("read the person for the same record: %w", err)
	}
	venue := e.LocationID
	if who.LocationID != nil && !e.AtVenue {
		venue = *who.LocationID
	}
	x.SameVenue = x.SiteLocationID == uuid.Nil && prior.LocationID != nil && *prior.LocationID == venue
	return x, nil
}

// validate is the refusals that need no database: Record makes them before any transaction
// opens, and Within's write makes them again before its row (a caller of Within builds its Entry
// inside the transaction).
func (r *Recorder) validate(e Entry) error {
	switch {
	case e.TenantID == uuid.Nil:
		return errors.New("manual: tenant id is required")
	case e.EmployeeID == uuid.Nil:
		return ErrUnknownEmployee
	case e.EnteredBy == uuid.Nil:
		return errors.New("manual: the administrator entering the record is required")
	}
	if _, ok := ParseDirection(string(e.Direction)); !ok {
		return ErrDirection
	}
	if e.AtVenue {
		switch {
		case e.SiteLocationID != uuid.Nil || e.AnchorID != uuid.Nil:
			return errors.New("manual: a record filed at a chosen venue names no partner venue and no anchor")
		case e.LocationID == uuid.Nil:
			return ErrVenue
		}
	}
	return r.Bounds(e.At)
}

// Write appends one manual record inside the transaction Within runs: the same refusals, venue,
// row and trail row as Record, in that transaction -- so the caller's own rows commit or roll back
// with it. Its errors are Record's: ErrUnknownEmployee, ErrVenue, ErrFuture, ErrTooOld,
// ErrDirection, or a database error.
type Write func(Entry) (Recorded, error)

// TxFunc is a caller's work inside Within: its own reads and writes, and write for the record.
type TxFunc func(ctx context.Context, tx pgx.Tx, write Write) error

// Within runs fn in ONE transaction of the person's, the transaction Record writes in: the
// person's tap lock first, then the race check and its retries (lock's comment below), and only
// then fn. It is the variant of Record that takes a caller's work into the transaction (M15-16:
// a punch claim's approval re-checks the chain, writes the record through write, then its decision
// row and its trail row -- ADR 0032 §C.4: "tek işlemde"; a rejection takes the same lock and writes
// no record).
//
// 🔴 fn MAY RUN MORE THAN ONCE. A retry starts the whole transaction again (a record of the
// person's committed after it began -- the third order below), so fn must read what it decides on
// inside the transaction, every time; nothing it wrote in a rolled-back attempt survives. An error
// from fn rolls everything back and is returned as it is; write's own errors are the typed ones.
//
// The records write appended are logged after the transaction commits, never before: a log line
// for a record a later statement rolled back would be a statement about nothing.
func (r *Recorder) Within(ctx context.Context, tenantID, employeeID uuid.UUID, fn TxFunc) error {
	return r.WithinFirst(ctx, tenantID, employeeID, nil, fn)
}

// WithinFirst is Within with first run at the head of every attempt, BEFORE the person's tap lock (M17-29, ADR 0053
// §2.4's order: a record's 'punch-decision:' key comes before the tap person lock). A claim's approval takes its
// anchor's decision key there, so a void of the anchor and the approval are serial. nil: Within.
func (r *Recorder) WithinFirst(ctx context.Context, tenantID, employeeID uuid.UUID, first func(ctx context.Context, tx pgx.Tx) error, fn TxFunc) error {
	return r.WithinWeeks(ctx, tenantID, employeeID, nil, first, fn)
}

// WeeksOf reads the unit-weeks a write touches (tenant.RecordWeeks), with q the transaction's.
type WeeksOf func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error)

// WithinWeeks is WithinFirst behind the week lock's unit keys (M17-31 choices 6 and 9): weeks is read once in a
// transaction of its own, and at the head of EVERY attempt -- before first and the person's tap lock -- worklock.Hold
// takes the units' keys shared and declares the set; weeks is read again under the keys, and a set that moved starts the
// whole write once more (twice: ErrUnitChanged). A record whose own unit-week is locked is refused by write at the
// week step (after the writer's scope): tenant.ErrWeekLocked, nothing written. nil weeks: WithinFirst, no keys (the
// belt of 00162 still refuses an undeclared record in a locked week).
func (r *Recorder) WithinWeeks(ctx context.Context, tenantID, employeeID uuid.UUID, weeks WeeksOf, first func(ctx context.Context, tx pgx.Tx) error, fn TxFunc) error {
	if weeks == nil {
		return r.within(ctx, tenantID, employeeID, nil, first, fn)
	}
	for moved := 0; moved < 2; moved++ {
		var before []tenant.UnitWeek
		if err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			before, err = weeks(ctx, store.New(tx))
			return err
		}); err != nil {
			return err
		}
		hold := func(ctx context.Context, tx pgx.Tx) ([]tenant.UnitWeek, error) {
			locked, err := worklock.Hold(ctx, tx, tenantID, before)
			if err != nil {
				return nil, err
			}
			after, err := weeks(ctx, store.New(tx))
			if err != nil {
				return nil, err
			}
			if !tenant.SameUnitWeeks(before, after) {
				return nil, tenant.ErrUnitsMoved
			}
			return locked, nil
		}
		err := r.within(ctx, tenantID, employeeID, hold, first, fn)
		if !errors.Is(err, tenant.ErrUnitsMoved) {
			return err
		}
	}
	return tenant.ErrUnitChanged
}

// within is the attempts' loop: hold (the unit keys) first, then first, then the person's tap lock, then fn.
func (r *Recorder) within(ctx context.Context, tenantID, employeeID uuid.UUID, hold func(ctx context.Context, tx pgx.Tx) ([]tenant.UnitWeek, error),
	first func(ctx context.Context, tx pgx.Tx) error, fn TxFunc) error {
	switch {
	case tenantID == uuid.Nil:
		return errors.New("manual: tenant id is required")
	case employeeID == uuid.Nil:
		return ErrUnknownEmployee
	case fn == nil:
		return errors.New("manual: nothing to run")
	}
	type entered struct {
		e   Entry
		rec Recorded
	}
	var written []entered
	var err error
	for attempt := 0; ; attempt++ {
		written = written[:0]
		err = r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			var locked []tenant.UnitWeek
			if hold != nil {
				var err error
				if locked, err = hold(ctx, tx); err != nil {
					return err
				}
			}
			if first != nil {
				if err := first(ctx, tx); err != nil {
					return err
				}
			}
			if err := r.lock(ctx, tx, tenantID, employeeID, attempt); err != nil {
				return err
			}
			return fn(ctx, tx, func(e Entry) (Recorded, error) {
				out, err := r.writeTx(ctx, tx, tenantID, employeeID, e, locked)
				if err == nil {
					written = append(written, entered{e, out})
				}
				return out, err
			})
		})
		if !errors.Is(err, errBeganBeforeATap) {
			break
		}
	}
	if err != nil {
		return err
	}
	// 🔴 THE NOTE IS NOT LOGGED. It is a manager's free text about a named person, so
	// it stays in the row it was written into; the ids below are opaque handles and
	// the direction is a two-value vocabulary (sections 4.7, 7).
	for _, w := range written {
		r.log.Info("attendance record entered by hand",
			"record_id", w.rec.ID, "employee_id", w.e.EmployeeID, "entered_by", w.e.EnteredBy,
			"direction", string(w.e.Direction), "backdated", w.rec.Backdated,
			"partner_venue", w.e.SiteLocationID != uuid.Nil, "answers_a_claim", w.e.AnchorID != uuid.Nil)
	}
	return nil
}

// lock is the first statements of every attempt of Within's transaction: the person's tap lock
// and the race check.
func (r *Recorder) lock(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, attempt int) error {
	q := store.New(tx)
	if r.beforeLock != nil {
		r.beforeLock(attempt)
	}
	// 🔴 THE PERSON'S TAP LOCK IS THE FIRST STATEMENT (M15-05; ADR 0032 §A.6 "Eşzamanlı yazım").
	// The checkout classification tells a manager's correction from a forgotten return by WHEN
	// each row was written (created_at): a correction written while the person's checkout tap is
	// being decided could otherwise commit with the EARLIER created_at and read as an orphan
	// checkout (c) rather than a correction's surplus (e). With the tap path's own lock taken
	// first (LockEmployeeForTap, checkin.go) the two are serial for this person. The order of
	// locks is the tap path's -- this person's key, then whatever the INSERT's triggers take (the
	// holding feed's counters, ADR 0027 §8, K-31) -- so no new lock order exists;
	// pg_advisory_xact_lock is re-entrant in one transaction.
	if err := q.LockEmployeeForTap(ctx, store.LockEmployeeForTapParams{
		TenantID: tenantID, EmployeeID: employeeID,
	}); err != nil {
		return fmt.Errorf("lock employee: %w", err)
	}
	// 🔴 AND SERIAL IS NOT ENOUGH: THREE ORDERS, NOT TWO. created_at is the transaction's START
	// (now()), and the lock is not the transaction's first instant. So:
	//
	//	the tap first            its out is written first, this correction after it: (e).
	//	the correction first     the tap waits on the lock, then sees the check-in closed and
	//	                         records an `in`: no surplus out exists.
	//	the correction BEGAN     its transaction started, then the tap took the lock, wrote its
	//	first, the tap LOCKED    out and committed, then this one reached the lock -- serial, yet
	//	first                    this row's created_at is EARLIER than the tap's: the tap's out
	//	                         would read (c). Measured (M15-05 review): `closes,orphan`.
	//
	// The third is detected here, under the lock -- a directed record of this person's committed
	// after this transaction began (AnyRecordWrittenSinceThisTransactionBegan) -- and answered by
	// starting again: the new transaction's now() is after that commit, so the correction is
	// written later than the tap, as it truly was. Bounded (retriesAfterATap); past the bound the
	// record is written anyway.
	if attempt < retriesAfterATap {
		later, err := q.AnyRecordWrittenSinceThisTransactionBegan(ctx, store.AnyRecordWrittenSinceThisTransactionBeganParams{
			TenantID: tenantID, EmployeeID: employeeID,
		})
		if err != nil {
			return fmt.Errorf("check for a record written meanwhile: %w", err)
		}
		if later {
			return errBeganBeforeATap
		}
	} else {
		r.log.Warn("manual record written after its last retry; its checkout classification may lean to an orphan",
			"employee_id", employeeID, "retries", retriesAfterATap)
	}
	return nil
}

// writeTx is Write: the refusals, the read, the INSERT and the trail row, in Within's transaction.
// The entry must be the locked person's -- a record of somebody else's would be written outside
// their lock.
func (r *Recorder) writeTx(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, e Entry, locked []tenant.UnitWeek) (Recorded, error) {
	if e.TenantID != tenantID || e.EmployeeID != employeeID {
		return Recorded{}, errors.New("manual: the entry is not the locked person's")
	}
	if err := r.validate(e); err != nil {
		return Recorded{}, err
	}
	var out Recorded
	err := r.write(ctx, tx, e, r.Backdated(e.At), locked, &out)
	if week, ok := tenant.WeekBelt(err); ok {
		return Recorded{}, week
	}
	switch {
	case err == nil:
		return out, nil
	case errors.Is(err, tenant.ErrWeekLocked):
		return Recorded{}, err
	case errors.Is(err, ErrVenue):
		return Recorded{}, ErrVenue
	case isWriterRefusal(err):
		return Recorded{}, err
	case errors.Is(err, pgx.ErrNoRows):
		// 🔴 NO ROWS IS A REFUSAL HERE, NOT AN ABSENCE, and it is the statement's design
		// rather than an accident: the INSERT builds its row FROM an employee in this
		// tenant, so "nothing was inserted" means "that is not your employee". Treating
		// it as success would make this endpoint report records it never wrote.
		return Recorded{}, ErrUnknownEmployee
	default:
		return Recorded{}, err
	}
}

// write is the read, the INSERT and the trail row of one record.
func (r *Recorder) write(ctx context.Context, tx pgx.Tx, e Entry, backdated bool, locked []tenant.UnitWeek, out *Recorded) error {
	q := store.New(tx)
	// WHO AND WHERE, READ FIRST IN THE SAME TRANSACTION, so a 0-row INSERT below can
	// be told apart: no such person (ErrUnknownEmployee) or no venue to file a
	// venue-less person at (ErrVenue). The statement remains the authority on
	// scope; this read only names the refusal.
	who, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{
		TenantID: e.TenantID, ID: e.EmployeeID,
	})
	if err != nil {
		return err
	}
	// THE WRITER, READ IN THE SAME TRANSACTION (M17-50): their membership of this business and whether the
	// person is their own. The verdict is VerdictFor's (or PartnerGate's), never a literal here.
	w, err := readWriter(ctx, tx, e)
	if err != nil {
		return err
	}
	if err := writerInScope(ctx, q, e, w, who.LocationID); err != nil {
		return err
	}
	// THE DIALOG'S INSTANT, READ BACK UNDER THE LOCK (M17-30 choice 5): M17-28's resolver as the write sees it.
	if !e.WorkDay.Zero() {
		loc, cutoffOf, err := cutoffsAround(ctx, q, e.TenantID, e.EmployeeID, e.WorkDay)
		if err != nil {
			return err
		}
		if err := inWorkDay(e.At, e.WorkDay, loc, cutoffOf); err != nil {
			return err
		}
	}
	// THE WEEK LOCK, AFTER THE WRITER'S SCOPE (M17-31 choice 9): the record's own unit-week, held by WithinWeeks.
	if len(locked) > 0 {
		uw, ok, err := tenant.RecordUnitWeek(ctx, q, e.TenantID, tenant.Punch{EmployeeID: e.EmployeeID, At: e.At})
		if err != nil {
			return err
		}
		if at, hit := tenant.LockedIn(locked, uw.Unit, uw.Week); ok && hit {
			return tenant.Locked(at)
		}
	}
	if e.SiteLocationID != uuid.Nil {
		v, err := PartnerGate(w, e.HoldForReview)
		if err != nil {
			return err
		}
		out.SelfDecided = v.SelfDecided
		return r.recordAtPartner(ctx, tx, e, backdated, out)
	}
	v, err := VerdictFor(w, e.HoldForReview)
	if err != nil {
		return err
	}
	if e.MustApprove && !v.Approved() {
		// A linked manager's own record is named as such (the caller's self-decision refusal), not as a
		// missing authority: VerdictFor's 'flag' here is the link's, not the role's.
		if w.OwnRecord {
			return ErrOwnRecord
		}
		return ErrNotApprover
	}
	out.SelfDecided = v.SelfDecided
	if e.AnchorID != uuid.Nil {
		return r.recordAtAnchor(ctx, tx, e, v, backdated, out)
	}
	if e.AtVenue {
		return r.recordAtVenue(ctx, tx, e, v, backdated, out)
	}
	if who.LocationID == nil && e.LocationID == uuid.Nil {
		return ErrVenue
	}
	params := store.InsertManualTransactionParams{
		TenantID:   e.TenantID,
		EmployeeID: e.EmployeeID,
		EnteredBy:  e.EnteredBy,
		Pending:    !v.Approved(),
		Type:       string(e.Direction),
		// UTC IS RESTATED HERE EVEN THOUGH THE COLUMN IS timestamptz AND WOULD
		// STORE THE SAME INSTANT EITHER WAY. What it protects is the RETURNING
		// value: a time.Time carrying a location travels back into a template, and
		// section 6 puts exactly one conversion in the render layer.
		OccurredAt: e.At.UTC(),
		Trust:      tap.TrustBase,
	}
	if e.Note != "" {
		n := e.Note
		params.Note = &n
	}
	if who.LocationID == nil {
		venue := e.LocationID
		params.LocationID = &venue
	}
	row, err := q.InsertManualTransaction(ctx, params)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) && who.LocationID == nil {
			// The person exists (read above), so no row means the chosen venue did
			// not resolve inside this business.
			return ErrVenue
		}
		return manualRefusal(err)
	}
	*out = Recorded{
		SelfDecided: out.SelfDecided,
		ID:          row.ID,
		At:          row.OccurredAt,
		CreatedAt:   row.CreatedAt,
		Direction:   Direction(deref(row.Type)),
		Verdict:     row.Verdict,
		Channel:     row.Channel,
		Backdated:   backdated,
		EmployeeID:  e.EmployeeID,
	}
	if row.Trust != nil {
		out.Trust = *row.Trust
	}
	return r.trailOf(ctx, tx, e, backdated, false, out)
}

// recordAtPartner is Record's write for a holding PEER's venue (M11 API-1c, ADR 0027 §9): the
// venue is resolved through holding_site_locations IN THIS TRANSACTION (a venue that is no peer's
// -- C's, an unknown id, a peer whose membership ended -- is ErrVenue, K-33), the row is written by
// InsertManualSiteTransaction, and the database's site gate has the last word (strict: a
// membership that ends between the read and the INSERT refuses it -- 23514, ErrVenue). The trail
// row is this business's, in the same transaction, like every manual record's.
func (r *Recorder) recordAtPartner(ctx context.Context, tx pgx.Tx, e Entry, backdated bool, out *Recorded) error {
	venues, err := db.HoldingOn(tx).SiteLocations(ctx)
	if err != nil {
		return fmt.Errorf("read the partner venues: %w", err)
	}
	venue, ok := venues[e.SiteLocationID]
	if !ok {
		return ErrVenue
	}
	params := store.InsertManualSiteTransactionParams{
		TenantID:       e.TenantID,
		EmployeeID:     e.EmployeeID,
		EnteredBy:      e.EnteredBy,
		Type:           string(e.Direction),
		OccurredAt:     e.At.UTC(),
		Trust:          tap.TrustBase,
		SiteTenantID:   venue.SiteTenantID,
		SiteLocationID: venue.LocationID,
	}
	if e.Note != "" {
		n := e.Note
		params.Note = &n
	}
	row, err := store.New(tx).InsertManualSiteTransaction(ctx, params)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == "holding_site_gate" {
			return ErrVenue
		}
		return manualRefusal(err)
	}
	*out = Recorded{
		SelfDecided: out.SelfDecided,
		ID:          row.ID,
		At:          row.OccurredAt,
		CreatedAt:   row.CreatedAt,
		Direction:   Direction(deref(row.Type)),
		Verdict:     row.Verdict,
		Channel:     row.Channel,
		Backdated:   backdated,
		EmployeeID:  e.EmployeeID,
	}
	if row.Trust != nil {
		out.Trust = *row.Trust
	}
	return r.trailOf(ctx, tx, e, backdated, true, out)
}

// recordAtAnchor is the write of a record that answers a punch claim (Entry.AnchorID, M15-16): filed
// at the anchor's local venue by InsertManualTransactionAtAnchor, which reads that venue from the
// anchor row under the tenant and the person. No row means the anchor names no local venue (or is
// not this person's -- the caller read it under the same predicate, so that is not reachable from
// it): ErrVenue, nothing written. The trail row is the record's own, like every manual record's.
func (r *Recorder) recordAtAnchor(ctx context.Context, tx pgx.Tx, e Entry, v Verdict, backdated bool, out *Recorded) error {
	params := store.InsertManualTransactionAtAnchorParams{
		TenantID:   e.TenantID,
		EmployeeID: e.EmployeeID,
		AnchorID:   e.AnchorID,
		EnteredBy:  e.EnteredBy,
		Pending:    !v.Approved(),
		Type:       string(e.Direction),
		OccurredAt: e.At.UTC(),
		Trust:      tap.TrustBase,
	}
	if e.Note != "" {
		n := e.Note
		params.Note = &n
	}
	row, err := store.New(tx).InsertManualTransactionAtAnchor(ctx, params)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrVenue
		}
		return manualRefusal(err)
	}
	*out = Recorded{
		SelfDecided: out.SelfDecided,
		ID:          row.ID,
		At:          row.OccurredAt,
		CreatedAt:   row.CreatedAt,
		Direction:   Direction(deref(row.Type)),
		Verdict:     row.Verdict,
		Channel:     row.Channel,
		Backdated:   backdated,
		EmployeeID:  e.EmployeeID,
	}
	if row.Trust != nil {
		out.Trust = *row.Trust
	}
	return r.trailOf(ctx, tx, e, backdated, false, out)
}

// recordAtVenue is Record's write for the day modal's dialog (M17-30 choice 3): the venue is the entry's, resolved by
// InsertManualTransactionAtVenue inside this business and active (zero rows -- the person was read above -- is
// ErrVenue), the department the person's own.
func (r *Recorder) recordAtVenue(ctx context.Context, tx pgx.Tx, e Entry, v Verdict, backdated bool, out *Recorded) error {
	params := store.InsertManualTransactionAtVenueParams{
		TenantID:   e.TenantID,
		EmployeeID: e.EmployeeID,
		LocationID: e.LocationID,
		EnteredBy:  e.EnteredBy,
		Pending:    !v.Approved(),
		Type:       string(e.Direction),
		OccurredAt: e.At.UTC(),
		Trust:      tap.TrustBase,
	}
	if e.Note != "" {
		n := e.Note
		params.Note = &n
	}
	row, err := store.New(tx).InsertManualTransactionAtVenue(ctx, params)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrVenue
		}
		return manualRefusal(err)
	}
	*out = Recorded{
		SelfDecided: out.SelfDecided,
		ID:          row.ID,
		At:          row.OccurredAt,
		CreatedAt:   row.CreatedAt,
		Direction:   Direction(deref(row.Type)),
		Verdict:     row.Verdict,
		Channel:     row.Channel,
		Backdated:   backdated,
		EmployeeID:  e.EmployeeID,
	}
	if row.Trust != nil {
		out.Trust = *row.Trust
	}
	return r.trailOf(ctx, tx, e, backdated, false, out)
}

// trailOf writes a manual record's audit row in the record's transaction and keeps its id on out.
//
// THE TRAIL IS WRITTEN SECOND AND INSIDE THE SAME TRANSACTION. If it fails, the record is rolled
// back with it -- see Trail's comment for why that is the right direction here and the wrong one
// almost everywhere else.
func (r *Recorder) trailOf(ctx context.Context, tx pgx.Tx, e Entry, backdated, partner bool, out *Recorded) error {
	auditID, err := r.trail.RecordTx(ctx, tx, audit.Event{
		TenantID: e.TenantID,
		ActorID:  &e.EnteredBy,
		Action:   Action,
		Target:   e.EmployeeID.String(),
		Detail: detail{
			Direction: string(e.Direction),
			// BOTH INSTANTS COME FROM THE ROW, NOT FROM THE REQUEST. occurred_at is what the
			// database stored and created_at is what it stamped, so the trail cannot disagree
			// with the record it describes.
			OccurredAt:    out.At.UTC().Format(time.RFC3339),
			CreatedAt:     out.CreatedAt.UTC().Format(time.RFC3339),
			Verdict:       out.Verdict,
			Channel:       out.Channel,
			RecordID:      out.ID.String(),
			Backdated:     backdated,
			HasNote:       e.Note != "",
			PartnerVenue:  partner,
			SelfDecided:   out.SelfDecided,
			HeldForReview: e.HoldForReview,
		},
	})
	if err != nil {
		return err
	}
	out.AuditID = auditID
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
