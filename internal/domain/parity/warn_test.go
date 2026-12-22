package parity

import (
	"slices"
	"testing"
)

// TestCompute_ReviewWarningCases: PAGES §D.4's RW rows through the engine (ADR 0052 K1; HR-REF §4.3.4). The
// role is the kept punch's index in the day; the output is ordered by the instant, then the kind.
//
// RW-04 and RW-05's NULL and unknown directions do not occur on Tappa's countable rows; the rows are the
// engine's input through ParseDirection (m17-ik's acceptance mapping), RW-05 (b)'s "break" a string given to
// it.
func TestCompute_ReviewWarningCases(t *testing.T) {
	const (
		mismatchInOut = "parity_mismatch role:in dir:out"
		mismatchOutIn = "parity_mismatch role:out dir:in"
	)
	tests := []struct {
		name    string
		punches []Punch
		want    []string
	}{
		{"RW-01 empty", nil, nil},
		{"RW-02 (a) wrong direction at the first position", []Punch{pn(1, "08:00", out, auto), pn(2, "17:00", out, auto)},
			[]string{"P1 " + mismatchInOut + " src:auto"}},
		{"RW-02 (b) wrong direction at the second position", []Punch{pn(1, "08:00", in, auto), pn(2, "17:00", in, auto)},
			[]string{"P2 " + mismatchOutIn + " src:auto"}},
		{"RW-03 everything agrees", []Punch{
			pn(1, "08:00", in, auto), pn(2, "12:00", out, auto), pn(3, "13:00", in, auto), pn(4, "17:00", out, auto),
		}, nil},
		{"RW-04 legacy rows on an odd day", []Punch{pn(1, "08:00", dir("")), pn(2, "12:00", dir("")), pn(3, "13:00", dir(""))}, nil},
		{"RW-05 (a) null direction", []Punch{pn(1, "08:00", dir(""), auto), pn(2, "17:00", out, auto)}, nil},
		{"RW-05 (b) unknown direction", []Punch{pn(1, "08:00", dir("break"), auto), pn(2, "17:00", out, auto)}, nil},
		{"RW-05 (c) direction value outside In and Out", []Punch{pn(1, "08:00", func(p *Punch) { p.Direction = Direction(3) }, auto), pn(2, "17:00", out, auto)}, nil},
		{"RW-06 (a) employee-chosen direction that agrees", []Punch{pn(1, "08:00", in, employee), pn(2, "17:00", out, auto)},
			[]string{"P1 employee_direction role:in dir:in src:employee"}},
		{"RW-06 (b) employee source without a direction", []Punch{pn(1, "08:00", in, auto), pn(2, "17:00", dir(""), employee)},
			[]string{"P2 employee_direction role:out dir: src:employee"}},
		{"RW-07 both warnings on one punch", []Punch{pn(1, "08:00", in, auto), pn(2, "17:00", in, employee)},
			[]string{"P2 " + mismatchOutIn + " src:employee", "P2 employee_direction role:out dir:in src:employee"}},
		{"RW-08 cross-area punch reported once", []Punch{pn(1, "08:00", out, employee, inA), pn(2, "17:00", out, auto, inB)},
			[]string{"P1 " + mismatchInOut + " src:employee", "P1 employee_direction role:in dir:out src:employee"}},
		{"RW-09 (a) roles after area switches", []Punch{
			pn(1, "08:00", out, auto, inA), pn(2, "12:00", in, auto, inB), pn(3, "13:00", in, auto, inB), pn(4, "17:00", out, auto, inC),
		}, []string{"P1 " + mismatchInOut + " src:auto", "P2 " + mismatchOutIn + " src:auto"}},
		{"RW-09 (b) roles after area switches", []Punch{
			pn(1, "08:00", in, auto, inA), pn(2, "12:00", out, auto, inB), pn(3, "13:00", out, auto, inB), pn(4, "17:00", in, auto, inC),
		}, []string{"P3 " + mismatchInOut + " src:auto", "P4 " + mismatchOutIn + " src:auto"}},
		{"RW-10 null areas", []Punch{
			pn(1, "08:00", in, inA), pn(2, "12:00", out), pn(3, "13:00", out), pn(4, "17:00", in, inB),
		}, []string{"P3 " + mismatchInOut + " src:", "P4 " + mismatchOutIn + " src:"}},
		{"RW-11 unsorted input", []Punch{pn(2, "17:00", in, auto), pn(1, "08:00", in, auto)},
			[]string{"P2 " + mismatchOutIn + " src:auto"}},
		{"RW-12 output order", []Punch{
			pn(4, "17:00", in, employee), pn(3, "13:00", in, employee), pn(1, "08:00", out, auto), pn(2, "12:00", out, employee),
		}, []string{
			"P1 " + mismatchInOut + " src:auto",
			"P2 employee_direction role:out dir:out src:employee",
			"P3 employee_direction role:in dir:in src:employee",
			"P4 " + mismatchOutIn + " src:employee",
			"P4 employee_direction role:out dir:in src:employee",
		}},
		// Two kept punches on one instant (an out then an in: the filter's exception). "By the instant, then by
		// the kind" is taken literally: both mismatches, then both employee warnings, each kind in id order.
		{"same instant: the instant, then the kind", []Punch{pn(1, "12:00", out, employee), pn(2, "12:00", in, employee)},
			[]string{
				"P1 " + mismatchInOut + " src:employee",
				"P2 " + mismatchOutIn + " src:employee",
				"P1 employee_direction role:in dir:out src:employee",
				"P2 employee_direction role:out dir:in src:employee",
			}},
		// The warnings read the KEPT punches: P2 is dropped by the filter and its index is P3's.
		{"a filtered punch takes no role", []Punch{pn(1, "08:00", in, auto), pn(2, "08:01", in, employee), pn(3, "17:00", out, auto)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := compute(t, oneDay(tt.punches...))
			var got []string
			for _, d := range res.Days {
				got = append(got, showWarnings(d.Warnings)...)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("warnings\n %v\nwant\n %v", got, tt.want)
			}
		})
	}
}

// TestCompute_WarningsNeverChangeTheHours: the same day with its directions and sources and without them has
// the same pairs and the same total (ADR 0052 K1; choice 8). The day is chosen so that pairing by direction
// would differ (it starts with an out): an engine that let the direction into the pairing fails here.
func TestCompute_WarningsNeverChangeTheHours(t *testing.T) {
	directed := []Punch{
		pn(1, "08:00", out, auto, inA), pn(2, "09:00", in, employee, inA), pn(3, "12:00", out, auto, inB),
		pn(4, "13:00", in, auto, inB), pn(5, "17:00", out, employee, inB),
	}
	bare := make([]Punch, len(directed))
	for i, p := range directed {
		p.Direction, p.Source = NoDirection, NoSource
		bare[i] = p
	}
	a := only(t, compute(t, oneDay(directed...)))
	b := only(t, compute(t, oneDay(bare...)))
	if len(a.Warnings) == 0 {
		t.Fatal("POSITIVE CONTROL FAILED: the directed day raised no warning")
	}
	if len(b.Warnings) != 0 {
		t.Errorf("the bare day raised %v", showWarnings(b.Warnings))
	}
	if a.TotalMinutes != b.TotalMinutes || !slices.Equal(show(a.Pairs), show(b.Pairs)) {
		t.Errorf("directed %v = %d min; bare %v = %d min: a warning changed the hours",
			show(a.Pairs), a.TotalMinutes, show(b.Pairs), b.TotalMinutes)
	}
	if want := []string{"08:00A-09:00A 60", "12:00B-13:00B 60", "17:00B-open 0"}; !slices.Equal(show(a.Pairs), want) {
		t.Errorf("pairs %v, want the parity's %v", show(a.Pairs), want)
	}
}

// TestWarningKind_String: the wire words of PAGES §B.11's PunchReviewWarning.kind.
func TestWarningKind_String(t *testing.T) {
	for k, want := range map[WarningKind]string{ParityMismatch: "parity_mismatch", EmployeeDirection: "employee_direction", 0: ""} {
		if got := k.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", k, got, want)
		}
	}
}
