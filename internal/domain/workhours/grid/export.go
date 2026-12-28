package grid

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Export reads a unit's range for the signed sheet (M17-36 choices 3, 5, 7): each week the range touches is the grid's
// own read of that unit-week (grid -- the rows, the scoped minutes, the lock and its snapshot, the cap), all in ONE
// transaction, so a lock cannot land between two weeks of one file. The leave labels are not read: the sheet draws no
// badge, and the only figure they touch is the review ring (Q70), never a minute -- so one failed label read cannot
// abort the transaction under the next week's read either.
//
// A person a locked week's snapshot does not hold is in After for that week, live, and in no total; their other weeks
// stay in the table. A week past the read cap, or the weeks' rows past it in sum (ErrTooMany), make no file: a signed
// sheet of half the figures is worse than none.
func (s *Service) Export(ctx context.Context, q workhours.ExportQuery) (workhours.Export, error) {
	if q.TenantID == uuid.Nil || q.Unit.LocationID == uuid.Nil || !q.View.Shows(q.Unit.LocationID) {
		return workhours.Export{}, ErrInvalid
	}
	if err := workhours.CheckRange(q.Range); err != nil {
		return workhours.Export{}, err
	}
	// The labels are left out (above); the overtime reader's sources are not -- a Week-mode file reads them.
	reader := &Service{data: s.data, log: s.log, overtimeOn: s.overtimeOn, credits: s.credits, weeks: s.weeks}
	var overtime *workhours.OvertimeAsk
	if workhours.OneWeek(q.Range) {
		overtime = q.Overtime
	}
	var weeks []workhours.Grid
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		weeks = nil
		// The cap is the file's as well as each week's: the weeks' countable rows are summed (an edge row of two
		// adjacent weeks' ±24 h reads counts twice -- it was read twice).
		spent := 0
		for w := workweek.WeekOf(q.Range.From); !w.Monday().After(q.Range.Through); w = w.Next() {
			g, err := reader.grid(ctx, tx, workhours.GridQuery{TenantID: q.TenantID, Unit: q.Unit, Week: w, View: q.View,
				Overtime: overtime}, &spent)
			if err != nil {
				return err
			}
			if g.TooMany {
				return ErrTooMany
			}
			weeks = append(weeks, g)
		}
		return nil
	})
	if err != nil {
		return workhours.Export{}, err
	}
	return fold(q, weeks), nil
}

// fold is the weeks' grids as one export: one row per person, the range's days alone. A Week-mode file's one grid
// gives each row its Fixed Hours and Overtime and the table their sums, as the grid drew them.
func fold(q workhours.ExportQuery, weeks []workhours.Grid) workhours.Export {
	out := workhours.Export{Unit: q.Unit, Range: q.Range}
	columns := len(weeks) == 1 && workhours.OneWeek(q.Range) && weeks[0].Overtime != workhours.OvertimeNotRead
	if columns {
		out.Overtime, out.FixedTotal, out.OvertimeTotal = weeks[0].Overtime, weeks[0].FixedTotal, weeks[0].OvertimeTotal
	}
	table, after := map[uuid.UUID]*workhours.ExportRow{}, map[uuid.UUID]*workhours.ExportRow{}
	rowOf := func(set map[uuid.UUID]*workhours.ExportRow, r workhours.Row) *workhours.ExportRow {
		x, ok := set[r.EmployeeID]
		if !ok {
			x = &workhours.ExportRow{EmployeeID: r.EmployeeID, Name: r.Name, Code: r.Code, Days: map[workweek.Date]workhours.ExportDay{}}
			set[r.EmployeeID] = x
		}
		return x
	}
	for _, g := range weeks {
		out.Weeks = append(out.Weeks, workhours.ExportWeek{Week: g.Week, Locked: g.Lock.Locked, Late: g.Lock.Late})
		out.Unbucketed += g.Unbucketed
		for _, r := range g.Rows {
			set := table
			if r.NotInSnapshot {
				set = after
			}
			var x *workhours.ExportRow
			for _, c := range r.Cells {
				if !q.Range.Contains(c.Date) {
					continue
				}
				if !g.Lock.Locked && c.Pending > 0 {
					out.Pending = true
				}
				if c.Minutes == 0 && !c.Punched {
					continue
				}
				if x == nil {
					x = rowOf(set, r)
				}
				x.Days[c.Date] = workhours.ExportDay{Minutes: c.Minutes, Punched: c.Punched}
				x.Total += c.Minutes
			}
			if x == nil && !r.NotInSnapshot && !r.Visitor {
				// A home person of the unit's week with no figure in the range is still a row of the table (a person of
				// the unit with nothing to sign is named, not dropped); a visitor is a row only by their punches here.
				x = rowOf(set, r)
			}
			if x != nil && out.Overtime == workhours.OvertimeRead {
				x.Fixed, x.Overtime, x.NotComputed = r.Fixed, r.Overtime, r.NotComputed
			}
		}
	}
	out.Rows, out.After = alphabetical(table), alphabetical(after)
	return out
}

// alphabetical is the sheet's order (choice 3: not the grid's Total order): the name, then the code, then the id's
// bytes -- the same order on every read of the same data.
func alphabetical(set map[uuid.UUID]*workhours.ExportRow) []workhours.ExportRow {
	out := make([]workhours.ExportRow, 0, len(set))
	for _, r := range set {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b workhours.ExportRow) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		return bytes.Compare(a.EmployeeID[:], b.EmployeeID[:])
	})
	return out
}
