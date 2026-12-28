package ledger

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// THE PARITY PATH (M17-32, ADR 0052 K1, K2, §6; ADR 0053 §2.6).
//
// Every reader that produces hours -- the report and its CSV (Hours), /v1/timesheets (Timesheet), My hours
// (OwnHours), the Odd shapes lists (Anomalies) and The Pass's "left open" (leftOpenAt) -- asks UsesParity ONCE,
// at the start of its read, and takes one of two paths for the whole request:
//
//	the chain   ListWorkedShiftEvents & co. -> events -> accumulate (checkoutChain, ADR 0032 §A.6) -- today's
//	            answer, byte for byte, for every business whose key is off;
//	parity      ListCountablePunches -> countableEvents -> parityReport (M17-27's engine, the read-time business
//	            day) -- the one computation, for a business whose key is on.
//
// A business sees one algorithm at a time (ADR 0052 §5.5); a page never mixes them, because no reader asks the key
// itself (TestParityKey_OnlyTheClosedListAsks). The presence readers -- floorAt, tapeAt, the app's presence and
// tap.PredictDirection -- stay on the recorded direction and do not ask (ADR 0052 K1's named exception; tapeAt is
// its fourth reader).

// UseParity wires the parity release switch (FD-1; config.ParitySwitch.On in production). A Reader that is never
// given one reads every business through the chain -- the switch's own "off".
func (r *Reader) UseParity(on func(uuid.UUID) bool) { r.parity = on }

// UsesParity is the one question (M17-32 choice 1): does this business read its hours through parity? It is asked
// once per request, by the reader that opens the transaction, and nowhere else -- the closed list of
// TestParityKey_OnlyTheClosedListAsks. Exported so a reader outside this package that takes the single path (Work
// Hours, M17-34; the week lock's snapshot, M17-31) asks the same question and is a line on that list.
func (r *Reader) UsesParity(tenantID uuid.UUID) bool {
	return r.parity != nil && r.parity(tenantID)
}

// readWidening is HR-REF §4.3.2/1's widening: the countable read runs a day either side of the range, so a
// business day that straddles a range edge has both its ends, and the engine drops the buckets outside.
const readWidening = 24 * time.Hour

// parityPeriod is a range's Period on the parity path: workweek's local midnights (M17-32 choice 8). WeekOf builds
// a Monday with time.Date at 00:00, which a zone whose clock changes at midnight moves by an hour
// (America/Sao_Paulo 2018-11-04, America/Havana 2026-03-08 -- M17-09); StartOfDay answers the day's first instant.
func parityPeriod(rng workweek.Range, zone *time.Location) Period {
	if zone == nil {
		zone = time.UTC
	}
	return Period{
		From:     workweek.StartOfDay(rng.From, zone),
		To:       workweek.StartOfDay(rng.Through.AddDays(1), zone),
		FirstDay: rng.From,
		days:     rng.Days(),
	}
}

// countableExtra is what a countable row carries beside ListWorkedShiftEventsRow's columns: its id (the engine
// orders two punches at one instant by it, and the lists name the record) and its direction_source (the review
// warnings' input).
type countableExtra struct {
	id     uuid.UUID
	source string
}

// readCountable reads the countable set (FD-10) of rng, widened by readWidening, through ListCountablePunches:
// one statement, the void anti-join, practice and the undirected verdicts left out, the scope inside it. employees
// nil reads every person of the view. It returns up to cap+1 rows -- the caller decides what a cut means (a floor
// for the report, a dropped person for /v1's page) -- each mapped onto the chain's row type so events() resolves
// the same venue and shift.
func readCountable(ctx context.Context, q *store.Queries, tenantID uuid.UUID, rng workweek.Range, zone *time.Location, view permission.View, employees []uuid.UUID, cap int32) ([]store.ListWorkedShiftEventsRow, []countableExtra, error) {
	p := parityPeriod(rng, zone)
	got, err := q.ListCountablePunches(ctx, store.ListCountablePunchesParams{
		TenantID:       tenantID,
		FromAt:         p.From.Add(-readWidening),
		UntilAt:        p.To.Add(readWidening),
		EmployeeIds:    employees,
		ScopeAll:       view.All(),
		ScopeLocations: view.Locations(),
		RowLimit:       readLimit(cap),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list countable punches: %w", err)
	}
	rows := make([]store.ListWorkedShiftEventsRow, len(got))
	extra := make([]countableExtra, len(got))
	for i, g := range got {
		rows[i] = countableRow(g)
		extra[i] = countableExtra{id: g.ID, source: deref(g.DirectionSource)}
	}
	return rows, extra, nil
}

// countableRow is a countable row on the chain's row type, field by field: the two queries' shared columns are
// the same columns in the same order (db/queries/parity.sql), so the lateness and the venue are resolved by one
// events().
func countableRow(g store.ListCountablePunchesRow) store.ListWorkedShiftEventsRow {
	return store.ListWorkedShiftEventsRow{
		EmployeeID:           g.EmployeeID,
		OccurredAt:           g.OccurredAt,
		Type:                 g.Type,
		Verdict:              g.Verdict,
		Channel:              g.Channel,
		LocationID:           g.LocationID,
		SiteLocationID:       g.SiteLocationID,
		CreatedAt:            g.CreatedAt,
		BusinessDayStart:     g.BusinessDayStart,
		ShiftSource:          g.ShiftSource,
		ShiftStart:           g.ShiftStart,
		ShiftEnd:             g.ShiftEnd,
		ShiftOvernight:       g.ShiftOvernight,
		ShiftTimezone:        g.ShiftTimezone,
		ReviewOutcome:        g.ReviewOutcome,
		EmployeeName:         g.EmployeeName,
		LocationName:         g.LocationName,
		LocationShiftStart:   g.LocationShiftStart,
		LocationShiftEnd:     g.LocationShiftEnd,
		LocationOvernight:    g.LocationOvernight,
		DepartmentShiftStart: g.DepartmentShiftStart,
		DepartmentShiftEnd:   g.DepartmentShiftEnd,
		DepartmentOvernight:  g.DepartmentOvernight,
	}
}

// countableEvents maps the countable rows onto the arithmetic's input, events() row by row so every event keeps
// its record's id and direction source. A row events() cannot attribute is counted, never dropped (§4.6).
func countableEvents(rows []store.ListWorkedShiftEventsRow, extra []countableExtra, zoneName string, sites siteVenues) (out []reportEvent, unattributable int) {
	out = make([]reportEvent, 0, len(rows))
	for i := range rows {
		evs, u := events(rows[i:i+1], zoneName, sites)
		unattributable += u
		for _, e := range evs {
			e.ID, e.Source = extra[i].id, extra[i].source
			out = append(out, e)
		}
	}
	return out, unattributable
}

// parityReport is the parity path's one computation (M17-32 choice 2): the people's cutoffs, then
// computeParity. Every parity reader goes through it.
func parityReport(ctx context.Context, q *store.Queries, tenantID uuid.UUID, evs []reportEvent, rng workweek.Range, zone *time.Location, now time.Time) (Report, []parityOpen, error) {
	cutoffs, err := readCutoffs(ctx, q, tenantID, evs, rng)
	if err != nil {
		return Report{}, nil, err
	}
	return computeParity(evs, cutoffs, rng, zone, now)
}

// readCutoffs is ParityCutoffs for the people the events name.
func readCutoffs(ctx context.Context, q *store.Queries, tenantID uuid.UUID, evs []reportEvent, rng workweek.Range) (map[uuid.UUID]workweek.CutoffOf, error) {
	seen := map[uuid.UUID]bool{}
	ids := make([]uuid.UUID, 0)
	for _, e := range evs {
		if !seen[e.EmployeeID] {
			seen[e.EmployeeID] = true
			ids = append(ids, e.EmployeeID)
		}
	}
	return ParityCutoffs(ctx, q, tenantID, ids, rng)
}

// ParityCutoffs is THE single path's day cutoffs (M17-34 B2): each person's dated business day (M17-28's
// dayread.Read -- exception › person history › department › branch › business › 05:00, the branch and department
// the day's unit assignment) over rng.From − 2 .. rng.Through + 4, the days ParityDays asks (parity.Input.Cutoff).
// Hours, Timesheet, the CSV, /v1, the Work Hours grid and the week lock's snapshot read it, so one week never shows two
// figures; the tap path reads the same rows (dayread). A person of the business always resolves (the business tier
// is NOT NULL, the floor 05:00); a read error fails the read -- never a guessed day.
//
// ONE STATEMENT FOR THE SET (dayread.ReadPeople, m17-batch-bdrows): every person's facts in one read, each the one
// dayread.Read gives that person -- the named cost "one statement per person" (M17-34 B2, M17-37) is closed. The
// person set is the caller's. The claim's parity day reads this function too (internal/domain/claim readParity, M17-37
// gate 8); only the claim's gate and its chain path keep dayread.Claim.
func ParityCutoffs(ctx context.Context, q *store.Queries, tenantID uuid.UUID, ids []uuid.UUID, rng workweek.Range) (map[uuid.UUID]workweek.CutoffOf, error) {
	facts, err := dayread.ReadPeople(ctx, q, tenantID, ids, rng.From.AddDays(-2), rng.Through.AddDays(4))
	if err != nil {
		return nil, fmt.Errorf("read the business day: %w", err)
	}
	out := make(map[uuid.UUID]workweek.CutoffOf, len(facts))
	for id, f := range facts {
		out[id] = f.CutoffOf()
	}
	return out, nil
}

// parityOpen is one open pair of a business day in the range: the odd last punch of the day (HR-REF §4.3.3). Its
// recorded direction splits the two Odd shapes lists (Q74): an `in` is a "checkout missing" entry, an `out` a
// "check-in missing" one. It stays visible (§4.6); the system writes no punch.
type parityOpen struct {
	ID           uuid.UUID
	EmployeeID   uuid.UUID
	EmployeeName string
	LocationName string
	At           time.Time
	Day          workweek.Date
	Manual       bool
	// InMissing is the recorded direction `out`; false is `in`.
	InMissing bool
}

// CountableClass is FD-10's mapping of a countable record onto the engine's class -- the hours run: an ok record and
// an approved flag are Counted, a flag awaiting its decision Pending, a rejected flag Listed (on the day, in no
// total). Every reader of the single path classes its punches here; a reader whose set differs (the claim's, Q107
// (b)) is a named variant beside it, never a second copy of the rule.
func CountableClass(verdict, review string) parity.Class {
	switch endpointState(verdict, review) {
	case HoursCounted:
		return parity.Counted
	case HoursRefused:
		return parity.Listed
	default:
		return parity.Pending
	}
}

// ClaimClass is CountableClass's named variant for the claim's set (Q107 (b), M17-33): a flag still waiting is a
// touched record, so it pairs with the counted ones (Counted, not Pending); everything else is CountableClass's
// answer -- a refused flag stays Listed (out of the claim's set). One rule with one difference, never a second copy.
// A verdict outside the countable set (reject, ignored: ListCountablePunches never returns one) is Listed, so the
// difference can never count it.
func ClaimClass(verdict, review string) parity.Class {
	if verdict != "ok" && verdict != "flag" {
		return parity.Listed
	}
	if c := CountableClass(verdict, review); c != parity.Pending {
		return c
	}
	return parity.Counted
}

// refusedClass is the refused minutes' run (computeParity's second): the refused punches in Pending's place, the
// pending ones Listed, so the run's Awaiting is the refused minutes.
func refusedClass(verdict, review string) parity.Class {
	switch endpointState(verdict, review) {
	case HoursCounted:
		return parity.Counted
	case HoursRefused:
		return parity.Pending
	default:
		return parity.Listed
	}
}

// ParityPunch is one record of the countable set as the single path's engine reads it. LocationID uuid.Nil is a
// punch with no area (WH-14, WH-15: it never expands); Direction is transactions.type ("in", "out" or empty) and
// Source its direction_source, the review warnings' inputs (RW-01...12) -- the direction never pairs.
type ParityPunch struct {
	ID         uuid.UUID
	EmployeeID uuid.UUID
	At         time.Time
	LocationID uuid.UUID
	Direction  string
	Source     string
	Class      parity.Class
}

// ParityDays is the single path's one computation (M17-32 choice 2; B1 of its review): per person, M17-27's engine
// over that person's punches, the range, the zone, the person's per-day cutoff and the leave in view. A person with
// no cutoff in cutoffs has none: their punches are Unbucketed, never a guessed day. leave nil is no leave in view.
// Every reader of hours -- this package's report, /v1, My hours, the odd shapes lists, and outside it Work Hours
// (M17-34), the week lock's snapshot (M17-31) and the claim's anchor (M17-33) -- calls it rather than
// parity.Compute.
func ParityDays(punches []ParityPunch, cutoffs map[uuid.UUID]workweek.CutoffOf, rng workweek.Range, zone *time.Location, leave func(uuid.UUID, workweek.Date) bool) (map[uuid.UUID]parity.Result, error) {
	if zone == nil {
		zone = time.UTC
	}
	byPerson := map[uuid.UUID][]parity.Punch{}
	for _, e := range punches {
		byPerson[e.EmployeeID] = append(byPerson[e.EmployeeID], parity.Punch{
			ID:        [16]byte(e.ID),
			At:        e.At,
			Area:      [16]byte(e.LocationID),
			Direction: parity.ParseDirection(e.Direction),
			Source:    parity.ParseSource(e.Source),
			Class:     e.Class,
		})
	}
	out := make(map[uuid.UUID]parity.Result, len(byPerson))
	for id, ps := range byPerson {
		cutoff := cutoffs[id]
		if cutoff == nil {
			// NO CUTOFF IS NO DAY, NOT A BAD INPUT (third eye N1): the engine refuses a nil Cutoff with ErrBadInput, which
			// would fail every person's figures for one person's missing entry. A cutoff that never answers puts this
			// person's punches in Unbucketed -- the doc's promise -- and leaves everybody else computed.
			cutoff = noCutoff
		}
		in := parity.Input{Punches: ps, Range: rng, Zone: zone, Cutoff: cutoff}
		if leave != nil {
			person := id
			in.LeaveInView = func(d workweek.Date) bool { return leave(person, d) }
		}
		res, err := parity.Compute(in)
		if err != nil {
			return nil, fmt.Errorf("parity: %w", err)
		}
		out[id] = res
	}
	return out, nil
}

// noCutoff is a person's cutoff when ParityDays was given none: no day is ever answered.
func noCutoff(workweek.Date) (time.Duration, bool) { return 0, false }

// parityPunches is the report's events on ParityDays' input, each classed by class.
func parityPunches(evs []reportEvent, class func(verdict, review string) parity.Class) []ParityPunch {
	out := make([]ParityPunch, len(evs))
	for i, e := range evs {
		out[i] = ParityPunch{ID: e.ID, EmployeeID: e.EmployeeID, At: e.At, LocationID: e.LocationID,
			Direction: e.Direction, Source: e.Source, Class: class(e.Verdict, e.Review)}
	}
	return out
}

// computeParity builds the report of rng from the countable events: per person, M17-27's engine over the read, and
// its days onto the report's shape (Q74's mapping).
//
//	Worked / Daily      the business day's parity total (the day's pairs, not "the shifts that began that day")
//	Awaiting            FD-12: parity(Counted ∪ Pending) − parity(Counted) per business day, never below 0
//	Refused             the same rule with the refused punches in Pending's place (a second run; named cost: a
//	                    refused and a pending punch on one day are measured apart, never together)
//	Shifts              closed pairs of more than 0 minutes; the cross-area expansion's 0-minute pair is no shift
//	ManualShifts        such a pair with a manual end
//	Open / OutWithoutIn the days whose open pair's punch was recorded `in` / `out` -- disjoint, and together the
//	                    days with an open pair
//	Unbucketed          the punches whose cutoff did not resolve: the person's total is incomplete (choice 7)
//
// There is no TooLong and no StartedEarlier: the parity day has no maximum (HR-REF §4.3.3), and the widened read
// answers the seam by the business day's membership of the range. A person's row exists when a punch's business
// day is in the range or a punch did not bucket (M17-27 B3: HasPunchInRange || Unbucketed > 0).
//
// Lateness is the chain's: every attributed check-in in the period's instants is an arrival, measured against
// its own shift -- the parity changes how hours are paired, not what turning up late means.
func computeParity(evs []reportEvent, cutoffs map[uuid.UUID]workweek.CutoffOf, rng workweek.Range, zone *time.Location, now time.Time) (Report, []parityOpen, error) {
	if zone == nil {
		zone = time.UTC
	}
	p := parityPeriod(rng, zone)
	out := Report{Parity: true}
	var opens []parityOpen
	venues := map[uuid.UUID]*VenueHours{}
	byID := make(map[uuid.UUID]reportEvent, len(evs))
	byPerson := map[uuid.UUID][]reportEvent{}
	var order []uuid.UUID
	for _, e := range evs {
		byID[e.ID] = e
		if _, ok := byPerson[e.EmployeeID]; !ok {
			order = append(order, e.EmployeeID)
		}
		byPerson[e.EmployeeID] = append(byPerson[e.EmployeeID], e)
	}

	hoursRun, err := ParityDays(parityPunches(evs, CountableClass), cutoffs, rng, zone, nil)
	if err != nil {
		return Report{}, nil, err
	}
	refusedRun, err := ParityDays(parityPunches(evs, refusedClass), cutoffs, rng, zone, nil)
	if err != nil {
		return Report{}, nil, fmt.Errorf("refused minutes: %w", err)
	}
	for _, id := range order {
		person := byPerson[id]
		res := hoursRun[id]
		if !res.HasPunchInRange && res.Unbucketed == 0 {
			continue
		}
		ref := refusedRun[id]

		ph := PersonHours{
			EmployeeID: id,
			Name:       person[0].Name,
			Daily:      make([]time.Duration, p.Days()),
			Marks:      make([]DayMarks, p.Days()),
			Unbucketed: res.Unbucketed,
		}
		out.Unbucketed += res.Unbucketed
		for _, d := range res.Days {
			idx := DaysBetween(rng.From, d.Date)
			if idx < 0 || idx >= len(ph.Daily) {
				continue
			}
			total := time.Duration(d.TotalMinutes) * time.Minute
			ph.Daily[idx] += total
			ph.Worked += total
			out.Totals.Worked += total
			awaiting := time.Duration(d.Awaiting) * time.Minute
			ph.Awaiting += awaiting
			out.Totals.Awaiting += awaiting
			for _, pair := range d.Pairs {
				if pair.Expansion {
					continue
				}
				if pair.Open {
					e := byID[uuid.UUID(pair.In.ID)]
					o := parityOpen{
						ID: e.ID, EmployeeID: id, EmployeeName: e.Name, LocationName: e.LocationName,
						At: e.At, Day: d.Date, Manual: e.Manual,
						InMissing: parity.ParseDirection(e.Direction) == parity.Out,
					}
					opens = append(opens, o)
					if o.InMissing {
						ph.OutWithoutIn++
						out.Totals.OutWithoutIn++
						ph.Marks[idx].InMissing = true
						continue
					}
					ph.Open++
					out.Totals.Open++
					ph.Marks[idx].Open = true
					out.Open = append(out.Open, OpenEntry{
						EmployeeID:   id,
						EmployeeName: e.Name,
						LocationName: e.LocationName,
						At:           e.At,
						Stale:        now.Sub(e.At) > tap.StaleOpenIn,
						Manual:       e.Manual,
					})
					continue
				}
				if pair.Minutes == 0 {
					continue
				}
				in, end := byID[uuid.UUID(pair.In.ID)], byID[uuid.UUID(pair.Out.ID)]
				worked := time.Duration(pair.Minutes) * time.Minute
				ph.Shifts++
				out.Totals.Shifts++
				switch {
				case in.Home == nil || in.LocationID == uuid.Nil:
					out.Totals.OtherVenueUnknown++
				case in.LocationID != *in.Home:
					out.Totals.OtherVenue++
					ph.Marks[idx].Other = true
				}
				if approvedFlag(in) || approvedFlag(end) {
					out.Totals.Approved++
				}
				if in.Manual || end.Manual {
					ph.ManualShifts++
					ph.Marks[idx].ManualShift = true
				}
				v, ok := venues[in.LocationID]
				if !ok {
					v = &VenueHours{LocationID: in.LocationID, Name: in.LocationName}
					venues[in.LocationID] = v
				}
				v.Worked += worked
				v.Shifts++
			}
		}
		for _, d := range ref.Days {
			refused := time.Duration(d.Awaiting) * time.Minute
			ph.Refused += refused
			out.Totals.Refused += refused
		}
		for _, e := range person {
			parityArrival(&ph, &out.Totals, e, p, zone)
		}
		out.People = append(out.People, ph)
	}

	sort.Slice(out.People, func(i, j int) bool {
		if out.People[i].Name != out.People[j].Name {
			return out.People[i].Name < out.People[j].Name
		}
		return out.People[i].EmployeeID.String() < out.People[j].EmployeeID.String()
	})
	out.Venues = make([]VenueHours, 0, len(venues))
	for _, v := range venues {
		out.Venues = append(out.Venues, *v)
	}
	sort.Slice(out.Venues, func(i, j int) bool {
		if out.Venues[i].Name != out.Venues[j].Name {
			return out.Venues[i].Name < out.Venues[j].Name
		}
		return out.Venues[i].LocationID.String() < out.Venues[j].LocationID.String()
	})
	sort.Slice(out.Open, func(i, j int) bool {
		if !out.Open[i].At.Equal(out.Open[j].At) {
			return out.Open[i].At.Before(out.Open[j].At)
		}
		return out.Open[i].EmployeeName < out.Open[j].EmployeeName
	})
	sort.Slice(opens, func(i, j int) bool {
		if !opens[i].At.Equal(opens[j].At) {
			return opens[i].At.Before(opens[j].At)
		}
		return bytes.Compare(opens[i].ID[:], opens[j].ID[:]) < 0
	})
	return out, opens, nil
}

// parityArrival is accumulate's arrival on the parity path: a check-in inside the period's instants, measured
// against its own shift (§5: the tapped venue's or the department's).
func parityArrival(ph *PersonHours, totals *Totals, e reportEvent, p Period, zone *time.Location) {
	if e.Direction != "in" || e.At.Before(p.From) || !e.At.Before(p.To) {
		return
	}
	if e.Manual {
		ph.ManualArrivals++
		totals.ManualArrivals++
		if d := dayIndex(e.At, p, zone); d >= 0 && d < len(ph.Marks) {
			ph.Marks[d].Manual = true
		}
	}
	if e.ShiftFromToday {
		totals.ShiftFromToday++
	}
	if e.Shift == nil {
		ph.Unmeasured++
		return
	}
	late := tap.MinutesLate(e.At, *e.Shift)
	if late == nil {
		ph.Unmeasured++
		return
	}
	if *late > 0 {
		ph.LateShifts++
		ph.LateBy += time.Duration(*late) * time.Minute
	}
}

// parityWindow is the countable read of one range for the view, cut at cap: the people, the events and whether
// the read was cut. The anomaly lists and The Pass's "left open" read through it.
func parityWindow(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, rng workweek.Range, zone *time.Location, view permission.View, now time.Time) (Report, []parityOpen, bool, error) {
	if zone == nil {
		zone = time.UTC
	}
	q := store.New(tx)
	rows, extra, err := readCountable(ctx, q, tenantID, rng, zone, view, nil, ReportEventCap)
	if err != nil {
		return Report{}, nil, false, err
	}
	truncated := truncatedBy(len(rows))
	if truncated {
		rows, extra = rows[:ReportEventCap], extra[:ReportEventCap]
	}
	// A holding peer's venue is named as the report names it (siteVenuesFor), read only when a row names one.
	need := false
	for _, row := range rows {
		need = need || row.SiteLocationID != nil
	}
	sites, err := siteVenuesFor(ctx, tx, need)
	if err != nil {
		return Report{}, nil, false, err
	}
	evs, _ := countableEvents(rows, extra, zone.String(), sites)
	body, opens, err := parityReport(ctx, q, tenantID, evs, rng, zone, now)
	if err != nil {
		return Report{}, nil, false, err
	}
	return body, opens, truncated, nil
}
