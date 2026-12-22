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
}

// QuickLeave reads the component for actor: DayTypes on the Actual side, then -- when the day has a live record in the
// reader's view -- that record's id and status.
func (s *Service) QuickLeave(ctx context.Context, actor Actor, employeeID uuid.UUID, day workweek.Date) (QuickLeave, error) {
	dt, err := s.DayTypes(ctx, actor, employeeID, day, leaverules.Actual)
	if err != nil {
		return QuickLeave{}, err
	}
	out := QuickLeave{DayTypes: dt}
	if dt.Active == "" {
		return out, nil
	}
	recs, err := s.PersonLeave(ctx, actor, employeeID, workweek.Range{From: day, Through: day})
	if err != nil {
		return QuickLeave{}, err
	}
	for _, r := range recs {
		if r.Code == dt.Active && !day.Before(r.From) && !day.After(r.Through) {
			out.ActiveID, out.ActiveStatus = r.ID, r.Status
			return out, nil
		}
	}
	// The record ended between the two reads: draw the buttons, as for a day with none.
	out.Active = ""
	return out, nil
}
