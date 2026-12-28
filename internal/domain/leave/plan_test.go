package leave

// plan_test.go -- the label arm's pure halves (M17-23 round 2, R1): the annual counter's year split and the Planning
// gate over a week that crosses 31 December. No database.

import (
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// yearEnd is a Tuesday-to-Saturday run across 31 December: three days of 2026, two of 2027.
func yearEnd(t *testing.T) []workweek.Date {
	t.Helper()
	var out []workweek.Date
	for _, s := range []string{"2026-12-29", "2026-12-30", "2026-12-31", "2027-01-01", "2027-01-02"} {
		d, err := workweek.ParseDate(s)
		if err != nil {
			t.Fatalf("PREMISE: %s is not a date: %v", s, err)
		}
		out = append(out, d)
	}
	return out
}

// TestAnnualYears_ThePlanningSideSplitsByYear: a roster label is one day, so the Planning side asks each calendar
// year's counter about its own days, in order; the Actual side asks the start year about all (AnnualFor's rule: a
// record belongs to its start year). MUTATION: give Planning the Actual side's single group and the first row fails.
func TestAnnualYears_ThePlanningSideSplitsByYear(t *testing.T) {
	week := yearEnd(t)
	for _, c := range []struct {
		name string
		side leaverules.Context
		days []workweek.Date
		want []yearDays
	}{
		{"Planning across 31 December: a counter per year", leaverules.Planning, week,
			[]yearDays{{year: 2026, days: week[:3]}, {year: 2027, days: week[3:]}}},
		{"Actual across 31 December: the start year's counter", leaverules.Actual, week,
			[]yearDays{{year: 2026, days: week}}},
		{"Planning within one year: one counter", leaverules.Planning, week[:3],
			[]yearDays{{year: 2026, days: week[:3]}}},
		{"Planning, one day of the new year", leaverules.Planning, week[4:],
			[]yearDays{{year: 2027, days: week[4:]}}},
	} {
		if got := annualYears(c.side, c.days); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestGate_ThePlanningAnnualCounterIsPerYear: annual on 29 December - 2 January for a full-time person with 3 days in
// 2026 and 2 in 2027. Each year's counter is asked about its own days only and the refusal names that year and its
// counter. CONTROL: the Actual side asks 2026 about all five and refuses with an empty 2026 counter.
func TestGate_ThePlanningAnnualCounterIsPerYear(t *testing.T) {
	week := yearEnd(t)
	day := func(s string) workweek.Date {
		d, err := workweek.ParseDate(s)
		if err != nil {
			t.Fatalf("PREMISE: %s is not a date: %v", s, err)
		}
		return d
	}
	planned := func(s string) liveRecord {
		d := day(s)
		return liveRecord{id: uuid.New(), rule: leaverules.Record{Code: leaverules.Annual, From: d, Through: d, Status: leaverules.Planned}}
	}
	rows := []leaverules.Entitlement{{Days: 3, From: day("2026-01-01")}, {Days: 2, From: day("2027-01-01")}}
	cfg := Config{Types: leaverules.PresetTypes(), Settings: leaverules.PresetSettings()}
	for _, c := range []struct {
		name            string
		side            leaverules.Context
		records         []liveRecord
		want            leaverules.Reason
		year            int
		allowance, used int
	}{
		{"each year has room for its own days", leaverules.Planning, nil, leaverules.NoReason, 0, 0, 0},
		{"2026's counter is one day short", leaverules.Planning, []liveRecord{planned("2026-12-01")},
			leaverules.ReasonAnnualUsedUp, 2026, 3, 1},
		{"2027's counter is one day short", leaverules.Planning, []liveRecord{planned("2027-01-11")},
			leaverules.ReasonAnnualUsedUp, 2027, 2, 1},
		{"a 2027 day used is not 2026's", leaverules.Planning, []liveRecord{planned("2027-02-01")},
			leaverules.ReasonAnnualUsedUp, 2027, 2, 1},
		{"CONTROL: the Actual side asks the start year about all five", leaverules.Actual, nil,
			leaverules.ReasonAnnualUsedUp, 2026, 3, 0},
	} {
		got := gate(c.side, leaverules.Annual, week, leaverules.FullTime, facts{records: c.records, entitlements: rows}, cfg)
		if got.reason != c.want {
			t.Errorf("%s: %v, want %v", c.name, got.reason, c.want)
			continue
		}
		if c.want == leaverules.NoReason {
			continue
		}
		if got.year != c.year || got.annual.Allowance != c.allowance || got.annual.Used != c.used {
			t.Errorf("%s: year %d, %d of %d used; want year %d, %d of %d", c.name, got.year, got.annual.Used,
				got.annual.Allowance, c.year, c.used, c.allowance)
		}
	}
}
