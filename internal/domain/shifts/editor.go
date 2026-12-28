package shifts

// editor.go -- THE SHIFT EDITOR'S AND THE COVER SEARCH'S READS (M17-17; docs/plan/m17-ik.md M17-17, PAGES §A.7.1,
// §A.7.2, HR-REF §1.2.11, §2.9). Both are asked only for a unit the caller has already allowed: the editor for
// ActShiftPlan, the search for ActCoverSearch, each on the unit's venue (the handler's first step, the grid's pattern).
//
// THE EDITOR opens one cell of the grid: a person the unit's week draws (its home staff that week, or a visitor with a
// live row in the unit), this unit's slices of every day of the week, and -- Q85 (a), the user's answer of 2026-12-20 --
// the same person's live rows at OTHER units that week: the date, the unit's names and the times, the narrow form the
// 409 of M17-14 already gives, so a double booking is seen before the press. A person the grid does not draw is the one
// unknown person (ErrUnknownPerson): the editor reads nobody the grid would not show. A locked week has no editor
// (ErrWeekLocked): its cells are not buttons (M17-16).
//
// THE COVER SEARCH is HR-REF §1.2.11's named exception, accepted in M17-03's matrix with LimitedFields: it lists the
// business's people of every branch, but each with THREE FIELDS ONLY -- the name, the code and the department's name.
// It reads no personal-details table and no card, and opens neither (the card keeps M17-04's scope). The grid's own
// people are left out, archived people are not offered, at most CoverSearchMax are answered, and the query is 1-64
// characters with LIKE's three special characters escaped (coverPattern).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// EditorQuery is one cell's editor as a request asks for it.
type EditorQuery struct {
	TenantID   uuid.UUID
	Unit       Unit
	Week       workweek.Week
	EmployeeID uuid.UUID
	// View is the request's view (the grid's): a visitor whose home venue it does not show is Limited.
	View permission.View
}

// OtherShift is one live row of the person at another unit in the week (Q85 (a)).
type OtherShift struct {
	Day workweek.Date
	// Venue is the other row's venue name; Department its department's, "" for a venue unit.
	Venue, Department string
	shiftplan.Shift
}

// Editor is one cell's editor: the person, this unit's slices of the week, and the person's rows elsewhere.
type Editor struct {
	EmployeeID uuid.UUID
	Name       string
	// Limited: a visitor whose home venue is outside the view (the grid's limitedIn) -- drawn by name alone.
	Limited bool
	Days    [7]workweek.Date
	// Shifts are this unit's live slices of each day, by start.
	Shifts [7][]shiftplan.Shift
	// Others are the person's live rows at other units in the week, by day and start.
	Others []OtherShift
}

// Editor reads one cell's editor (the file's comment). u names the unit as the picker's list did; a unit outside
// q.View is refused (the grid's belt).
func (s *Service) Editor(ctx context.Context, q EditorQuery, u GridUnit) (Editor, error) {
	if q.TenantID == uuid.Nil || q.EmployeeID == uuid.Nil || q.Unit.LocationID == uuid.Nil || !q.Week.Monday().Valid() ||
		!u.Is(q.Unit) || !q.View.Shows(q.Unit.LocationID) {
		return Editor{}, ErrInvalid
	}
	out := Editor{EmployeeID: q.EmployeeID}
	for i, d := range q.Week.Days() {
		out.Days[i] = d
	}
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		db := store.New(tx)
		clock, err := db.GetTenantClock(ctx, q.TenantID)
		if err != nil {
			return fmt.Errorf("read the business's zone: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("load the business's zone: %w", err)
		}
		if q.Week.Locked(s.now(), zone) {
			return &WeekLockedError{Week: q.Week}
		}
		homes, err := homeUnits(ctx, db, q.TenantID, q.Week.Monday())
		if err != nil {
			return err
		}
		rows, err := db.ListLiveUnitShiftsInWeek(ctx, store.ListLiveUnitShiftsInWeekParams{
			TenantID: q.TenantID, LocationID: q.Unit.LocationID, DepartmentID: q.Unit.DepartmentID,
			Monday: pgDay(q.Week.Monday()), Sunday: pgDay(q.Week.Sunday()),
		})
		if err != nil {
			return fmt.Errorf("read the unit's week: %w", err)
		}
		withRows := false
		for _, r := range rows {
			if r.EmployeeID != q.EmployeeID {
				continue
			}
			withRows = true
			sh, err := shiftOf(r.StartTime, r.EndTime)
			if err != nil {
				return fmt.Errorf("read the unit's week: %w", err)
			}
			i := -1
			for j, d := range out.Days {
				if d.Compare(dateOf(r.WorkDate)) == 0 {
					i = j
				}
			}
			if i < 0 {
				return errors.New("read the unit's week: a row outside the week")
			}
			out.Shifts[i] = append(out.Shifts[i], sh)
		}
		people, err := db.ListShiftGridPeople(ctx, store.ListShiftGridPeopleParams{TenantID: q.TenantID, Ids: []uuid.UUID{q.EmployeeID}})
		if err != nil {
			return fmt.Errorf("read the person: %w", err)
		}
		if len(people) != 1 {
			return ErrUnknownPerson
		}
		p := people[0]
		h, hasHome := homes[p.ID]
		home := hasHome && h.Is(q.Unit)
		employment := workweek.Employment{Hire: dateOf(p.HireDate), Termination: dateOf(p.TerminationDate)}
		// The grid's rows, exactly (Grid): the home staff employed that week, and anyone with a live row here.
		if !withRows && (!home || !employment.Employed(q.Week)) {
			return ErrUnknownPerson
		}
		out.Name = p.FullName
		out.Limited = limitedIn(GridQuery{Unit: q.Unit, View: q.View}, homes, p.ID)

		days := make([]pgtype.Date, 0, 7)
		for _, d := range out.Days {
			days = append(days, pgDay(d))
		}
		live, err := db.ListLivePersonShiftsOnDays(ctx, store.ListLivePersonShiftsOnDaysParams{
			TenantID: q.TenantID, EmployeeID: q.EmployeeID, Days: days,
		})
		if err != nil {
			return fmt.Errorf("read the person's week: %w", err)
		}
		for _, r := range live {
			if (Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}).Is(q.Unit) {
				continue
			}
			sh, err := shiftOf(r.StartTime, r.EndTime)
			if err != nil {
				return fmt.Errorf("read the person's week: %w", err)
			}
			o := OtherShift{Day: dateOf(r.WorkDate), Venue: r.LocationName, Shift: sh}
			if r.DepartmentName != nil {
				o.Department = *r.DepartmentName
			}
			out.Others = append(out.Others, o)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrUnknownPerson) || errors.Is(err, ErrWeekLocked) {
			return Editor{}, err
		}
		return Editor{}, fmt.Errorf("shifts: read the editor: %w", err)
	}
	return out, nil
}

// The cover search's bounds (the card): at most CoverSearchMax people, a query of 1-MaxCoverQuery characters.
const (
	CoverSearchMax = 20
	MaxCoverQuery  = 64
)

// CoverPerson is one search result: the three limited fields and the id the press writes for.
type CoverPerson struct {
	ID         uuid.UUID
	Name       string
	Code       string
	Department string
}

// ParseCoverQuery is the search's boundary: trimmed, valid UTF-8, 1-MaxCoverQuery characters. Anything else is
// ErrInvalid; the error never echoes the input.
func ParseCoverQuery(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if q == "" || !utf8.ValidString(q) || utf8.RuneCountInString(q) > MaxCoverQuery || strings.ContainsRune(q, 0) {
		return "", ErrInvalid
	}
	return q, nil
}

// coverPattern is the query as a LIKE pattern that matches it literally anywhere: the escape character (a backslash,
// the statement's ESCAPE clause) and LIKE's two wildcards are escaped, then the pattern is wrapped in %.
func coverPattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// CoverSearch answers the cover search for one unit's week (the file's comment): the business's people whose name,
// code or department name contains query, the unit's own grid left out. query is ParseCoverQuery's.
func (s *Service) CoverSearch(ctx context.Context, tenantID uuid.UUID, u Unit, w workweek.Week, query string) ([]CoverPerson, error) {
	if _, err := ParseCoverQuery(query); err != nil || tenantID == uuid.Nil || u.LocationID == uuid.Nil || !w.Monday().Valid() {
		return nil, ErrInvalid
	}
	var out []CoverPerson
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		db := store.New(tx)
		homes, err := homeUnits(ctx, db, tenantID, w.Monday())
		if err != nil {
			return err
		}
		rows, err := db.ListLiveUnitShiftsInWeek(ctx, store.ListLiveUnitShiftsInWeekParams{
			TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID,
			Monday: pgDay(w.Monday()), Sunday: pgDay(w.Sunday()),
		})
		if err != nil {
			return fmt.Errorf("read the unit's week: %w", err)
		}
		// The grid's people: its home staff (an unemployed one is drawn nowhere and cannot be planned that week either)
		// and everyone with a live row in the unit.
		exclude := []uuid.UUID{}
		for id, h := range homes {
			if h.Is(u) {
				exclude = append(exclude, id)
			}
		}
		for _, r := range rows {
			exclude = append(exclude, r.EmployeeID)
		}
		got, err := db.SearchCoverPeople(ctx, store.SearchCoverPeopleParams{
			TenantID: tenantID, Exclude: exclude, Pattern: coverPattern(strings.TrimSpace(query)),
		})
		if err != nil {
			return fmt.Errorf("search the people: %w", err)
		}
		out = make([]CoverPerson, 0, len(got))
		for _, g := range got {
			c := CoverPerson{ID: g.ID, Name: g.FullName}
			if g.EmployeeCode != nil {
				c.Code = *g.EmployeeCode
			}
			if g.DepartmentName != nil {
				c.Department = *g.DepartmentName
			}
			out = append(out, c)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("shifts: search a cover: %w", err)
	}
	if len(out) > CoverSearchMax {
		out = out[:CoverSearchMax]
	}
	return out, nil
}
