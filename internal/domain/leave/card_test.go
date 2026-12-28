package leave

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestAllowanceHistory_CurrentIsTheYearsResolution (third eye D2): the history is newest first, and "Current" is the
// row 31 December of the counter's year resolves to (Q77 (a)) -- not the first row. A row that starts next year is
// listed first and is not current; a later-written row on the same day wins the tie.
func TestAllowanceHistory_CurrentIsTheYearsResolution(t *testing.T) {
	at := time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	row := func(days int, from workweek.Date, written time.Time) leaverules.Entitlement {
		return leaverules.Entitlement{Days: days, From: from, CreatedAt: written, ID: uuid.New()}
	}
	thisYear := row(20, workweek.Date{Year: 2027, Month: time.January, Day: 1}, at)
	nextYear := row(25, workweek.Date{Year: 2028, Month: time.January, Day: 1}, at)
	older := row(18, workweek.Date{Year: 2025, Month: time.June, Day: 1}, at.Add(-400*24*time.Hour))
	got := allowanceHistory([]leaverules.Entitlement{older, nextYear, thisYear}, 2027)
	if len(got) != 3 || got[0].ID != uuid.UUID(nextYear.ID) || got[1].ID != uuid.UUID(thisYear.ID) || got[2].ID != uuid.UUID(older.ID) {
		t.Fatalf("the order: %+v, want next year's, this year's, the older", got)
	}
	for i, want := range []bool{false, true, false} {
		if got[i].Current != want {
			t.Errorf("row %d (%d days) Current = %v, want %v", i, got[i].Days, got[i].Current, want)
		}
	}
	// The same day twice: the later-written row is current (the resolution's tie-break).
	later := row(21, thisYear.From, at.Add(time.Hour))
	got = allowanceHistory([]leaverules.Entitlement{thisYear, later}, 2027)
	if !got[0].Current || got[0].ID != uuid.UUID(later.ID) || got[1].Current {
		t.Errorf("the tie: %+v, want the later-written row current", got)
	}
	// No row in force by 31 December: nothing is current (the business's default applies).
	if got := allowanceHistory([]leaverules.Entitlement{nextYear}, 2027); got[0].Current {
		t.Error("a row that starts next year is current this year")
	}
}
