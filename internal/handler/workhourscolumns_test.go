package handler

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

func whMinutes(v int64) *int64 { return &v }

// whColumnsWeek is whWeek with the Fixed Hours and Overtime the grid read: Maria at home under her contract and short
// of it in a week she joined mid-week, Joe a limited visitor ("—" both: Bekleyen T14).
func whColumnsWeek(holidays bool) workhours.Grid {
	g := whWeek()
	g.Overtime, g.HolidayCredit = workhours.OvertimeRead, holidays
	for i := range g.Rows {
		if g.Rows[i].EmployeeID == whPersonA {
			g.Rows[i].Fixed, g.Rows[i].Overtime, g.Rows[i].MidWeek = whMinutes(2400), whMinutes(780-2400), true
		}
	}
	g.FixedTotal, g.OvertimeTotal = whMinutes(2400), whMinutes(780-2400)
	return g
}

// whColumnCounts is the number of header columns and, for every body and footer row, its cells: the table is
// rectangular when each row has the header's count.
func whColumnCounts(t *testing.T, body string) (int, []int) {
	t.Helper()
	table := regexp.MustCompile(`(?s)<table class="shift-grid wh-grid">.*?</table>`).FindString(body)
	if table == "" {
		t.Fatal("no grid table")
	}
	head := regexp.MustCompile(`(?s)<thead>.*?</thead>`).FindString(table)
	var rows []int
	for _, part := range []string{`(?s)<tbody>.*?</tbody>`, `(?s)<tfoot.*?</tfoot>`} {
		for _, tr := range regexp.MustCompile(`(?s)<tr.*?</tr>`).FindAllString(regexp.MustCompile(part).FindString(table), -1) {
			rows = append(rows, strings.Count(tr, "<td")+strings.Count(tr, `<th scope="row"`))
		}
	}
	return strings.Count(head, `<th scope="col"`), rows
}

// TestWorkHours_FixedAndOvertimeAreDrawnFromTheRead (M17-39 choices 1, 2, 4, 7; T13 (a); Kabul 8): with the columns
// read, the header carries Fixed Hours and Overtime, described by the legend under the grid; Fixed is unsigned,
// Overtime signed with its minus as text and in tomato; the mid-week note sits under the value; "—" for a nil value;
// the footer is the read's sums, sign kept. Every row has the header's cells. The Fixed Hours hint follows the
// business's holiday credit switch as the read found it.
func TestWorkHours_FixedAndOvertimeAreDrawnFromTheRead(t *testing.T) {
	g := &fakeWorkHoursGrid{grid: whColumnsWeek(false)}
	body := whGET(t, whBrowser(t, "owner", ownerScope(), g, nil, true), whURL(gridVenue), http.StatusOK)
	for _, want := range []string{
		`aria-describedby="work-hours-fixed-tip">Fixed Hours</th>`,
		`aria-describedby="work-hours-overtime-tip">Overtime</th>`,
		`id="work-hours-fixed-tip"`, `id="work-hours-overtime-tip"`,
		workHoursFixedTip, workHoursOvertimeTip,
		`<span class="wh-total text-tomato">-27h 0m</span>`,
		`started or left mid-week`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(body, workHoursFixedTipHolidays) {
		t.Error("the holiday credit switch is off, and the Fixed Hours hint names the public holidays")
	}
	if strings.Contains(body, "week not over") {
		t.Error("the hint names a week not over, and the read did not say so")
	}
	maria := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(body)
	if !strings.Contains(maria, `<span class="wh-total">40h 0m</span>`) || !strings.Contains(maria, "-27h 0m") {
		t.Errorf("Maria's row does not draw Fixed 40h 0m and Overtime -27h 0m:\n%s", maria)
	}
	joe := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whGuest.String() + `".*?</tr>`).FindString(body)
	if strings.Count(joe, `<span class="wh-total">—</span>`) != 2 {
		t.Errorf("the limited visitor's row does not draw \"—\" in both columns:\n%s", joe)
	}
	foot := regexp.MustCompile(`(?s)<tfoot.*?</tfoot>`).FindString(body)
	if !strings.Contains(foot, `<span class="wh-total">40h 0m</span>`) || !strings.Contains(foot, `<span class="wh-total text-tomato">-27h 0m</span>`) {
		t.Errorf("the footer does not draw the read's sums:\n%s", foot)
	}
	head, rows := whColumnCounts(t, body)
	if head != 11 {
		t.Errorf("the header has %d columns; want 11 (Employee, seven days, Total, Fixed Hours, Overtime)", head)
	}
	for i, n := range rows {
		if n != head {
			t.Errorf("row %d has %d cells; the header has %d", i, n, head)
		}
	}

	g = &fakeWorkHoursGrid{grid: whColumnsWeek(true)}
	if body := whGET(t, whBrowser(t, "owner", ownerScope(), g, nil, true), whURL(gridVenue), http.StatusOK); !strings.Contains(body, workHoursFixedTipHolidays) {
		t.Error("the holiday credit switch is on, and the Fixed Hours hint does not name the public holidays")
	}
}

// TestWorkHours_TheSignedValues (choice 4): "+" above zero, the minus as text below it, "0h 0m" unsigned, nil "—";
// only a negative is tomato. Fixed carries no sign. The hint is drawn only under a drawn value.
func TestWorkHours_TheSignedValues(t *testing.T) {
	for _, c := range []struct {
		in   *int64
		text string
		neg  bool
	}{
		{whMinutes(300), "+5h 0m", false},
		{whMinutes(-1320), "-22h 0m", true},
		{whMinutes(0), "0h 0m", false},
		{nil, "—", false},
	} {
		if got := workHoursSigned(c.in); got.Text != c.text || got.Negative != c.neg {
			t.Errorf("%s: %q negative %v; want %q, %v", num64(c.in), got.Text, got.Negative, c.text, c.neg)
		}
	}
	if workHoursFixed(whMinutes(2400)) != "40h 0m" || workHoursFixed(nil) != "—" {
		t.Error("Fixed is not the unsigned duration, or nil is not \"—\"")
	}
	both := workhours.Row{Overtime: whMinutes(60), WeekNotOver: true, MidWeek: true}
	if got := workHoursHint(both); got != "week not over · started or left mid-week" {
		t.Errorf("both notes: %q", got)
	}
	if got := workHoursHint(workhours.Row{WeekNotOver: true}); got != "" {
		t.Errorf("a note under no value: %q", got)
	}
}

func num64(v *int64) string {
	if v == nil {
		return "nil"
	}
	return workHoursSigned(v).Text
}

// TestWorkHours_AGridThatReadNoColumnDrawsNone: a grid that did not read the columns (a branch view, a locked week, a
// business without the reader: Bekleyen T6, T9, T7, T10) draws neither header nor cell -- the page as before -- and a
// month past its cap says why in a status line while the hours stand.
func TestWorkHours_AGridThatReadNoColumnDrawsNone(t *testing.T) {
	for _, c := range []struct {
		name  string
		state workhours.OvertimeState
		line  bool
	}{
		{"not read", workhours.OvertimeNotRead, false},
		{"too many", workhours.OvertimeTooMany, true},
	} {
		g := whColumnsWeek(false)
		g.Overtime = c.state
		body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, nil, true), whURL(gridVenue), http.StatusOK)
		if strings.Contains(body, ">Fixed Hours</th>") || strings.Contains(body, "work-hours-fixed-tip") || strings.Contains(body, "40h 0m") {
			t.Errorf("%s: the page draws the Fixed Hours column", c.name)
		}
		if strings.Contains(body, workHoursOvertimeUnread) != c.line {
			t.Errorf("%s: the status line drawn %v; want %v", c.name, !c.line, c.line)
		}
		if !strings.Contains(body, "13h 0m") {
			t.Errorf("%s: Maria's Total is not drawn", c.name)
		}
		head, rows := whColumnCounts(t, body)
		for i, n := range rows {
			if n != head {
				t.Errorf("%s: row %d has %d cells; the header has %d", c.name, i, n, head)
			}
		}
	}
}

// TestWorkHours_ThePageAsksWithItsWeekAnswer (Bekleyen: T5): the page asks the grid for the columns, and its answer to
// "is the week over" is the business's today past the week's Sunday -- this week is not, last week is.
func TestWorkHours_ThePageAsksWithItsWeekAnswer(t *testing.T) {
	g := &fakeWorkHoursGrid{grid: whWeek()}
	whGET(t, whBrowser(t, "owner", ownerScope(), g, nil, true), whURL(gridVenue), http.StatusOK)
	if g.asked() != 1 || g.queries[0].Overtime == nil || g.queries[0].Overtime.Finished == nil {
		t.Fatal("the page did not ask for the Fixed Hours and Overtime columns")
	}
	this := workweek.WeekOf(gridToday)
	if f := g.queries[0].Overtime.Finished; f(this) || !f(workweek.WeekOf(this.Monday().AddDays(-1))) {
		t.Error("the week answer: this week over, or last week not over")
	}
}

// TestWorkDay_TheRefreshedRowKeepsTheColumns (M17-35 choice 13 with M17-39): a write's out-of-band row and footer carry
// the Fixed Hours and Overtime cells when the day read read them, so the refreshed row keeps the table's columns; the
// gate asked as the page does.
func TestWorkDay_TheRefreshedRowKeepsTheColumns(t *testing.T) {
	d := wdDay()
	d.Overtime = workhours.OvertimeRead
	d.Row.Fixed, d.Row.Overtime = whMinutes(2400), whMinutes(480-2400)
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	w.grid.grid = whColumnsWeek(false)
	form := wdQuery(gridVenue, whPersonA, "unit")
	form.Set("id", wdPunchIn.String())
	form.Set("reason", "a duplicate punch")
	res := w.hx(http.MethodPost, workDayVoidHref, form, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("a void: %d", res.Code)
	}
	body := res.Body.String()
	row := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(body)
	if !strings.Contains(row, `<span class="wh-total">40h 0m</span>`) || !strings.Contains(row, `<span class="wh-total text-tomato">-32h 0m</span>`) {
		t.Errorf("the refreshed row lacks its Fixed Hours and Overtime:\n%s", row)
	}
	foot := regexp.MustCompile(`(?s)<tfoot.*?</tfoot>`).FindString(body)
	if !strings.Contains(foot, `<span class="wh-total text-tomato">-27h 0m</span>`) {
		t.Errorf("the refreshed footer lacks its Overtime:\n%s", foot)
	}
	for _, q := range w.day.asked {
		if q.Overtime == nil || q.Overtime.Finished == nil {
			t.Fatal("the day modal's gate did not ask for the columns as the page does")
		}
	}
}

// TestOvertimeWeekOver_EndsWithSundaysCalendarDay (Bekleyen: T5, the provisional (a)): on the week's Sunday the week is
// not over; on the Monday after, it is.
func TestOvertimeWeekOver_EndsWithSundaysCalendarDay(t *testing.T) {
	w := workweek.WeekOf(gridToday)
	if overtimeWeekOver(w.Sunday())(w) {
		t.Error("the week is over on its own Sunday")
	}
	if !overtimeWeekOver(w.Sunday().AddDays(1))(w) {
		t.Error("the week is not over on the Monday after")
	}
}
