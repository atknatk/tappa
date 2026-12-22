package parity

import (
	"slices"
	"strings"
	"testing"
)

// showRows writes display rows in the case form: "P1-P2", "P1-missing", "missing-P2", "P3?" (no direction).
func showRows(rows []DisplayRow) []string {
	side := func(p *Punch) string {
		if p == nil {
			return "missing"
		}
		return name(p.ID)
	}
	var out []string
	for _, r := range rows {
		if r.Undirected != nil {
			if r.In != nil || r.Out != nil {
				out = append(out, "BROKEN ROW")
			}
			out = append(out, name(r.Undirected.ID)+"?")
			continue
		}
		out = append(out, side(r.In)+"-"+side(r.Out))
	}
	return out
}

// TestDisplay_PairsByTheRecordedDirection: PAGES §B.8.7's display pairing (ADR 0052 K1's second reader). An
// in opens a row, emitting a row still open; an out closes the open row or stands alone.
func TestDisplay_PairsByTheRecordedDirection(t *testing.T) {
	tests := []struct {
		name    string
		punches []Punch
		want    []string
	}{
		{"empty", nil, nil},
		{"a normal day", []Punch{pn(1, "08:00", in), pn(2, "12:00", out), pn(3, "13:00", in), pn(4, "17:00", out)},
			[]string{"P1-P2", "P3-P4"}},
		{"a day that starts with an out", []Punch{pn(1, "08:00", out), pn(2, "09:00", in), pn(3, "17:00", out)},
			[]string{"missing-P1", "P2-P3"}},
		{"two ins in a row", []Punch{pn(1, "08:00", in), pn(2, "09:00", in), pn(3, "17:00", out)},
			[]string{"P1-missing", "P2-P3"}},
		{"two outs in a row", []Punch{pn(1, "08:00", in), pn(2, "12:00", out), pn(3, "17:00", out)},
			[]string{"P1-P2", "missing-P3"}},
		{"an open last in", []Punch{pn(1, "08:00", in), pn(2, "12:00", out), pn(3, "13:00", in)},
			[]string{"P1-P2", "P3-missing"}},
		{"a punch without a direction closes the open row", []Punch{pn(1, "08:00", in), pn(2, "12:00"), pn(3, "17:00", out)},
			[]string{"P1-missing", "P2?", "missing-P3"}},
		{"unsorted input", []Punch{pn(2, "17:00", out), pn(1, "08:00", in)}, []string{"P1-P2"}},
		{"it shows Pending and Listed punches it is given", []Punch{pn(1, "08:00", in, pending), pn(2, "17:00", out, listed)},
			[]string{"P1-P2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := showRows(Display(tt.punches)); !slices.Equal(got, tt.want) {
				t.Errorf("rows %v, want %v", got, tt.want)
			}
		})
	}
}

// TestDisplay_IsNotTheTotal: a day whose display rows add up to another figure than the parity total (ADR 0052
// K1: the display is a picture, the hours are the parity's). out 08:00, in 09:00, out 17:00 is 60 minutes by
// parity -- (08:00, 09:00) and an open 17:00 -- and an 8-hour row on the display.
func TestDisplay_IsNotTheTotal(t *testing.T) {
	punches := []Punch{pn(1, "08:00", out), pn(2, "09:00", in), pn(3, "17:00", out)}
	d := only(t, compute(t, oneDay(punches...)))
	var shown int64
	for _, r := range Display(punches) {
		if r.In != nil && r.Out != nil {
			shown += minutes(r.In.At, r.Out.At)
		}
	}
	if d.TotalMinutes != 60 || shown != 480 {
		t.Fatalf("parity %d min, display %d min; want 60 and 480", d.TotalMinutes, shown)
	}
	if len(d.Warnings) == 0 {
		t.Error("the day the display and the parity disagree on raised no warning")
	}
}

// TestDisplay_DoesNotTouchItsInput: Display sorts a copy; the caller's slice keeps its order.
func TestDisplay_DoesNotTouchItsInput(t *testing.T) {
	punches := []Punch{pn(2, "17:00", out), pn(1, "08:00", in)}
	Display(punches)
	if got := strings.Join(names(punches), ","); got != "P2,P1" {
		t.Errorf("the input is now %s", got)
	}
}
