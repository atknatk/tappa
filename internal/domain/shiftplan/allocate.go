package shiftplan

import (
	"bytes"
	"slices"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// UnitShare is one unit's part of a person's week after the contract is split.
type UnitShare struct {
	Unit [16]byte
	// Planned is the unit's planned minutes: the grid's "Planned Hours".
	Planned int64
	// Fixed is the part of Planned the contract covers.
	Fixed int64
	// Overtime is Planned - Fixed: the grid's "Overtime"; 0 without a contract.
	Overtime int64
}

// Allocation is a person's week with the contract split across the units that planned it.
type Allocation struct {
	// Contract is the week's obligation in minutes (workweek.Contract.WeeklyThreshold); 0 without a contract.
	Contract int64
	// Leave is what the week's paid leave days are worth in minutes (workweek.Contract.LeaveMinutes): paid
	// leave days x one leave day.
	Leave int64
	// Budget is max(0, Contract - Leave): the minutes the contract still asks for -- the grid's "Fixed
	// Hours" (HR-REF §2.7), 0 without a contract.
	Budget int64
	// Units is every planned unit's share, in the order the budget was spent: home first, then the others by
	// key in uuid byte order.
	Units []UnitShare
}

// Allocate splits a person's weekly contract across the units that planned the week -- "contract hours go to
// the home unit first" (HR-REF §2.7; PAGES §D.8):
//
//	contract = c.WeeklyThreshold()           leaveDay = c.LeaveDayMinutes(divisor)
//	budget   = max(0, contract - w.PaidLeaveDays x leaveDay)
//	for each unit u, home first, then by key: fixed_u = min(budget, planned_u); OT_u = planned_u - fixed_u;
//	                                         budget -= fixed_u
//	contract <= 0: fixed_u = planned_u, OT_u = 0   (no contract, no overtime)
//
// The budget reads PaidLeaveDays alone, across all units -- AnnualLeaveDays never cuts it (PA-03) -- and a paid
// leave day of any type is worth the same (PA-02). Overtime lands on the unit that planned it (PA-04).
//
// home is the person's home unit key that week (tenant.Unit.Key() of workweek.Resolve's row); the zero key is
// no home unit (K-14: a person with no unit). A home unit with no slice that week is not in w.Units and takes
// no part: the order is then the other units' alone. The order of the others is uuid byte order, the order
// workweek.Resolve's tie-break and PostgreSQL's uuid comparison use.
//
// divisor is the business's leave divisor (ADR 0052 Ç7); below 1 it is workweek.DefaultLeaveDivisor.
func Allocate(c workweek.Contract, divisor int, home [16]byte, w PersonWeek) Allocation {
	a := Allocation{Contract: c.WeeklyThreshold(), Leave: c.LeaveMinutes(w.PaidLeaveDays, divisor)}
	a.Budget = max(0, a.Contract-a.Leave)

	hasHome := home != [16]byte{}
	order := slices.Clone(w.Units)
	slices.SortStableFunc(order, func(x, y UnitWeek) int {
		xh, yh := hasHome && x.Unit == home, hasHome && y.Unit == home
		switch {
		case xh && !yh:
			return -1
		case yh && !xh:
			return 1
		}
		return bytes.Compare(x.Unit[:], y.Unit[:])
	})

	left := a.Budget
	for _, u := range order {
		s := UnitShare{Unit: u.Unit, Planned: u.PlannedMinutes}
		if a.Contract <= 0 {
			s.Fixed = s.Planned
		} else {
			s.Fixed = min(left, s.Planned)
			left -= s.Fixed
		}
		s.Overtime = s.Planned - s.Fixed
		a.Units = append(a.Units, s)
	}
	return a
}
