package workweek

import (
	"testing"
	"time"
)

// dated is a test's effective-dated record: a name, its range and its two tie-breaks.
type dated struct {
	name          string
	from, through string
	created       string
	id            byte
}

func (r dated) effective() Effective {
	e := Effective{From: day(r.from), ID: [16]byte{15: r.id}}
	if r.through != "" {
		e.Through = day(r.through)
	}
	if r.created != "" {
		e.CreatedAt = instant(r.created)
	}
	return e
}

// TestResolve is the general effective-dated resolver: latest start wins, reversed ranges are ignored, a tie
// goes to the newest created_at and then the largest id -- and the answer is the same in every input order
// (each row is resolved over every permutation of its records).
func TestResolve(t *testing.T) {
	const t0, t1 = "2026-11-01T10:00:00Z", "2026-11-01T10:00:01Z"
	tests := []struct {
		name    string
		records []dated
		// reads maps a day to the record in force on it ("" for none).
		reads map[string]string
	}{
		{
			name: "pay periods after a backdated write (HR-REF §1.2.4's example)",
			records: []dated{
				{name: "A", from: "2026-01-01", through: "2026-02-28", created: t0, id: 1},
				{name: "B", from: "2026-06-01", created: t0, id: 2},
				{name: "C", from: "2026-03-01", through: "2026-05-31", created: t1, id: 3},
			},
			reads: map[string]string{
				"2025-12-31": "", "2026-01-01": "A", "2026-02-28": "A", "2026-03-01": "C", "2026-05-31": "C",
				"2026-06-01": "B", "2030-01-01": "B",
			},
		},
		{
			name: "overlapping ranges: the latest start wins, whatever was written first",
			records: []dated{
				{name: "early-open", from: "2026-01-01", created: t1, id: 9},
				{name: "late-closed", from: "2026-03-01", through: "2026-03-31", created: t0, id: 1},
			},
			reads: map[string]string{"2026-02-15": "early-open", "2026-03-15": "late-closed", "2026-04-01": "early-open"},
		},
		{
			name: "a reversed range is ignored, even when it starts latest",
			records: []dated{
				{name: "good", from: "2026-01-01", created: t0, id: 1},
				{name: "reversed", from: "2026-05-01", through: "2026-04-01", created: t1, id: 2},
			},
			reads: map[string]string{"2026-04-15": "good", "2026-05-01": "good", "2026-06-01": "good"},
		},
		{
			name: "the same start: the newest created_at wins (two edits in a week -- the last saved)",
			records: []dated{
				{name: "older", from: "2026-12-07", created: t0, id: 9},
				{name: "newer", from: "2026-12-07", created: t1, id: 1},
			},
			reads: map[string]string{"2026-12-06": "", "2026-12-07": "newer", "2026-12-31": "newer"},
		},
		{
			name: "the same start and created_at: the largest id wins",
			records: []dated{
				{name: "small", from: "2026-12-07", created: t0, id: 1},
				{name: "large", from: "2026-12-07", created: t0, id: 200},
				{name: "middle", from: "2026-12-07", created: t0, id: 7},
			},
			reads: map[string]string{"2026-12-07": "large"},
		},
		{
			name: "a one-day range",
			records: []dated{
				{name: "base", from: "2026-01-01", created: t0, id: 1},
				{name: "one-day", from: "2026-06-17", through: "2026-06-17", created: t0, id: 2},
			},
			reads: map[string]string{"2026-06-16": "base", "2026-06-17": "one-day", "2026-06-18": "base"},
		},
		{
			// M17-08's two reads come from this one function: a week's Monday for the grids, a month's last
			// day for the monthly attribution -- so a transfer later in the month moves the whole month.
			name: "a unit transfer read on a week's Monday and on a month's last day",
			records: []dated{
				{name: "unit A", from: "2026-11-30", created: t0, id: 1},
				// moved on Wed 2026-12-09: in force from the next Monday, 2026-12-14
				{name: "unit B", from: TransferWeek(day("2026-12-09")).Monday().String(), created: t1, id: 2},
			},
			reads: map[string]string{
				WeekOf(day("2026-12-10")).Monday().String(): "unit A",
				WeekOf(day("2026-12-16")).Monday().String(): "unit B",
				Month{2026, time.November}.Last().String():  "unit A",
				Month{2026, time.December}.Last().String():  "unit B",
			},
		},
		{
			name:    "no records",
			records: nil,
			reads:   map[string]string{"2026-06-17": ""},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, order := range permutations(tc.records) {
				for at, want := range tc.reads {
					got, ok := Resolve(order, day(at), dated.effective)
					if ok != (want != "") || (ok && got.name != want) {
						t.Errorf("on %s over %v: %q (%v), want %q", at, names(order), got.name, ok, want)
					}
				}
			}
		})
	}
}

func TestResolve_InvalidDatesAreNeverInForce(t *testing.T) {
	type rec struct {
		name string
		e    Effective
	}
	records := []rec{
		{"base", Effective{From: day("2026-01-01")}},
		{"zero start", Effective{From: Date{}}},
		{"impossible start", Effective{From: Date{Year: 2026, Month: time.February, Day: 30}}},
		{"impossible end", Effective{From: day("2026-03-01"), Through: Date{Year: 2026, Month: time.April, Day: 31}}},
	}
	for _, at := range []string{"2026-03-02", "2026-03-30", "2027-01-01"} {
		got, ok := Resolve(records, day(at), func(r rec) Effective { return r.e })
		if !ok || got.name != "base" {
			t.Errorf("on %s: %q (%v), want base", at, got.name, ok)
		}
	}
	if _, ok := Resolve(records, day("2025-12-31"), func(r rec) Effective { return r.e }); ok {
		t.Error("a record was in force before every valid start")
	}
}

func permutations(in []dated) [][]dated {
	if len(in) <= 1 {
		return [][]dated{append([]dated(nil), in...)}
	}
	var out [][]dated
	for i := range in {
		rest := append(append([]dated(nil), in[:i]...), in[i+1:]...)
		for _, p := range permutations(rest) {
			out = append(out, append([]dated{in[i]}, p...))
		}
	}
	return out
}

func names(rs []dated) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.name)
	}
	return out
}
