// Package shifts is the shift plan's database write path (M17-14; docs/plan/m17-ik.md M17-14, ADR 0052 "M17-12
// uygulama notu" and "M17-14 uygulama notu"; migrations 00142, 00143): a person's days at one unit, rewritten in one
// transaction with its log (M17-15 adds copying a week and applying a template on top of it). The arithmetic is
// internal/domain/shiftplan's (pure); this package reads the facts, asks it, and writes -- internal/domain/tap (pure)
// beside internal/domain/checkin (database) is the precedent.
//
// A WRITE IS A REPLACE OF DAYS (ReplaceDays): {person, unit (venue, department), dates, slices}. For each date the
// unit's live rows of that person are removed (a 'removed' child each -- nothing is deleted or updated) and every
// slice becomes a row with its 'created' child, under one parent entry (replace_days). No slice empties the days.
// The single-row acts (create, edit the times, delete) are a one-date replace: the cell's rows plus the new,
// changed or missing one (the card's *Liste düzeltmesi* 4: no endpoint of their own).
//
// EVERY CHECK RUNS FOR EVERY DATE BEFORE ANYTHING IS WRITTEN (HR-REF §2.4, §2.12/4). THE ORDER IS A DISCLOSURE
// RULE (M17-14 round 2): a refusal that needs no knowledge of the person comes before any that does, so a write
// that cannot succeed anyway (a locked week, slices that clash with each other) says nothing about the person.
//
//	0 the boundary (ParseReplaceDays; the domain checks the command again): 1-7 distinct dates of one ISO week,
//	  0-8 slices, start != end; a label of the closed six or slices, never both (M17-23);
//	1 the transaction: the actor's mark first, then the person's shift-plan lock (LockPlanPerson: its own
//	  namespace, never the tap's), then the person's 'leave:' lock (both arms: the slice arm may end a label --
//	  M17-23); the server's clock is read after the locks;
//	2 the scope: permission.Decide(actor, ActShiftPlan, the unit's venue) in the same transaction -- an
//	  out-of-scope unit answers exactly as a unit that does not exist (ErrUnknownUnit), then the pair's two
//	  halves must agree (ErrUnitMismatch; M17-12's hand-over D4);
//	3 the plan lock: a date whose week has locked (its Monday has begun in the business's zone, the server's
//	  clock) refuses the write -- no exception, managers included (Ç7);
//	4 the write's own slices do not clash with each other (SH-14);
//	5 the person: on the roster, not archived, every date inside the employment window. A person the actor may
//	  not read (permission.ActEmployeeRead over the profile venue -- another branch's cover) gets ONE dateless
//	  answer for all three (ErrUnknownPerson); a person the actor may read is told the date;
//	5a THE LABEL ARM ONLY (M17-23 steps 7-10, internal/domain/leave's half, LeavePlan.PlanDays): every date's
//	  Monday home unit against ActLeaveMark (403: a cover person's label is not this branch's to write); no ADR 0037
//	  refusal (a planned label is gross); one live leave a day (409: another unit's label, named by its unit, date
//	  and -- when the reader may see that record -- its type; real leave); the planning gates (400). The slice arm
//	  only learns which of its unit's planned labels on the dates it ends;
//	6 ownership: a live row is the cell's iff its unit is the target pair -- another unit's row is kept, and a
//	  new slice that clashes with one is refused (SH-12). A label removes the unit's own rows and leaves every other
//	  unit's (SH-16: the label is the person's, the row the unit's);
//	7 the write: the parent, the 'removed' and 'created' children, then the label rows under the same parent
//	  (LeavePlan.WritePlan). A press that only changes a label writes a parent without children.
//
// THE DATABASE HOLDS THE LOCK TOO (00142's INSERT-time belt, 00143's commit-time one -- tappa_app sessions only):
// both refuse with TS001 on shift_plan_week_is_open, the second as Commit's error; both become ErrWeekLocked here
// (weekLockedFrom), so a clock skew between this server and the database's at the boundary still answers 403.
//
// THE PLAN IS GROSS AND DECIDES NOTHING: a linked manager may plan their own shifts (ADR 0037's self-decision list
// does not name the plan); the plan does not change hours, a verdict, overtime or a business day, and does not
// feed lateness (ADR 0052 open item 8).
package shifts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Database is the one method the service needs: a tenant transaction (db.DB.WithTenant).
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Actor is the verified panel admin a write is made for: adminauth.Actor in production (only Verify makes one), whose
// Mark names it in the transaction for 00142's actor belt. The consumer's interface (CLAUDE.md §7).
type Actor interface {
	TenantID() uuid.UUID
	AdminUserID() uuid.UUID
	Mark(ctx context.Context, tx pgx.Tx) error
}

// Service writes the plan.
type Service struct {
	data Database
	// now is the server's clock the plan lock is measured with (Staff.now's pattern): time.Now in production, an
	// instant in a test.
	now func() time.Time
	// beforeWrite, when set, runs inside the write's transaction after every check and before the first INSERT --
	// a test's window, with the person's shift-plan lock held. nil in production.
	beforeWrite func(ctx context.Context)
	// labels is the grid's day-label reader (WithLabels; M17-23 binds it). nil: the grid draws no label.
	labels Labels
	// leave is the label arm's other half (WithLeave; M17-23): the person's 'leave:' lock, the label's view, its
	// conflicts and its gates, and the label rows the write records. nil: a label is refused (ErrNoLabels) and the
	// slice arm touches no label.
	leave LeavePlan
	// logLabels is the plan log's label lines (WithLogLabels; M17-23 choice 7). nil: the log draws none.
	logLabels LogLabels
	// trail is the templates' audit trail (WithTrail; M17-15). nil: a template is neither saved nor deleted.
	trail Trail
}

// New wires the service. A nil database is refused.
func New(data Database, opts ...Option) (*Service, error) {
	if data == nil {
		return nil, errors.New("shifts: nil database")
	}
	s := &Service{data: data, now: time.Now}
	for _, o := range opts {
		o(s)
	}
	return s, nil
}

// The refusals. Each is a sentinel the panel maps to its status and sentence; the ones that carry a fact (a date, a
// week, the other unit's row) are typed errors that answer errors.Is with their sentinel.
var (
	// ErrInvalid: the command is not a replace of days -- a malformed id, date or time, no date, more than seven,
	// a repeated date, dates of two weeks, more than eight slices, a start without an end. 400.
	ErrInvalid = errors.New("shifts: not a valid replace of days")
	// ErrSameStartEnd: a slice whose start is its end. 400, "Each shift must have different start and end times".
	ErrSameStartEnd = errors.New("shifts: a shift's start is its end")
	// ErrUnknownUnit: the venue or the department is not this business's -- OR IT IS OUTSIDE THE ACTOR'S SCOPE.
	// The two are one answer (M17-04 note 4): no row, no trail, nothing about which.
	ErrUnknownUnit = errors.New("shifts: no such unit")
	// ErrUnitMismatch: the department does not sit under the venue (M17-12's hand-over D4). 400. It is answered
	// only after the scope has allowed BOTH venues, so it tells a branch manager nothing they could not see.
	ErrUnitMismatch = errors.New("shifts: the department is not under that venue")
	// ErrUnknownPerson: the person is not on this business's roster, or is archived (deactivated) -- and, for a
	// person the actor may not read, also a date outside the employment window. One answer, no date. 404.
	ErrUnknownPerson = errors.New("shifts: the person cannot be planned")
	// ErrOutsideEmployment: a date is before the hire date or after the termination date (*EmploymentError).
	ErrOutsideEmployment = errors.New("shifts: a date is outside the person's employment")
	// ErrWeekLocked: the week's plan has locked (*WeekLockedError) -- the Go gate's refusal and the database
	// belts' (TS001), at the INSERT or at the commit.
	ErrWeekLocked = errors.New("shifts: the week's plan is locked")
	// ErrSelfOverlap: two slices of the write clash with each other (SH-14). 409.
	ErrSelfOverlap = errors.New("shifts: the write's shifts overlap each other")
	// ErrClash: a slice clashes with the person's live row at another unit (*ClashError; SH-12). 409.
	ErrClash = errors.New("shifts: the person has a shift at another unit at that time")
	// ErrNoLabels: a label was asked of a service that has no leave half (WithLeave). 503; nothing is written.
	ErrNoLabels = errors.New("shifts: day labels are not available")
)

// EmploymentError names the first date outside the person's employment window.
type EmploymentError struct{ Date workweek.Date }

func (e *EmploymentError) Error() string {
	return "shifts: " + e.Date.String() + " is outside the person's employment"
}

// Is makes errors.Is(err, ErrOutsideEmployment) true.
func (e *EmploymentError) Is(target error) bool { return target == ErrOutsideEmployment }

// WeekLockedError names the locked week by its Monday.
type WeekLockedError struct{ Week workweek.Week }

func (e *WeekLockedError) Error() string {
	return "shifts: the plan of the week of " + e.Week.String() + " is locked"
}

// Is makes errors.Is(err, ErrWeekLocked) true.
func (e *WeekLockedError) Is(target error) bool { return target == ErrWeekLocked }

// ClashError names the other unit's row a slice clashes with: its date, its unit's names and its times. Q85's
// answer (a) (2026-12-20): the editor of a person may see that person's other-branch shift in this narrow form --
// the person being edited, the week being written, the date, the unit's name and the time.
type ClashError struct {
	Date workweek.Date
	// Venue is the other row's venue name; Department its department's, "" for a venue unit.
	Venue, Department string
	Shift             shiftplan.Shift
	// Unit is the other row's unit and VenueRef its venue's external ref (nil when it has none): /v1's answer names
	// the other unit by them (M17-44b choice 8 B8), the panel's sentence by the names.
	Unit     Unit
	VenueRef *string
}

func (e *ClashError) Error() string {
	return fmt.Sprintf("shifts: a shift at another unit on %s from %s to %s", e.Date, e.Shift.Start, e.Shift.End)
}

// Is makes errors.Is(err, ErrClash) true.
func (e *ClashError) Is(target error) bool { return target == ErrClash }

// Written is what one write did.
type Written struct {
	// Entry is the parent log entry.
	Entry uuid.UUID
	// Removed are the live rows the write replaced; Created the rows it wrote, in the command's order (date by
	// date, slice by slice).
	Removed, Created []uuid.UUID
	// Labelled are the day labels the write recorded (the label arm's new planned leave, by date); Unlabelled the
	// unit's labels it ended (M17-23 choice 1). A day that already carried the label is in neither ("unchanged").
	Labelled, Unlabelled []uuid.UUID
}
