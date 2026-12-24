package grid

// overtime.go -- THE OVERTIME READER (M17-38 choice 1): the one caller in product code of the pure engine
// (internal/domain/overtime's Week and Month; TestOvertime_OnlyTheReaderCallsTheEngine). The Work Hours columns
// (M17-39) and the Overtime page (M17-40) call this reader and never the engine, so the two cannot disagree (HR-REF
// §4.7/10).
//
// ONE TRANSACTION per call, every read before the arithmetic: the zone, the people's contract and employment fields,
// their pay periods, the countable punches of the month's read window, the cutoffs, and the credit (grid.Credits).
// The worked minutes come from the single path alone (ledger.ParityDays, choice 6), one run per week of the month and
// one over the read window for the no-punches signal; parity.Compute is never called here.
//
// FOUR OPEN ANSWERS ARE INPUTS, NOT DEFAULTS -- and an unset one is ErrInvalid, never a silent pick:
//   - T5 (when is a week over): OvertimeQuery.WeekOver and Now, the caller's rule and instant (WeekOverUnset and a
//     zero Now are refused), evaluated per person with the cutoffs read here;
//   - T6 (a partner venue's minutes in a branch's view): OvertimeQuery.Partners, the caller's (PartnersUnset is
//     refused);
//   - T7 (a locked week's figures): the WeekSource the wiring hands in -- LiveWeeks today;
//   - T9 (the credit's view): OvertimeQuery.CreditView, the caller's (an empty view is refused).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// ErrNotAvailable is an overtime read of a business whose parity release switch is off (M17-38 choice 2; ADR 0053
// §2.6): the chain's arithmetic has no overtime figure, so none is given. It is also the answer when the wiring
// handed no switch or no credit source in.
var ErrNotAvailable = errors.New("workhours: overtime is not available for this business")

// WeekSource is where each person's week inputs come from once the live read has built them -- THE T7 SEAM. Its one
// producer today is LiveWeeks, which keeps the live input for every week, locked or not. T7's answer replaces the one
// wiring line in cmd/tappa with a producer that reads the lock's snapshot, and it widens the engine's input too: T7
// (a) scores a locked week against its frozen obligation, a field overtime.Input does not have yet, and T8's week
// "not computed before the lock" is a state the engine does not have yet. Until both are answered every week is
// scored live.
type WeekSource interface {
	Inputs(ctx context.Context, q *store.Queries, tenantID uuid.UUID, month workweek.Month, live map[uuid.UUID][]overtime.Input) (map[uuid.UUID][]overtime.Input, error)
}

// LiveWeeks is the WeekSource that reads nothing: every week, a locked one included, is scored from the live read.
type LiveWeeks struct{}

// Inputs returns live unchanged.
func (LiveWeeks) Inputs(_ context.Context, _ *store.Queries, _ uuid.UUID, _ workweek.Month, live map[uuid.UUID][]overtime.Input) (map[uuid.UUID][]overtime.Input, error) {
	return live, nil
}

// UseOvertime hands the overtime reader its sources (cmd/tappa's wiring, M17-33's UseParity form): the business's
// parity switch, the credit source and the week source. Until it is called, Overtime answers ErrNotAvailable.
func (s *Service) UseOvertime(on func(uuid.UUID) bool, credits Credits, weeks WeekSource) {
	s.overtimeOn, s.credits, s.weeks = on, credits, weeks
}

// PartnerRule is T6's answer for the worked minutes: does a partner venue's punch count? The zero is unset, and the
// reader refuses it (ErrInvalid) rather than pick an answer.
//   - T6 (a) is PartnersCounted in every view.
//   - T6 (b) is today's grid rule (Q99 (b), figures.go's full run): PartnersCounted in head office's view
//     (View.All), PartnersDropped in a branch's.
//   - T6 (c) is PartnersCounted, and the caller draws "—" for a person whose OvertimePerson.PartnerPunches is set.
type PartnerRule int

const (
	// PartnersUnset is the zero: no answer given.
	PartnersUnset PartnerRule = iota
	// PartnersCounted counts a partner venue's punches in the worked minutes.
	PartnersCounted
	// PartnersDropped leaves a partner venue's punches out of the worked minutes.
	PartnersDropped
)

// OvertimeQuery is one month of a set of people.
type OvertimeQuery struct {
	TenantID uuid.UUID
	Month    workweek.Month
	// People is the caller's set: the viewer's view picks it and never touches the minutes (choice 6). A person of
	// another business, or one not in the business at all, is left out.
	People []uuid.UUID
	// WeekOver is when a week is over (workweek.WeekOverRule) and Now the instant it is asked at -- the engine never
	// reads a clock. Both required: WeekOverUnset, an unknown rule or a zero Now is ErrInvalid. The rule is evaluated
	// per person, in the business's zone, with the person's cutoffs (the ones the single path reads); a cutoff it
	// needs that does not resolve leaves the week not over (never a guessed settlement). Bekleyen: T5 -- each caller
	// (M17-39's columns, M17-40's page) names its rule at its call site.
	WeekOver workweek.WeekOverRule
	Now      time.Time
	// Partners is whether a partner venue's punches count in the worked minutes. Required (PartnersUnset is
	// ErrInvalid). Bekleyen: T6 -- the caller sets it at its call site (PartnerRule names each answer's value).
	Partners PartnerRule
	// CreditView is the view the credit's leave is read in. Required: an empty view (permission.View's zero) reads no
	// leave, so every week would owe a fake deficit -- it is ErrInvalid. Bekleyen: T9 -- a one-line choice at the
	// caller's call site (the viewer's view or permission.ViewAll).
	CreditView permission.View
}

// OvertimePerson is one person's month.
type OvertimePerson struct {
	EmployeeID uuid.UUID
	Month      overtime.MonthResult
	// PartnerPunches: a punch of the person at a partner venue falls on a business day of the month's read window (or
	// on none: it took no day), whatever the query's Partners rule -- T6 (c)'s "—" reads it. Every class the single
	// path buckets sets it (whether a rejected or pending partner tap should is decided with (c)). It names no venue
	// and no minute.
	PartnerPunches bool
}

// Overtime scores q's people over q's month, in the order of their ids. ErrNotAvailable while the business's switch
// is off; ErrInvalid without a business, a month, a WeekOver rule and its Now, a Partners rule or a non-empty
// CreditView; ErrTooMany
// past the countable read's cap.
func (s *Service) Overtime(ctx context.Context, q OvertimeQuery) ([]OvertimePerson, error) {
	ids, err := s.overtimeIDs(q)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var out monthRead
	err = s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = s.overtime(ctx, store.New(tx), monthPre{}, q, ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out.people, nil
}

// overtimeTx is Overtime in the caller's transaction (the Work Hours grid's, M17-39): the same refusals, the same
// computation.
func (s *Service) overtimeTx(ctx context.Context, q *store.Queries, pre monthPre, oq OvertimeQuery) (monthRead, error) {
	ids, err := s.overtimeIDs(oq)
	if err != nil || len(ids) == 0 {
		return monthRead{}, err
	}
	return s.overtime(ctx, q, pre, oq, ids)
}

// monthPre is what the Work Hours grid already read for the fold (m17-batch-bdrows): its zone, and the month's
// countable rows and cutoffs of a superset of the fold's people (prefetch's month). The zero value reads everything,
// as the Overtime page does.
type monthPre struct {
	zone   *time.Location
	inputs *monthInputs
}

// overtimeIDs is the reader's gate: the query's refusals (ErrInvalid), the switch (ErrNotAvailable), and the people
// sorted by id, once each.
func (s *Service) overtimeIDs(q OvertimeQuery) ([]uuid.UUID, error) {
	if q.TenantID == uuid.Nil || !q.Month.First().Valid() || q.Now.IsZero() || q.CreditView.Empty() {
		return nil, ErrInvalid
	}
	if q.WeekOver != workweek.WeekOverCalendarSunday && q.WeekOver != workweek.WeekOverSundayBusinessDay {
		return nil, ErrInvalid
	}
	if q.Partners != PartnersCounted && q.Partners != PartnersDropped {
		return nil, ErrInvalid
	}
	if s.overtimeOn == nil || s.credits == nil || s.weeks == nil || !s.overtimeOn(q.TenantID) {
		return nil, ErrNotAvailable
	}
	ids := slices.Clone(q.People)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(ids), nil
}

// monthRead is the reader's answer as the package reads it: the people's months, and the business's holiday credit
// switch as the credit read found it (the grid's Fixed Hours hint says which rule the figure follows -- choice 7 --
// from this read, not a second one). Overtime gives only the people.
type monthRead struct {
	people        []OvertimePerson
	holidayCredit bool
}

// overtime is Overtime's transaction.
func (s *Service) overtime(ctx context.Context, q *store.Queries, pre monthPre, oq OvertimeQuery, ids []uuid.UUID) (monthRead, error) {
	zone := pre.zone
	if zone == nil {
		clock, err := q.GetTenantClock(ctx, oq.TenantID)
		if err != nil {
			return monthRead{}, fmt.Errorf("workhours: read the business's zone: %w", err)
		}
		if zone, err = time.LoadLocation(clock.Timezone); err != nil {
			return monthRead{}, fmt.Errorf("workhours: load the business's zone: %w", err)
		}
	}
	people, err := q.ListOvertimePeople(ctx, store.ListOvertimePeopleParams{TenantID: oq.TenantID, EmployeeIds: ids})
	if err != nil {
		return monthRead{}, fmt.Errorf("workhours: read the overtime people: %w", err)
	}
	if len(people) == 0 {
		return monthRead{}, nil
	}
	ids = ids[:0]
	for _, p := range people {
		ids = append(ids, p.ID)
	}
	periodRows, err := q.ListOvertimePayPeriods(ctx, store.ListOvertimePayPeriodsParams{TenantID: oq.TenantID, EmployeeIds: ids})
	if err != nil {
		return monthRead{}, fmt.Errorf("workhours: read the pay periods: %w", err)
	}
	periods := map[uuid.UUID][]overtime.PayPeriod{}
	for _, r := range periodRows {
		periods[r.EmployeeID] = append(periods[r.EmployeeID], overtime.PayPeriod{
			Type: overtime.PayType(r.PayType),
			Effective: workweek.Effective{From: dateOfPg(r.StartDate), Through: dateOfPg(r.EndDate),
				CreatedAt: r.CreatedAt, ID: [16]byte(r.ID)},
		})
	}

	window := oq.Month.ReadWindow()
	rows, cutoffs, err := s.monthInputsOf(ctx, q, pre, oq, ids, window, zone)
	if err != nil {
		return monthRead{}, err
	}
	book, err := s.credits.Credits(ctx, q, oq.TenantID, oq.CreditView, ids, window)
	if err != nil {
		return monthRead{}, fmt.Errorf("workhours: read the overtime credit: %w", err)
	}

	var punches, partnerOnly []ledger.ParityPunch
	for _, r := range rows {
		if r.EmployeeID == nil {
			continue
		}
		p := ledger.ParityPunch{ID: r.ID, EmployeeID: *r.EmployeeID, At: r.OccurredAt, LocationID: venueOf(r),
			Direction: deref(r.Type), Source: deref(r.DirectionSource), Class: ledger.CountableClass(r.Verdict, deref(r.ReviewOutcome))}
		if partner := r.LocationID == nil && r.SiteLocationID != nil; partner {
			partnerOnly = append(partnerOnly, p)
			if oq.Partners == PartnersDropped {
				continue
			}
		}
		punches = append(punches, p)
	}
	// PartnerPunches is read the way no_punches is: by business day, not by calendar instant. A partner punch belongs
	// to the month when the single path buckets it into a day of the read window -- a 01:00 check-out the day after the
	// window closes its last day; a 03:00 one on its first day is the day before it -- or when it buckets nowhere.
	partners, err := ledger.ParityDays(partnerOnly, cutoffs, window, zone, nil)
	if err != nil {
		return monthRead{}, fmt.Errorf("workhours: %w", err)
	}
	// Q92 (a)'s signal is the single path's own (Day.LeaveOnPunchedDay): the day's credit-bearing leave in the book.
	leaveDays := map[uuid.UUID]map[workweek.Date]bool{}
	for _, id := range ids {
		for _, l := range book.Leave[[16]byte(id)] {
			if l.Rest {
				continue
			}
			if leaveDays[id] == nil {
				leaveDays[id] = map[workweek.Date]bool{}
			}
			leaveDays[id][l.Day] = true
		}
	}
	leave := func(id uuid.UUID, d workweek.Date) bool { return leaveDays[id][d] }

	whole, err := ledger.ParityDays(punches, cutoffs, window, zone, nil)
	if err != nil {
		return monthRead{}, fmt.Errorf("workhours: %w", err)
	}
	weeks := oq.Month.Weeks()
	byWeek := make([]map[uuid.UUID]parityResult, len(weeks))
	for k, w := range weeks {
		res, err := ledger.ParityDays(punches, cutoffs, w.Range(), zone, leave)
		if err != nil {
			return monthRead{}, fmt.Errorf("workhours: %w", err)
		}
		byWeek[k] = map[uuid.UUID]parityResult{}
		for id, r := range res {
			var pr parityResult
			for _, d := range r.Days {
				pr.worked += d.TotalMinutes
				if d.LeaveOnPunchedDay {
					pr.punched = append(pr.punched, d.Date)
				}
			}
			pr.unbucketed = r.Unbucketed
			byWeek[k][id] = pr
		}
	}

	live := make(map[uuid.UUID][]overtime.Input, len(people))
	for _, p := range people {
		contract, err := contractOf(p)
		if err != nil {
			return monthRead{}, err
		}
		employment := workweek.Employment{Hire: dateOfPg(p.HireDate), Termination: dateOfPg(p.TerminationDate)}
		var emp overtime.EmploymentType
		if p.EmploymentType != nil {
			emp = overtime.EmploymentType(*p.EmploymentType)
		}
		for k, w := range weeks {
			pr := byWeek[k][p.ID]
			pay, hasPay := overtime.PayTypeOn(periods[p.ID], w)
			over, known := w.OverAt(oq.WeekOver, oq.Now, zone, cutoffs[p.ID])
			finished := over && known
			live[p.ID] = append(live[p.ID], overtime.Input{
				Week: w, Finished: finished, Employment: employment, Contract: contract, Divisor: book.Divisor,
				Reason:     overtime.Eligibility(pay, hasPay, emp, contract),
				CreditDays: overtime.CreditDays(w, employment, book.For([16]byte(p.ID), pr.punched)),
				Worked:     pr.worked, Unbucketed: pr.unbucketed,
			})
		}
	}
	inputs, err := s.weeks.Inputs(ctx, q, oq.TenantID, oq.Month, live)
	if err != nil {
		return monthRead{}, fmt.Errorf("workhours: read the overtime weeks: %w", err)
	}

	out := make([]OvertimePerson, 0, len(people))
	for _, p := range people {
		in := inputs[p.ID]
		r := whole[p.ID]
		month := overtime.Month(oq.Month, func(w workweek.Week) overtime.Input {
			for _, i := range in {
				if i.Week == w {
					return i
				}
			}
			return overtime.Input{Week: w}
		}, r.HasPunchInRange || r.Unbucketed > 0)
		pr := partners[p.ID]
		out = append(out, OvertimePerson{EmployeeID: p.ID, Month: month, PartnerPunches: pr.HasPunchInRange || pr.Unbucketed > 0})
	}
	return monthRead{people: out, holidayCredit: book.HolidayCredit}, nil
}

// monthInputsOf is the fold's countable rows and cutoffs: the grid's month share when it read one (pre.inputs, a
// superset of ids -- the rows and cutoffs of ids alone are kept, in the statement's order), else the fold's own two
// statements.
func (s *Service) monthInputsOf(ctx context.Context, q *store.Queries, pre monthPre, oq OvertimeQuery, ids []uuid.UUID,
	window workweek.Range, zone *time.Location) ([]store.ListCountablePunchesRow, map[uuid.UUID]workweek.CutoffOf, error) {
	if pre.inputs != nil && pre.inputs.tooMany {
		return nil, nil, ErrTooMany
	}
	if pre.inputs != nil {
		keep := make(map[uuid.UUID]bool, len(ids))
		cutoffs := make(map[uuid.UUID]workweek.CutoffOf, len(ids))
		for _, id := range ids {
			keep[id] = true
			cutoffs[id] = pre.inputs.cutoff[id]
		}
		var rows []store.ListCountablePunchesRow
		for _, r := range pre.inputs.rows {
			if r.EmployeeID != nil && keep[*r.EmployeeID] {
				rows = append(rows, r)
			}
		}
		return rows, cutoffs, nil
	}
	unscoped := permission.ViewAll()
	rows, err := q.ListCountablePunches(ctx, store.ListCountablePunchesParams{
		TenantID:    oq.TenantID,
		FromAt:      workweek.StartOfDay(window.From, zone).Add(-24 * time.Hour),
		UntilAt:     workweek.StartOfDay(window.Through.AddDays(1), zone).Add(24 * time.Hour),
		EmployeeIds: ids,
		// The full run (choice 6): every venue of the business; a partner venue's punch is kept or dropped below by
		// the query's Partners rule (T6), never by the statement.
		ScopeAll:       unscoped.All(),
		ScopeLocations: unscoped.Locations(),
		RowLimit:       ledger.ReportEventCap + 1,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("workhours: read the countable punches: %w", err)
	}
	if len(rows) > ledger.ReportEventCap {
		return nil, nil, ErrTooMany
	}
	cutoffs, err := ledger.ParityCutoffs(ctx, q, oq.TenantID, ids, window)
	if err != nil {
		return nil, nil, fmt.Errorf("workhours: %w", err)
	}
	return rows, cutoffs, nil
}

// parityResult is one person's week from the single path: the worked minutes, the days whose leave was punched and
// the punches no day took.
type parityResult struct {
	worked     int64
	punched    []workweek.Date
	unbucketed int
}

// contractOf reads the person's contract fields; the database's numeric text always parses, so a failure is a
// defect, not a person without a contract.
func contractOf(p store.ListOvertimePeopleRow) (workweek.Contract, error) {
	weekly, err := workweek.ParseCentiHours(p.FixedHours)
	if err != nil {
		return workweek.Contract{}, fmt.Errorf("workhours: read a person's contract hours: %w", err)
	}
	day, err := workweek.ParseCentiHours(p.StandardHoursPerDay)
	if err != nil {
		return workweek.Contract{}, fmt.Errorf("workhours: read a person's standard day: %w", err)
	}
	return workweek.Contract{Weekly: weekly, StandardDay: day}, nil
}

// dateOfPg is a date column's day, in UTC (dates are stored as midnight UTC; M17-09's note); the zero Date for NULL.
func dateOfPg(d pgtype.Date) workweek.Date {
	if !d.Valid {
		return workweek.Date{}
	}
	return workweek.DateIn(d.Time, time.UTC)
}
