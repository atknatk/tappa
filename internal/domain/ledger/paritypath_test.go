package ledger

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// ppWeek is the pure tests' week: Monday 2026-06-08 .. Sunday 2026-06-14, Malta, the 05:00 cutoff.
var ppWeek = workweek.Range{From: workweek.Date{Year: 2026, Month: time.June, Day: 8}, Through: workweek.Date{Year: 2026, Month: time.June, Day: 14}}

// ppAt is a Malta wall clock on the week's day d (0 = Monday).
func ppAt(t *testing.T, d, hh, mm int) time.Time {
	t.Helper()
	return time.Date(2026, time.June, 8+d, hh, mm, 0, 0, malta(t))
}

type ppEvent struct {
	dir     string
	at      time.Time
	verdict string
	review  string
	manual  bool
	area    uuid.UUID
}

// ppEvents is one person's events with fresh, ascending ids (the engine's tie order).
func ppEvents(person uuid.UUID, name string, rows ...ppEvent) []reportEvent {
	out := make([]reportEvent, 0, len(rows))
	for _, r := range rows {
		verdict := r.verdict
		if verdict == "" {
			verdict = "ok"
		}
		out = append(out, reportEvent{ID: uuid.New(), EmployeeID: person, Name: name, At: r.at.UTC(), Direction: r.dir,
			Verdict: verdict, Review: r.review, Manual: r.manual, LocationID: r.area})
	}
	return out
}

// fixedCutoffs is one cutoff on every day per person -- the fixtures' business days do not move; a person missing has
// none (Unbucketed).
func fixedCutoffs(cutoffs map[uuid.UUID]time.Duration) map[uuid.UUID]workweek.CutoffOf {
	out := make(map[uuid.UUID]workweek.CutoffOf, len(cutoffs))
	for id, c := range cutoffs {
		out[id] = func(workweek.Date) (time.Duration, bool) { return c, true }
	}
	return out
}

func ppCompute(t *testing.T, evs []reportEvent, cutoffs map[uuid.UUID]time.Duration) (Report, []parityOpen) {
	t.Helper()
	body, opens, err := computeParity(evs, fixedCutoffs(cutoffs), ppWeek, malta(t), ppAt(t, 9, 12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !body.Parity {
		t.Fatal("a parity report does not say it is one")
	}
	return body, opens
}

// TestComputeParity_TheQ74Mapping is M17-32 choice 7, one business day per meaning:
//
//	Monday     09:00 in alone                     -> openEntries 1 (the open punch recorded `in`)
//	Tuesday    17:00 out alone                    -> checkInMissing 1 (recorded `out`), disjoint from Monday's
//	Wednesday  09:00 in ok, 17:00 out PENDING     -> awaitingMinutes 480: FD-12, a pending manual checkout
//	           (typed)                               closing an open day is that pair's minutes; the counted set
//	                                                 alone leaves the day open
//	Thursday   09:00 in at A, 17:00 out at B      -> 480 minutes and ONE shift: the cross-area expansion's 0-minute
//	                                                 pair is no shift
//	Friday     09:00 in ok, 17:00 out REFUSED     -> refused 480, awaiting 0
//
// and the two open counts together are the days with an open pair.
func TestComputeParity_TheQ74Mapping(t *testing.T) {
	person, a, b := uuid.New(), uuid.New(), uuid.New()
	evs := ppEvents(person, "Mapped",
		ppEvent{dir: "in", at: ppAt(t, 0, 9, 0)},
		ppEvent{dir: "out", at: ppAt(t, 1, 17, 0)},
		ppEvent{dir: "in", at: ppAt(t, 2, 9, 0)},
		ppEvent{dir: "out", at: ppAt(t, 2, 17, 0), verdict: "flag", manual: true},
		ppEvent{dir: "in", at: ppAt(t, 3, 9, 0), area: a},
		ppEvent{dir: "out", at: ppAt(t, 3, 17, 0), area: b},
		ppEvent{dir: "in", at: ppAt(t, 4, 9, 0)},
		ppEvent{dir: "out", at: ppAt(t, 4, 17, 0), verdict: "flag", review: "rejected"},
	)
	body, opens := ppCompute(t, evs, map[uuid.UUID]time.Duration{person: 5 * time.Hour})
	if len(body.People) != 1 {
		t.Fatalf("%d people; want 1", len(body.People))
	}
	ph := body.People[0]
	// Monday open, Wednesday open (the counted set leaves its `in` alone), Friday open likewise: three `in` days;
	// Tuesday's `out`.
	if ph.Open != 3 || ph.OutWithoutIn != 1 {
		t.Errorf("openEntries %d, checkInMissing %d; want 3, 1", ph.Open, ph.OutWithoutIn)
	}
	if got := len(opens); got != ph.Open+ph.OutWithoutIn {
		t.Errorf("%d open days listed; want openEntries + checkInMissing = %d (disjoint)", got, ph.Open+ph.OutWithoutIn)
	}
	if ph.Awaiting != 480*time.Minute {
		t.Errorf("awaiting %v; want 8h (FD-12: the pending checkout's pair)", ph.Awaiting)
	}
	if ph.Refused != 480*time.Minute {
		t.Errorf("refused %v; want 8h", ph.Refused)
	}
	if ph.Worked != 480*time.Minute || ph.Daily[3] != 480*time.Minute {
		t.Errorf("worked %v, Thursday %v; want 8h, 8h (the cross-area pair alone counts)", ph.Worked, ph.Daily[3])
	}
	if ph.Shifts != 1 {
		t.Errorf("shifts %d; want 1 -- the expansion's 0-minute pair is no shift", ph.Shifts)
	}
	marks := []DayMarks{{Open: true}, {InMissing: true}, {Open: true}, {}, {Open: true}, {}, {}}
	if !slices.Equal(ph.Marks, marks) {
		t.Errorf("marks %+v; want %+v", ph.Marks, marks)
	}
	if body.Totals.TooLong != 0 || body.StartedEarlier != 0 {
		t.Errorf("TooLong %d, StartedEarlier %d: the chain's classes have no parity meaning", body.Totals.TooLong, body.StartedEarlier)
	}
}

// TestComputeParity_ManualShiftIsAPairWithATypedEnd: shifts with a manual end are ManualShifts; a typed check-in
// is a manual arrival.
func TestComputeParity_ManualShiftIsAPairWithATypedEnd(t *testing.T) {
	person := uuid.New()
	evs := ppEvents(person, "Typed",
		ppEvent{dir: "in", at: ppAt(t, 0, 9, 0), manual: true},
		ppEvent{dir: "out", at: ppAt(t, 0, 17, 0)},
		ppEvent{dir: "in", at: ppAt(t, 1, 9, 0)},
		ppEvent{dir: "out", at: ppAt(t, 1, 17, 0)},
	)
	body, _ := ppCompute(t, evs, map[uuid.UUID]time.Duration{person: 5 * time.Hour})
	ph := body.People[0]
	if ph.Shifts != 2 || ph.ManualShifts != 1 || ph.ManualArrivals != 1 || !ph.Marks[0].ManualShift || ph.Marks[1].ManualShift {
		t.Errorf("shifts %d, manual shifts %d, manual arrivals %d, marks %+v; want 2, 1, 1, Monday only",
			ph.Shifts, ph.ManualShifts, ph.ManualArrivals, ph.Marks)
	}
}

// TestComputeParity_AnUnbucketedPunchIsSaidNotDropped is M17-32 choice 7 and M17-27 B3: a person whose cutoff did
// not resolve has a row, no day and the count -- the report's "total incomplete" number. A person with only punches
// outside the range has no row.
func TestComputeParity_AnUnbucketedPunchIsSaidNotDropped(t *testing.T) {
	lost, outside := uuid.New(), uuid.New()
	evs := append(ppEvents(lost, "Lost",
		ppEvent{dir: "in", at: ppAt(t, 0, 9, 0)}, ppEvent{dir: "out", at: ppAt(t, 0, 17, 0)}),
		ppEvents(outside, "Outside", ppEvent{dir: "in", at: ppAt(t, -1, 20, 0)})...)
	body, opens := ppCompute(t, evs, map[uuid.UUID]time.Duration{outside: 5 * time.Hour})
	if len(body.People) != 1 || body.People[0].EmployeeID != lost {
		t.Fatalf("people %+v; want the unbucketed person alone", body.People)
	}
	ph := body.People[0]
	if ph.Unbucketed != 2 || body.Unbucketed != 2 || ph.Worked != 0 || len(opens) != 0 {
		t.Errorf("unbucketed %d (report %d), worked %v, %d opens; want 2, 2, 0, 0", ph.Unbucketed, body.Unbucketed, ph.Worked, len(opens))
	}
}

// TestComputeParity_AVoidedPunchIsNotInTheEngine: the engine sees what the countable read hands it, so the cost
// case's shape (M17-29: 09:00 in, 12:00 out voided, 17:00 out) is 480 minutes once the void is out of the read --
// the read is pinned in TestParityPath_TheCountableSet (DB).
func TestComputeParity_AVoidedPunchIsNotInTheEngine(t *testing.T) {
	person := uuid.New()
	with := ppEvents(person, "Voided",
		ppEvent{dir: "in", at: ppAt(t, 0, 9, 0)}, ppEvent{dir: "out", at: ppAt(t, 0, 12, 0)}, ppEvent{dir: "out", at: ppAt(t, 0, 17, 0)})
	body, _ := ppCompute(t, with, map[uuid.UUID]time.Duration{person: 5 * time.Hour})
	if got := body.People[0].Worked; got != 180*time.Minute || body.People[0].Open+body.People[0].OutWithoutIn != 1 {
		t.Errorf("with the 12:00 out: worked %v; want 3h and one open day", got)
	}
	without := slices.Delete(slices.Clone(with), 1, 2)
	body, _ = ppCompute(t, without, map[uuid.UUID]time.Duration{person: 5 * time.Hour})
	if got := body.People[0].Worked; got != 480*time.Minute {
		t.Errorf("without it: worked %v; want 8h (the void raises the hours -- M17-29's cost)", got)
	}
}

// TestParityPeriod_IsWorkweeksLocalMidnights is M17-32 choice 8: on the two days M17-09 measured -- a midnight that
// does not exist (America/Sao_Paulo 2018-11-04, America/Havana 2026-03-08) -- the parity path's range starts at the
// day's first instant: an instant before it is the previous local day, From itself is the day. A Malta week is the
// chain's WeekOf exactly (the chain path's week is unchanged).
func TestParityPeriod_IsWorkweeksLocalMidnights(t *testing.T) {
	for _, tc := range []struct {
		zone string
		day  workweek.Date
	}{
		{"America/Sao_Paulo", workweek.Date{Year: 2018, Month: time.November, Day: 4}},
		{"America/Havana", workweek.Date{Year: 2026, Month: time.March, Day: 8}},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			zone, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Skipf("zone %s: %v", tc.zone, err)
			}
			for _, rng := range []workweek.Range{{From: tc.day, Through: tc.day.AddDays(6)}, {From: tc.day.AddDays(-6), Through: tc.day.AddDays(-1)}} {
				p := parityPeriod(rng, zone)
				if got := workweek.DateIn(p.From, zone); got != rng.From {
					t.Errorf("%v: From %v is local day %v; want %v", rng, p.From, got, rng.From)
				}
				if got := workweek.DateIn(p.From.Add(-time.Nanosecond), zone); got != rng.From.AddDays(-1) {
					t.Errorf("%v: the instant before From is local day %v; want %v", rng, got, rng.From.AddDays(-1))
				}
				if got := workweek.DateIn(p.To.Add(-time.Nanosecond), zone); got != rng.Through {
					t.Errorf("%v: the last instant is local day %v; want %v", rng, got, rng.Through)
				}
				if got := workweek.DateIn(p.To, zone); got != rng.Through.AddDays(1) {
					t.Errorf("%v: To is local day %v; want %v", rng, got, rng.Through.AddDays(1))
				}
				if p.Days() != rng.Days() || p.FirstDay != rng.From {
					t.Errorf("%v: %d days from %v", rng, p.Days(), p.FirstDay)
				}
			}
		})
	}
	m := malta(t)
	chain := WeekOf(ppWeek.From, m)
	if p := parityPeriod(ppWeek, m); !p.From.Equal(chain.From) || !p.To.Equal(chain.To) || p.FirstDay != chain.FirstDay || p.Days() != chain.Days() {
		t.Errorf("Malta: parity %v..%v, chain %v..%v; want the same week", p.From, p.To, chain.From, chain.To)
	}
}

func TestPresenceParityGap_CountsBothSides(t *testing.T) {
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	tests := []struct {
		name                   string
		inside, open           []uuid.UUID
		insideOnly, parityOnly int
	}{
		{"agree", []uuid.UUID{a, b}, []uuid.UUID{b, a}, 0, 0},
		{"inside by the chain, closed by the parity", []uuid.UUID{a, b}, []uuid.UUID{a}, 1, 0},
		{"open by the parity, not inside by the chain (ADR 0052 K1)", []uuid.UUID{a}, []uuid.UUID{a, c, d}, 0, 2},
		{"repeated ids count once", []uuid.UUID{a, a}, []uuid.UUID{b, b}, 1, 1},
		{"nobody", nil, nil, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i, p := presenceParityGap(tt.inside, tt.open)
			if i != tt.insideOnly || p != tt.parityOnly {
				t.Errorf("gap (%d, %d); want (%d, %d)", i, p, tt.insideOnly, tt.parityOnly)
			}
		})
	}
}

// TestCountableRow_CopiesEveryColumn is the M17-32 review's non-blocker on countableRow: the countable statement's
// row is the chain's row plus id and direction_source (countableExtra), column for column and type for type, and
// countableRow's literal names every one of the chain row's fields. A column added to one statement and not the
// other, or a field left out of the copy, is red here rather than a zero on the parity path.
func TestCountableRow_CopiesEveryColumn(t *testing.T) {
	chain := reflect.TypeFor[store.ListWorkedShiftEventsRow]()
	countable := reflect.TypeFor[store.ListCountablePunchesRow]()
	extra := map[string]bool{"ID": true, "DirectionSource": true}
	for i := range countable.NumField() {
		f := countable.Field(i)
		if extra[f.Name] {
			continue
		}
		c, ok := chain.FieldByName(f.Name)
		if !ok || c.Type != f.Type {
			t.Errorf("ListCountablePunchesRow.%s (%v) is not a column of ListWorkedShiftEventsRow of the same type", f.Name, f.Type)
		}
	}
	if got, want := countable.NumField()-len(extra), chain.NumField(); got != want {
		t.Errorf("the countable row has %d shared columns; the chain row has %d", got, want)
	}
	f, err := parser.ParseFile(token.NewFileSet(), "paritypath.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "countableRow" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					keys[id.Name] = true
				}
			}
			return true
		})
	}
	for i := range chain.NumField() {
		if name := chain.Field(i).Name; !keys[name] {
			t.Errorf("countableRow does not copy %s", name)
		}
	}
}
