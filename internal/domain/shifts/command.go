package shifts

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/planwire"
)

// The command's bounds (the card): the modal's seven day buttons are its one consumer (PAGES §A.7.1), and a bulk
// write is M17-15's path; the slices are external input, so they are bounded too (CLAUDE.md §7).
// They are planwire's, where the /v1 surface reads them (Q94: it may not import this package).
const (
	MaxDates  = planwire.MaxDates
	MaxSlices = planwire.MaxSlices
)

// Unit is a plan row's unit: M17-08's pair, a venue and the department within it when there is one.
type Unit struct {
	LocationID uuid.UUID
	// DepartmentID is nil for a venue unit.
	DepartmentID *uuid.UUID
}

// Key is the unit's own row -- the department when there is one, else the venue (tenant.Unit.Key's rule): the
// [16]byte shiftplan compares units by.
func (u Unit) Key() [16]byte {
	if u.DepartmentID != nil {
		return *u.DepartmentID
	}
	return u.LocationID
}

// Is reports whether o is the same pair: the same venue and the same department, or both venue units.
func (u Unit) Is(o Unit) bool {
	if u.LocationID != o.LocationID {
		return false
	}
	if u.DepartmentID == nil || o.DepartmentID == nil {
		return u.DepartmentID == nil && o.DepartmentID == nil
	}
	return *u.DepartmentID == *o.DepartmentID
}

// ReplaceDays is one write: the person's days at one unit become exactly Slices, on every date of Dates -- or, with a
// Label, the day label (M17-23: the label arm). No slice and no label leaves the days unplanned.
type ReplaceDays struct {
	EmployeeID uuid.UUID
	Unit
	// Dates: 1-7, distinct, of one ISO week.
	Dates []workweek.Date
	// Slices: 0-8, each with a start that is not its end. The same slices are written on every date.
	Slices []shiftplan.Shift
	// Label is the day label the dates take (one of LabelKinds; M17-23 choice 1): "" is the slice arm. A label and a
	// slice together are no command (ErrInvalid) -- the editor closes the times when a label is chosen, so a press
	// carrying both is a client's fault and is not silently dropped.
	Label LabelKind
}

// Week is the one week the dates fall in (valid once check has passed).
func (c ReplaceDays) Week() workweek.Week { return workweek.WeekOf(c.Dates[0]) }

// check is step 0 again, inside the domain: the handler parses with ParseReplaceDays, and a caller that builds the
// command by hand meets the same rules.
func (c ReplaceDays) check() error {
	if c.EmployeeID == uuid.Nil || c.LocationID == uuid.Nil || (c.DepartmentID != nil && *c.DepartmentID == uuid.Nil) {
		return ErrInvalid
	}
	return c.checkShape()
}

// checkShape is check without the ids: /v1 names the person and the venue by their refs (APIReplaceDays) and checks
// the dates and slices before the transaction's first statement.
func (c ReplaceDays) checkShape() error {
	if c.DepartmentID != nil && *c.DepartmentID == uuid.Nil {
		return ErrInvalid
	}
	if len(c.Dates) == 0 || len(c.Dates) > MaxDates || len(c.Slices) > MaxSlices {
		return ErrInvalid
	}
	if c.Label != "" && (!c.Label.Known() || len(c.Slices) > 0) {
		return ErrInvalid
	}
	week := workweek.WeekOf(c.Dates[0])
	seen := make(map[workweek.Date]bool, len(c.Dates))
	for _, d := range c.Dates {
		if !d.Valid() || seen[d] || !week.Contains(d) {
			return ErrInvalid
		}
		seen[d] = true
	}
	for _, s := range c.Slices {
		if !s.Valid() {
			return ErrInvalid
		}
	}
	// Ordered after the shape: a press with a broken field and a zero-length slice names the broken field first.
	for _, s := range c.Slices {
		if s.Start == s.End {
			return ErrSameStartEnd
		}
	}
	return nil
}

// RawReplaceDays is the press as the form sent it: every value a string, the slices as two parallel lists.
type RawReplaceDays struct {
	Employee, Location, Department string
	Dates                          []string
	Starts, Ends                   []string
	// Label is the day label's code; "" (or blank) is the slice arm.
	Label string
}

// ParseReplaceDays is the boundary (step 0): ids, ISO dates (workweek.ParseDate), HH:MM times (shiftplan.ParseClock)
// and the label's code, then the command's own rules. An empty Department is a venue unit. Anything malformed -- a
// label outside the closed six, a label with a slice -- is ErrInvalid; a slice whose start is its end is
// ErrSameStartEnd. The errors never echo the input.
func ParseReplaceDays(raw RawReplaceDays) (ReplaceDays, error) {
	var c ReplaceDays
	var err error
	if c.EmployeeID, err = uuid.Parse(strings.TrimSpace(raw.Employee)); err != nil {
		return ReplaceDays{}, ErrInvalid
	}
	if c.LocationID, err = uuid.Parse(strings.TrimSpace(raw.Location)); err != nil {
		return ReplaceDays{}, ErrInvalid
	}
	if dep := strings.TrimSpace(raw.Department); dep != "" {
		id, err := uuid.Parse(dep)
		if err != nil {
			return ReplaceDays{}, ErrInvalid
		}
		c.DepartmentID = &id
	}
	c.Label = LabelKind(strings.TrimSpace(raw.Label))
	// The lists are bounded before they are read: a press of a thousand dates costs a thousand parses otherwise.
	if len(raw.Dates) == 0 || len(raw.Dates) > MaxDates || len(raw.Starts) != len(raw.Ends) || len(raw.Starts) > MaxSlices {
		return ReplaceDays{}, ErrInvalid
	}
	for _, s := range raw.Dates {
		d, err := workweek.ParseDate(strings.TrimSpace(s))
		if err != nil {
			return ReplaceDays{}, ErrInvalid
		}
		c.Dates = append(c.Dates, d)
	}
	for i := range raw.Starts {
		start, err := shiftplan.ParseClock(strings.TrimSpace(raw.Starts[i]))
		if err != nil {
			return ReplaceDays{}, ErrInvalid
		}
		end, err := shiftplan.ParseClock(strings.TrimSpace(raw.Ends[i]))
		if err != nil {
			return ReplaceDays{}, ErrInvalid
		}
		c.Slices = append(c.Slices, shiftplan.Shift{Start: start, End: end})
	}
	if err := c.check(); err != nil {
		return ReplaceDays{}, err
	}
	return c, nil
}

// lockedWeek is step 4's rule over the command's dates (they are one week, so it is one question): the week whose
// plan has locked at now in zone, and true; false when it is open. workweek.Week.Locked: now >= the first instant of
// its Monday in the business's zone, inclusive (SL-04, SL-05; SL-03 in winter).
func lockedWeek(dates []workweek.Date, now time.Time, zone *time.Location) (workweek.Week, bool) {
	for _, d := range dates {
		if w := workweek.WeekOf(d); w.Locked(now, zone) {
			return w, true
		}
	}
	return workweek.Week{}, false
}

// outsideEmployment is step 3's window over the dates: the first date before the hire date or after the
// termination date, and true. A date that was not recorded bounds nothing (workweek.Employment).
func outsideEmployment(dates []workweek.Date, e workweek.Employment) (workweek.Date, bool) {
	for _, d := range dates {
		if (!e.Hire.Zero() && d.Before(e.Hire)) || (!e.Termination.Zero() && d.After(e.Termination)) {
			return d, true
		}
	}
	return workweek.Date{}, false
}
