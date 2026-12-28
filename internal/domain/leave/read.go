package leave

// read.go -- WHAT THE GATES READ (M17-22 choices 6, 8, 9): the person's live records, the punches of the counted
// periods and the annual entitlement rows, read once, under the person's leave lock, in the write's own transaction --
// so two concurrent writes of one person cannot pass the same limit together (choice 6), and a backdated day that
// pushes a later one out is measured (LL-09's server side).
//
// THE PERIODS ARE NOT CLIPPED (the card's pitfall): the gates count the whole period -- the record's year for the
// annual counter, every day's calendar year for sick, every maternity episode -- never a display window. The person's
// live records are read whole (one person's history is small); the punches over the years the days touch, from the
// earliest maternity record when that is earlier, to the end of the year after the last day (an episode runs a year).
//
// TWO PUNCH SETS (choice 2.7 and Q92 (a)):
//   - blocking: a punch on a day refuses the day (409) -- ok, a flag no review rejected (a PENDING flag too), every
//     channel, a manual row and a holding tap of the person included; never practice, reject or ignored.
//   - countable (Punched): M17-27's set -- ok, or a flag a review approved. A leave day with one enters no counter
//     (Q92 (a)); a pending flag does not, because it may yet be rejected.
//
// No plan is read (Q93 (a)): every marked sick day counts, a rest day inside an illness included.
//
// THE PLANNING SIDE (M17-23 step 10) reads the same facts through the same function, with the counters' Planning filter
// (leaverules.Planning: planned labels count) and only what its code's gate reads (need): the annual entitlement rows
// only for the annual counter -- annual itself and unpaid's opening (LL-13: a sick or maternity label never looks the
// allowance up) -- and the punches only where a counter reads them (a rest label reads neither: LL-14 (c)).

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// liveRecord is one live record of the person, with its id (to leave a record out of its own checks), its origin
// and -- for a roster label -- the unit that wrote it (the plan arm's conflicts, M17-23 choice 2).
type liveRecord struct {
	id     uuid.UUID
	rule   leaverules.Record
	origin string
	// unit is the record's unit; nil for a Work Hours record.
	unit *shifts.Unit
}

// planned reports whether the record is a roster label that is still only planned (no submitted or approved step).
func (r liveRecord) planned() bool {
	return r.origin == originShiftPlan && r.rule.Status == leaverules.Planned
}

// need is what a gate reads besides the records (M17-23, LL-13): the annual entitlement rows, the punches.
type need struct{ entitlements, punches bool }

// needAll is a real leave write's: Mark and Confirm read every input (the punch 409 needs the punches).
var needAll = need{entitlements: true, punches: true}

// needOf is the planning gate's reads for a label of code: the allowance only for the annual counter (annual, and
// unpaid's opening, which asks whether the allowance is used up); the punches wherever a counter reads them; a rest
// label reads neither.
func needOf(code leaverules.Code) need {
	switch code {
	case leaverules.Annual, leaverules.Unpaid:
		return needAll
	case leaverules.Sick, leaverules.Maternity:
		return need{punches: true}
	}
	return need{}
}

// facts is what the gates read about one person.
type facts struct {
	records      []liveRecord
	blocking     map[workweek.Date]bool
	punched      []workweek.Date
	entitlements []leaverules.Entitlement
}

// blocked reports whether any of days has a blocking punch.
func (f facts) blocked(days []workweek.Date) bool {
	for _, d := range days {
		if f.blocking[d] {
			return true
		}
	}
	return false
}

func (f facts) rules() []leaverules.Record {
	out := make([]leaverules.Record, 0, len(f.records))
	for _, r := range f.records {
		out = append(out, r.rule)
	}
	return out
}

// without is records less the one with id.
func without(records []liveRecord, id uuid.UUID) []liveRecord {
	out := make([]liveRecord, 0, len(records))
	for _, r := range records {
		if r.id != id {
			out = append(out, r)
		}
	}
	return out
}

// The whole history's bounds: one person's live records, read whole.
var (
	firstDay = workweek.Date{Year: 1, Month: time.January, Day: 1}
	lastDay  = workweek.Date{Year: 9999, Month: time.December, Day: 31}
)

// readFacts reads the person's facts for days (non-empty, in order), under the person's leave lock -- the records
// always, the entitlements and the punches as n says.
func (s *Service) readFacts(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, days []workweek.Date, n need) (facts, error) {
	var f facts
	recs, err := q.ListLivePersonLeave(ctx, store.ListLivePersonLeaveParams{
		TenantID: tenantID, EmployeeID: employeeID, FromDay: pgDay(firstDay), ThroughDay: pgDay(lastDay),
	})
	if err != nil {
		return facts{}, fmt.Errorf("leave: read the person's leave: %w", err)
	}
	for _, r := range recs {
		lr := liveRecord{id: r.ID, origin: r.Origin, rule: leaverules.Record{
			Code: leaverules.Code(r.TypeCode), From: dateOf(r.StartDate), Through: dateOf(r.EndDate),
			Status: statusOf(stateFrom(r.BornStatus, r.Submitted, r.Approved, false, false)),
		}}
		if r.LocationID != nil {
			lr.unit = &shifts.Unit{LocationID: *r.LocationID, DepartmentID: r.DepartmentID}
		}
		f.records = append(f.records, lr)
	}
	f.blocking = map[workweek.Date]bool{}
	if !n.entitlements && !n.punches {
		return f, nil
	}
	if n.entitlements {
		if err := s.readEntitlements(ctx, q, tenantID, employeeID, &f); err != nil {
			return facts{}, err
		}
	}
	if !n.punches {
		return f, nil
	}
	return s.readPunches(ctx, q, tenantID, employeeID, days, f)
}

// readEntitlements reads the person's live annual allowance rows into f.
func (s *Service) readEntitlements(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, f *facts) error {
	ents, err := q.ListLiveAnnualEntitlements(ctx, store.ListLiveAnnualEntitlementsParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return fmt.Errorf("leave: read the annual entitlements: %w", err)
	}
	for _, e := range ents {
		f.entitlements = append(f.entitlements, leaverules.Entitlement{
			Days: int(e.Days), From: dateOf(e.EffectiveFrom), CreatedAt: e.CreatedAt, ID: e.ID,
		})
	}
	return nil
}

// readPunches reads the person's punches over the counted periods: the blocking days and the countable ones.
func (s *Service) readPunches(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, days []workweek.Date, f facts) (facts, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return facts{}, fmt.Errorf("leave: read the business's zone: %w", err)
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return facts{}, fmt.Errorf("leave: load the business's zone: %w", err)
	}
	from, through := punchWindow(f.records, days)
	// One calendar day wider on each side: a punch's day is its business day's, which may be the calendar day before.
	person := employeeID
	punches, err := q.ListLeavePunches(ctx, store.ListLeavePunchesParams{
		TenantID: tenantID, EmployeeID: &person,
		FromAt: workweek.StartOfDay(from.AddDays(-1), zone), UntilAt: workweek.StartOfDay(through.AddDays(2), zone),
	})
	if err != nil {
		return facts{}, fmt.Errorf("leave: read the person's punches: %w", err)
	}
	seen := map[workweek.Date]bool{}
	for _, p := range punches {
		d := tenant.PunchDay(zone, p.BusinessDayStart, p.OccurredAt)
		f.blocking[d] = true
		if p.Countable && !seen[d] {
			seen[d] = true
			f.punched = append(f.punched, d)
		}
	}
	return f, nil
}

// punchWindow is the counted periods' span for days: 1 January of the first day's year (earlier when a maternity
// record starts earlier -- its episode is counted whole) to 31 December of the year after the last day.
func punchWindow(records []liveRecord, days []workweek.Date) (from, through workweek.Date) {
	first, last := days[0], days[len(days)-1]
	from = workweek.Date{Year: first.Year, Month: time.January, Day: 1}
	for _, r := range records {
		if r.rule.Code == leaverules.Maternity && r.rule.From.Before(from) {
			from = r.rule.From
		}
	}
	through = workweek.Date{Year: last.Year + 1, Month: time.December, Day: 31}
	if through.After(lastDay) {
		through = lastDay
	}
	return from, through
}

// refused is a gate's refusal: its reason and, for the annual counter, the year and that year's usage -- the planning
// side's sentence names the most days the year can take and how many it holds (LL-12).
type refused struct {
	reason leaverules.Reason
	year   int
	annual leaverules.AnnualUsage
}

// gate is Mark's and Confirm's step 9 (side Actual) and the plan arm's step 10 (side Planning, M17-23) -- ONE
// orchestration over leaverules, the counters' filter the only difference: the day-type gate for every day (the
// employment type, the type's switch, the single-day limits, unpaid's opening), then the multi-day forms of the
// counters over all the days at once -- the annual counter, the sick and maternity limits, the weekly-off cap.
//
// THE ANNUAL COUNTER'S YEAR: a real record belongs to its start year (AnnualFor's rule), so the Actual side asks the
// start year's counter about every day; a roster label is one day, so the Planning side splits the days by year and
// asks each year's counter about its own days (a 28 Dec - 3 Jan week; Fits does not look at the days' year).
//
// records must not contain the record being confirmed (a planned label is counted by the annual counter, so leaving it
// out and adding its day is the same count; the actual side of the limits never counted it), nor -- on the Planning
// side -- the labels the write ends.
func gate(side leaverules.Context, code leaverules.Code, days []workweek.Date, staffing leaverules.Staffing, f facts, cfg Config) refused {
	rules := f.rules()
	for _, d := range days {
		in := leaverules.FactsFor(leaverules.Input{
			Context: side, Day: d, Staffing: staffing, Records: rules, Punched: f.punched,
			Entitlements: f.entitlements, Types: cfg.Types, Settings: cfg.Settings,
		})
		// The day's active label is the overlap's question (answered before the gate): a new mark is asked about.
		in.Active = ""
		for _, c := range leaverules.Gate(in) {
			if c.Code == code && !c.Enabled {
				return refused{reason: c.Reason, year: d.Year, annual: in.Annual}
			}
		}
	}
	switch code {
	case leaverules.Annual:
		for _, g := range annualYears(side, days) {
			usage := leaverules.AnnualFor(g.year, staffing, f.entitlements, cfg.Settings.AnnualDefaultDays, rules, f.punched)
			if !usage.Fits(g.days) {
				return refused{reason: leaverules.ReasonAnnualUsedUp, year: g.year, annual: usage}
			}
		}
	case leaverules.Sick, leaverules.Maternity:
		marked := leaverules.Marked(code, side, rules, f.punched)
		if leaverules.Blocks(code, cfg.Types.Config(code).Limit(), marked, days) {
			if code == leaverules.Sick {
				return refused{reason: leaverules.ReasonSickLimit}
			}
			return refused{reason: leaverules.ReasonMaternityLimit}
		}
	case leaverules.WeeklyOff:
		if !leaverules.WeeklyOffsFit(side, rules, days, cfg.Settings.WeeklyOffCap) {
			return refused{reason: leaverules.ReasonWeeklyOffCap}
		}
	}
	return refused{}
}

// yearDays is one annual counter's question: a year and the adding days it is asked about.
type yearDays struct {
	year int
	days []workweek.Date
}

// annualYears groups days (in order) for the annual counter: one group, the first day's year, on the Actual side (a
// record belongs to its start year); a group per calendar year, in order, on the Planning side (a label is one day).
func annualYears(side leaverules.Context, days []workweek.Date) []yearDays {
	if side != leaverules.Planning {
		return []yearDays{{year: days[0].Year, days: days}}
	}
	var out []yearDays
	for _, d := range days {
		if n := len(out); n > 0 && out[n-1].year == d.Year {
			out[n-1].days = append(out[n-1].days, d)
			continue
		}
		out = append(out, yearDays{year: d.Year, days: []workweek.Date{d}})
	}
	return out
}
