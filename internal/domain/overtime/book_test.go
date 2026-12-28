package overtime

import (
	"slices"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestBook_For hands each person their own leave and everyone the business's holidays and setting.
func TestBook_For(t *testing.T) {
	ann, ben := [16]byte{15: 1}, [16]byte{15: 2}
	mon, tue := day("2026-11-02"), day("2026-11-03")
	b := Book{
		Divisor: 6, HolidayCredit: true, Holidays: []workweek.Date{tue},
		Leave: map[[16]byte][]LeaveDay{ann: {{Day: mon}}},
	}

	got := b.For(ann, []workweek.Date{mon})
	if len(got.Leave) != 1 || got.Leave[0].Day != mon || !slices.Equal(got.Punched, []workweek.Date{mon}) ||
		!got.HolidayCredit || !slices.Equal(got.Holidays, []workweek.Date{tue}) {
		t.Fatalf("ann's credits %+v", got)
	}
	if n := CreditDays(nov2, wholeWeeks, got); n != 1 {
		t.Fatalf("ann's punched leave day and the holiday credit %d days; want 1 (the holiday)", n)
	}

	other := b.For(ben, nil)
	if other.Leave != nil || !other.HolidayCredit || len(other.Holidays) != 1 {
		t.Fatalf("ben's credits %+v; want no leave and the business's holiday", other)
	}
	if n := CreditDays(nov2, wholeWeeks, other); n != 1 {
		t.Fatalf("ben credits %d days; want 1", n)
	}
}
