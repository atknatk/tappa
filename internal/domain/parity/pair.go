package parity

import "time"

// End is one end of a pair: the punch's id, instant and area.
type End struct {
	ID   [16]byte
	At   time.Time
	Area [16]byte
}

// endOf is p's end.
func endOf(p Punch) End { return End{ID: p.ID, At: p.At, Area: p.Area} }

// Pair is one pair of a business day.
type Pair struct {
	// In is the pair's first punch.
	In End
	// Out is the pair's second punch; the zero End when Open.
	Out End
	// Open is the odd last punch of a day: a pair with no second punch, 0 minutes (HR-REF §4.3.3). It stays
	// visible (CLAUDE.md §4.6); the system writes no check-out.
	Open bool
	// Expansion marks the 0-minute in→in pair put IN FRONT OF a pair whose two ends are at two different areas
	// (ADR 0052 K1; HR-REF §4.3.3). Its In and Out are the same punch -- the next pair's In. A screen may draw
	// it apart or not at all; it never changes a total (it is 0 minutes and takes no punch from the parity).
	Expansion bool
	// Minutes is the pair's whole minutes: (Out − In + 30 s) / 1 min, half rounding up. 0 for an open pair
	// and for an expansion.
	Minutes int64
}

// pairUp pairs one business day's kept punches (in the engine's order) by index parity and returns the pairs
// and the day's total.
//
// PARITY FIRST, THEN THE EXPANSION (WH-16; HR-REF §4.7/8): the pairs are (0,1), (2,3), ... of the kept punches,
// and a pair whose two areas are both set and different gets the 0-minute pair in FRONT of it. The expansion
// takes no punch, so the later pairs keep their roles and the total is the plain parity total. Putting the
// extra pair after the parity pair, or into the punch sequence before pairing, shifts the parity and gives
// another total (the source's 1141 for WH-16's 330).
//
// No minimum or maximum duration, no break deduction, no per-pair cap (ADR 0052 K1). The punches are sorted,
// so Out is never before In and no pair is negative (WH-17).
func pairUp(kept []Punch) ([]Pair, int64) {
	var pairs []Pair
	var total int64
	for i := 0; i < len(kept); i += 2 {
		in := kept[i]
		if i+1 == len(kept) {
			pairs = append(pairs, Pair{In: endOf(in), Open: true})
			break
		}
		out := kept[i+1]
		if in.Area != noArea && out.Area != noArea && in.Area != out.Area {
			pairs = append(pairs, Pair{In: endOf(in), Out: endOf(in), Expansion: true})
		}
		m := minutes(in.At, out.At)
		pairs = append(pairs, Pair{In: endOf(in), Out: endOf(out), Minutes: m})
		total += m
	}
	return pairs, total
}

// minutes is the whole minutes from a to b, half a minute rounding up (HR-REF §4.3.3's round((out − in) /
// 60 s) for a non-negative span). Integer arithmetic on the nanosecond Duration; no float (CLAUDE.md §6).
func minutes(a, b time.Time) int64 {
	return int64((b.Sub(a) + 30*time.Second) / time.Minute)
}
