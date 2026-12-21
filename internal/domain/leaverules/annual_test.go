package leaverules

import (
	"testing"
	"time"
)

func TestStaffingOf(t *testing.T) {
	for in, want := range map[string]Staffing{
		"":          StaffingUnset,
		"full_time": FullTime,
		"part_time": NotFullTime,
		"probation": NotFullTime,
	} {
		if got := StaffingOf(in); got != want {
			t.Errorf("StaffingOf(%q) = %v; want %v", in, got, want)
		}
	}
}

func TestAllowance(t *testing.T) {
	at := time.Date(2026, time.January, 10, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		staffing Staffing
		year     int
		rows     []Entitlement
		want     int
	}{
		{
			name:     "full time with a dated allowance changed mid-year: the 31 December value, for the whole year",
			staffing: FullTime,
			year:     2026,
			rows: []Entitlement{
				{Days: 14, From: day("2025-01-01"), CreatedAt: at},
				{Days: 20, From: day("2026-07-01"), CreatedAt: at},
			},
			want: 20,
		},
		{
			name:     "the year before the change keeps the old value",
			staffing: FullTime,
			year:     2025,
			rows: []Entitlement{
				{Days: 14, From: day("2025-01-01"), CreatedAt: at},
				{Days: 20, From: day("2026-07-01"), CreatedAt: at},
			},
			want: 14,
		},
		{
			name:     "a row that starts next year does not apply",
			staffing: FullTime,
			year:     2026,
			rows:     []Entitlement{{Days: 25, From: day("2027-01-01"), CreatedAt: at}},
			want:     14,
		},
		{
			name:     "on the same start the newer row wins",
			staffing: FullTime,
			year:     2026,
			rows: []Entitlement{
				{Days: 18, From: day("2026-03-01"), CreatedAt: at.Add(time.Hour)},
				{Days: 16, From: day("2026-03-01"), CreatedAt: at},
			},
			want: 18,
		},
		{
			name:     "full time without a row: the business default",
			staffing: FullTime,
			year:     2026,
			want:     14,
		},
		{
			name:     "no proration (Q77 (a)): a July joiner has the whole default",
			staffing: FullTime,
			year:     2026,
			want:     14,
		},
		{
			name:     "part time and probation: 0",
			staffing: NotFullTime,
			year:     2026,
			rows:     []Entitlement{{Days: 20, From: day("2026-01-01"), CreatedAt: at}},
			want:     0,
		},
		{
			name:     "unset employment type: 0",
			staffing: StaffingUnset,
			year:     2026,
			rows:     []Entitlement{{Days: 20, From: day("2026-01-01"), CreatedAt: at}},
			want:     0,
		},
		{
			name:     "an explicit 0 entitlement is 0, not the default",
			staffing: FullTime,
			year:     2026,
			rows:     []Entitlement{{Days: 0, From: day("2026-01-01"), CreatedAt: at}},
			want:     0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Allowance(tt.staffing, tt.year, tt.rows, 14); got != tt.want {
				t.Errorf("Allowance = %d; want %d", got, tt.want)
			}
		})
	}
}

func TestAnnualFor_TheSingleCounter(t *testing.T) {
	t.Run("planned, pending and approved all count, on either side", func(t *testing.T) {
		records := []Record{
			rec(Annual, Planned, "2026-05-04", "2026-05-04"),
			rec(Annual, Pending, "2026-05-05", "2026-05-05"),
			rec(Annual, Approved, "2026-05-06", "2026-05-06"),
			rec(Sick, Approved, "2026-05-07", "2026-05-07"),
			{Code: Annual, From: day("2026-05-08"), Through: day("2026-05-08")}, // not live
		}
		if got := AnnualFor(2026, FullTime, nil, 14, records, nil).Used; got != 3 {
			t.Errorf("used = %d; want 3", got)
		}
	})
	t.Run("the same day twice counts once", func(t *testing.T) {
		records := []Record{
			rec(Annual, Planned, "2026-05-04", "2026-05-04"),
			rec(Annual, Approved, "2026-05-04", "2026-05-05"),
		}
		if got := AnnualFor(2026, FullTime, nil, 14, records, nil).Used; got != 2 {
			t.Errorf("used = %d; want 2", got)
		}
	})
	t.Run("a record crossing the year counts in its start year", func(t *testing.T) {
		records := []Record{rec(Annual, Approved, "2026-12-31", "2027-01-02")}
		if got := AnnualFor(2026, FullTime, nil, 14, records, nil).Used; got != 3 {
			t.Errorf("2026 used = %d; want 3", got)
		}
		if got := AnnualFor(2027, FullTime, nil, 14, records, nil).Used; got != 0 {
			t.Errorf("2027 used = %d; want 0", got)
		}
	})
	t.Run("used + new <= allowance; a day marked again is not added again", func(t *testing.T) {
		records := []Record{rec(Annual, Approved, "2026-05-04", "2026-05-15")} // 12 days
		a := AnnualFor(2026, FullTime, nil, 14, records, nil)
		if a.Used != 12 || a.Remaining() != 2 || a.UsedUp() {
			t.Fatalf("annual = %+v (remaining %d); want 12 used, 2 left", a, a.Remaining())
		}
		if !a.Fits(dates("2026-06-01", "2026-06-02")) {
			t.Error("two new days do not fit 12/14")
		}
		if a.Fits(dates("2026-06-01", "2026-06-02", "2026-06-03")) {
			t.Error("three new days fit 12/14")
		}
		if !a.Fits(dates("2026-05-04", "2026-05-05", "2026-06-01", "2026-06-02")) {
			t.Error("re-marked days are counted again")
		}
		if !a.Fits(dates("2026-06-01", "2026-06-01", "2026-06-02")) {
			t.Error("a repeated new day is counted twice")
		}
	})
	t.Run("remaining never goes below zero", func(t *testing.T) {
		a := AnnualFor(2026, NotFullTime, nil, 14, []Record{rec(Annual, Approved, "2026-05-04", "2026-05-05")}, nil)
		if a.Allowance != 0 || a.Used != 2 || a.Remaining() != 0 || !a.UsedUp() {
			t.Errorf("annual = %+v; want 0 allowance, 2 used, 0 remaining, used up", a)
		}
	})
}
