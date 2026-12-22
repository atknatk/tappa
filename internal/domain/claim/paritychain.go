package claim

// paritychain.go -- M17-33: the claim's anchor on the parity day (ADR 0052 K1; plan m17-ik.md M17-33). The pure half
// of a business on the parity path, beside chain.go's direction chain: one person's records as M17-27's engine buckets
// and pairs them, and the claim's questions asked of that day -- which half the record misses, the window, K4, whether
// an approval truly closes the day. No database and no clock: every instant is a parameter.
//
// THE CARD'S CONDITION IS Q64 (a), IN PARITY TERMS (choice 2). The open punch of an odd business day always has the
// parity role `in` (its index is even), so:
//
//	(i)   the day is odd and its open punch was recorded `in`            -> KindOut ("What time did you leave?")
//	(ii)  the day holds one punch and it was recorded `out`              -> KindIn  ("What time did you come in?")
//	(iii) anything else (an odd day of three or more ending `out`, an even day) -> no card; the day is the
//	      manager's review
//
// Q64 (b), if chosen, changes Missing's condition alone.
//
// THE DEFAULTS OF THE CARD'S OPEN QUESTIONS (open-questions.md Q101-Q108; the card does not merge before they are
// answered):
//
//	Q102 (a)  K4's "same business day" is the read-time business day, the one the anchor is judged in
//	Q103 (a)  a record without a frozen business day (manual, before M15) takes no card -- Ü-Y2 kept
//	Q104 (a)  Closes reruns the engine with the record an approval would write
//	Q105 (a)  a check-in claim beats a checkout claim; among one kind the freshest anchor wins
//	Q107 (b)  the set is the counted and the pending punches: a refused punch is not in it
//	Q108 (b)  "no card while the open day is today's" binds the checkout claim only
//
// THE CHAIN'S OTHER RULES ARE NOT HERE, ON PURPOSE. The 18-hour bound (tap.StaleOpenIn) and DayCutShort are the
// chain's: parity has no longest shift and reads the business day at read time (choice 4), so the window is the
// business day's two ends, and the 5-minute repeat filter's edge (a claimed half closer than parity.RepeatWindow to
// the anchor would not count, so the window leaves that sliver out).

import (
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// ParityDays is one person's records of the claim's set (Q107 (b)) as the parity engine reads them.
//
// COVERAGE IS SAID, NOT GUESSED. The loader reads [from, to); a business day whose ±24 h neighbourhood (the engine's
// widened read, M17-27) reaches before `from` cannot be judged, and every answer about it is ok=false. `to` is read up
// to now and past it, so nothing after it exists.
type ParityDays struct {
	events []Event
	zone   *time.Location
	cutoff workweek.CutoffOf
	from   time.Time
}

// NewParityDays is the set's records (any order -- they are sorted in the chain's order, which is the engine's), read
// from `from` up to now, in zone, each day's cutoff from cutoff. A nil zone or cutoff is a business whose day cannot be
// worked out: every record misses nothing (no card; asking less).
func NewParityDays(events []Event, zone *time.Location, cutoff workweek.CutoffOf, from time.Time) ParityDays {
	p := ParityDays{zone: zone, cutoff: cutoff, from: from}
	for _, e := range events {
		if e.Direction == tap.TypeIn || e.Direction == tap.TypeOut {
			p.events = append(p.events, e)
		}
	}
	slices.SortStableFunc(p.events, func(a, b Event) int {
		switch {
		case before(a, b):
			return -1
		case before(b, a):
			return 1
		}
		return 0
	})
	return p
}

// Index is the position of the record id in the set, or -1 (a refused, voided or practice record is not in it).
func (p ParityDays) Index(id uuid.UUID) int {
	for i, e := range p.events {
		if e.ID == id {
			return i
		}
	}
	return -1
}

// dayAt is the business day of an instant under the person's dated cutoff (ADR 0052 K2; readParity reads it through
// ledger.ParityCutoffs, the report's function, so the claim's day is the report's).
func (p ParityDays) dayAt(at time.Time) (workweek.BusinessDay, bool) {
	if p.zone == nil || p.cutoff == nil {
		return workweek.BusinessDay{}, false
	}
	return workweek.BusinessDayAt(at, p.zone, p.cutoff)
}

// covered reports whether the read holds what the engine needs for business day d: the 24 hours before it.
func (p ParityDays) covered(d workweek.BusinessDay) bool {
	return !d.Start.Add(-24 * time.Hour).Before(p.from)
}

// claimPerson is the one person of a claim's read: ParityDays keys its answer by person, and the set is one person's.
var claimPerson = uuid.Nil

// enginePunch is a record as the single path reads it: the set is already Q107 (b)'s (readParity keeps the records
// ledger.ClaimClass counts), so every punch is Counted; no area (the cross-area expansion takes no punch and changes
// no parity).
func enginePunch(e Event) ledger.ParityPunch {
	return ledger.ParityPunch{ID: e.ID, EmployeeID: claimPerson, At: e.At, Direction: string(e.Direction), Class: parity.Counted}
}

// dayOf is the single path's cell for business day d over the set plus extra (M17-32's ledger.ParityDays, the
// computation every reader of hours calls), or ok=false when the engine refuses.
func (p ParityDays) dayOf(d workweek.BusinessDay, extra ...ledger.ParityPunch) (parity.Day, bool) {
	if p.zone == nil || p.cutoff == nil {
		return parity.Day{}, false
	}
	punches := make([]ledger.ParityPunch, 0, len(p.events)+len(extra))
	for _, e := range p.events {
		punches = append(punches, enginePunch(e))
	}
	punches = append(punches, extra...)
	res, err := ledger.ParityDays(punches, map[uuid.UUID]workweek.CutoffOf{claimPerson: p.cutoff},
		workweek.Range{From: d.Day, Through: d.Day}, p.zone, nil)
	if err != nil {
		return parity.Day{}, false
	}
	for _, day := range res[claimPerson].Days {
		if day.Date == d.Day {
			return day, true
		}
	}
	return parity.Day{}, false
}

// kept is the number of the day's punches the engine paired: two per closed pair, one for the open one; an expansion
// takes no punch.
func kept(day parity.Day) int {
	n := 0
	for _, pr := range day.Pairs {
		switch {
		case pr.Expansion:
		case pr.Open:
			n++
		default:
			n += 2
		}
	}
	return n
}

// openOf is the day's open pair's punch, or false for an even day.
func openOf(day parity.Day) ([16]byte, bool) {
	if n := len(day.Pairs); n > 0 && day.Pairs[n-1].Open {
		return day.Pairs[n-1].In.ID, true
	}
	return [16]byte{}, false
}

// Missing is the claim the record at i admits on the parity day (choice 2's three arms), or "" for none. ok is false
// when the read does not cover the record's business day.
func (p ParityDays) Missing(i int) (Kind, bool) {
	if i < 0 || i >= len(p.events) {
		return "", true
	}
	e := p.events[i]
	if e.DayStart == nil {
		return "", true // Q103 (a): Ü-Y2 -- a manual record or one before M15 takes no card
	}
	bd, ok := p.dayAt(e.At)
	if !ok {
		return "", true // no business day can be worked out: no card, the day stays on the manager's lists
	}
	if !p.covered(bd) {
		return "", false
	}
	day, ok := p.dayOf(bd)
	if !ok {
		return "", true
	}
	open, ok := openOf(day)
	if !ok || open != e.ID {
		return "", true
	}
	switch {
	case e.Direction == tap.TypeIn:
		return KindOut, true // (i)
	case e.Direction == tap.TypeOut && kept(day) == 1:
		return KindIn, true // (ii)
	}
	return "", true // (iii)
}

// StillOpenToday reports whether the record at i is a check-in whose business day is still today's (choice 4, Q108
// (b)): the next tap would close it, so it takes no claim yet -- ErrStillOpen at Submit, no card, not on the app's
// list. A check-out's claim is not bound by it: no later tap supplies a missing check-in. A "now" whose business day
// cannot be worked out leans to asking less.
func (p ParityDays) StillOpenToday(i int, now time.Time) bool {
	if i < 0 || i >= len(p.events) || p.events[i].Direction != tap.TypeIn {
		return false
	}
	a, ok1 := p.dayAt(p.events[i].At)
	n, ok2 := p.dayAt(now)
	return !ok1 || !ok2 || a.Day == n.Day
}

// WindowOf is the window of the claim anchored at i (choice 4): the anchor's business day, cut at now, less the
// repeat filter's sliver at the anchor.
//
//	out claim (anchor the open `in` A):      [A.At + RepeatWindow, min(day end excluded, now included)]
//	in claim  (anchor the lone `out` X):     [day start, X.At − RepeatWindow]
//
// A claimed half closer than parity.RepeatWindow to the anchor would be dropped by the filter (an in→out or an
// out→out is no shift boundary) and leave the day odd; exactly RepeatWindow is kept (the filter compares with `<`).
func (p ParityDays) WindowOf(i int, now time.Time) (Window, bool) {
	kind, ok := p.Missing(i)
	if !ok || kind == "" {
		return Window{}, false
	}
	a := p.events[i]
	bd, ok := p.dayAt(a.At)
	if !ok {
		return Window{}, false
	}
	if kind == KindOut {
		return Window{From: Bound{At: a.At.Add(parity.RepeatWindow), Inclusive: true},
			To: upper(Bound{At: bd.End, Inclusive: false}, Bound{At: now, Inclusive: true})}, true
	}
	return Window{From: Bound{At: bd.Start, Inclusive: true}, To: Bound{At: a.At.Add(-parity.RepeatWindow), Inclusive: true}}, true
}

// approvalID is the id the engine gives the record an approval would write: it is never a stored id (its version
// nibble is 0, uuid.New's is 4), and no stored record shares its instant (Closes refuses one).
var approvalID = [16]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x0f, 0xff, 0xbf, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

// Closes is the decision's second check on the parity path (Q104 (a)): the record an approval would write -- the
// claimed half at `at`, its direction the claim's kind -- is added to the set and the engine runs again. It truly
// closes when the anchor's business day becomes even and the anchor and the new record are the two ends of one of its
// pairs: the new record falls in the anchor's day, the filter keeps it, and nothing else moved. An instant shared with
// a record already in the set is refused -- the pair's order would then be an id's.
//
// It does not trust WindowOf: a window arithmetic that let `at` past the day, or inside the filter's sliver, gives a
// pair this calls not closing.
func (p ParityDays) Closes(i int, at time.Time) bool {
	kind, ok := p.Missing(i)
	if !ok || kind == "" {
		return false
	}
	for _, e := range p.events {
		if e.At.Equal(at) {
			return false
		}
	}
	a := p.events[i]
	bd, ok1 := p.dayAt(a.At)
	nd, ok2 := p.dayAt(at)
	if !ok1 || !ok2 || nd.Day != bd.Day {
		return false
	}
	half := ledger.ParityPunch{ID: uuid.UUID(approvalID), EmployeeID: claimPerson, At: at, Direction: string(tap.TypeOut), Class: parity.Counted}
	if kind == KindIn {
		half.Direction = string(tap.TypeIn)
	}
	day, ok := p.dayOf(bd, half)
	if !ok {
		return false
	}
	if _, odd := openOf(day); odd {
		return false
	}
	for _, pr := range day.Pairs {
		if pr.Expansion || pr.Open {
			continue
		}
		in, out := pr.In.ID, pr.Out.ID
		if (kind == KindOut && in == a.ID && out == approvalID) || (kind == KindIn && in == approvalID && out == a.ID) {
			return true
		}
	}
	return false
}

// Shown is K4 on the parity day (ADR 0032 §C.1; choice 3 -- the rule is the chain's, Q102 (a) its day the read-time
// one): whether the claim card for the record at anchor is offered on the result screen of the record at tapAt.
//
//	out claim (anchor an in A):  (1) T1, the first record after A; (2) the first `out` after T1 within T1's
//	                             business day.
//	in claim (anchor an out X):  (1) X's own result screen; (2) the first `out` after X within X's business day --
//	                             which on the parity path never asks: any later record of X's day leaves it two
//	                             punches, no longer (ii).
func (p ParityDays) Shown(anchor, tapAt int) bool {
	if tapAt < anchor || anchor < 0 || tapAt >= len(p.events) {
		return false
	}
	a, t := p.events[anchor], p.events[tapAt]
	var first int
	switch a.Direction {
	case tap.TypeIn:
		if tapAt == anchor {
			return false
		}
		if tapAt == anchor+1 {
			return true
		}
		first = anchor + 1
	case tap.TypeOut:
		if tapAt == anchor {
			return true
		}
		first = anchor
	default:
		return false
	}
	fd, ok1 := p.dayAt(p.events[first].At)
	td, ok2 := p.dayAt(t.At)
	if t.Direction != tap.TypeOut || !ok1 || !ok2 || fd.Day != td.Day {
		return false
	}
	for j := first + 1; j < tapAt; j++ {
		if p.events[j].Direction == tap.TypeOut {
			return false
		}
	}
	return true
}

// Offer is the claim the result screen of the record at tapAt asks for on the parity day, if any: Chain.Offer's rule
// (Q105 (a)) over the parity answers -- among the records up to and including the tap, each that misses its half,
// has no claim yet, is shown here by K4, is not a check-in still open today (Q108 (b)) and leaves a window with an
// instant no older than manual.MaxBackdate.
func (p ParityDays) Offer(tapAt int, claimed func(uuid.UUID) bool, now time.Time) (Candidate, bool) {
	var best Candidate
	found := false
	for i := 0; i <= tapAt && i < len(p.events); i++ {
		kind, ok := p.Missing(i)
		if !ok || kind == "" || !p.Shown(i, tapAt) || (claimed != nil && claimed(p.events[i].ID)) {
			continue
		}
		if kind == KindOut && p.StillOpenToday(i, now) {
			continue
		}
		w, ok := p.WindowOf(i, now)
		if !ok || w.Empty() || now.Sub(w.To.At) > manual.MaxBackdate {
			continue
		}
		cand := Candidate{Anchor: p.events[i], Kind: kind, Window: w}
		switch {
		case !found:
			best, found = cand, true
		case cand.Kind == KindIn && best.Kind == KindOut:
			best = cand
		case cand.Kind == best.Kind:
			best = cand // later in the set: fresher
		}
	}
	return best, found
}
