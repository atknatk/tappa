package handler

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

func whMinutes(v int64) *int64 { return &v }

// whColumnsWeek is whWeek with the Fixed Hours and Overtime the grid read: Maria at home under her contract and short
// of it in a week she joined mid-week, Joe a limited visitor ("—" both: T14 (a), the user's decision of 2026-12-24).
//
// Joe, whWeek's limited visitor, beside OvertimeRead is the shape a branch's view reaches since T6 (a) opened its
// columns: a visitor homed outside the view is not read, and the row draws "—" (the grid's own pin:
// TestGridDB_ALimitedVisitorsColumnsAreADashInABranch).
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
		// The hints as the page writes them: templ escapes the apostrophe ("unit's" is "unit&#39;s").
		html.EscapeString(workHoursFixedTip), html.EscapeString(workHoursOvertimeTip),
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

// TestWorkHours_AGridThatReadNoColumnDrawsNone: a grid that did not read the columns (a business without the reader;
// a Phase D lock is read since T8 (a), its cells say so) draws neither header nor cell -- the page as before -- and a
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

// TestWorkHours_ThePageAsksWithItsWeekAnswer (T5 (b)): the page asks the grid for the columns with the
// decided rule (b) -- the person's Sunday business day -- at the request's instant.
func TestWorkHours_ThePageAsksWithItsWeekAnswer(t *testing.T) {
	g := &fakeWorkHoursGrid{grid: whWeek()}
	before := time.Now()
	whGET(t, whBrowser(t, "owner", ownerScope(), g, nil, true), whURL(gridVenue), http.StatusOK)
	after := time.Now()
	if g.asked() != 1 || g.queries[0].Overtime == nil {
		t.Fatal("the page did not ask for the Fixed Hours and Overtime columns")
	}
	ask := g.queries[0].Overtime
	if ask.WeekOver != workweek.WeekOverSundayBusinessDay {
		t.Errorf("the week rule is %v; want WeekOverSundayBusinessDay", ask.WeekOver)
	}
	if ask.Now.Before(before) || ask.Now.After(after) {
		t.Errorf("the ask's instant %v is not the request's (%v .. %v)", ask.Now, before, after)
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
	res := w.hx(http.MethodPost, workDayVoidHref, whVoidForm(true), nil)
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
	asked := w.day.asked
	if len(asked) != 2 || asked[0].Overtime != nil {
		t.Fatalf("the day reads: %d, the write's own first; want two, the first without the columns", len(asked))
	}
	if q := asked[1].Overtime; q == nil || q.WeekOver != workweek.WeekOverSundayBusinessDay || q.Now.IsZero() {
		t.Error("the read after the write did not ask for the columns as the page does")
	}
	if w.grid.asked() != 1 || w.grid.queries[0].Overtime == nil {
		t.Error("the footer read did not ask for the columns")
	}
}

// whVoidForm is a void of the person's check-in from a page that drew the columns (columns) or not.
func whVoidForm(columns bool) url.Values {
	form := wdQuery(gridVenue, whPersonA, "unit")
	form.Set("id", wdPunchIn.String())
	form.Set("reason", "a duplicate punch")
	if columns {
		form.Set("columns", "1")
	}
	return form
}

// whAnswerCells is the refreshed row's and the refreshed footer's cell counts in a write's answer (0: not drawn).
func whAnswerCells(body string) (row, foot int) {
	count := func(s string) int { return strings.Count(s, "<td") + strings.Count(s, `<th scope="row"`) }
	r := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(body)
	f := regexp.MustCompile(`(?s)<tfoot.*?</tfoot>`).FindString(body)
	return count(r), count(f)
}

// TestWorkDay_AWriteDoesNotNeedTheColumnsRead (the lens's LOW on slice 2; the third eye's on cd3ad59f): the write's
// own read does not ask for Fixed Hours and Overtime, so an overtime read that fails refuses nothing -- the void is
// reached once and said. The read after the write fails on the columns alone and is read once more without them: the
// row is the fresh one (its new Total), drawn in the page's shape with "—" in both cells (11, the header's count).
func TestWorkDay_AWriteDoesNotNeedTheColumnsRead(t *testing.T) {
	d := wdDay()
	d.Overtime = workhours.OvertimeRead
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	w.grid.grid = whColumnsWeek(false)
	w.day.columnsErr = errors.New("the overtime read is down")
	after := wdDay()
	after.Row.Total = 999
	w.day.then = &after
	res := w.hx(http.MethodPost, workDayVoidHref, whVoidForm(true), nil)
	if res.Code != http.StatusOK || w.voids.n() != 1 {
		t.Fatalf("a void with the overtime read down: %d, %d void(s); want 200 and one", res.Code, w.voids.n())
	}
	body := res.Body.String()
	if !strings.Contains(body, workDayVoided) {
		t.Error("the void's outcome is not said")
	}
	row := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(body)
	if cells, _ := whAnswerCells(body); cells != 11 || !strings.Contains(row, "16h 39m") {
		t.Errorf("the refreshed row has %d cells (the header has 11) and is not the fresh read's (16h 39m):\n%s", cells, row)
	}
	asked := w.day.asked
	if len(asked) != 3 || asked[0].Overtime != nil || asked[1].Overtime == nil || asked[2].Overtime != nil {
		t.Errorf("the day reads: %d; want the bare write's read, the columns' read, and one bare read again", len(asked))
	}
}

// TestWorkDay_TheModalOpensWithoutTheColumns (the lens's LOW on fada9b34): the modal's GET whose columns' read fails is
// read once more without them -- 200, not 503.
func TestWorkDay_TheModalOpensWithoutTheColumns(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	w.day.columnsErr = errors.New("the overtime read is down")
	q := wdQuery(gridVenue, whPersonA, "unit")
	q.Set("columns", "1")
	if res := w.hx(http.MethodGet, workDayHref+"?"+q.Encode(), nil, nil); res.Code != http.StatusOK {
		t.Fatalf("the modal with the columns' read down: %d; want 200", res.Code)
	}
	if asked := w.day.asked; len(asked) != 2 || asked[1].Overtime != nil {
		t.Errorf("the modal's reads: %d; want the columns' read and one bare read", len(asked))
	}
}

// TestWorkDay_ABranchAsksForTheColumnsAsHeadOfficeDoes (T6 (a), T9 (a)): a branch's page draws Fixed Hours and
// Overtime, so its ?columns=1 asks the day reader for them as head office's does, and the refreshed row and footer
// keep the page's 11 cells (the base 9 and the two columns).
func TestWorkDay_ABranchAsksForTheColumnsAsHeadOfficeDoes(t *testing.T) {
	d := wdDay()
	d.Overtime = workhours.OvertimeRead
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, d)
	w.grid.grid = whColumnsWeek(false)
	res := w.hx(http.MethodPost, workDayVoidHref, whVoidForm(true), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("a branch's void: %d", res.Code)
	}
	if row, foot := whAnswerCells(res.Body.String()); row != 11 || foot != 11 {
		t.Errorf("a branch's refreshed row has %d cells and its footer %d; want 11 and 11", row, foot)
	}
	asked := false
	for _, q := range w.day.asked {
		asked = asked || q.Overtime != nil
		if q.Planned {
			t.Error("a branch's columns asked for the plan")
		}
	}
	if !asked {
		t.Error("a branch's ?columns=1 did not ask for the columns")
	}
}

// TestWorkDay_ABranchCannotAskForThePlan (the lens's LOW on 2aed898d..c20c4835): T16 (a) gives a branch no Planned and
// no Difference, so a branch's ?planned=1 -- on the modal's open and on a write -- asks for no plan read, the modal
// carries no plan shape, and the refreshed row and footer keep the branch's 9 cells.
func TestWorkDay_ABranchCannotAskForThePlan(t *testing.T) {
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	q := wdQuery(gridVenue, whPersonA, "unit")
	q.Set("planned", "1")
	body := w.hx(http.MethodGet, workDayHref+"?"+q.Encode(), nil, nil).Body.String()
	if strings.Contains(body, "planned=1") || strings.Contains(body, `name="planned" value="1"`) {
		t.Error("a branch's modal carries the plan shape")
	}
	form := whVoidForm(false)
	form.Set("planned", "1")
	res := w.hx(http.MethodPost, workDayVoidHref, form, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("a branch's void: %d", res.Code)
	}
	if row, foot := whAnswerCells(res.Body.String()); row != 9 || foot != 9 {
		t.Errorf("a branch's refreshed row has %d cells and its footer %d; want 9 and 9", row, foot)
	}
	for _, q := range w.day.asked {
		if q.Planned {
			t.Error("a branch's ?planned=1 asked the day reader for the plan")
		}
	}
	for _, q := range w.grid.queries {
		if q.Planned {
			t.Error("a branch's ?planned=1 asked the grid for the plan")
		}
	}
}

// TestWorkDay_ARefreshPastTheCapKeepsThePageShape (the third eye's LOW on slice 2): a write that takes the month past
// the countable cap reads TooMany after it -- the row and the footer are still drawn in the page's shape, "—" in both
// columns; the header's status line stays as the page drew it until the next open. A page that drew no columns asks
// for none and draws none (9 cells).
func TestWorkDay_ARefreshPastTheCapKeepsThePageShape(t *testing.T) {
	d := wdDay()
	d.Overtime = workhours.OvertimeTooMany
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	g := whWeek()
	g.Overtime = workhours.OvertimeTooMany
	w.grid.grid = g
	res := w.hx(http.MethodPost, workDayVoidHref, whVoidForm(true), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("a void: %d", res.Code)
	}
	if row, foot := whAnswerCells(res.Body.String()); row != 11 || foot != 11 {
		t.Errorf("past the cap: the row has %d cells, the footer %d; the page's header has 11", row, foot)
	}
	dash := `<span class="wh-total">—</span>`
	row := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(res.Body.String())
	foot := regexp.MustCompile(`(?s)<tfoot.*?</tfoot>`).FindString(res.Body.String())
	if strings.Count(row, dash) < 2 || strings.Count(foot, dash) < 2 {
		t.Errorf("past the cap the two columns are not \"—\":\n%s\n%s", row, foot)
	}

	w = newWDWorld(t, "owner", ownerScope(), false, wdDay())
	res = w.hx(http.MethodPost, workDayVoidHref, whVoidForm(false), nil)
	if row, foot := whAnswerCells(res.Body.String()); res.Code != http.StatusOK || row != 9 || foot != 9 {
		t.Errorf("no columns on the page: %d, the row has %d cells, the footer %d; want 200, 9 and 9", res.Code, row, foot)
	}
	for _, q := range w.day.asked {
		if q.Overtime != nil {
			t.Error("a page without the columns had them asked for")
		}
	}
	if w.grid.asked() != 1 || w.grid.queries[0].Overtime != nil {
		t.Error("the footer read of a page without the columns asked for them")
	}
}

// TestWorkDay_ARefusalIsNotReadAgain (the lens's LOW on 0e943483): the columns' fallback re-reads a failure, never a
// refusal -- a person outside the row set with ?columns=1 is one read and the page's one 404.
func TestWorkDay_ARefusalIsNotReadAgain(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	w.day.err = errWDUnknown
	q := wdQuery(gridVenue, whPersonA, "unit")
	q.Set("columns", "1")
	if res := w.hx(http.MethodGet, workDayHref+"?"+q.Encode(), nil, nil); res.Code != http.StatusNotFound {
		t.Fatalf("an unknown person with the columns asked: %d; want 404", res.Code)
	}
	if asked := w.day.asked; len(asked) != 1 || asked[0].Overtime == nil {
		t.Errorf("the day reads: %d; want one, with the columns", len(asked))
	}
}

// whPlanWeek is whColumnsWeek with the plan read (M17-39 choice 3): Maria planned 600 minutes in the unit, so +180 against
// her 780; Joe, the limited visitor, has neither ("—").
func whPlanWeek() workhours.Grid {
	g := whColumnsWeek(false)
	g.Planned = true
	for i := range g.Rows {
		if g.Rows[i].EmployeeID == whPersonA {
			g.Rows[i].Planned, g.Rows[i].Difference = whMinutes(600), whMinutes(180)
		}
	}
	g.PlannedTotal, g.DifferenceTotal = whMinutes(600), whMinutes(180)
	return g
}

// TestWorkHours_PlannedAndDifferenceAreDrawnFromTheRead (M17-39 choices 3, 4): with the plan read, Planned Hours and
// Difference follow Overtime -- Planned unsigned, Difference signed -- and the footer carries their sums. Every row has
// the header's 13 cells, and a cell's modal address carries the page's shape (planned=1). The page asks for the plan.
func TestWorkHours_PlannedAndDifferenceAreDrawnFromTheRead(t *testing.T) {
	b, g, _ := whMenuBrowser(t, nil)
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	if g.asked() != 1 || !g.queries[0].Planned {
		t.Fatal("the page did not ask for the plan")
	}
	for _, want := range []string{`<th scope="col">Planned Hours</th>`, `<th scope="col">Difference</th>`, "planned=1"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	row := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(body)
	if !strings.Contains(row, `<span class="wh-total">10h 0m</span>`) || !strings.Contains(row, `<span class="wh-total">+3h 0m</span>`) {
		t.Errorf("Maria's row lacks Planned 10h 0m and Difference +3h 0m:\n%s", row)
	}
	foot := regexp.MustCompile(`(?s)<tfoot.*?</tfoot>`).FindString(body)
	if !strings.Contains(foot, `<span class="wh-total">10h 0m</span>`) || !strings.Contains(foot, `<span class="wh-total">+3h 0m</span>`) {
		t.Errorf("the footer lacks the plan's sums:\n%s", foot)
	}
	head, rows := whColumnCounts(t, body)
	if head != 13 {
		t.Errorf("the header has %d columns; want 13", head)
	}
	for i, n := range rows {
		if n != head {
			t.Errorf("row %d has %d cells; the header has %d", i, n, head)
		}
	}
}

// TestWorkDay_TheRefreshedRowKeepsThePlan: a write's refreshed row and footer carry Planned Hours and Difference when the
// page drew them (planned=1), from the read after the write; the write's own read asks for no plan.
func TestWorkDay_TheRefreshedRowKeepsThePlan(t *testing.T) {
	d := wdDay()
	d.Overtime, d.Planned = workhours.OvertimeRead, true
	d.Row.Planned, d.Row.Difference = whMinutes(600), whMinutes(480-600)
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	w.grid.grid = whPlanWeek()
	form := whVoidForm(true)
	form.Set("planned", "1")
	res := w.hx(http.MethodPost, workDayVoidHref, form, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("a void: %d", res.Code)
	}
	body := res.Body.String()
	if row, foot := whAnswerCells(body); row != 13 || foot != 13 {
		t.Errorf("the refreshed row has %d cells and the footer %d; want 13 and 13", row, foot)
	}
	row := regexp.MustCompile(`(?s)<tr[^>]*id="work-hours-row-` + whPersonA.String() + `".*?</tr>`).FindString(body)
	if !strings.Contains(row, `<span class="wh-total">10h 0m</span>`) || !strings.Contains(row, `<span class="wh-total text-tomato">-2h 0m</span>`) {
		t.Errorf("the refreshed row lacks its plan:\n%s", row)
	}
	if asked := w.day.asked; len(asked) != 2 || asked[0].Planned || !asked[1].Planned {
		t.Errorf("the day reads: %d; want the write's bare read and a read with the plan", len(asked))
	}
}
