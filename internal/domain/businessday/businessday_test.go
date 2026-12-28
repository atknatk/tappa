package businessday

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

func d(s string) workweek.Date {
	v, err := workweek.ParseDate(s)
	if err != nil {
		panic("test date " + s + ": " + err.Error())
	}
	return v
}

func h(hours int) *time.Duration {
	v := time.Duration(hours) * time.Hour
	return &v
}

var t0 = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

// row is a test row; n orders created_at (t0 + n minutes) and names the id.
func row(from string, cutoff *time.Duration, n int) Row {
	return Row{ID: Key{15: byte(n)}, From: d(from), Cutoff: cutoff, CreatedAt: t0.Add(time.Duration(n) * time.Minute)}
}

var (
	plant  = Key{1}
	bakery = Key{2}
	sliema = Key{3}
)

// TestResolver_TheReferenceCases is PAGES §D.1's SDH-01 .. SDH-08 in Tappa's shape (M17-28's acceptance: the vectors are
// rows of a table test). Rows carry a start only, so the reference's "[hour, start→end]" is written as a start, and an edit
// is a NEW row (choice 2) -- the resolver's tie-breaks make it win. The reference's system default 6 is Tappa's 05:00.
func TestResolver_TheReferenceCases(t *testing.T) {
	t.Parallel()
	type ask struct {
		day  string
		want time.Duration
		src  Source
	}
	tests := []struct {
		name string
		f    Facts
		asks []ask
	}{
		{
			// SDH-02: on one start the newest created_at wins, so the answer does not depend on order.
			name: "SDH-02_same_start_the_newest_wins",
			f:    Facts{Person: []Row{row("2026-06-08", h(12), 1), row("2026-06-08", h(0), 2)}},
			asks: []ask{{"2026-06-08", 0, SourcePerson}},
		},
		{
			// SDH-03: nothing in the person's history -- the cascade (Tappa's "employee default") answers.
			name: "SDH-03_nothing_covers_the_day_the_tier_answers",
			f:    Facts{Business: []Row{row("2026-01-01", h(0), 1)}},
			asks: []ask{{"2026-07-01", 0, SourceBusiness}},
		},
		{
			// SDH-03's second half: no tier row either -- the system default, the last resort.
			name: "SDH-03_no_tier_row_the_system_default",
			f:    Facts{},
			asks: []ask{{"2026-07-01", SystemDefault, SourceDefault}},
		},
		{
			name: "SDH-04_an_exception_overrides_the_history_for_its_day_alone",
			f:    Facts{Person: []Row{row("2026-01-01", h(6), 1)}, Exceptions: []Row{row("2026-06-10", h(3), 2)}},
			asks: []ask{{"2026-06-10", 3 * time.Hour, SourceException}, {"2026-06-11", 6 * time.Hour, SourcePerson}},
		},
		{
			// SDH-05 in Tappa's shape: the edit is a second row on the same start and the one IN FORCE there; the old
			// row stays as the trail (the reference's "still exactly 1 row" is the effective row).
			name: "SDH-05_an_edit_on_the_same_start_is_the_one_row_in_force",
			f:    Facts{Person: []Row{row("2026-06-08", h(0), 1), row("2026-06-08", h(5), 2)}},
			asks: []ask{{"2026-06-08", 5 * time.Hour, SourcePerson}, {"2026-07-30", 5 * time.Hour, SourcePerson}},
		},
		{
			name: "SDH-07_repeated_same_date_edits_the_last_wins_and_nothing_inverts",
			f: Facts{Person: []Row{row("2026-05-01", h(4), 1), row("2026-06-08", h(0), 2), row("2026-06-08", h(12), 3),
				row("2026-06-08", h(3), 4)}},
			asks: []ask{{"2026-06-08", 3 * time.Hour, SourcePerson}, {"2026-06-20", 3 * time.Hour, SourcePerson},
				{"2026-05-15", 4 * time.Hour, SourcePerson}},
		},
		{
			// SDH-08: a row from 05-20 ends the covering row at 05-19 and runs to the next break (06-08), by shape.
			name: "SDH-08_a_split_does_not_touch_a_later_break",
			f:    Facts{Person: []Row{row("2026-05-01", h(4), 1), row("2026-06-08", h(0), 2), row("2026-05-20", h(9), 3)}},
			asks: []ask{{"2026-05-10", 4 * time.Hour, SourcePerson}, {"2026-05-25", 9 * time.Hour, SourcePerson},
				{"2026-06-10", 0, SourcePerson}},
		},
		{
			name: "a_withdrawn_exception_falls_back_to_the_history",
			f: Facts{Person: []Row{row("2026-01-01", h(6), 1)},
				Exceptions: []Row{row("2026-06-10", h(3), 2), row("2026-06-10", nil, 3)}},
			asks: []ask{{"2026-06-10", 6 * time.Hour, SourcePerson}},
		},
		{
			name: "a_history_row_of_nil_returns_to_the_cascade",
			f: Facts{Person: []Row{row("2026-01-01", h(6), 1), row("2026-06-01", nil, 2)},
				Business: []Row{row("2026-01-01", h(23), 3)}},
			asks: []ask{{"2026-05-31", 6 * time.Hour, SourcePerson}, {"2026-06-01", 23 * time.Hour, SourceBusiness}},
		},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, a := range tc.asks {
				got, ok := tc.f.On(d(a.day))
				if !ok || got.Cutoff != a.want || got.Source != a.src {
					t.Errorf("%s: got %v from %s (%v), want %v from %s", a.day, got.Cutoff, got.Source, ok, a.want, a.src)
				}
			}
		})
	}
}

// TestResolver_SDH01_AReversedRangeIsNeverInForce: Tappa's rows carry no end, so SDH-01's corrupt row cannot exist; the
// row measures the one resolver ignoring a reversed Effective handed to it, the rule that keeps the case impossible.
func TestResolver_SDH01_AReversedRangeIsNeverInForce(t *testing.T) {
	t.Parallel()
	type ranged struct {
		r       Row
		through workweek.Date
	}
	rows := []ranged{{row("2026-06-08", h(12), 2), d("2026-06-07")}, {row("2026-06-08", h(0), 1), workweek.Date{}}}
	got, ok := workweek.Resolve(rows, d("2026-06-08"), func(x ranged) workweek.Effective {
		e := x.r.effective()
		e.Through = x.through
		return e
	})
	if !ok || *got.r.Cutoff != 0 {
		t.Fatalf("got %v, %v; want the open row's 0", got.r.Cutoff, ok)
	}
}

// TestResolver_SDH06_AnEditThatChangesNothingIsSeenAsTheSame: the writer's "already this value" compares the PERSON'S
// OWN layer (PersonOwn) -- [5 from 06-08], set 5 from 06-08: the same, so nothing is written. Inheriting a 05:00 is not
// choosing it: with no own row the layer is nil, and an explicit 05:00 is a change (it would not move with the tier).
func TestResolver_SDH06_AnEditThatChangesNothingIsSeenAsTheSame(t *testing.T) {
	t.Parallel()
	own := PersonOwn([]Row{row("2026-06-08", h(5), 1)}, d("2026-06-08"))
	if own == nil || *own != 5*time.Hour {
		t.Fatalf("PersonOwn = %v, want 5h (the same value: no write)", own)
	}
	if inherited := PersonOwn(nil, d("2026-06-08")); inherited != nil {
		t.Fatalf("PersonOwn with no row = %v, want nil (inheriting is not choosing)", *inherited)
	}
	f := Facts{Business: []Row{row("2026-01-01", h(5), 1)}}
	if r, _ := f.On(d("2026-06-08")); r.Cutoff != 5*time.Hour || r.Source != SourceBusiness {
		t.Fatalf("the inherited value is %v from %s", r.Cutoff, r.Source)
	}
	if ex := ExceptionOn([]Row{row("2026-06-08", h(3), 1), row("2026-06-08", nil, 2)}, d("2026-06-08")); ex != nil {
		t.Errorf("a withdrawn exception reads %v, want nil", *ex)
	}
}

// TestReach_SDH09_HowFarTheLockCheckReaches is SDH-09: "from this date onward" re-buckets every day up to the next break,
// open-ended when there is none; a row on the same start is replaced, not a break.
func TestReach_SDH09_HowFarTheLockCheckReaches(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		rows []Row
		day  string
		want Reach
	}{
		{"SDH-09a_no_later_break_is_open_ended", []Row{row("2026-01-01", h(6), 1)}, "2026-06-10",
			Reach{From: d("2026-06-10"), Open: true}},
		{"SDH-09b_the_next_break_ends_it", []Row{row("2026-01-01", h(6), 1), row("2026-07-01", h(10), 2)}, "2026-06-10",
			Reach{From: d("2026-06-10"), Through: d("2026-06-30")}},
		{"a_row_on_the_same_start_is_no_break", []Row{row("2026-06-10", h(6), 1)}, "2026-06-10",
			Reach{From: d("2026-06-10"), Open: true}},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HistoryReach(tc.rows, d(tc.day)); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := ExceptionReach(d("2026-06-10")); got != (Reach{From: d("2026-06-10"), Through: d("2026-06-10")}) {
		t.Errorf("an exception reaches %+v, want its day", got)
	}
}

// TestReach_TheDayBeforeJoinsWhenTheCutoffRises: a later H(D) moves D's early punches into D−1's business day (HR-REF
// §1.5/5), so the lock check adds D−1 -- and only then; the week of a Monday change thus reaches the week before.
func TestReach_TheDayBeforeJoinsWhenTheCutoffRises(t *testing.T) {
	t.Parallel()
	r := Reach{From: d("2026-06-08"), Through: d("2026-06-14")} // a Monday to its Sunday
	if got := LockReach(r, 5*time.Hour, 6*time.Hour); got.From != d("2026-06-07") {
		t.Errorf("rising: from %s, want 2026-06-07", got.From)
	}
	if got := LockReach(r, 6*time.Hour, 5*time.Hour); got.From != d("2026-06-08") {
		t.Errorf("falling: from %s, want 2026-06-08 (nothing moves out of D)", got.From)
	}
	if got := LockReach(r, 5*time.Hour, 5*time.Hour); got != r {
		t.Errorf("unchanged: %+v, want %+v", got, r)
	}
	first, last, open := LockReach(r, 5*time.Hour, 6*time.Hour).Weeks()
	if open || first.Monday() != d("2026-06-01") || last.Monday() != d("2026-06-08") {
		t.Errorf("weeks = %s .. %s (open %v); want 2026-06-01 .. 2026-06-08", first, last, open)
	}
	if _, _, open := (Reach{From: d("2026-06-08"), Open: true}).Weeks(); !open {
		t.Error("an open reach has no last week")
	}
}

// TestResolver_TheTierIsReadOnTheDaysUnit: the branch and the department are the person's unit on the day (choice 4;
// Q100 (a)): department › branch › business, each on its own dated history. The MOVE WEEK: a move counts from the next
// Monday, so the days between the move and that Monday read the old unit's cutoff; from the Monday, the new one's.
func TestResolver_TheTierIsReadOnTheDaysUnit(t *testing.T) {
	t.Parallel()
	dep := bakery
	f := Facts{
		Units: []Unit{
			{ID: Key{15: 1}, From: d("2026-01-05"), Location: sliema, CreatedAt: t0},
			{ID: Key{15: 2}, From: d("2026-06-15"), Location: plant, Department: &dep, CreatedAt: t0.Add(time.Minute)},
		},
		Business: []Row{row("2026-01-01", h(5), 1)},
		Branches: map[Key][]Row{sliema: {row("2026-01-01", h(6), 2)}, plant: {row("2026-01-01", h(4), 3)}},
		Departments: map[Key][]Row{
			bakery: {row("2026-01-01", h(23), 4), row("2026-07-01", nil, 5)}, // inherits from July
		},
	}
	tests := []struct {
		day     string
		want    time.Duration
		src     Source
		subject Key
	}{
		{"2026-06-11", 6 * time.Hour, SourceBranch, sliema}, // the move week's Thursday: still Sliema
		{"2026-06-14", 6 * time.Hour, SourceBranch, sliema},
		{"2026-06-15", 23 * time.Hour, SourceDepartment, bakery}, // the Monday: the bakery
		{"2026-07-01", 4 * time.Hour, SourceBranch, plant},       // the bakery inherits: its venue
		// Before the first unit: the earliest unit's branch (the M17-28 review's B5; it read the business before).
		{"2026-01-04", 6 * time.Hour, SourceBranch, sliema},
	}
	for _, tc := range tests {
		got, ok := f.On(d(tc.day))
		if !ok || got.Cutoff != tc.want || got.Source != tc.src || got.Subject != tc.subject {
			t.Errorf("%s: %v from %s %v (%v); want %v from %s %v", tc.day, got.Cutoff, got.Source, got.Subject, ok,
				tc.want, tc.src, tc.subject)
		}
	}
	// A dated tier change moves no past day: yesterday the old value, today the new.
	g := Facts{Business: []Row{row("2026-01-01", h(5), 1), row("2026-06-10", h(6), 2)}}
	if y, _ := g.On(d("2026-06-09")); y.Cutoff != 5*time.Hour {
		t.Errorf("the day before the change reads %v, want 5h", y.Cutoff)
	}
	if n, _ := g.On(d("2026-06-10")); n.Cutoff != 6*time.Hour {
		t.Errorf("the change's day reads %v, want 6h", n.Cutoff)
	}
}

// TestResolver_AWindowAndABrokenRowAreNoBusinessDay: a day outside the window the rows were read for is not answered (a
// guess), nor is a resolved value outside [0, 24h); Constant says whether the engine may take one value for the window.
func TestResolver_AWindowAndABrokenRowAreNoBusinessDay(t *testing.T) {
	t.Parallel()
	w := workweek.Range{From: d("2026-06-08"), Through: d("2026-06-12")}
	f := Facts{Business: []Row{row("2026-01-01", h(5), 1)}, Window: w}
	if _, ok := f.On(d("2026-06-13")); ok {
		t.Error("a day outside the window resolved")
	}
	if v, ok := f.Constant(); !ok || v != 5*time.Hour {
		t.Errorf("Constant = %v, %v; want 5h", v, ok)
	}
	f.Exceptions = []Row{row("2026-06-10", h(3), 2)}
	if _, ok := f.Constant(); ok {
		t.Error("a window with an exception day is constant")
	}
	broken := 24 * time.Hour
	f.Exceptions = []Row{{ID: Key{15: 9}, From: d("2026-06-10"), Cutoff: &broken, CreatedAt: t0}}
	if _, ok := f.On(d("2026-06-10")); ok {
		t.Error("a 24:00 cutoff resolved")
	}
	cut, ok := f.CutoffOf()(d("2026-06-11"))
	if !ok || cut != 5*time.Hour {
		t.Errorf("CutoffOf(06-11) = %v, %v; want 5h", cut, ok)
	}
}

// TestBusinessday_LinksOnlyTheStandardLibraryAndWorkweek measures the package's purity with the toolchain's own listing.
func TestBusinessday_LinksOnlyTheStandardLibraryAndWorkweek(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{.Standard}}", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		path, std, _ := strings.Cut(line, "|")
		switch {
		case std == "true":
		case path == "github.com/atknatk/tappa/internal/domain/businessday",
			path == "github.com/atknatk/tappa/internal/domain/workweek":
		default:
			t.Errorf("businessday links %s", path)
		}
	}
}

// TestBusinessday_HasNoFloat scans the package's own source (CLAUDE.md §6): no float type, float literal, strconv float
// call, math or math/big. The positive control proves the reader sees each before the package is read.
func TestBusinessday_HasNoFloat(t *testing.T) {
	t.Parallel()
	floats := func(f *ast.File) []string {
		var found []string
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if x.Name == "float32" || x.Name == "float64" {
					found = append(found, x.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.FLOAT {
					found = append(found, x.Value)
				}
			case *ast.ImportSpec:
				if path := strings.Trim(x.Path.Value, `"`); path == "math" || path == "math/big" {
					found = append(found, "import "+path)
				}
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "strconv" && strings.Contains(x.Sel.Name, "Float") {
					found = append(found, "strconv."+x.Sel.Name)
				}
			}
			return true
		})
		return found
	}
	fset := token.NewFileSet()
	const snippet = `package p

import (
	"math"
	"strconv"
)

var x float64 = 1.5
var y, _ = strconv.ParseFloat("1", 64)
var w = math.MaxInt64
`
	probe, err := parser.ParseFile(fset, "probe.go", snippet, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := floats(probe)
	slices.Sort(got)
	if want := []string{"1.5", "float64", "import math", "strconv.ParseFloat"}; !slices.Equal(got, want) {
		t.Fatalf("POSITIVE CONTROL FAILED: the reader found %v in the snippet; want %v", got, want)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		read++
		if got := floats(f); len(got) > 0 {
			t.Errorf("%s uses a float: %v", name, got)
		}
	}
	if read < 2 {
		t.Fatalf("read %d source files; the scan has gone blind", read)
	}
}

// TestResolver_ADayBeforeTheFirstUnitReadsTheFirstWritten is the M17-28 review's B5 (the security lens's option (b)): a person
// hired next Monday has their first unit then; a tap this week reads THAT unit's branch, not the business's -- the
// profile's answer before M17-28 -- and a day inside the history still reads its own row.
func TestResolver_ADayBeforeTheFirstUnitReadsTheFirstWritten(t *testing.T) {
	unit := func(from string, loc Key, n int) Unit {
		return Unit{ID: Key{15: byte(n)}, From: d(from), Location: loc, CreatedAt: t0.Add(time.Duration(n) * time.Minute)}
	}
	// The re-review's scenario: hired for 2026-07-06 at plant (written first); a move on Wednesday 2026-06-17 writes
	// bakery from next Monday, 2026-06-22 -- before the hire date. The trial days before 2026-06-22 keep plant.
	units := []Unit{unit("2026-07-06", plant, 1), unit("2026-06-22", bakery, 2)}
	tests := []struct {
		name string
		day  string
		want Key
	}{
		{"a trial day before every start, the first-written (the hire's)", "2026-06-17", plant},
		{"the moved-to row in force", "2026-06-23", bakery},
		// M17-08's residue (named in the card's hand-off): on the hire day the hire's row starts and wins.
		{"the hire day, the hire's row", "2026-07-06", plant},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u, ok := UnitOn(units, d(tc.day))
			if !ok || u.Location != tc.want {
				t.Fatalf("UnitOn(%s) = %v, %v; want %v", tc.day, u.Location, ok, tc.want)
			}
		})
	}
	// Two rows written in the same instant: the smaller id.
	tie := []Unit{{ID: Key{15: 9}, From: d("2026-07-06"), Location: sliema, CreatedAt: t0}, {ID: Key{15: 4}, From: d("2026-07-13"), Location: bakery, CreatedAt: t0}}
	if u, _ := UnitOn(tie, d("2026-06-17")); u.Location != bakery {
		t.Fatalf("the same created_at chose %v; want the smaller id's bakery", u.Location)
	}
	if _, ok := UnitOn(nil, d("2026-06-10")); ok {
		t.Fatal("a person with no unit row resolved one")
	}
	f := Facts{
		Units:    []Unit{unit("2026-06-15", sliema, 1)},
		Business: []Row{row("2026-01-01", h(5), 1)},
		Branches: map[Key][]Row{sliema: {row("2026-01-01", h(3), 2)}},
	}
	if got := f.Tier(d("2026-06-10")); got.Source != SourceBranch || got.Cutoff != 3*time.Hour || got.Subject != sliema {
		t.Fatalf("a tap before the hire Monday read %+v; want the hire unit's branch, 03:00", got)
	}
}
