package parity

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestCompute_PairingCases: PAGES §D.3's WH rows through the whole engine, one business day (ADR 0052 K1;
// HR-REF §4.3.3). The punches are an hour or more apart, so the filter keeps them all.
//
// WH-16 IS THE ORDER'S CASE: the expansion goes IN FRONT OF the parity pair, after the parity is built. An
// engine that put the 0-minute pair after the parity pair fails the row's pair order; one that put the extra
// punch into the sequence before pairing fails its 330 (the source's wrong figure is 1141).
func TestCompute_PairingCases(t *testing.T) {
	tests := []struct {
		name    string
		punches []Punch
		want    []string
		total   int64
	}{
		{"WH-01 empty", nil, nil, 0},
		{"WH-02 single punch", []Punch{pn(1, "08:00", inA)}, []string{"08:00A-open 0"}, 0},
		{"WH-03 even, one area", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inA), pn(3, "13:00", inA), pn(4, "17:00", inA)},
			[]string{"08:00A-12:00A 240", "13:00A-17:00A 240"}, 480},
		{"WH-04 odd, one area", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inA), pn(3, "13:00", inA)},
			[]string{"08:00A-12:00A 240", "13:00A-open 0"}, 240},
		{"WH-05 unsorted input", []Punch{pn(4, "17:00", inA), pn(1, "08:00", inA), pn(3, "13:00", inA), pn(2, "12:00", inA)},
			[]string{"08:00A-12:00A 240", "13:00A-17:00A 240"}, 480},
		{"WH-06 single switch", []Punch{pn(1, "08:00", inA), pn(2, "17:00", inB)},
			[]string{"08:00A-08:00A 0 exp", "08:00A-17:00B 540"}, 540},
		{"WH-07 switch in the 2nd pair", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inA), pn(3, "13:00", inA), pn(4, "17:00", inB)},
			[]string{"08:00A-12:00A 240", "13:00A-13:00A 0 exp", "13:00A-17:00B 240"}, 480},
		{"WH-08 area changes between pairs", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inA), pn(3, "13:00", inB), pn(4, "17:00", inB)},
			[]string{"08:00A-12:00A 240", "13:00B-17:00B 240"}, 480},
		{"WH-09 A-B-B-B", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inB), pn(3, "13:00", inB), pn(4, "17:00", inB)},
			[]string{"08:00A-08:00A 0 exp", "08:00A-12:00B 240", "13:00B-17:00B 240"}, 480},
		{"WH-10 A-B-B-C", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inB), pn(3, "13:00", inB), pn(4, "17:00", inC)},
			[]string{"08:00A-08:00A 0 exp", "08:00A-12:00B 240", "13:00B-13:00B 0 exp", "13:00B-17:00C 240"}, 480},
		{"WH-11 split shift back to the first area", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inB), pn(3, "13:00", inB), pn(4, "17:00", inA)},
			[]string{"08:00A-08:00A 0 exp", "08:00A-12:00B 240", "13:00B-13:00B 0 exp", "13:00B-17:00A 240"}, 480},
		{"WH-12 odd cross-area", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inB), pn(3, "13:00", inB)},
			[]string{"08:00A-08:00A 0 exp", "08:00A-12:00B 240", "13:00B-open 0"}, 240},
		{"WH-13 six alternating punches", []Punch{
			pn(1, "08:00", inA), pn(2, "12:00", inB), pn(3, "13:00", inA), pn(4, "17:00", inB), pn(5, "18:00", inA), pn(6, "22:00", inB),
		}, []string{
			"08:00A-08:00A 0 exp", "08:00A-12:00B 240", "13:00A-13:00A 0 exp", "13:00A-17:00B 240", "18:00A-18:00A 0 exp", "18:00A-22:00B 240",
		}, 720},
		{"WH-14 null area never expands", []Punch{pn(1, "08:00", inA), pn(2, "12:00"), pn(3, "13:00"), pn(4, "17:00", inB)},
			[]string{"08:00A-12:00_ 240", "13:00_-17:00B 240"}, 480},
		{"WH-15 null check-in area", []Punch{pn(1, "08:00"), pn(2, "17:00", inB)},
			[]string{"08:00_-17:00B 540"}, 540},
		{"WH-15 null check-out area", []Punch{pn(1, "08:00", inA), pn(2, "17:00")},
			[]string{"08:00A-17:00_ 540"}, 540},
		{"WH-16 example from the reference doc", []Punch{pn(1, "09:33", inA), pn(2, "15:03", inB), pn(3, "23:05", inB)},
			[]string{"09:33A-09:33A 0 exp", "09:33A-15:03B 330", "23:05B-open 0"}, 330},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := compute(t, oneDay(tt.punches...))
			if len(tt.punches) == 0 {
				if len(res.Days) != 0 || res.HasPunchInRange {
					t.Fatalf("an empty read gave days %v", dates(res))
				}
				return
			}
			d := only(t, res)
			if got := show(d.Pairs); !slices.Equal(got, tt.want) {
				t.Errorf("pairs %v\n want %v", got, tt.want)
			}
			if d.TotalMinutes != tt.total {
				t.Errorf("total %d, want %d", d.TotalMinutes, tt.total)
			}
		})
	}
}

// TestCompute_ExpansionRepeatsThePairsIn: the 0-minute pair's two ends are the next pair's In -- the same
// punch, not a copy with another id (M17-34 and M17-35 draw it from that id).
func TestCompute_ExpansionRepeatsThePairsIn(t *testing.T) {
	d := only(t, compute(t, oneDay(pn(1, "08:00", inA), pn(2, "17:00", inB))))
	exp, pair := d.Pairs[0], d.Pairs[1]
	if !exp.Expansion || exp.In != pair.In || exp.Out != pair.In || exp.Minutes != 0 || exp.Open {
		t.Errorf("expansion %+v does not repeat the pair's In %+v", exp, pair.In)
	}
}

// TestCompute_AreasOfTheDay: the day's areas are its pairs' set areas, once each, in byte order (the
// elsewhere box's input, M17-34). The test's byte order is C < A < B.
func TestCompute_AreasOfTheDay(t *testing.T) {
	tests := []struct {
		name    string
		punches []Punch
		want    [][16]byte
	}{
		{"WH-10's three areas", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inB), pn(3, "13:00", inB), pn(4, "17:00", inC)},
			[][16]byte{areaC, areaA, areaB}},
		{"an open pair's area counts", []Punch{pn(1, "08:00", inA), pn(2, "12:00", inA), pn(3, "13:00", inB)},
			[][16]byte{areaA, areaB}},
		{"no area is no area", []Punch{pn(1, "08:00"), pn(2, "17:00")}, nil},
		{"a filtered punch's area is not the day's", []Punch{pn(1, "08:00", in, inA), pn(2, "08:01", in, inB), pn(3, "17:00", out, inA)},
			[][16]byte{areaA}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := only(t, compute(t, oneDay(tt.punches...))).Areas; !slices.Equal(got, tt.want) {
				t.Errorf("areas %v, want %v", got, tt.want)
			}
		})
	}
}

// TestMinutes_RoundsHalfAMinuteUp: (out − in + 30 s) / 1 min on the instants (HR-REF §4.3.3's round).
func TestMinutes_RoundsHalfAMinuteUp(t *testing.T) {
	tests := []struct {
		name string
		from string
		to   string
		want int64
	}{
		{"same instant", "08:00:00", "08:00:00", 0},
		{"29 s", "08:00:00", "08:00:29", 0},
		{"30 s", "08:00:00", "08:00:30", 1},
		{"8h00m29s", "08:00:00", "16:00:29", 480},
		{"8h00m30s", "08:00:00", "16:00:30", 481},
		{"across midnight", "22:00:00", "2026-06-11 06:00:00", 480},
		// Malta springs forward at 02:00 on 2026-03-29: 22:00 CET to 04:30 CEST is 5h30m on the clock of the
		// world, 6h30m on the wall. The pair is the world's.
		{"over the spring DST step", "2026-03-28 22:00:00", "2026-03-29 04:30:00", 330},
		// And falls back at 03:00 on 2026-10-25: 22:00 CEST to 04:00 CET is 7 h.
		{"over the autumn DST step", "2026-10-24 22:00:00", "2026-10-25 04:00:00", 420},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := minutes(at(tt.from), at(tt.to)); got != tt.want {
				t.Errorf("minutes(%s, %s) = %d, want %d", tt.from, tt.to, got, tt.want)
			}
		})
	}
}

// TestCompute_ThePairIsTheWorldsTimeOverDST: through the engine, a night shift over Malta's spring step is in
// one business day and counts the elapsed 330 minutes.
func TestCompute_ThePairIsTheWorldsTimeOverDST(t *testing.T) {
	input := oneDay(pn(1, "2026-03-28 22:00", in), pn(2, "2026-03-29 04:30", out))
	input.Range = workweek.Range{From: day("2026-03-28"), Through: day("2026-03-29")}
	d := only(t, compute(t, input))
	if d.Date != day("2026-03-28") || d.TotalMinutes != 330 {
		t.Errorf("%s: %d min, want 2026-03-28: 330", d.Date, d.TotalMinutes)
	}
}

// plainParity is the reference the WH-17 invariants compare with: (0,1), (2,3), ... and nothing else.
func plainParity(sorted []Punch) ([]Pair, int64) {
	var pairs []Pair
	var total int64
	for i := 0; i < len(sorted); i += 2 {
		if i+1 == len(sorted) {
			pairs = append(pairs, Pair{In: endOf(sorted[i]), Open: true})
			continue
		}
		m := int64((sorted[i+1].At.Sub(sorted[i].At) + 30*time.Second) / time.Minute)
		pairs = append(pairs, Pair{In: endOf(sorted[i]), Out: endOf(sorted[i+1]), Minutes: m})
		total += m
	}
	return pairs, total
}

// TestPairUp_WH17Invariants: PAGES §D.3's four invariants over 2000 generated days of 0-9 punches at areas A,
// B, C or none (a fixed seed; integer minutes and seconds, no float):
//   - WH-17: no pair is negative;
//   - the day total is the plain parity pairs' total;
//   - the output is the plain parity pairs, each cross-area pair preceded by a 0-minute in→in pair;
//   - on a single-area day the output IS the plain parity pairs.
//
// The pairing is read on its own (every punch of the day), and then the engine on the same day: its total is
// the plain parity of the punches its filter keeps, whatever order the day is given in.
//
// POSITIVE CONTROLS: the generator produced both cross-area and single-area days, and days the filter
// thinned, so no invariant passed by never being asked.
func TestPairUp_WH17Invariants(t *testing.T) {
	r := rand.New(rand.NewPCG(27, 2026))
	areas := [][16]byte{noArea, areaA, areaB, areaC}
	base := at("05:00")
	var crossDays, singleDays, thinned int
	for i := range 2000 {
		n := r.IntN(10)
		punches := make([]Punch, n)
		for j := range punches {
			offset := time.Duration(r.IntN(24*60))*time.Minute + time.Duration(r.IntN(60))*time.Second
			punches[j] = Punch{
				ID:    [16]byte{0: byte(r.IntN(256)), 13: byte(i >> 8), 14: byte(i), 15: byte(j)},
				At:    base.Add(offset),
				Area:  areas[r.IntN(len(areas))],
				Class: Counted,
			}
			if r.IntN(2) == 0 {
				punches[j].Direction = Direction(1 + r.IntN(2))
			}
		}
		s := sorted(punches)

		got, total := pairUp(s)
		plain, plainTotal := plainParity(s)
		var want []Pair
		cross := false
		for _, p := range plain {
			if !p.Open && p.In.Area != noArea && p.Out.Area != noArea && p.In.Area != p.Out.Area {
				want = append(want, Pair{In: p.In, Out: p.In, Expansion: true})
				cross = true
			}
			want = append(want, p)
		}
		for _, p := range got {
			if p.Minutes < 0 || (!p.Open && p.Out.At.Before(p.In.At)) {
				t.Fatalf("day %d: WH-17 negative pair %+v", i, p)
			}
		}
		if total != plainTotal {
			t.Fatalf("day %d: total %d, plain parity %d", i, total, plainTotal)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("day %d: pairs\n%v\nwant\n%v", i, show(got), show(want))
		}
		distinct := map[[16]byte]bool{}
		for _, p := range s {
			distinct[p.Area] = true
		}
		if len(distinct) == 1 {
			singleDays++
			if !slices.Equal(got, plain) {
				t.Fatalf("day %d: a single-area day is not plain parity", i)
			}
		}
		if cross {
			crossDays++
		}

		var survivors []Punch
		for j, k := range keeps(s) {
			if k {
				survivors = append(survivors, s[j])
			}
		}
		if len(survivors) < len(s) {
			thinned++
		}
		_, wantTotal := plainParity(survivors)
		r.Shuffle(len(punches), func(a, b int) { punches[a], punches[b] = punches[b], punches[a] })
		res := compute(t, oneDay(punches...))
		var engineTotal int64
		for _, d := range res.Days {
			engineTotal += d.TotalMinutes
		}
		if engineTotal != wantTotal {
			t.Fatalf("day %d: the engine's total %d, the plain parity of the kept punches %d", i, engineTotal, wantTotal)
		}
	}
	if crossDays < 100 || singleDays < 100 || thinned < 50 {
		t.Fatalf("POSITIVE CONTROL FAILED: %d cross-area, %d single-area, %d thinned days; the generator went blind",
			crossDays, singleDays, thinned)
	}
}
