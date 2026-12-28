package parity

import "slices"

// DisplayRow is one row of the day modal's punch list (PAGES §B.8.7): a check-in, a check-out, both, or -- for
// a punch without a direction -- neither side.
//
// IT CARRIES NO MINUTES, ON PURPOSE. Display is a picture of the recorded directions; the hours are the
// parity's (ADR 0052 K1; HR-REF §4.3.3). A row that carried minutes would invite a screen to sum them, which is
// direction pairing by another door (HR-REF §4.7/1).
type DisplayRow struct {
	// In is the row's check-in; nil is the light "Missing check in".
	In *Punch
	// Out is the row's check-out; nil is the light "Missing check out".
	Out *Punch
	// Undirected is a punch with no recognised direction, on a row of its own. Tappa's listed rows always
	// carry a direction, so this stays nil in practice; the engine still says where such a punch goes.
	Undirected *Punch
}

// Display pairs one day's listed punches by their RECORDED direction for the day modal (ADR 0052 K1's second
// reader; PAGES §B.8.7; M17-35 calls it and writes no copy). Walking in the engine's order: an In opens a new
// row, emitting a row still open first with its Out empty; an Out closes the open row, or is a row of its own
// with its In empty. A punch without a direction emits the open row and is a row of its own.
//
// IT IS ONLY A PICTURE: the day's total is Compute's, and the two can differ (out 08:00, in 09:00, out 17:00
// is 60 minutes by parity and an 8-hour row here). The review warnings say why.
//
// It does not filter, so it shows the punches it is given -- the reader gives the day's list (Counted,
// Pending and Listed; never a voided punch, ADR 0052 Ç3).
func Display(punches []Punch) []DisplayRow {
	sorted := slices.Clone(punches)
	slices.SortStableFunc(sorted, before)
	var rows []DisplayRow
	var open *Punch
	flush := func() {
		if open != nil {
			rows = append(rows, DisplayRow{In: open})
			open = nil
		}
	}
	for i := range sorted {
		p := &sorted[i]
		switch p.Direction {
		case In:
			flush()
			open = p
		case Out:
			if open != nil {
				rows = append(rows, DisplayRow{In: open, Out: p})
				open = nil
			} else {
				rows = append(rows, DisplayRow{Out: p})
			}
		default:
			flush()
			rows = append(rows, DisplayRow{Undirected: p})
		}
	}
	flush()
	return rows
}
