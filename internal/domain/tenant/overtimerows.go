package tenant

// overtimerows.go -- THE OVERTIME PAGE'S ROW SET (M17-40 choices 3 and 4; docs/plan/m17-ik.md). Who is a row of a month,
// and the row's home unit. No minute is read here: the figures are the overtime reader's (internal/domain/workhours/grid,
// overtime.go), and the page hands it the ids this file returns.
//
// A ROW (choice 3) is a person employed (workweek.Employment.Employed) in at least one week the month OWNS
// (workweek.Month.Weeks, the Thursday rule) AND in payroll (workweek.Employment.InPayroll, active = not archived) over
// those weeks' span, the first Monday to the last Sunday -- not over the calendar month:
//   - a person who leaves on 2026-06-30 is a June row and a July row (06-29's week is July's);
//   - a person hired on 2026-08-01 is a July row (07-27 ... 08-02 is July's last week);
//   - a person employed on 2026-06-30 alone is a July row and not a June row -- a NAMED DEVIATION from HR-REF §4.4.1's
//     letter ("employed on any day of the month"): June owns no week that person is scored in;
//   - an archived person with no termination date is never a row (InPayroll needs a termination in or after the span).
//
// THE HOME UNIT (choice 4) is the unit row that applies on the month's LAST CALENDAR DAY (MonthUnits' rule, HR-REF §1.2.5),
// with its named cost: that day can sit in the next month's first week, so a move effective that week carries the whole
// month. A person with no unit row on that day has no home unit: only head office's view draws them (the "—" home cell);
// a branch's view never does (M17-08's and leave/view.go's named cost, until M17-43 dates /v1's unit writes).
//
// THE VIEW is in the statement (ListOvertimeRowPeople, M17-04) as a superset, and the resolved unit is asked of the view
// again here: a row is the view's when its home unit's venue is one the view shows.
//
// THE VENUES WORKED (choice 10) are read for the rows alone too: the venues of each row person's worked records in the
// month's span (ListOvertimeRowVenues), the business's own by the unit list's names. A partner venue is read only in
// head office's view and named by holding_site_locations (K-39: the name alone), "Elsewhere" when that read cannot
// give it; a branch's view reads no partner punch (Work Hours' Q99 (b)). A branch's view names only its own venues:
// an own venue outside the view is "another branch", with no id, and all of them are ONE entry, so the amber line
// tells no count (coordinator's decisions, 2026-12-24 -- this page is not the person view, so Q99 (b)'s name is not
// borrowed). NAMED COST: the span is read by calendar
// instants -- the first Monday's 00:00 to the day after the last Sunday's, in the business's zone -- so a record in
// the small hours before a person's cutoff at either edge (a business day of the neighbouring month) can add its
// venue to the line. The line names venues; the figures are the reader's.
//
// THE CARD GAPS (choice 12, T18 (a)) are read for the rows alone, after the row rule and in the same transaction: the two
// person reads (M17-38's ListOvertimePeople and ListOvertimePayPeriods) are asked for the rows' ids and nobody else's, so
// a branch's warning counts and links only the branch's own people.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// OvertimeRow is one person of the Overtime page's month: the person cell's fields and the home unit.
type OvertimeRow struct {
	EmployeeID uuid.UUID
	Name       string
	// Code is employee_code, display only ("" when unset).
	Code string
	// Home is the unit row that applies on the month's last calendar day; HasHome false for a person with no unit then (a row
	// of head office's view only).
	Home    Unit
	HasHome bool
	// HomeName is the home unit as the panel names it ("Venue" or "Venue · Department"); "" without a home unit.
	HomeName string
	// Gaps is the row's card fields that leave its overtime off without anyone having decided it (T18 (a)).
	Gaps OvertimeGaps
	// Worked is the venues of the person's worked records in the month's span, by name then id (choice 10).
	Worked []OvertimeVenue
	// CardInView: the person's card opens for the view (CardOpensIn over the profile venue) -- the page links the name
	// only then. A person whose profile venue is another branch's (somebody who moved, in any past month) is a row of
	// the branch by the dated unit and an unlinked name.
	CardInView bool
}

// OvertimeVenue is a venue a row person worked at in the month: the business's own, or -- head office's view only -- a
// partner venue (Partner), named by the holding's read or "Elsewhere".
//
// Outside is an own venue a branch's view does not show: its LocationID is uuid.Nil and its Name the generic
// overtimeAnotherBranch, so nothing about the venue leaves the view. Generic marks a name that is not the venue's own
// (overtimeAnotherBranch, or overtimeElsewhere for a partner venue the holding's read could not name): two such entries
// read alike, and the page writes the name once.
type OvertimeVenue struct {
	LocationID uuid.UUID
	Name       string
	Partner    bool
	Outside    bool
	Generic    bool
}

// overtimeElsewhere names a partner venue the holding's read could not (ErrHoldingSiteLocationsTruncated).
const overtimeElsewhere = "Elsewhere"

// overtimeAnotherBranch is an own venue outside a branch's view.
const overtimeAnotherBranch = "another branch"

// OvertimeGaps is T18 (a)'s data-quality read of one row on the month's last calendar day (choice 12; HR-REF §4.7/15:
// a missing contract or type turns overtime off silently). Each is a card field to fill in, never a figure.
type OvertimeGaps struct {
	// NoPayType: no pay period applies on the day.
	NoPayType bool
	// NoEmploymentType: the employment type is not set.
	NoEmploymentType bool
	// NoContractHours: paid monthly on the day, with weekly contract hours of 0.
	NoContractHours bool
}

// Any reports whether a field is missing.
func (g OvertimeGaps) Any() bool { return g.NoPayType || g.NoEmploymentType || g.NoContractHours }

// overtimeCandidate is a person the statement returned, before the row rule.
type overtimeCandidate struct {
	id         uuid.UUID
	name, code string
	active     bool
	employment workweek.Employment
	// profile is the profile venue (employees.location_id), read for CardOpensIn alone.
	profile *uuid.UUID
}

// errOvertimeRowsInput is a call with no business or no month: a defect of the caller, never an empty page.
var errOvertimeRowsInput = errors.New("tenant: the overtime rows need a business and a month")

// OvertimeRows is the month's rows in view, by name then id. An empty view is no row and no read (a branch manager
// with no branch chosen).
func (s *Staff) OvertimeRows(ctx context.Context, tenantID uuid.UUID, m workweek.Month, view permission.View) ([]OvertimeRow, error) {
	if tenantID == uuid.Nil || !m.First().Valid() {
		return nil, errOvertimeRowsInput
	}
	if view.Empty() {
		return nil, nil
	}
	last := m.Last()
	var out []OvertimeRow
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var cands []overtimeCandidate
		var assignments []UnitAssignment
		names := map[uuid.UUID]string{}
		venues := map[uuid.UUID]string{}
		q := store.New(tx)
		people, err := q.ListOvertimeRowPeople(ctx, store.ListOvertimeRowPeopleParams{
			TenantID: tenantID, AsOf: pgDay(last), ScopeAll: view.All(), ScopeLocations: view.Locations(),
		})
		if err != nil {
			return fmt.Errorf("read the month's people: %w", err)
		}
		if len(people) == 0 {
			return nil
		}
		for _, p := range people {
			cands = append(cands, overtimeCandidate{
				id: p.ID, name: p.FullName, code: deref(p.EmployeeCode), active: p.Status != statusDeactivated,
				employment: workweek.Employment{Hire: workDate(p.HireDate), Termination: workDate(p.TerminationDate)},
				profile:    p.LocationID,
			})
		}
		ids := make([]uuid.UUID, len(cands))
		for i, c := range cands {
			ids[i] = c.id
		}
		rows, err := q.ListOvertimeRowUnits(ctx, store.ListOvertimeRowUnitsParams{TenantID: tenantID, EmployeeIds: ids, AsOf: pgDay(last)})
		if err != nil {
			return fmt.Errorf("read the unit history: %w", err)
		}
		for _, g := range rows {
			assignments = append(assignments, UnitAssignment{
				ID: g.ID, EmployeeID: g.EmployeeID, Unit: Unit{LocationID: g.LocationID, DepartmentID: g.DepartmentID},
				EffectiveFrom: workweek.DateIn(g.EffectiveFrom.Time, time.UTC), CreatedAt: g.CreatedAt,
			})
		}
		units, err := q.ListPanelUnits(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the unit names: %w", err)
		}
		for _, u := range units {
			unit := Unit{LocationID: u.LocationID, DepartmentID: u.DepartmentID}
			name := u.LocationName
			if u.DepartmentName != nil {
				name += " · " + *u.DepartmentName
			}
			names[unit.Key()] = name
			venues[u.LocationID] = u.LocationName
		}
		out = overtimeRowSet(cands, ResolveUnits(assignments, last), names, m, view)
		if err := readOvertimeGaps(ctx, q, tenantID, last, out); err != nil {
			return err
		}
		return readOvertimeVenues(ctx, tx, q, tenantID, m, view, venues, out)
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: overtime rows: %w", err)
	}
	return out, nil
}

// readOvertimeVenues fills each row's Worked (choice 10, the file comment), asked for the rows' ids alone.
func readOvertimeVenues(ctx context.Context, tx pgx.Tx, q *store.Queries, tenantID uuid.UUID, m workweek.Month, view permission.View,
	names map[uuid.UUID]string, rows []OvertimeRow) error {
	weeks := m.Weeks()
	if len(rows) == 0 || len(weeks) == 0 {
		return nil
	}
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("read the business's zone: %w", err)
	}
	zone := zoneOf(clock.Timezone)
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.EmployeeID
	}
	got, err := q.ListOvertimeRowVenues(ctx, store.ListOvertimeRowVenuesParams{
		TenantID: tenantID, EmployeeIds: ids,
		FromAt:       workweek.StartOfDay(weeks[0].Monday(), zone),
		UntilAt:      workweek.StartOfDay(weeks[len(weeks)-1].Sunday().AddDays(1), zone),
		WithPartners: view.All(),
	})
	if err != nil {
		return fmt.Errorf("read the venues worked: %w", err)
	}
	var sites map[uuid.UUID]db.HoldingSiteLocation
	if view.All() && slices.ContainsFunc(got, func(r store.ListOvertimeRowVenuesRow) bool { return r.LocationID == nil }) {
		sites, err = db.HoldingOn(tx).SiteLocations(ctx)
		switch {
		case errors.Is(err, db.ErrHoldingSiteLocationsTruncated):
			sites = nil
		case err != nil:
			return fmt.Errorf("read the partner venues: %w", err)
		}
	}
	worked := map[uuid.UUID][]OvertimeVenue{}
	for _, r := range got {
		v, ok := overtimeVenueOf(r, names, sites, view)
		if !ok {
			continue
		}
		worked[r.EmployeeID] = overtimeWorkedWith(worked[r.EmployeeID], v)
	}
	for i := range rows {
		w := worked[rows[i].EmployeeID]
		slices.SortFunc(w, func(a, b OvertimeVenue) int {
			if c := strings.Compare(a.Name, b.Name); c != 0 {
				return c
			}
			return bytes.Compare(a.LocationID[:], b.LocationID[:])
		})
		rows[i].Worked = w
	}
	return nil
}

// overtimeWorkedWith adds v to a person's venues, every venue outside a branch's view folded into ONE entry before the
// page counts them (coordinator's decision, 2026-12-24): the amber line's "more than one" then says nothing of how many
// venues outside the view a person worked at -- two read as one, and a person who worked only outside it is one venue.
func overtimeWorkedWith(worked []OvertimeVenue, v OvertimeVenue) []OvertimeVenue {
	if v.Outside && slices.ContainsFunc(worked, func(w OvertimeVenue) bool { return w.Outside }) {
		return worked
	}
	return append(worked, v)
}

// overtimeVenueOf names one venue row: the business's own by the unit list -- "another branch", with no id, when the
// view does not show it --, a partner's by the holding's read or "Elsewhere". A row with neither id (the statement
// never returns one) is no venue.
func overtimeVenueOf(r store.ListOvertimeRowVenuesRow, names map[uuid.UUID]string, sites map[uuid.UUID]db.HoldingSiteLocation,
	view permission.View) (OvertimeVenue, bool) {
	switch {
	case r.LocationID != nil && !view.All() && !view.Shows(*r.LocationID):
		return OvertimeVenue{Name: overtimeAnotherBranch, Outside: true, Generic: true}, true
	case r.LocationID != nil:
		return OvertimeVenue{LocationID: *r.LocationID, Name: names[*r.LocationID]}, true
	case r.SiteLocationID != nil:
		v := OvertimeVenue{LocationID: *r.SiteLocationID, Name: overtimeElsewhere, Partner: true, Generic: true}
		if l, ok := sites[*r.SiteLocationID]; ok && l.Name != "" {
			v.Name, v.Generic = l.Name, false
		}
		return v, true
	}
	return OvertimeVenue{}, false
}

// readOvertimeGaps fills each row's Gaps from the two person reads, asked for the rows' ids alone.
func readOvertimeGaps(ctx context.Context, q *store.Queries, tenantID uuid.UUID, day workweek.Date, rows []OvertimeRow) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.EmployeeID
	}
	people, err := q.ListOvertimePeople(ctx, store.ListOvertimePeopleParams{TenantID: tenantID, EmployeeIds: ids})
	if err != nil {
		return fmt.Errorf("read the card fields: %w", err)
	}
	periods, err := q.ListOvertimePayPeriods(ctx, store.ListOvertimePayPeriodsParams{TenantID: tenantID, EmployeeIds: ids})
	if err != nil {
		return fmt.Errorf("read the pay periods: %w", err)
	}
	byPerson := map[uuid.UUID][]store.ListOvertimePayPeriodsRow{}
	for _, p := range periods {
		byPerson[p.EmployeeID] = append(byPerson[p.EmployeeID], p)
	}
	gaps := make(map[uuid.UUID]OvertimeGaps, len(people))
	for _, p := range people {
		g, err := overtimeGapsOf(p, byPerson[p.ID], day)
		if err != nil {
			return err
		}
		gaps[p.ID] = g
	}
	for i := range rows {
		rows[i].Gaps = gaps[rows[i].EmployeeID]
	}
	return nil
}

// overtimeGapsOf is one person's gaps on day: the pay period that applies then (workweek.Resolve; the periods never
// share a day, 00123), the employment type, and the weekly contract when the pay is monthly.
func overtimeGapsOf(p store.ListOvertimePeopleRow, periods []store.ListOvertimePayPeriodsRow, day workweek.Date) (OvertimeGaps, error) {
	g := OvertimeGaps{NoEmploymentType: p.EmploymentType == nil || *p.EmploymentType == ""}
	period, ok := workweek.Resolve(periods, day, func(r store.ListOvertimePayPeriodsRow) workweek.Effective {
		return workweek.Effective{From: workDate(r.StartDate), Through: workDate(r.EndDate), CreatedAt: r.CreatedAt, ID: [16]byte(r.ID)}
	})
	if !ok {
		g.NoPayType = true
		return g, nil
	}
	if period.PayType == PayMonthly {
		weekly, err := workweek.ParseCentiHours(p.FixedHours)
		if err != nil {
			// The database's numeric text always parses (grid's contractOf): a failure is a defect.
			return OvertimeGaps{}, fmt.Errorf("read a person's contract hours: %w", err)
		}
		g.NoContractHours = weekly == 0
	}
	return g, nil
}

// overtimeRowSet is the row rule over what was read (the file comment): pure, so every boundary case is a table case.
func overtimeRowSet(cands []overtimeCandidate, units map[uuid.UUID]UnitAssignment, names map[uuid.UUID]string, m workweek.Month, view permission.View) []OvertimeRow {
	weeks := m.Weeks()
	if len(weeks) == 0 || view.Empty() {
		return nil
	}
	span := workweek.Range{From: weeks[0].Monday(), Through: weeks[len(weeks)-1].Sunday()}
	var out []OvertimeRow
	for _, c := range cands {
		if !slices.ContainsFunc(weeks, c.employment.Employed) || !c.employment.InPayroll(span, c.active) {
			continue
		}
		row := OvertimeRow{EmployeeID: c.id, Name: c.name, Code: c.code, CardInView: CardOpensIn(view, c.profile)}
		if home, ok := units[c.id]; ok {
			if !view.Shows(home.LocationID) {
				continue
			}
			row.Home, row.HasHome, row.HomeName = home.Unit, true, names[home.Key()]
		} else if !view.All() {
			continue
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b OvertimeRow) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return bytes.Compare(a.EmployeeID[:], b.EmployeeID[:])
	})
	return out
}

// workDate is a date column's day (stored as midnight UTC, M17-09's note); the zero Date for NULL.
func workDate(d pgtype.Date) workweek.Date {
	if !d.Valid {
		return workweek.Date{}
	}
	return workweek.DateIn(d.Time, time.UTC)
}
