package leaverules

import (
	"errors"
	"testing"
)

// TestHoldsTheDay_EveryCodeHasItsAnswerAndAnOutOfSetCodeIsAnError (M17-44b choice 7, LOW 1): the four leave codes hold
// the day and the two rest codes do not; a code outside the closed set -- a word of the product and the empty code --
// is ErrUnknownCode, never "no leave". CONTROL: the codes are read from Codes(), so a seventh code with no answer
// here fails by name.
func TestHoldsTheDay_EveryCodeHasItsAnswerAndAnOutOfSetCodeIsAnError(t *testing.T) {
	want := map[Code]bool{
		WeeklyOff: false, DayOff: false,
		Annual: true, Unpaid: true, Sick: true, Maternity: true,
	}
	for _, c := range Codes() {
		w, ok := want[c]
		if !ok {
			t.Errorf("code %q has no answer in this test: say whether it holds the day", c)
			continue
		}
		got, err := HoldsTheDay(c)
		if err != nil || got != w {
			t.Errorf("HoldsTheDay(%q) = %v, %v; want %v, nil", c, got, err, w)
		}
	}
	if len(want) != len(Codes()) {
		t.Errorf("the test answers %d codes, the closed set holds %d", len(want), len(Codes()))
	}
	for _, c := range []Code{"work_hours", ""} {
		if got, err := HoldsTheDay(c); !errors.Is(err, ErrUnknownCode) || got {
			t.Errorf("HoldsTheDay(%q) = %v, %v; want false, ErrUnknownCode", c, got, err)
		}
	}
}
