package handler

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestOvertime_AWeekLockedBeforePhaseE (T8 (a)): a NotComputed week is "Not computed when the week was locked", muted,
// with no hint and the Work Hours link kept (the week is locked again there); its month's net is a muted "—" with the
// sentence that says to lock the week again -- never a net short of the week. CONTROL: the same row without the state
// draws its signed net and no sentence.
func TestOvertime_AWeekLockedBeforePhaseE(t *testing.T) {
	c := overtimeCellOf(overtime.WeekResult{Week: workweek.WeekOf(workweek.Date{Year: 2026, Month: 6, Day: 1}),
		State: overtime.NotComputed}, tenant.Unit{}, true)
	if c.Text != "Not computed when the week was locked" || c.Tone != "none" || c.Hint != "" || c.Href == "" {
		t.Errorf("the not computed cell: %+v; want the sentence, muted, no hint, the link", c)
	}
	figures := &fakeOvertimeFigures{people: []grid.OvertimePerson{{EmployeeID: otAda, Month: overtime.MonthResult{Month: otMonth,
		Eligible: true, Totals: overtime.Totals{NotComputed: true}, Exempt: overtime.NoPunches,
		Weeks: []overtime.WeekResult{{State: overtime.NotComputed}, {State: overtime.Settled, Balance: 125, Overtime: 125}}}}}}
	row := overtimeRowIn(t, otGET(t, newOvertimeWorld(t, headOffice(), otRows(), figures), otJune, http.StatusOK), otAda)
	for _, want := range []string{"Not computed when the week was locked", overtimeNetNotComputed} {
		if !strings.Contains(row, want) {
			t.Errorf("the row lacks %q: %s", want, row)
		}
	}
	if !regexp.MustCompile(`<td class="shift-num font-semibold">\s*<span class="text-ink/70">—</span>`).MatchString(row) {
		t.Errorf("the not computed month is not the muted dash: %s", row)
	}
	if strings.Contains(row, "No clock-ins in the month") {
		t.Errorf("a month with no net says no shortfall was charged: %s", row)
	}
	figures.people[0].Month.Totals = overtime.Totals{Overtime: 125}
	figures.people[0].Month.Weeks[0] = overtime.WeekResult{State: overtime.Settled}
	row = overtimeRowIn(t, otGET(t, newOvertimeWorld(t, headOffice(), otRows(), figures), otJune, http.StatusOK), otAda)
	if strings.Contains(row, overtimeNetNotComputed) || strings.Contains(row, "Not computed") || !strings.Contains(row, "+2h 5m") {
		t.Errorf("CONTROL: the computed month: %s", row)
	}
}

// TestWorkHours_ANotComputedRowSaysSo (T8 (a), M17-39 choice 6): a row whose snapshot predates the columns says "Not
// computed when the week was locked" in Fixed Hours and Overtime (NotComputed) and in Planned Hours and Difference
// (PlanNotComputed), each pair on its own flag; the file's two cells say it too, and its Total row prints the grid's
// footer, "—" over such a row (grid: a sum short of the row is not drawn).
func TestWorkHours_ANotComputedRowSaysSo(t *testing.T) {
	week := workweek.WeekOf(workweek.Date{Year: 2026, Month: 11, Day: 2})
	for _, c := range []struct {
		name            string
		fixed, plan     bool
		wantFix, wantPl string
	}{
		{"both", true, true, workHoursNotComputed, workHoursNotComputed},
		{"version 1: the plan alone", false, true, "40h 0m", workHoursNotComputed},
		{"CONTROL: neither", false, false, "40h 0m", "8h 0m"},
	} {
		p := workhours.Row{Name: "Maria", Fixed: whMinutes(2400), Overtime: whMinutes(60), Planned: whMinutes(480),
			Difference: whMinutes(0), NotComputed: c.fixed, PlanNotComputed: c.plan}
		if c.fixed {
			p.Fixed, p.Overtime = nil, nil
		}
		if c.plan {
			p.Planned, p.Difference = nil, nil
		}
		r := workHoursRowOf(p, false, week, nil, workHoursAllColumns)
		if r.Fixed != c.wantFix || r.Planned != c.wantPl || (c.fixed && r.Overtime.Text != workHoursNotComputed) ||
			(c.plan && r.Difference.Text != workHoursNotComputed) {
			t.Errorf("%s: Fixed %q Overtime %q Planned %q Difference %q", c.name, r.Fixed, r.Overtime.Text, r.Planned, r.Difference.Text)
		}
	}
	e := whExportFixture()
	e.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(3)}
	e.Overtime = workhours.OvertimeRead
	e.Rows[0].NotComputed = true
	e.Rows[1].Fixed, e.Rows[1].Overtime = whMinutes(2400), whMinutes(-2400)
	s := workHoursSheet(e, "Valletta")
	cells := func(i int) []string {
		var out []string
		for _, c := range s.Rows[i] {
			out = append(out, c.Text)
		}
		return out
	}
	if row := cells(1); len(row) < 3 || row[len(row)-3] != workHoursNotComputed || row[len(row)-2] != workHoursNotComputed {
		t.Errorf("the file's not computed row: %q", row)
	}
	if got := strings.Join(cells(3), "|"); got != "Total|8h 0m|0h 0m|8h 0m|—|—|" {
		t.Errorf("the file's Total row: %q", got)
	}
}
