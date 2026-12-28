package leave

// quick.go -- THE QUICK-LEAVE COMPONENT'S READ (M17-25, for M17-35's day modal; HR-REF §3.3.1, PAGES §B.8.4). It adds
// no rule: the buttons, their reasons and the badges are DayTypes -- editor.go's one gate and counter reader -- on the
// Actual side (the day modal is Work Hours'); every closed reason has passed leave.RefusalFor there. The one thing the
// component needs beyond it is the day's live record's id and status ("Remove" names the record; a pending one carries
// ⏳), read through PersonLeave -- view.go's one definition, the same ActLeaveRead rule DayTypes' Active obeys.
//
// THE CALLER PASSES THE SCOPE CHECK FIRST (M17-17's audit): DayTypes answers a person who is not on the roster with
// ErrUnknownPerson and an unmarkable one with six closed buttons -- the day modal reaches it only for a person and a
// day its own gate already let through (M17-34's grid, M17-35's route class).
//
// Both reads are advisory, each in its own read transaction: a press is judged again by the write (Mark, Cancel) under
// the person's leave lock.
//
// THE PAYROLL WEEK'S LOCK IS THE CALLER'S (M17-35 choice 6; M17-25's hand-off and its 2026-12-22 correction): the day
// modal reads it from the person's grid row -- the home unit's week (M17-31), the page's lock when there is no row --
// and passes it in; this package reads no lock. Locked closes every new mark (Gate's priority 1, ReasonWeekLocked) and
// Confirm, and the Remove of a pending or approved REAL record; a PLANNED record's Remove stays open, because the lock
// does not stop it (FD-6; M17-31 choice 8's belt lets it through). The write enforces the lock either way: a press that
// races a lock is refused with shifts.ErrWeekLocked and writes nothing.

import (
	"context"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// QuickLeave is the component's read: the day types, and the active record's id and status.
type QuickLeave struct {
	DayTypes
	// ActiveID and ActiveStatus are the day's live record in the reader's view; zero when DayTypes.Active is "".
	ActiveID     uuid.UUID
	ActiveStatus leaverules.Status
	// Locked is the caller's lock flag for the day's payroll week, as passed in.
	Locked bool
}

// ConfirmOpen reports whether Confirm is drawn pressable: the day's live record is a planned label and the week is
// not locked.
func (q QuickLeave) ConfirmOpen() bool {
	return q.ActiveID != uuid.Nil && q.ActiveStatus == leaverules.Planned && !q.Locked
}

// RemoveOpen reports whether Remove is drawn pressable: there is a live record, and either the week is not locked or
// the record is a planned label (the lock does not stop a plan's Remove).
func (q QuickLeave) RemoveOpen() bool {
	return q.ActiveID != uuid.Nil && (!q.Locked || q.ActiveStatus == leaverules.Planned)
}

// withLock is QuickLeave under the lock flag: on a markable day every code but the active one is closed with
// ReasonWeekLocked -- Gate's priority 1, which outranks the punch and every other reason, so a reason drawn open to be
// withheld (RefusalFor) is closed by a reason that names nothing of the person. ReasonWeekLocked is not withheld
// (TestQuickLeave_TheLockClosesNewMarks pins it). The active code keeps its button: it is the record's, not a new mark,
// and Remove is RemoveOpen's question. A day that is not the reader's to mark keeps its six reasonless closed buttons.
func withLock(q QuickLeave, locked bool) QuickLeave {
	q.Locked = locked
	if !locked || !q.Markable {
		return q
	}
	types := make([]DayType, len(q.Types))
	for i, t := range q.Types {
		if t.Code != q.Active {
			t = DayType{Code: t.Code, Reason: leaverules.ReasonWeekLocked}
		}
		types[i] = t
	}
	q.Types = types
	return q
}

// QuickLeave reads the component for actor: DayTypes on the Actual side, then -- when the day has a live record in the
// reader's view -- that record's id and status; locked is the caller's lock flag for the day's week (the file's
// comment).
func (s *Service) QuickLeave(ctx context.Context, actor Actor, employeeID uuid.UUID, day workweek.Date, locked bool) (QuickLeave, error) {
	dt, err := s.DayTypes(ctx, actor, employeeID, day, leaverules.Actual)
	if err != nil {
		return QuickLeave{}, err
	}
	out := QuickLeave{DayTypes: dt}
	if dt.Active == "" {
		return withLock(out, locked), nil
	}
	recs, err := s.PersonLeave(ctx, actor, employeeID, workweek.Range{From: day, Through: day})
	if err != nil {
		return QuickLeave{}, err
	}
	for _, r := range recs {
		if r.Code == dt.Active && !day.Before(r.From) && !day.After(r.Through) {
			out.ActiveID, out.ActiveStatus = r.ID, r.Status
			return withLock(out, locked), nil
		}
	}
	// The record ended between the two reads: draw the buttons, as for a day with none.
	out.Active = ""
	return withLock(out, locked), nil
}
