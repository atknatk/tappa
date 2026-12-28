package claim

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// pmon is a Monday; the business is in UTC with a 05:00 cutoff.
var pmon = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

func pat(d, hh, mm int) time.Time {
	return pmon.AddDate(0, 0, d).Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
}

var pcut = tap.DayCutoff{Cutoff: 5 * time.Hour, Timezone: "UTC"}

// pev is a tap of the person's with its frozen business day under the 05:00 cutoff.
func pev(dir tap.Type, at time.Time) Event {
	s, ok := tap.BusinessDayStart(at, pcut)
	if !ok {
		panic("no business day")
	}
	return Event{ID: uuid.New(), Direction: dir, At: at, WrittenAt: at, DayStart: &s, Channel: tap.ChannelNFC}
}

func pdays(evs ...Event) ParityDays {
	return NewParityDays(evs, time.UTC, func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }, pmon.AddDate(0, 0, -7))
}

// TestParityAnchor_Q64aTheThreeArms is choice 2: (i) an odd day whose open punch was recorded `in` asks the
// checkout; (ii) a day of one punch recorded `out` asks the check-in; (iii) an odd day of three or more ending `out`,
// and an even day, ask nothing.
func TestParityAnchor_Q64aTheThreeArms(t *testing.T) {
	in, out := tap.TypeIn, tap.TypeOut
	for _, c := range []struct {
		name string
		evs  []Event
		want []Kind // per event, in order
	}{
		{"(i) one check-in", []Event{pev(in, pat(0, 9, 0))}, []Kind{KindOut}},
		{"(i) three check-ins: the last one is open", []Event{pev(in, pat(0, 9, 0)), pev(in, pat(0, 13, 0)), pev(in, pat(0, 17, 0))}, []Kind{"", "", KindOut}},
		{"(ii) one check-out", []Event{pev(out, pat(0, 17, 0))}, []Kind{KindIn}},
		{"(iii) three punches ending out", []Event{pev(in, pat(0, 9, 0)), pev(out, pat(0, 12, 0)), pev(out, pat(0, 17, 0))}, []Kind{"", "", ""}},
		{"(iii) an even day", []Event{pev(in, pat(0, 9, 0)), pev(out, pat(0, 17, 0))}, []Kind{"", ""}},
		{"(iii) an even day whose directions are reversed", []Event{pev(out, pat(0, 9, 0)), pev(in, pat(0, 17, 0))}, []Kind{"", ""}},
		{"a night shift is one business day", []Event{pev(in, pat(0, 22, 0)), pev(out, pat(1, 3, 0))}, []Kind{"", ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := pdays(c.evs...)
			for i, e := range c.evs {
				got, ok := p.Missing(p.Index(e.ID))
				if !ok || got != c.want[i] {
					t.Errorf("record %d: %q, %v; want %q", i, got, ok, c.want[i])
				}
			}
		})
	}
}

// TestParityAnchor_Q103ARecordWithoutAFrozenDayTakesNoCard: a manual check-in alone on its day is the parity's open
// punch, but Ü-Y2 keeps it off the card (Q103 (a)).
func TestParityAnchor_Q103ARecordWithoutAFrozenDayTakesNoCard(t *testing.T) {
	m := Event{ID: uuid.New(), Direction: tap.TypeIn, At: pat(0, 9, 0), WrittenAt: pat(0, 9, 0), Channel: tap.ChannelManual}
	p := pdays(m)
	if got, ok := p.Missing(0); !ok || got != "" {
		t.Errorf("the manual check-in: %q, %v; want no card", got, ok)
	}
	if got, ok := pdays(pev(tap.TypeIn, pat(0, 9, 0))).Missing(0); !ok || got != KindOut {
		t.Errorf("CONTROL: the tapped check-in: %q, %v", got, ok)
	}
}

// TestParityAnchor_Q107TheClaimsSet: the counted and the pending punches are in the set, a refused one is not --
// ledger.ClaimClass, FD-10's named variant (M17-32 B1: no second copy of the mapping here). The pending flag is the
// one difference from ledger.CountableClass, and the case says so.
func TestParityAnchor_Q107TheClaimsSet(t *testing.T) {
	approved, rejected := "approved", "rejected"
	for _, c := range []struct {
		verdict string
		review  *string
		want    bool
	}{
		{"ok", nil, true}, {"flag", nil, true}, {"flag", &approved, true}, {"flag", &rejected, false},
		{"reject", nil, false}, {"ignored", nil, false},
	} {
		review := ""
		if c.review != nil {
			review = *c.review
		}
		if got := ledger.ClaimClass(c.verdict, review) == parity.Counted; got != c.want {
			t.Errorf("ClaimClass(%s, %v) counted = %v, want %v", c.verdict, c.review, got, c.want)
		}
	}
	if ledger.CountableClass("flag", "") != parity.Pending || ledger.ClaimClass("flag", "") != parity.Counted {
		t.Error("the variant's one difference: a pending flag is Pending for the hours and Counted for the claim")
	}
}

// TestParityAnchor_TheChainAndTheParityDisagreeBothWays is the card's divergence criterion on one set of records:
// two check-ins of one business day are a claim for the chain (the first is left open) and an even day for parity;
// a check-out three minutes after the check-in closes it for the chain, and parity's repeat filter drops it.
func TestParityAnchor_TheChainAndTheParityDisagreeBothWays(t *testing.T) {
	a, b := pev(tap.TypeIn, pat(0, 9, 0)), pev(tap.TypeIn, pat(0, 13, 0))
	chain, days := NewChain([]Event{a, b}, true), pdays(a, b)
	if k, _ := chain.Missing(0); k != KindOut {
		t.Fatalf("PREMISE: the chain's first check-in: %q, want a checkout claim", k)
	}
	if k, ok := days.Missing(0); !ok || k != "" {
		t.Errorf("parity's even day: %q, want no card", k)
	}

	c, d := pev(tap.TypeIn, pat(0, 9, 0)), pev(tap.TypeOut, pat(0, 9, 3))
	chain, days = NewChain([]Event{c, d}, true), pdays(c, d)
	if k, _ := chain.Missing(0); k != "" {
		t.Fatalf("PREMISE: the chain's closed pair: %q, want none", k)
	}
	if k, ok := days.Missing(0); !ok || k != KindOut {
		t.Errorf("parity's odd day (the 3-minute check-out is filtered): %q, want a checkout claim", k)
	}
}

// TestParityAnchor_Q108OnlyTheCheckoutClaimWaitsForTheDayToEnd: a check-in whose business day is still today takes no
// claim; a lone check-out's claim is asked on its own result screen.
func TestParityAnchor_Q108OnlyTheCheckoutClaimWaitsForTheDayToEnd(t *testing.T) {
	a := pev(tap.TypeIn, pat(0, 9, 0))
	p := pdays(a)
	if !p.StillOpenToday(0, pat(0, 15, 0)) || p.StillOpenToday(0, pat(1, 6, 0)) {
		t.Errorf("the check-in's day: still open at Mon 15:00 %v, at Tue 06:00 %v; want true, false",
			p.StillOpenToday(0, pat(0, 15, 0)), p.StillOpenToday(0, pat(1, 6, 0)))
	}
	x := pev(tap.TypeOut, pat(0, 12, 0))
	q := pdays(x)
	if q.StillOpenToday(0, pat(0, 12, 1)) {
		t.Error("a check-out is held as still open")
	}
	cand, ok := q.Offer(0, nil, pat(0, 12, 1))
	if !ok || cand.Kind != KindIn || cand.Anchor.ID != x.ID {
		t.Errorf("the lone check-out's own screen: %+v, %v; want its check-in claim", cand, ok)
	}
	// A check-in two minutes after the first is filtered: its own screen asks nothing about today's open check-in.
	f := pev(tap.TypeIn, pat(0, 9, 2))
	r := pdays(a, f)
	if _, ok := r.Offer(1, nil, pat(0, 9, 3)); ok {
		t.Error("the filtered tap's screen asked about today's still-open check-in")
	}
	// M17-33/4b: at 09:03 the window [09:05, 09:03] is empty, so that screen would ask nothing without the check. Read
	// at Monday 15:00 the window [09:05, 15:00] is open and T1 is K4's showing: only StillOpenToday stops the card.
	// CONTROL: read once Monday's business day has ended (Tuesday 06:00), the same screen asks Monday's checkout.
	if !r.StillOpenToday(0, pat(0, 15, 0)) {
		t.Fatal("PREMISE: Monday's check-in is not still open at Monday 15:00")
	}
	if w, ok := r.WindowOf(0, pat(0, 15, 0)); !ok || w.Empty() {
		t.Fatalf("PREMISE: the window at Monday 15:00 is %+v (%v), want an open one", w, ok)
	}
	if cand, ok := r.Offer(1, nil, pat(0, 15, 0)); ok {
		t.Errorf("at Monday 15:00 the screen asked %+v about the check-in still open today", cand)
	}
	if cand, ok := r.Offer(1, nil, pat(1, 6, 0)); !ok || cand.Anchor.ID != a.ID || cand.Kind != KindOut {
		t.Errorf("CONTROL: at Tuesday 06:00 the screen asks %+v, %v; want Monday's checkout claim", cand, ok)
	}
}

// TestParityAnchor_K4IsTheChainsRuleOnTheReadTimeDay (Q102 (a)): the checkout claim of Monday's open check-in is
// shown on T1 (Tuesday's first tap) and on the first check-out after T1 within T1's business day -- read at read
// time: T2's frozen day is wrong on purpose and does not move it -- and on no later screen.
func TestParityAnchor_K4IsTheChainsRuleOnTheReadTimeDay(t *testing.T) {
	a := pev(tap.TypeIn, pat(0, 9, 0))
	t1 := pev(tap.TypeIn, pat(1, 9, 0))
	t2 := pev(tap.TypeOut, pat(1, 17, 0))
	wrong := pat(2, 5, 0)
	t2.DayStart = &wrong
	t3 := pev(tap.TypeOut, pat(1, 18, 0))
	p := pdays(a, t1, t2, t3)
	for _, c := range []struct {
		tap  int
		now  time.Time
		want bool
	}{{1, pat(1, 9, 1), true}, {2, pat(1, 17, 1), true}, {3, pat(1, 18, 1), false}} {
		cand, ok := p.Offer(c.tap, nil, c.now)
		if ok != c.want || (ok && (cand.Anchor.ID != a.ID || cand.Kind != KindOut)) {
			t.Errorf("screen %d: %+v, %v; want shown=%v (Monday's checkout claim)", c.tap, cand, ok, c.want)
		}
	}
	if !p.Shown(0, 2) {
		t.Error("Shown(A, T2) is false: the frozen day was read")
	}
}

// TestParityAnchor_TheWindowAndClosesAgree (choice 4, Q104 (a)): every minute inside the window is a moment an approval
// closes the day with, and every minute outside it is not -- the business day's two ends and the filter's sliver.
func TestParityAnchor_TheWindowAndClosesAgree(t *testing.T) {
	now := pat(3, 12, 0)
	for _, c := range []struct {
		name   string
		anchor Event
		from   time.Time
		to     time.Time
	}{
		{"checkout claim", pev(tap.TypeIn, pat(0, 9, 0)), pat(0, 9, 5), pat(1, 4, 59)},
		{"check-in claim", pev(tap.TypeOut, pat(0, 17, 0)), pat(0, 5, 0), pat(0, 16, 55)},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := pdays(c.anchor)
			w, ok := p.WindowOf(0, now)
			if !ok {
				t.Fatal("no window")
			}
			if !w.Contains(c.from) || !w.Contains(c.to) || w.Contains(c.from.Add(-time.Minute)) || w.Contains(c.to.Add(time.Minute)) {
				t.Errorf("window %+v; want [%s, %s] at minute resolution", w, c.from, c.to)
			}
			seenIn, seenOut := 0, 0
			for m := pat(-1, 0, 0); m.Before(pat(2, 0, 0)); m = m.Add(time.Minute) {
				if m.Equal(c.anchor.At) {
					continue
				}
				in, closes := w.Contains(m), p.Closes(0, m)
				if in != closes {
					t.Fatalf("%s: inside the window %v, closes %v", m, in, closes)
				}
				if in {
					seenIn++
				} else {
					seenOut++
				}
			}
			if seenIn == 0 || seenOut == 0 {
				t.Errorf("anti-vacuity: %d inside, %d outside", seenIn, seenOut)
			}
			if p.Closes(0, c.anchor.At) {
				t.Error("the anchor's own instant closes it")
			}
		})
	}
	// The window is cut at now while the day runs on.
	p := pdays(pev(tap.TypeIn, pat(0, 9, 0)))
	if w, _ := p.WindowOf(0, pat(0, 20, 0)); !w.To.At.Equal(pat(0, 20, 0)) || !w.To.Inclusive {
		t.Errorf("the window at Mon 20:00 ends %+v, want now, included", w.To)
	}
}

// TestParityAnchor_Q105ACheckInClaimBeatsACheckoutClaim: on Tuesday's lone check-out's screen both Monday's open
// check-in (shown: Tuesday's is its T1) and the check-out itself take a claim; the check-in claim is asked.
func TestParityAnchor_Q105ACheckInClaimBeatsACheckoutClaim(t *testing.T) {
	a, x := pev(tap.TypeIn, pat(0, 9, 0)), pev(tap.TypeOut, pat(1, 12, 0))
	p := pdays(a, x)
	if k, _ := p.Missing(0); k != KindOut {
		t.Fatalf("PREMISE: Monday's check-in: %q", k)
	}
	cand, ok := p.Offer(1, nil, pat(1, 12, 1))
	if !ok || cand.Anchor.ID != x.ID || cand.Kind != KindIn {
		t.Errorf("the screen asks %+v, %v; want the check-in claim of Tuesday's check-out", cand, ok)
	}
	if cand, ok := p.Offer(1, func(id uuid.UUID) bool { return id == x.ID }, pat(1, 12, 1)); !ok || cand.Anchor.ID != a.ID {
		t.Errorf("with the check-in claim sent, the screen asks %+v, %v; want Monday's checkout claim", cand, ok)
	}
}

// TestParityAnchor_AnUncoveredDayIsSaidNotJudged: a record whose business day's 24 hours before lie before the read is
// ok=false; with no cutoff every record misses nothing.
func TestParityAnchor_AnUncoveredDayIsSaidNotJudged(t *testing.T) {
	a := pev(tap.TypeIn, pat(0, 9, 0))
	p := NewParityDays([]Event{a}, time.UTC, func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }, pat(0, 0, 0))
	if _, ok := p.Missing(0); ok {
		t.Error("an uncovered day was judged")
	}
	q := NewParityDays([]Event{a}, nil, nil, pmon.AddDate(0, 0, -7))
	if k, ok := q.Missing(0); !ok || k != "" {
		t.Errorf("no cutoff: %q, %v; want no card", k, ok)
	}
}

// claimFuncCalls is, for each function or method declared in the package's non-test files, the names it calls.
func claimFuncCalls(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch f := call.Fun.(type) {
				case *ast.Ident:
					out[fn.Name.Name] = append(out[fn.Name.Name], f.Name)
				case *ast.SelectorExpr:
					out[fn.Name.Name] = append(out[fn.Name.Name], f.Sel.Name)
				}
				return true
			})
		}
	}
	return out
}

func callersOfName(calls map[string][]string, name string) []string {
	var out []string
	for fn, cs := range calls {
		if slices.Contains(cs, name) {
			out = append(out, fn)
		}
	}
	sort.Strings(out)
	return out
}

// TestParityKey_TheClaimAsksInTheFourEntryPoints is choice 1's scan: the switch field is called only by parityFor;
// parityFor by the four entry points (Offer, Open, Submit, evaluate); the one parity read (readParity) only by their
// four parity halves; and no parity half reads the chain or calls the chain's own rules -- a half that went back to a
// second copy of the chain's judgement is red. POSITIVE CONTROL: the scan finds readChain's callers.
func TestParityKey_TheClaimAsksInTheFourEntryPoints(t *testing.T) {
	calls := claimFuncCalls(t)
	if got := callersOfName(calls, "readChain"); !slices.Contains(got, "chainAround") {
		t.Fatalf("POSITIVE CONTROL FAILED: readChain's callers %v", got)
	}
	if got, want := callersOfName(calls, "parity"), []string{"parityFor"}; !slices.Equal(got, want) {
		t.Errorf("the switch field is called by %v; want %v", got, want)
	}
	if got, want := callersOfName(calls, "parityFor"), []string{"Offer", "Open", "Submit", "evaluate"}; !slices.Equal(got, want) {
		t.Errorf("parityFor is called by %v; want the four entry points %v", got, want)
	}
	halves := []string{"evaluateParity", "offerParity", "openParity", "submitParity"}
	if got := callersOfName(calls, "readParity"); !slices.Equal(got, halves) {
		t.Errorf("readParity is called by %v; want the four parity halves %v", got, halves)
	}
	for _, h := range halves {
		for _, banned := range []string{"readChain", "chainAround", "ClassOf", "DayCutShort", "StillClosable", "NewChain"} {
			if slices.Contains(calls[h], banned) {
				t.Errorf("%s calls %s: the parity half judges on the parity day only", h, banned)
			}
		}
		// Offer asks Missing for each candidate itself.
		if !slices.Contains(calls[h], "Missing") && !slices.Contains(calls[h], "Offer") {
			t.Errorf("%s asks neither ParityDays.Missing nor ParityDays.Offer", h)
		}
	}
	if !slices.Contains(calls["Offer"], "Missing") {
		t.Error("ParityDays.Offer no longer asks Missing")
	}
}

// q104Oracle is Q104 (a)'s rule computed apart from Closes: the engine over the whole week with the line the approval
// would write added; the line closes the claim iff the anchor's business day comes out even and one of its closed
// pairs joins the anchor and the line (the anchor is the pair's end the claim names: In for a checkout claim, Out for
// a check-in claim).
func q104Oracle(t *testing.T, evs []Event, anchor Event, kind Kind, at time.Time) bool {
	t.Helper()
	line := parity.Punch{ID: [16]byte{0x0e}, At: at, Direction: parity.Out, Class: parity.Counted}
	if kind == KindIn {
		line.Direction = parity.In
	}
	punches := []parity.Punch{line}
	// The oracle stays apart from dayOf: its own punches, its own engine run.
	for _, e := range evs {
		d := parity.In
		if e.Direction == tap.TypeOut {
			d = parity.Out
		}
		punches = append(punches, parity.Punch{ID: e.ID, At: e.At, Direction: d, Class: parity.Counted})
	}
	res, err := parity.Compute(parity.Input{Punches: punches,
		Range: workweek.Range{From: workweek.DateIn(pmon.AddDate(0, 0, -1), time.UTC), Through: workweek.DateIn(pmon.AddDate(0, 0, 7), time.UTC)},
		Zone:  time.UTC, Cutoff: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range res.Days {
		var holds, open bool
		for _, pr := range d.Pairs {
			if pr.Expansion {
				continue
			}
			if pr.Open {
				open = true
				continue
			}
			if (kind == KindOut && pr.In.ID == anchor.ID && pr.Out.ID == line.ID) ||
				(kind == KindIn && pr.In.ID == line.ID && pr.Out.ID == anchor.ID) {
				holds = true
			}
		}
		if holds {
			return !open
		}
	}
	return false
}

// TestParityAnchor_Q104TheApprovalsLineMustEvenTheDayWithTheAnchor pins Q104 (a): the approval's second check adds the
// line it would write to the anchor's set and runs the engine again; it closes iff the day comes out even AND the
// anchor and the line are one closed pair. Named cases, then every minute of two days against the oracle.
func TestParityAnchor_Q104TheApprovalsLineMustEvenTheDayWithTheAnchor(t *testing.T) {
	lone := pev(tap.TypeIn, pat(0, 9, 0))
	in9, out12, in13 := pev(tap.TypeIn, pat(0, 9, 0)), pev(tap.TypeOut, pat(0, 12, 0)), pev(tap.TypeIn, pat(0, 13, 0))
	x := pev(tap.TypeOut, pat(0, 17, 0))
	for _, c := range []struct {
		name   string
		evs    []Event
		anchor int
		at     time.Time
		want   bool
	}{
		{"a checkout at 17:00 pairs the lone check-in", []Event{lone}, 0, pat(0, 17, 0), true},
		{"NEGATIVE: 09:03 is inside the repeat filter -- the line is dropped and the day stays odd", []Event{lone}, 0, pat(0, 9, 3), false},
		{"NEGATIVE: Tuesday 06:00 is the next business day -- Monday stays odd", []Event{lone}, 0, pat(1, 6, 0), false},
		{"three punches: a checkout at 17:00 pairs the open 13:00 check-in", []Event{in9, out12, in13}, 2, pat(0, 17, 0), true},
		{"NEGATIVE: a checkout at 10:30 evens the day but re-pairs it -- 13:00 closes with 12:00, not with the line",
			[]Event{in9, out12, in13}, 2, pat(0, 10, 30), false},
		{"a check-in at 09:00 pairs the lone check-out", []Event{x}, 0, pat(0, 9, 0), true},
		{"NEGATIVE: a check-in at 18:00 makes the check-out the pair's start, not its end", []Event{x}, 0, pat(0, 18, 0), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := pdays(c.evs...)
			kind, _ := p.Missing(c.anchor)
			if kind == "" {
				t.Fatal("PREMISE: the anchor takes no claim")
			}
			if got := p.Closes(c.anchor, c.at); got != c.want {
				t.Errorf("Closes = %v, want %v", got, c.want)
			}
			if o := q104Oracle(t, c.evs, c.evs[c.anchor], kind, c.at); o != c.want {
				t.Errorf("PREMISE: the oracle says %v, the case %v", o, c.want)
			}
			if k, _ := p.Missing(c.anchor); k != kind {
				t.Error("Closes changed the set it was asked about")
			}
		})
	}
	for _, f := range []struct {
		evs    []Event
		anchor int
	}{{[]Event{lone}, 0}, {[]Event{in9, out12, in13}, 2}, {[]Event{x}, 0}} {
		p := pdays(f.evs...)
		kind, _ := p.Missing(f.anchor)
		yes, no := 0, 0
		for m := pat(0, 0, 0); m.Before(pat(2, 0, 0)); m = m.Add(time.Minute) {
			taken := false
			for _, e := range f.evs {
				taken = taken || e.At.Equal(m)
			}
			if taken {
				continue
			}
			got, want := p.Closes(f.anchor, m), q104Oracle(t, f.evs, f.evs[f.anchor], kind, m)
			if got != want {
				t.Fatalf("anchor %s, line at %s: Closes %v, oracle %v", f.evs[f.anchor].At.Format("15:04"), m, got, want)
			}
			if got {
				yes++
			} else {
				no++
			}
		}
		if yes == 0 || no == 0 {
			t.Errorf("anti-vacuity: %d closing and %d not", yes, no)
		}
	}
}

// TestParityAnchor_TheClaimCallsTheSinglePath: claim's product files call ledger.ParityDays and never the engine
// itself (M17-32 B1: one computation for every reader). The test file's q104Oracle is the one engine call, on
// purpose apart from dayOf.
func TestParityAnchor_TheClaimCallsTheSinglePath(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	single := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok {
				switch {
				case x.Name == "parity" && sel.Sel.Name == "Compute":
					t.Errorf("%s calls parity.Compute; the claim reads the day through ledger.ParityDays", name)
				case x.Name == "ledger" && sel.Sel.Name == "ParityDays":
					single++
				}
			}
			return true
		})
	}
	if single == 0 {
		t.Error("no product file calls ledger.ParityDays: the scan is blind or the anchor moved")
	}
}
