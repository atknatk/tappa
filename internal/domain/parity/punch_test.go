package parity

import (
	"errors"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestParseDirection_IsClosed: only "in" and "out" are directions (HR-REF §4.3.4); a NULL read as "", a case
// variant and RW-05 (b)'s "break" are no direction.
func TestParseDirection_IsClosed(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Direction
	}{
		{"in", "in", In},
		{"out", "out", Out},
		{"NULL", "", NoDirection},
		{"RW-05 (b) break", "break", NoDirection},
		{"upper case", "IN", NoDirection},
		{"padded", " out", NoDirection},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseDirection(tt.in); got != tt.want {
				t.Errorf("ParseDirection(%q) = %v, want %v", tt.in, got, tt.want)
			}
			if got := ParseDirection(tt.in).String(); got != tt.want.String() {
				t.Errorf("String() = %q", got)
			}
		})
	}
}

// TestParseSource_IsClosed: direction_source's two words; NULL (manual and pre-M15 rows) is NoSource.
func TestParseSource_IsClosed(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Source
		word string
	}{
		{"auto", "auto", Auto, "auto"},
		{"employee", "employee", Employee, "employee"},
		{"NULL", "", NoSource, ""},
		{"unknown", "device", NoSource, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseSource(tt.in)
			if got != tt.want || got.String() != tt.word {
				t.Errorf("ParseSource(%q) = %v (%q), want %v (%q)", tt.in, got, got.String(), tt.want, tt.word)
			}
		})
	}
}

// TestCompute_RefusesBadInput: no zone, no cutoff and a punch without a class are misuses, refused rather
// than guessed (a class-less punch could be counted or not).
func TestCompute_RefusesBadInput(t *testing.T) {
	classless := pn(1, "08:00")
	classless.Class = 0
	tests := []struct {
		name string
		in   Input
	}{
		{"no zone", func() Input { input := oneDay(); input.Zone = nil; return input }()},
		{"no cutoff", func() Input { input := oneDay(); input.Cutoff = nil; return input }()},
		{"punch without a class", oneDay(pn(2, "07:00"), classless)},
		{"class out of range", func() Input { p := pn(1, "08:00"); p.Class = Listed + 1; return oneDay(p) }()},
		{"zero range", func() Input { input := oneDay(pn(1, "08:00")); input.Range = workweek.Range{}; return input }()},
		{"inverted range", func() Input {
			input := oneDay(pn(1, "08:00"))
			input.Range = workweek.Range{From: day("2026-06-10"), Through: day("2026-06-09")}
			return input
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Compute(tt.in)
			if !errors.Is(err, ErrBadInput) {
				t.Fatalf("err = %v, want ErrBadInput", err)
			}
			if len(res.Days) != 0 || res.Unbucketed != 0 || res.HasPunchInRange {
				t.Errorf("a refused input answered %+v", res)
			}
		})
	}
}
