// Package grid is M17-34's reader of the Work Hours grid (internal/domain/workhours's types; that package's grid.go
// file comment is the rule). It is a package of its own because it calls the single path (internal/domain/ledger) and
// the week lock (internal/domain/worklock), and workhours sits below both: ledger's tests reach worklock, which reads
// workhours.Rows. Nothing below the panel imports this package.
package grid

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// ErrInvalid is a grid read without a business, a unit or a week -- or of a unit outside the query's view (belt and
// braces: the caller allowed the unit by that view, so a unit it does not show is the caller's defect, never a read).
var ErrInvalid = errors.New("workhours: a grid read names a business, a unit in view and a week")

// Database is the consumer side of internal/db (CLAUDE.md §7).
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Service reads the Work Hours grid and freezes a locked week's figures (worklock.Freezer).
type Service struct {
	data   Database
	labels shifts.Labels
	log    *slog.Logger
	// The overtime reader's sources (UseOvertime, M17-38): nil until the wiring hands them in.
	overtimeOn func(uuid.UUID) bool
	credits    Credits
	weeks      WeekSource
}

// New is the grid reader. labels may be nil: no badge is drawn and LabelsFailed stays false.
func New(data Database, labels shifts.Labels, log *slog.Logger) (*Service, error) {
	if data == nil || log == nil {
		return nil, errors.New("workhours: New needs a database and a logger")
	}
	return &Service{data: data, labels: labels, log: log}, nil
}

// Grid reads one unit's week in ONE transaction: the rows, the lock and its snapshot, the people, the unit names, the
// home units' locks, the countable read and the cutoffs, the peer venues' names, and last the leave labels -- a failed
// leave read leaves the figures standing (LabelsFailed), and nothing reads after it in the transaction it may have
// aborted. The computation runs after every read (it needs the labels' Q70 bit).
func (s *Service) Grid(ctx context.Context, q workhours.GridQuery) (workhours.Grid, error) {
	if q.TenantID == uuid.Nil || q.Unit.LocationID == uuid.Nil || !q.Week.Monday().Valid() || !q.View.Shows(q.Unit.LocationID) {
		return workhours.Grid{}, ErrInvalid
	}
	var g workhours.Grid
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		g, err = s.grid(ctx, tx, q, nil)
		return err
	})
	return g, err
}

// grid is one unit-week's read. spent, when not nil, is a caller's running count of the countable rows read across
// several weeks in one transaction (Export): past ledger.ReportEventCap in all the week answers TooMany, as one week
// past the cap does -- the cap bounds the work of one request, not of one week.
func (s *Service) grid(ctx context.Context, tx pgx.Tx, gq workhours.GridQuery, spent *int) (workhours.Grid, error) {
	got, err := s.readWeek(ctx, tx, gq, uuid.Nil, spent)
	return got.grid, err
}

// weekRead is one read of a unit's week: the grid, and what the day modal reads beside it from the SAME read (M17-35:
// the modal's figures are the row's, never a second computation).
type weekRead struct {
	grid      workhours.Grid
	week      workhours.WeekRead
	read      countableRead
	figs      map[uuid.UUID]figures
	inView    func(uuid.UUID, workweek.Date) bool
	venueName map[uuid.UUID]string
	sites     map[uuid.UUID]string
	about     map[uuid.UUID]store.ListShiftGridPeopleRow
}

// readWeek is the grid's read. only != uuid.Nil keeps one person of the row set (the day modal's one-row read): the
// lock's late counter is counted over the whole set first, and every figure of a row is its own person's, so the row is
// the grid's row byte for byte. A person outside the row set leaves no row. spent is grid's (nil: no file-level cap).
func (s *Service) readWeek(ctx context.Context, tx pgx.Tx, gq workhours.GridQuery, only uuid.UUID, spent *int) (weekRead, error) {
	q := store.New(tx)
	g := workhours.Grid{Unit: gq.Unit, Week: gq.Week}
	out := weekRead{inView: func(uuid.UUID, workweek.Date) bool { return false }}
	w, err := workhours.ReadWeek(ctx, q, gq.TenantID, gq.Unit, gq.Week)
	if err != nil {
		return weekRead{}, err
	}
	snap, err := lockOf(ctx, q, gq, w, &g)
	if err != nil {
		return weekRead{}, err
	}
	if only != uuid.Nil {
		w.People = slices.DeleteFunc(w.People, func(p workhours.Person) bool { return p.EmployeeID != only })
	}
	out.week = w
	if len(w.People) == 0 {
		out.grid = g
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(w.People))
	for _, p := range w.People {
		ids = append(ids, p.EmployeeID)
	}
	people, err := q.ListShiftGridPeople(ctx, store.ListShiftGridPeopleParams{TenantID: gq.TenantID, Ids: ids})
	if err != nil {
		return weekRead{}, fmt.Errorf("workhours: read the people: %w", err)
	}
	about := make(map[uuid.UUID]store.ListShiftGridPeopleRow, len(people))
	for _, p := range people {
		about[p.ID] = p
	}
	out.about = about
	// Every unit's name: a row's home unit may be one out of the reader's view (a visitor's), and the grid names it.
	unscoped := permission.ViewAll()
	units, err := q.ListShiftUnitsInView(ctx, store.ListShiftUnitsInViewParams{TenantID: gq.TenantID,
		ScopeAll: unscoped.All(), ScopeLocations: unscoped.Locations()})
	if err != nil {
		return weekRead{}, fmt.Errorf("workhours: read the unit names: %w", err)
	}
	unitName := make(map[string]string, len(units))
	venueName := map[uuid.UUID]string{}
	for _, u := range units {
		n := u.LocationName
		if u.DepartmentName != nil {
			n += " · " + *u.DepartmentName
		} else {
			venueName[u.LocationID] = u.LocationName
		}
		unitName[tenant.Unit{LocationID: u.LocationID, DepartmentID: u.DepartmentID}.UnitText()] = n
	}
	out.venueName = venueName
	homeLocked, err := homeLocks(ctx, q, gq, w)
	if err != nil {
		return weekRead{}, err
	}

	// The Q70 bit needs the labels before the engine runs; the labels are read last (the comment above), so the engine
	// runs after them -- the countable read is a read like the others and comes first.
	// A limited visitor is one whose home unit is not in the view -- and a visitor with no home unit on the Monday counts
	// as one (T14 (a): "the home unit is not in the view"; no home is not a home in the view). Head office's view shows
	// every unit, so it limits no one, the unit-less visitor included.
	limited := func(p workhours.Person) bool {
		if p.Home || gq.View.All() {
			return false
		}
		h, ok := w.Homes[p.EmployeeID]
		return !ok || !gq.View.Shows(h.Unit.LocationID)
	}
	var labelPeople []uuid.UUID
	for _, p := range w.People {
		if p.Home {
			labelPeople = append(labelPeople, p.EmployeeID)
		}
	}
	// The columns' month is read with the week when they are read (m17-batch-bdrows): one countable read and one
	// cutoff read for both.
	var month *workweek.Range
	if s.wideFor(gq, g.Lock.Locked) {
		m := gq.Week.OwningMonth().ReadWindow()
		month = &m
	}
	countable, err := prefetch(ctx, q, gq, w, month)
	if err != nil {
		if errors.Is(err, ErrTooMany) {
			g.TooMany = true
			out.grid = g
			return out, nil
		}
		return weekRead{}, err
	}
	if spent != nil {
		*spent += len(countable.rows)
		if *spent > ledger.ReportEventCap {
			g.TooMany = true
			out.grid = g
			return out, nil
		}
	}
	out.read = countable
	sites, err := siteNames(ctx, tx, gq, countable)
	if err != nil {
		return weekRead{}, err
	}
	out.sites = sites
	// The Fixed and Overtime columns (M17-39) read before the labels, which are read last.
	cols, err := s.weekOvertime(ctx, q, gq, w, limited, snap, countable.month)
	if err != nil {
		return weekRead{}, err
	}
	g.Overtime, g.HolidayCredit = cols.state, cols.holidayCredit
	planned, planNotComputed, plannedRead, err := weekPlanned(ctx, q, gq, w, limited, snap)
	if err != nil {
		return weekRead{}, err
	}
	g.Planned = plannedRead
	labels := map[uuid.UUID]map[workweek.Date]shifts.DayLabel{}
	if s.labels != nil && len(labelPeople) > 0 {
		got, err := s.labels.DayLabels(ctx, tx, gq.TenantID, gq.View, labelPeople, workweek.Range{From: gq.Week.Monday(), Through: gq.Week.Sunday()})
		if err != nil {
			s.log.WarnContext(ctx, "workhours: the leave labels did not read", "err", err)
			g.LabelsFailed = true
		}
		for _, l := range got {
			if labels[l.EmployeeID] == nil {
				labels[l.EmployeeID] = map[workweek.Date]shifts.DayLabel{}
			}
			labels[l.EmployeeID][l.Day] = l
		}
	}
	// Y2a: only a record in view gives the bit (DayLabels returns only those), so a record out of view leaves no trace.
	inView := func(id uuid.UUID, d workweek.Date) bool { _, ok := labels[id][d]; return ok }
	out.inView = inView
	figs, err := compute(gq, w, countable, inView)
	if err != nil {
		return weekRead{}, err
	}
	out.figs = figs

	// A footer over a row that is not computed (T8 (a)) would be a sum short of that row: it is "—" instead. A visitor
	// has no Fixed (setOvertime), so a not computed visitor shortens the Overtime footer alone.
	var fixedShort, overtimeShort, planShort bool
	for _, p := range w.People {
		a := about[p.EmployeeID]
		f := figs[p.EmployeeID]
		h, hasHome := w.Homes[p.EmployeeID]
		row := workhours.Row{EmployeeID: p.EmployeeID, Name: a.FullName, Visitor: !p.Home, Limited: limited(p)}
		if a.EmployeeCode != nil {
			row.Code = *a.EmployeeCode
		}
		if a.PositionName != nil && !row.Limited {
			row.Position = *a.PositionName
		}
		if hasHome {
			row.HomeUnit = unitName[h.Unit.UnitText()]
			row.HomeLocked = homeLocked[h.Unit.UnitText()]
		}
		row.CardInView = tenant.CardOpensIn(gq.CardView, a.LocationID)
		row.Unbucketed = f.scoped.Unbucketed
		g.Unbucketed += f.scoped.Unbucketed
		for i := range 7 {
			row.Cells[i].Date = gq.Week.Monday().AddDays(i)
		}
		for _, d := range f.scoped.Days {
			i := dayIndex(gq.Week, d.Date)
			if i < 0 {
				continue
			}
			c := &row.Cells[i]
			c.Minutes, c.Raw, c.Pending, c.Punched = d.TotalMinutes, d.Raw, d.Pending, d.Raw > 0
			c.Review = len(d.Warnings)
			if d.LeaveOnPunchedDay {
				c.Review++
			}
		}
		if p.Home && !row.Limited {
			for i := range 7 {
				if l, ok := labels[p.EmployeeID][row.Cells[i].Date]; ok {
					row.Cells[i].Leave, row.Cells[i].LeavePending = string(l.Kind), l.Pending
				}
			}
		}
		if p.Home {
			row.Elsewhere = elsewhereDays(f, gq.Week, gq.Unit, venueName, sites)
		}
		frozen(&row, snap, gq.Week, gq.View)
		for i := range 7 {
			row.Total += row.Cells[i].Minutes
		}
		for _, e := range row.Elsewhere {
			row.ElsewhereTotal += e.Minutes
		}
		if r, ok := cols.weeks[p.EmployeeID]; ok {
			setOvertime(&row, r, p.Home)
		}
		setPlanned(&row, planned[p.EmployeeID])
		row.PlanNotComputed = planNotComputed[p.EmployeeID]
		if !row.NotInSnapshot {
			for i := range 7 {
				g.DayTotals[i] += row.Cells[i].Minutes
			}
			g.Total += row.Total
			addTotal(&g.FixedTotal, row.Fixed)
			addTotal(&g.OvertimeTotal, row.Overtime)
			addTotal(&g.PlannedTotal, row.Planned)
			addTotal(&g.DifferenceTotal, row.Difference)
			fixedShort = fixedShort || (row.NotComputed && p.Home)
			overtimeShort = overtimeShort || row.NotComputed
			planShort = planShort || row.PlanNotComputed
		}
		g.Rows = append(g.Rows, row)
	}
	if fixedShort {
		g.FixedTotal = nil
	}
	if overtimeShort {
		g.OvertimeTotal = nil
	}
	if planShort {
		g.PlannedTotal, g.DifferenceTotal = nil, nil
	}
	sortRows(g.Rows)
	out.grid = g
	return out, nil
}

// sortRows is the grid's order (PAGES §B.5.2; Kabul 10): Total descending, then the name, then the id's bytes -- the same
// order on every read of the same data.
func sortRows(rows []workhours.Row) {
	slices.SortStableFunc(rows, func(a, b workhours.Row) int {
		if c := cmp.Compare(b.Total, a.Total); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return bytes.Compare(a.EmployeeID[:], b.EmployeeID[:])
	})
}
