package workweek

import (
	"testing"
	"time"
)

// TestWeekAt_PayrollWeekStart is PAGES §D.11 PW-06: an instant's week is its MALTA date's week, and a
// transfer takes effect from the next Monday.
func TestWeekAt_PayrollWeekStart(t *testing.T) {
	malta := zone(t, "Europe/Malta")
	tests := []struct {
		name string
		// at are the instants; wantMonday and wantNext (the transfer week; "" where the document states
		// none) are each instant's.
		at         []string
		wantMonday []string
		wantNext   []string
	}{
		{
			name:       "PW-06 week start uses the Malta date",
			at:         []string{"2026-06-14T22:30:00Z", "2026-01-11T23:30:00Z", "2026-06-17T12:00:00Z"},
			wantMonday: []string{"2026-06-15", "2026-01-12", "2026-06-15"},
			wantNext:   []string{"2026-06-22", "", "2026-06-22"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i, at := range tc.at {
				w := WeekAt(instant(at), malta)
				if got := w.Monday().String(); got != tc.wantMonday[i] {
					t.Errorf("%s: Monday %s, want %s", at, got, tc.wantMonday[i])
				}
				if tc.wantNext[i] != "" {
					if got := TransferWeek(DateIn(instant(at), malta)).Monday().String(); got != tc.wantNext[i] {
						t.Errorf("%s: next Monday %s, want %s", at, got, tc.wantNext[i])
					}
				}
			}
		})
	}
	// The case's reason, measured: the UTC date of the first instant gives the previous week.
	if got := WeekAt(instant("2026-06-14T22:30:00Z"), time.UTC).Monday().String(); got != "2026-06-08" {
		t.Errorf("in UTC 2026-06-14T22:30Z is in the week of %s, want 2026-06-08 (the bug PW-06 names)", got)
	}
}

// TestWeek_PlanLock is PAGES §D.7 SL-01...SL-05: a week locks at 00:00 Malta on its own Monday, inclusive.
func TestWeek_PlanLock(t *testing.T) {
	malta := zone(t, "Europe/Malta")
	tests := []struct {
		name string
		// dates are the shift dates the row asks about; every expectation holds for each of them. An empty
		// expectation is not part of the case.
		dates      []string
		wantMonday string
		wantLock   string
		nows       []string
		wantLocked bool
	}{
		{
			name:       "SL-01 week Monday",
			dates:      []string{"2026-06-15", "2026-06-17", "2026-06-21"},
			wantMonday: "2026-06-15",
		},
		{
			name:     "SL-02 lock instant, summer",
			dates:    []string{"2026-06-15", "2026-06-16", "2026-06-17", "2026-06-18", "2026-06-19", "2026-06-20", "2026-06-21"},
			wantLock: "2026-06-14T22:00:00Z",
		},
		{
			name:     "SL-03 lock instant, winter",
			dates:    []string{"2026-01-12"},
			wantLock: "2026-01-11T23:00:00Z",
		},
		{
			name:       "SL-04 one second before",
			dates:      []string{"2026-06-17"},
			nows:       []string{"2026-06-14T21:59:59Z"},
			wantLocked: false,
		},
		{
			name:       "SL-05 at and after the instant",
			dates:      []string{"2026-06-17", "2026-06-15", "2026-06-21"},
			nows:       []string{"2026-06-14T22:00:00Z", "2026-06-17T12:00:00Z"},
			wantLocked: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, ds := range tc.dates {
				w := WeekOf(day(ds))
				if tc.wantMonday != "" && w.Monday().String() != tc.wantMonday {
					t.Errorf("%s: Monday %s, want %s", ds, w.Monday(), tc.wantMonday)
				}
				if tc.wantLock != "" && !w.LockInstant(malta).Equal(instant(tc.wantLock)) {
					t.Errorf("%s: lock instant %s, want %s", ds, w.LockInstant(malta).UTC().Format(time.RFC3339), tc.wantLock)
				}
				for _, now := range tc.nows {
					if got := w.Locked(instant(now), malta); got != tc.wantLocked {
						t.Errorf("%s at %s: locked %v, want %v", ds, now, got, tc.wantLocked)
					}
				}
			}
		})
	}
}

// TestWeek_DSTWeeks are the lock and the week of an instant across Malta's two DST Sundays (2026-03-29,
// 2026-10-25): the week before the spring change is 167 hours long and the week before the autumn one 169,
// so neither a fixed offset nor a 168-hour step finds the next lock.
func TestWeek_DSTWeeks(t *testing.T) {
	malta := zone(t, "Europe/Malta")
	tests := []struct {
		name     string
		monday   string
		wantLock string
		// wantNextLock is the following week's lock; wantLength the week's length in hours.
		wantNextLock string
		wantLength   time.Duration
		// open and locked are instants just before and at the NEXT week's lock.
		open, locked string
		// inWeek are instants on the DST Sunday that belong to this week.
		inWeek []string
	}{
		{
			name:   "spring forward: the CET Monday locks at 23:00Z, the next (CEST) one at 22:00Z",
			monday: "2026-03-23", wantLock: "2026-03-22T23:00:00Z",
			wantNextLock: "2026-03-29T22:00:00Z", wantLength: 167 * time.Hour,
			open: "2026-03-29T21:59:59Z", locked: "2026-03-29T22:00:00Z",
			// 01:59:59 CET, 03:00 CEST (02:00-02:59 does not exist), 23:59:59 CEST.
			inWeek: []string{"2026-03-29T00:59:59Z", "2026-03-29T01:00:00Z", "2026-03-29T21:59:59Z"},
		},
		{
			name:   "fall back: the CEST Monday locks at 22:00Z, the next (CET) one at 23:00Z",
			monday: "2026-10-19", wantLock: "2026-10-18T22:00:00Z",
			wantNextLock: "2026-10-25T23:00:00Z", wantLength: 169 * time.Hour,
			// 23:59:59 CET on the Sunday is still open; a 'summer is UTC+2' rule would have locked it.
			open: "2026-10-25T22:59:59Z", locked: "2026-10-25T23:00:00Z",
			// 02:30 CEST and 02:30 CET (the repeated hour), 23:59:59 CET.
			inWeek: []string{"2026-10-25T00:30:00Z", "2026-10-25T01:30:00Z", "2026-10-25T22:59:59Z"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := WeekOf(day(tc.monday))
			lock, next := w.LockInstant(malta), w.Next().LockInstant(malta)
			if !lock.Equal(instant(tc.wantLock)) || !next.Equal(instant(tc.wantNextLock)) {
				t.Errorf("locks %s and %s, want %s and %s", lock.UTC().Format(time.RFC3339),
					next.UTC().Format(time.RFC3339), tc.wantLock, tc.wantNextLock)
			}
			if got := next.Sub(lock); got != tc.wantLength {
				t.Errorf("the week is %s long, want %s", got, tc.wantLength)
			}
			if w.Next().Locked(instant(tc.open), malta) || !w.Next().Locked(instant(tc.locked), malta) {
				t.Errorf("the next week is not open at %s and locked at %s", tc.open, tc.locked)
			}
			for _, at := range tc.inWeek {
				if got := WeekAt(instant(at), malta); got != w {
					t.Errorf("%s is in the week of %s, want %s", at, got, w)
				}
			}
			if got := WeekAt(instant(tc.locked), malta); got != w.Next() {
				t.Errorf("%s (the next Monday's first second) is in the week of %s, want %s", tc.locked, got, w.Next())
			}
		})
	}
}

// TestStartOfDay_DSTDays: a day is 24 hours, or 23 / 25 on a DST day -- and in a zone whose clocks change AT
// midnight its first instant is not what time.Date answers for 00:00 (measured: the day before).
// Every midnight-transition case is a PAST date: a future transition is a forecast that tzdata
// releases revise (CI's zoneinfo had no 2026-11-01 change in Havana), so it cannot pin anything.
func TestStartOfDay_DSTDays(t *testing.T) {
	tests := []struct {
		name, zone, day string
		wantStart       string
		wantLength      time.Duration
	}{
		{"Malta, an ordinary day", "Europe/Malta", "2026-06-17", "2026-06-16T22:00:00Z", 24 * time.Hour},
		{"Malta, spring forward (02:00 -> 03:00)", "Europe/Malta", "2026-03-29", "2026-03-28T23:00:00Z", 23 * time.Hour},
		{"Malta, fall back (03:00 -> 02:00)", "Europe/Malta", "2026-10-25", "2026-10-24T22:00:00Z", 25 * time.Hour},
		{"Sao Paulo, midnight skipped: the day begins at 01:00", "America/Sao_Paulo", "2018-11-04", "2018-11-04T03:00:00Z", 23 * time.Hour},
		{"Havana, midnight skipped: the day begins at 01:00", "America/Havana", "2024-03-10", "2024-03-10T05:00:00Z", 23 * time.Hour},
		{"Havana, midnight repeated: the day begins at the first one", "America/Havana", "2024-11-03", "2024-11-03T04:00:00Z", 25 * time.Hour},
		{"Amman, midnight repeated and time.Date answers the second", "Asia/Amman", "2021-10-29", "2021-10-28T21:00:00Z", 25 * time.Hour},
		{"Tehran, a Monday whose midnight was skipped", "Asia/Tehran", "2021-03-22", "2021-03-21T20:30:00Z", 23 * time.Hour},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			loc := zone(t, tc.zone)
			d := day(tc.day)
			start, next := StartOfDay(d, loc), StartOfDay(d.AddDays(1), loc)
			if !start.Equal(instant(tc.wantStart)) {
				t.Errorf("starts at %s, want %s", start.UTC().Format(time.RFC3339), tc.wantStart)
			}
			if got := next.Sub(start); got != tc.wantLength {
				t.Errorf("is %s long, want %s", got, tc.wantLength)
			}
			if DateIn(start, loc) != d || DateIn(start.Add(-time.Second), loc) != d.AddDays(-1) {
				t.Errorf("%s is not the first second of %s in %s", start, d, tc.zone)
			}
		})
	}
	// The Monday case is a lock: the week of 2021-03-22 locked when Tehran's Monday began.
	tehran := zone(t, "Asia/Tehran")
	if lock := WeekOf(day("2021-03-24")).LockInstant(tehran); !lock.Equal(instant("2021-03-21T20:30:00Z")) {
		t.Errorf("Tehran's week of 2021-03-22 locks at %s, want 2021-03-21T20:30:00Z", lock.UTC().Format(time.RFC3339))
	}
}

func TestWeek_AnchorsAndNavigation(t *testing.T) {
	tests := []struct {
		name string
		got  Week
		want string
	}{
		{"first assignment: the hire date's Monday (Thu 2026-11-26)", HireWeek(day("2026-11-26"), day("2026-12-10")), "2026-11-23"},
		{"first assignment: no hire date, today's Monday", HireWeek(Date{}, day("2026-12-10")), "2026-12-07"},
		{"first assignment: a future hire date's Monday", HireWeek(day("2027-01-06"), day("2026-12-10")), "2027-01-04"},
		{"transfer on Wed 2026-12-02 takes effect Mon 2026-12-07", TransferWeek(day("2026-12-02")), "2026-12-07"},
		{"transfer on a Monday takes effect a week later", TransferWeek(day("2026-12-07")), "2026-12-14"},
		{"transfer on a Sunday takes effect the next day", TransferWeek(day("2026-12-06")), "2026-12-07"},
		{"a Sunday is the last day of its week", WeekOf(day("2026-06-21")), "2026-06-15"},
		{"a Monday is the first day of its week", WeekOf(day("2026-06-15")), "2026-06-15"},
		{"across a year end", WeekOf(day("2027-01-03")), "2026-12-28"},
		{"next and previous", WeekOf(day("2026-06-17")).Next().Prev().Prev(), "2026-06-08"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got.String() != tc.want || tc.got.Monday().Weekday() != time.Monday {
				t.Errorf("week of %s, want %s", tc.got, tc.want)
			}
		})
	}

	w := WeekOf(day("2026-06-17"))
	days := w.Days()
	if days[0] != day("2026-06-15") || days[6] != day("2026-06-21") || w.Sunday() != days[6] {
		t.Errorf("the week of 2026-06-15 runs %s to %s", days[0], days[6])
	}
	for i, d := range days {
		if d.Weekday() != time.Weekday((i+1)%7) || !w.Contains(d) || WeekOf(d) != w {
			t.Errorf("day %d of the week is %s, a %s", i, d, d.Weekday())
		}
	}
	if w.Contains(day("2026-06-14")) || w.Contains(day("2026-06-22")) {
		t.Error("the week holds a day of a neighbouring week")
	}
	if r := w.Range(); r.From != days[0] || r.Through != days[6] || r.Days() != 7 {
		t.Errorf("the week's range is %v", r)
	}
}
