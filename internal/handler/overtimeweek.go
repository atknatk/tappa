package handler

import "github.com/atknatk/tappa/internal/domain/workweek"

// overtimeWeekOver is the overtime reader's Finished for every panel caller -- the Work Hours columns (M17-39) and the
// Overtime page (M17-40) share it, so the two never disagree on whether a week is over. today is the business's
// calendar day in its zone (shifts.Service.Today): a week is over once its Sunday's calendar day has ended there.
func overtimeWeekOver(today workweek.Date) func(workweek.Week) bool {
	return func(w workweek.Week) bool { return w.Sunday().Before(today) } // Bekleyen: T5 — provisional, replace with the USER's answer.
}
