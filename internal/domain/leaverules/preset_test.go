package leaverules

import (
	"errors"
	"slices"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestPreset_EveryValueIsPinned: the Malta preset is the business's numbers until its first leave write.
// Changing a value here is a product decision, not a refactor (M17-20 choice 9).
func TestPreset_EveryValueIsPinned(t *testing.T) {
	want := Types{
		{Code: WeeklyOff, Active: true},
		{Code: DayOff, Active: true},
		{Code: Annual, Active: true},
		{Code: Unpaid, Active: true},
		{Code: Sick, Active: true, FullPayDays: 15, HalfPayDays: 36},
		{Code: Maternity, Active: true, FullPayDays: 98, HalfPayDays: 0},
	}
	if got := PresetTypes(); !slices.Equal(got, want) {
		t.Errorf("PresetTypes() = %+v; want %+v", got, want)
	}
	mine := PresetTypes()
	mine[0].Active = false
	if !PresetTypes()[0].Active {
		t.Error("PresetTypes() hands out the package's own array")
	}
	if got, want := PresetSettings(), (Settings{LeaveDivisor: 6, WeeklyOffCap: 2, AnnualDefaultDays: 14, BadgeAmberDays: 3, HolidayCredit: true}); got != want {
		t.Errorf("PresetSettings() = %+v; want %+v", got, want)
	}
	if workweek.DefaultLeaveDivisor != 6 {
		t.Errorf("the preset's divisor is workweek's default, now %d", workweek.DefaultLeaveDivisor)
	}
}

func TestTypes_Config(t *testing.T) {
	rows := Types{{Code: Sick, Active: false, FullPayDays: 10, HalfPayDays: 20}}
	if got := rows.Config(Sick); got.Active || got.Limit() != (Limit{Full: 10, Half: 20}) {
		t.Errorf("the business's own row = %+v", got)
	}
	if got := rows.Config(Maternity); !got.Active || got.Limit() != (Limit{Full: 98}) {
		t.Errorf("a missing row = %+v; want the preset's", got)
	}
	if got := rows.Config("other"); got.Active {
		t.Errorf("a code outside the set = %+v; want inactive", got)
	}
}

func TestMaltaHolidays(t *testing.T) {
	got, err := MaltaHolidays(2026)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		date string
		kind HolidayKind
	}{
		{"2026-01-01", HolidayPublic},
		{"2026-02-10", HolidayReligious},
		{"2026-03-19", HolidayReligious},
		{"2026-03-31", HolidayNational},
		{"2026-04-03", HolidayReligious}, // Good Friday
		{"2026-05-01", HolidayPublic},
		{"2026-06-07", HolidayNational},
		{"2026-06-29", HolidayReligious},
		{"2026-08-15", HolidayReligious},
		{"2026-09-08", HolidayNational},
		{"2026-09-21", HolidayNational},
		{"2026-12-08", HolidayReligious},
		{"2026-12-13", HolidayNational},
		{"2026-12-25", HolidayReligious},
	}
	if len(got) != len(want) {
		t.Fatalf("MaltaHolidays(2026) has %d dates; want %d", len(got), len(want))
	}
	names := map[string]bool{}
	for i, w := range want {
		h := got[i]
		if h.Date != day(w.date) || h.Kind != w.kind || !h.Paid || h.Name == "" {
			t.Errorf("holiday %d = %+v; want %s, %s, paid, named", i, h, w.date, w.kind)
		}
		if names[h.Name] {
			t.Errorf("name %q is used twice", h.Name)
		}
		names[h.Name] = true
	}
	if got[4].Name != "Good Friday" {
		t.Errorf("2026-04-03 is %q; want Good Friday", got[4].Name)
	}

	h2027, err := MaltaHolidays(2027)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(h2027, func(h Holiday) bool { return h.Name == "Good Friday" && h.Date == day("2027-03-26") }) {
		t.Errorf("2027's Good Friday is not 2027-03-26: %+v", h2027)
	}
	if len(h2027) != 14 {
		t.Errorf("MaltaHolidays(2027) has %d dates; want 14", len(h2027))
	}
}

func TestGoodFriday(t *testing.T) {
	for year, want := range map[int]string{
		2000: "2000-04-21",
		// 2049: h=28, l=6, so the m correction is 1; without it Easter would land on 25 April.
		2049: "2049-04-16",
		2026: "2026-04-03",
		2027: "2027-03-26",
		2100: "2100-03-26",
	} {
		if got := GoodFriday(year); got != day(want) {
			t.Errorf("GoodFriday(%d) = %s; want %s", year, got, want)
		}
	}
}

func TestMaltaHolidays_TheYearBounds(t *testing.T) {
	for _, year := range []int{FirstHolidayYear, LastHolidayYear} {
		if hs, err := MaltaHolidays(year); err != nil || len(hs) != 14 {
			t.Errorf("MaltaHolidays(%d) = %d dates, %v; want 14, nil", year, len(hs), err)
		}
	}
	for _, year := range []int{FirstHolidayYear - 1, LastHolidayYear + 1} {
		if _, err := MaltaHolidays(year); !errors.Is(err, ErrHolidayYear) {
			t.Errorf("MaltaHolidays(%d) err = %v; want ErrHolidayYear", year, err)
		}
	}
}
