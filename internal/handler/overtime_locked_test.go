package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// TestOvertime_ALockedWeeksHintNamesTheFrozenFigures (T7 (a)): a locked week's hint gives the frozen worked minutes, the
// frozen due and the credit DAYS -- the snapshot keeps the days, not their minutes, and the due is already net of them
// -- and says the figures are the lock's. CONTROL: the same week unlocked keeps the live hint with the credit minutes.
func TestOvertime_ALockedWeeksHintNamesTheFrozenFigures(t *testing.T) {
	wk := overtime.WeekResult{State: overtime.Settled, Locked: true, Worked: 2700, Owed: 2400, CreditDays: 1, Overtime: 300, Balance: 300}
	if got := overtimeCellOf(wk, tenant.Unit{}, false).Hint; got != "45h 0m worked, 40h 0m due, 1 leave credit day, as locked" {
		t.Errorf("the locked hint is %q", got)
	}
	wk.CreditDays = 2
	if got := overtimeCellOf(wk, tenant.Unit{}, false).Hint; got != "45h 0m worked, 40h 0m due, 2 leave credit days, as locked" {
		t.Errorf("the locked hint of two days is %q", got)
	}
	wk.Locked, wk.Credit = false, 800
	if got := overtimeCellOf(wk, tenant.Unit{}, false).Hint; got != "45h 0m worked, 40h 0m due, 13h 20m leave credit" {
		t.Errorf("CONTROL: the live hint is %q", got)
	}
}

// TestOvertime_TheLockedIneligibleSentence (T10 (a)): a month whose standing is the lock's frozen "not eligible" (the
// snapshot keeps the bit, never the reason) draws its own sentence and the muted month.
func TestOvertime_TheLockedIneligibleSentence(t *testing.T) {
	figures := &fakeOvertimeFigures{people: []grid.OvertimePerson{{EmployeeID: otAda,
		Month: overtime.MonthResult{Month: otMonth, Reason: overtime.IneligibleWhenLocked}}}}
	row := overtimeRowIn(t, otGET(t, newOvertimeWorld(t, headOffice(), otRows(), figures), otJune, http.StatusOK), otAda)
	if !strings.Contains(row, "Not eligible — when the week was locked") || !strings.Contains(row, `<td class="shift-num font-semibold text-ink/70">—</td>`) {
		t.Errorf("the locked ineligible row lacks its sentence and the muted month: %s", row)
	}
}
