package handler

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// TestOvertime_TheCreditLineTheTotalsAndTheWindow (the user's answers of 2026-12-24: T17 (a), T20 (a); choice 8's
// window note):
//   - a settled week with credit days writes them as one count of no kind under its balance ("2 credit days", "1 credit
//     day"); a week with none writes no line;
//   - the month's two totals are the people's overtime and their deductions apart -- Ada's +2h 5m is not netted against
//     Ben's and Eve's shortfalls --, each with its count of people; an ineligible person (Cleo) and a zero month (Dan)
//     add to neither; Ben's incomplete month marks the totals; the summary and the footer say the same;
//   - the window note names the month's run of days (June 2026 owns Mon 1 Jun .. Sun 28 Jun), the venues' hours and
//     when a week counts;
//   - no leave kind reaches the board (K6);
//   - a month past the read cap draws neither the summary nor the footer;
//   - an ineligible person's month adds nothing, its Incomplete mark included (Cleo, paid hourly, with figures and
//     the mark: without Ben the totals are Ada's and Eve's and unmarked);
//   - a branch's totals are its own rows' -- the rows arrive in its view --, with head office's as the control: Ada,
//     out of the branch's rows, is in head office's overtime and not in the branch's.
func TestOvertime_TheCreditLineTheTotalsAndTheWindow(t *testing.T) {
	figures := otFigures()
	figures.people[0].Month.Weeks[1].CreditDays = 2 // Ada
	figures.people[1].Month.Weeks[2].CreditDays = 1 // Ben
	w := newOvertimeWorld(t, headOffice(), otRows(), figures)
	body := otGET(t, w, otJune, http.StatusOK)
	summaryOf := func(body string) string {
		return regexp.MustCompile(`(?s)<dl class="grid[^"]*">.*?</dl>`).FindString(body)
	}
	// The sentence is the template's static text, which templ writes as it stands.
	incomplete := "A person's month has records that fell on no business day, so these totals may be off."

	t.Run("the credit line", func(t *testing.T) {
		row := func(id string) string {
			t.Helper()
			m := regexp.MustCompile(`(?s)<tr id="overtime-row-` + id + `"[^>]*>.*?</tr>`).FindString(body)
			if m == "" {
				t.Fatalf("no row for %s", id)
			}
			return m
		}
		if r := row(otAda.String()); !strings.Contains(r, ">2 credit days<") || strings.Contains(r, "1 credit day") {
			t.Errorf("Ada's credit week does not read \"2 credit days\" alone: %s", r)
		}
		if r := row(otBen.String()); strings.Count(r, ">1 credit day<") != 1 {
			t.Errorf("Ben's one credit day is not written once: %s", r)
		}
		if r := row(otEve.String()); strings.Contains(r, "credit day") {
			t.Errorf("Eve has no credit day and still has a credit line: %s", r)
		}
	})

	t.Run("the summary", func(t *testing.T) {
		summary := summaryOf(body)
		for _, want := range []string{">Overtime<", ">+2h 5m<", "1 person with overtime", ">Deductions<", `class="text-tomato">-2h 0m<`,
			"2 people with deductions"} {
			if !strings.Contains(summary, want) {
				t.Errorf("the summary lacks %q: %s", want, summary)
			}
		}
		if !strings.Contains(body, incomplete) {
			t.Error("Ben's incomplete month does not mark the totals with the sentence")
		}
		if strings.Contains(body, ">-0h 0m<") || strings.Contains(body, ">+0h 5m<") {
			t.Error("a total was netted")
		}
	})

	t.Run("the footer", func(t *testing.T) {
		foot := regexp.MustCompile(`(?s)<tfoot>.*?</tfoot>`).FindString(body)
		if !regexp.MustCompile(`(?s)Total overtime</th>.*?>\+2h 5m<.*?Total deductions</th>.*?>-2h 0m<`).MatchString(foot) {
			t.Errorf("the footer is not the two totals, overtime then deductions: %s", foot)
		}
	})

	// T8 (a): a counted month that is not computed leaves both totals without a figure -- both tiles and both footer
	// totals are "—", no people line and no incomplete sentence; the other subtests are the CONTROL (the same rows with
	// every month computed draw the figures).
	t.Run("a not computed month blanks both totals", func(t *testing.T) {
		nc := otFigures()
		nc.people[0].Month.Totals = overtime.Totals{NotComputed: true} // Ada, eligible
		if !nc.people[0].Month.Eligible {
			t.Fatal("PREMISE: Ada's month is not eligible")
		}
		body := otGET(t, newOvertimeWorld(t, headOffice(), otRows(), nc), otJune, http.StatusOK)
		summary := summaryOf(body)
		if strings.Count(summary, `class="text-ink/70">—<`) != 2 {
			t.Errorf("the summary does not draw two muted dashes: %s", summary)
		}
		for _, banned := range []string{"+2h 5m", "-2h 0m", "with overtime", "with deductions"} {
			if strings.Contains(summary, banned) {
				t.Errorf("the summary still draws %q: %s", banned, summary)
			}
		}
		if strings.Contains(body, incomplete) {
			t.Error("a not computed total carries the incomplete sentence")
		}
		foot := regexp.MustCompile(`(?s)<tfoot>.*?</tfoot>`).FindString(body)
		if !regexp.MustCompile(`(?s)Total overtime</th>.*?>—<.*?Total deductions</th>.*?>—<`).MatchString(foot) ||
			strings.Contains(foot, "2h") {
			t.Errorf("the footer is not two dashes: %s", foot)
		}
	})

	t.Run("the window note", func(t *testing.T) {
		for _, want := range []string{"This payroll month runs from Mon 1 Jun to Sun 28 Jun.",
			"Hours count at every venue a person worked, so a branch sees the same figure as head office.",
			"A week counts once the person&#39;s Sunday business day is over; until then it says &#34;week not over&#34;."} {
			if !strings.Contains(body, want) {
				t.Errorf("the window note lacks %q", want)
			}
		}
	})

	// K6: the leave kinds are the domain's own -- the six codes, written with a space or a hyphen, the Shifts page's
	// badge words and the panel's own half-pay words -- and the board writes none of them.
	t.Run("no leave kind", func(t *testing.T) {
		kinds := []string{"half-pay", "half-pay days"}
		for _, c := range leaverules.Codes() {
			kinds = append(kinds, strings.ReplaceAll(string(c), "_", " "), strings.ReplaceAll(string(c), "_", "-"))
		}
		for _, word := range shiftLabelWords {
			kinds = append(kinds, strings.ToLower(word))
		}
		for _, c := range []leaverules.Code{leaverules.Annual, leaverules.Unpaid, leaverules.Sick, leaverules.Maternity} {
			if !slices.Contains(kinds, string(c)) {
				t.Fatalf("PREMISE: the word list lacks the code %q", c)
			}
		}
		named := func(body string) []string {
			board := strings.ToLower(body[strings.Index(body, `id="overtime-board"`):])
			var out []string
			for _, kind := range kinds {
				if strings.Contains(board, kind) {
					out = append(out, kind)
				}
			}
			return out
		}
		// POSITIVE CONTROL: a board with a badge word and a code planted is caught.
		if got := named(`<div id="overtime-board"><span>2 credit days</span> Sick Leave, weekly off</div>`); !slices.Contains(got, "sick leave") ||
			!slices.Contains(got, "weekly off") {
			t.Fatalf("POSITIVE CONTROL FAILED: a planted board named %v; want sick leave and weekly off caught", got)
		}
		if got := named(body); len(got) != 0 {
			t.Errorf("the board names a leave kind (%q, K6)", got)
		}
	})

	t.Run("past the read cap", func(t *testing.T) {
		capped := otFigures()
		capped.err = grid.ErrTooMany
		w := newOvertimeWorld(t, headOffice(), otRows(), capped)
		if body := otGET(t, w, otJune, http.StatusOK); strings.Contains(body, "<tfoot>") || strings.Contains(body, "Total overtime") ||
			summaryOf(body) != "" {
			t.Error("a month past the read cap draws a total")
		}
	})

	t.Run("an ineligible month", func(t *testing.T) {
		marked := otFigures()
		marked.people[2].Month.Totals = overtime.Totals{Overtime: 600, Deficit: 300, Incomplete: true} // Cleo, hourly
		noBen := otRows()
		noBen.rows = append(noBen.rows[:1:1], noBen.rows[2:]...)
		w := newOvertimeWorld(t, headOffice(), noBen, marked)
		body := otGET(t, w, otJune, http.StatusOK)
		summary := summaryOf(body)
		if !strings.Contains(summary, ">+2h 5m<") || !strings.Contains(summary, ">-0h 30m<") || strings.Contains(body, incomplete) {
			t.Errorf("an ineligible month reached the totals or their mark: %s", summary)
		}
	})

	t.Run("a branch", func(t *testing.T) {
		branch := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome}
		inBranch := otRows()
		inBranch.rows = inBranch.rows[1:] // Ada is not the branch's
		w := newOvertimeWorld(t, branch, inBranch, otFigures())
		summary := summaryOf(otGET(t, w, otJune, http.StatusOK))
		if strings.Contains(summary, "+2h 5m") || !strings.Contains(summary, "Nobody with overtime") ||
			!strings.Contains(summary, ">-2h 0m<") || !strings.Contains(summary, "2 people with deductions") {
			t.Errorf("a branch's totals are not its own rows' (no overtime, Ben's and Eve's -2h 0m): %s", summary)
		}
		w = newOvertimeWorld(t, headOffice(), otRows(), otFigures())
		if summary := summaryOf(otGET(t, w, otJune, http.StatusOK)); !strings.Contains(summary, ">+2h 5m<") {
			t.Errorf("CONTROL: head office's totals lack Ada's +2h 5m: %s", summary)
		}
	})

	t.Run("a zero month", func(t *testing.T) {
		zero := otFigures()
		zero.people = zero.people[3:4] // Dan alone
		rows := otRows()
		rows.rows = rows.rows[3:4]
		w := newOvertimeWorld(t, headOffice(), rows, zero)
		body := otGET(t, w, otJune, http.StatusOK)
		if !strings.Contains(body, "Nobody with overtime") || !strings.Contains(body, "Nobody with deductions") ||
			strings.Count(body, `<span class="text-ink/70">0h 0m</span>`) < 4 {
			t.Errorf("a zero month's totals are not two muted zeros with nobody counted")
		}
	})
}
