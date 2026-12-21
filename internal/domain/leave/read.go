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

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// liveRecord is one live record of the person, with its id (to leave a record out of its own checks).
type liveRecord struct {
	id   uuid.UUID
	rule leaverules.Record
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

// readFacts reads the person's facts for days (non-empty, in order), under the person's leave lock.
func (s *Service) readFacts(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, days []workweek.Date) (facts, error) {
	var f facts
	recs, err := q.ListLivePersonLeave(ctx, store.ListLivePersonLeaveParams{
		TenantID: tenantID, EmployeeID: employeeID, FromDay: pgDay(firstDay), ThroughDay: pgDay(lastDay),
	})
	if err != nil {
		return facts{}, fmt.Errorf("leave: read the person's leave: %w", err)
	}
	for _, r := range recs {
		f.records = append(f.records, liveRecord{id: r.ID, rule: leaverules.Record{
			Code: leaverules.Code(r.TypeCode), From: dateOf(r.StartDate), Through: dateOf(r.EndDate),
			Status: statusOf(stateFrom(r.BornStatus, r.Submitted, r.Approved, false, false)),
		}})
	}

	ents, err := q.ListLiveAnnualEntitlements(ctx, store.ListLiveAnnualEntitlementsParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return facts{}, fmt.Errorf("leave: read the annual entitlements: %w", err)
	}
	for _, e := range ents {
		f.entitlements = append(f.entitlements, leaverules.Entitlement{
			Days: int(e.Days), From: dateOf(e.EffectiveFrom), CreatedAt: e.CreatedAt, ID: e.ID,
		})
	}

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
	f.blocking = make(map[workweek.Date]bool, len(punches))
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

// gate is step 9 on the Actual side: the day-type gate for every day (the employment type, the type's switch, the
// single-day limits, unpaid's opening), then the multi-day forms of the counters over all the days at once -- the
// annual counter of the record's start year, the sick and maternity limits, the weekly-off cap. records must not
// contain the record being confirmed (a planned label is counted by the annual counter, so leaving it out and adding
// its day is the same count; the actual side of the limits never counted it).
func gate(code leaverules.Code, days []workweek.Date, staffing leaverules.Staffing, f facts, cfg Config) leaverules.Reason {
	rules := f.rules()
	for _, d := range days {
		in := leaverules.FactsFor(leaverules.Input{
			Context: leaverules.Actual, Day: d, Staffing: staffing, Records: rules, Punched: f.punched,
			Entitlements: f.entitlements, Types: cfg.Types, Settings: cfg.Settings,
		})
		// The day's active label is the overlap's question (answered before the gate): a new mark is asked about.
		in.Active = ""
		for _, c := range leaverules.Gate(in) {
			if c.Code == code && !c.Enabled {
				return c.Reason
			}
		}
	}
	switch code {
	case leaverules.Annual:
		usage := leaverules.AnnualFor(days[0].Year, staffing, f.entitlements, cfg.Settings.AnnualDefaultDays, rules, f.punched)
		if !usage.Fits(days) {
			return leaverules.ReasonAnnualUsedUp
		}
	case leaverules.Sick, leaverules.Maternity:
		marked := leaverules.Marked(code, leaverules.Actual, rules, f.punched)
		if leaverules.Blocks(code, cfg.Types.Config(code).Limit(), marked, days) {
			if code == leaverules.Sick {
				return leaverules.ReasonSickLimit
			}
			return leaverules.ReasonMaternityLimit
		}
	case leaverules.WeeklyOff:
		if !leaverules.WeeklyOffsFit(leaverules.Actual, rules, days, cfg.Settings.WeeklyOffCap) {
			return leaverules.ReasonWeeklyOffCap
		}
	}
	return leaverules.NoReason
}
