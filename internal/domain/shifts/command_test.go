package shifts

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

func mustDate(t *testing.T, s string) workweek.Date {
	t.Helper()
	d, err := workweek.ParseDate(s)
	if err != nil {
		t.Fatalf("PREMISE: %s is not a date: %v", s, err)
	}
	return d
}

func mustInstant(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("PREMISE: %s is not an instant: %v", s, err)
	}
	return at
}

func malta(t *testing.T) *time.Location {
	t.Helper()
	z, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	return z
}

// TestParseReplaceDays_TheBoundary is step 0: the press is read whole, and every malformed field is ErrInvalid --
// never a guess -- while a zero-length slice is its own refusal (ErrSameStartEnd: "Each shift must have different
// start and end times", PAGES §A.7.1). The control is a well-formed press of seven dates and eight slices.
func TestParseReplaceDays_TheBoundary(t *testing.T) {
	emp, loc, dep := uuid.NewString(), uuid.NewString(), uuid.NewString()
	week := []string{"2026-06-15", "2026-06-16", "2026-06-17", "2026-06-18", "2026-06-19", "2026-06-20", "2026-06-21"}
	starts := []string{"00:00", "02:00", "04:00", "06:00", "08:00", "10:00", "12:00", "14:00"}
	ends := []string{"01:00", "03:00", "05:00", "07:00", "09:00", "11:00", "13:00", "15:00"}
	ok := RawReplaceDays{Employee: emp, Location: loc, Department: dep, Dates: week, Starts: starts, Ends: ends}
	tests := []struct {
		name string
		edit func(r *RawReplaceDays)
		want error
	}{
		{"CONTROL: seven dates, eight slices", func(*RawReplaceDays) {}, nil},
		{"CONTROL: a venue unit (no department)", func(r *RawReplaceDays) { r.Department = "" }, nil},
		{"CONTROL: no slice empties the days", func(r *RawReplaceDays) { r.Starts, r.Ends = nil, nil }, nil},
		{"CONTROL: a slice past midnight", func(r *RawReplaceDays) { r.Starts, r.Ends = []string{"22:00"}, []string{"02:00"} }, nil},
		{"the employee is not a uuid", func(r *RawReplaceDays) { r.Employee = "7" }, ErrInvalid},
		{"the venue is not a uuid", func(r *RawReplaceDays) { r.Location = "" }, ErrInvalid},
		{"the department is not a uuid", func(r *RawReplaceDays) { r.Department = "kitchen" }, ErrInvalid},
		{"the nil employee", func(r *RawReplaceDays) { r.Employee = uuid.Nil.String() }, ErrInvalid},
		{"no date", func(r *RawReplaceDays) { r.Dates = nil }, ErrInvalid},
		{"eight dates", func(r *RawReplaceDays) { r.Dates = append(append([]string{}, week...), "2026-06-15") }, ErrInvalid},
		{"a repeated date", func(r *RawReplaceDays) { r.Dates = []string{"2026-06-15", "2026-06-15"} }, ErrInvalid},
		{"two weeks (Sunday and the next Monday)", func(r *RawReplaceDays) { r.Dates = []string{"2026-06-21", "2026-06-22"} }, ErrInvalid},
		{"not a calendar date", func(r *RawReplaceDays) { r.Dates = []string{"2026-02-30"} }, ErrInvalid},
		{"a date in another form", func(r *RawReplaceDays) { r.Dates = []string{"15/06/2026"} }, ErrInvalid},
		{"nine slices", func(r *RawReplaceDays) {
			r.Starts, r.Ends = append(append([]string{}, starts...), "16:00"), append(append([]string{}, ends...), "17:00")
		}, ErrInvalid},
		{"a start without an end", func(r *RawReplaceDays) { r.Starts, r.Ends = []string{"09:00"}, nil }, ErrInvalid},
		{"a time that is not HH:MM", func(r *RawReplaceDays) { r.Starts, r.Ends = []string{"9:00"}, []string{"17:00"} }, ErrInvalid},
		{"24:00", func(r *RawReplaceDays) { r.Starts, r.Ends = []string{"20:00"}, []string{"24:00"} }, ErrInvalid},
		{"start = end", func(r *RawReplaceDays) { r.Starts, r.Ends = []string{"09:15"}, []string{"09:15"} }, ErrSameStartEnd},
		{"start = end beside a good slice", func(r *RawReplaceDays) {
			r.Starts, r.Ends = []string{"08:00", "12:00"}, []string{"10:00", "12:00"}
		}, ErrSameStartEnd},
		{"a broken field is named before start = end", func(r *RawReplaceDays) {
			r.Starts, r.Ends, r.Employee = []string{"09:15"}, []string{"09:15"}, "x"
		}, ErrInvalid},
		// The label arm (M17-23 choice 1): one of the closed six and no slice.
		{"CONTROL: a label and no slice", func(r *RawReplaceDays) { r.Starts, r.Ends, r.Label = nil, nil, "weekly_off" }, nil},
		{"CONTROL: a blank label is the slice arm", func(r *RawReplaceDays) { r.Label = "  " }, nil},
		{"a label with a slice", func(r *RawReplaceDays) { r.Label = "sick" }, ErrInvalid},
		{"a label outside the six", func(r *RawReplaceDays) { r.Starts, r.Ends, r.Label = nil, nil, "holiday" }, ErrInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := ok
			raw.Dates, raw.Starts, raw.Ends = append([]string{}, ok.Dates...), append([]string{}, ok.Starts...), append([]string{}, ok.Ends...)
			tc.edit(&raw)
			cmd, err := ParseReplaceDays(raw)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("ParseReplaceDays = %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if cmd.EmployeeID != uuid.Nil || cmd.Dates != nil {
					t.Errorf("a refused press returned a command: %+v", cmd)
				}
				return
			}
			if len(cmd.Dates) != len(raw.Dates) || len(cmd.Slices) != len(raw.Starts) {
				t.Errorf("the command carries %d dates and %d slices, want %d and %d", len(cmd.Dates), len(cmd.Slices), len(raw.Dates), len(raw.Starts))
			}
		})
	}
	// The error never echoes the input (CLAUDE.md §7).
	_, err := ParseReplaceDays(RawReplaceDays{Employee: "secret-looking-value"})
	if err == nil || fmt.Sprint(err) != ErrInvalid.Error() {
		t.Errorf("the refusal reads %q", err)
	}
}

// TestLockedWeek_SL is the plan lock's Go gate with the card's literal values (PAGES §D.7; M17-09's TestWeek_PlanLock
// is the pure half): Europe/Malta, the week of 2026-06-15 locks at 2026-06-14T22:00:00Z. SL-04: a date of that week,
// one second before, is open. SL-05: at the instant and after it, the dates 06-15, 06-17 and 06-21 are locked (and
// the locked week named). SL-03 is winter's own row: the week of 2026-01-12 locks at 2026-01-11T23:00:00Z.
// The end-to-end half -- 403, nothing written -- is TestReplaceDaysDB_TheLock.
func TestLockedWeek_SL(t *testing.T) {
	z := malta(t)
	tests := []struct {
		name   string
		dates  []string
		now    string
		locked bool
	}{
		{"SL-04 one second before", []string{"2026-06-17"}, "2026-06-14T21:59:59Z", false},
		{"SL-05 at the instant", []string{"2026-06-15", "2026-06-17", "2026-06-21"}, "2026-06-14T22:00:00Z", true},
		{"SL-05 after the instant", []string{"2026-06-15", "2026-06-17", "2026-06-21"}, "2026-06-17T12:00:00Z", true},
		{"SL-03 winter, one second before", []string{"2026-01-12"}, "2026-01-11T22:59:59Z", false},
		{"SL-03 winter, at the instant", []string{"2026-01-12", "2026-01-18"}, "2026-01-11T23:00:00Z", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var dates []workweek.Date
			for _, s := range tc.dates {
				dates = append(dates, mustDate(t, s))
			}
			w, locked := lockedWeek(dates, mustInstant(t, tc.now), z)
			if locked != tc.locked {
				t.Fatalf("locked = %v, want %v", locked, tc.locked)
			}
			if locked && w != workweek.WeekOf(dates[0]) {
				t.Errorf("the locked week is %s, want %s", w, workweek.WeekOf(dates[0]))
			}
		})
	}
}

// TestOutsideEmployment: the window is inclusive at both ends; an end that was not recorded bounds nothing.
func TestOutsideEmployment(t *testing.T) {
	hire, term := mustDate(t, "2026-06-16"), mustDate(t, "2026-06-19")
	week := []workweek.Date{mustDate(t, "2026-06-16"), mustDate(t, "2026-06-19")}
	if _, out := outsideEmployment(week, workweek.Employment{Hire: hire, Termination: term}); out {
		t.Error("the hire date and the termination date are inside the window")
	}
	if d, out := outsideEmployment([]workweek.Date{mustDate(t, "2026-06-17"), mustDate(t, "2026-06-15")}, workweek.Employment{Hire: hire}); !out || d != mustDate(t, "2026-06-15") {
		t.Errorf("a day before the hire = (%s, %v)", d, out)
	}
	if d, out := outsideEmployment([]workweek.Date{mustDate(t, "2026-06-20")}, workweek.Employment{Termination: term}); !out || d != mustDate(t, "2026-06-20") {
		t.Errorf("a day after the termination = (%s, %v)", d, out)
	}
	if _, out := outsideEmployment(week, workweek.Employment{}); out {
		t.Error("an unrecorded window refused a day")
	}
}

// TestUnit_IsThePairAndKeyIsItsRow: a venue unit and a department unit of the same venue are two units.
func TestUnit_IsThePairAndKeyIsItsRow(t *testing.T) {
	venue, dep, other := uuid.New(), uuid.New(), uuid.New()
	v, d, o := Unit{LocationID: venue}, Unit{LocationID: venue, DepartmentID: &dep}, Unit{LocationID: venue, DepartmentID: &other}
	depCopy := dep
	switch {
	case !v.Is(Unit{LocationID: venue}), !d.Is(Unit{LocationID: venue, DepartmentID: &depCopy}):
		t.Error("a unit is not its own pair")
	case v.Is(d), d.Is(v), d.Is(o), v.Is(Unit{LocationID: other}):
		t.Error("two pairs read as one")
	}
	if v.Key() != [16]byte(venue) || d.Key() != [16]byte(dep) {
		t.Error("Key is not the unit's own row")
	}
}

// TestWeekLockedFrom_EitherBeltIsTheSameAnswer (M17-12 hand-over D4's second half): the database's refusal is
// ErrWeekLocked whether it came from the INSERT (fn's error, as pgx returns it) or from the commit (WithTenant wraps
// Commit's error: "db: commit tx: %w"), by SQLSTATE or by constraint name; any other error is not.
func TestWeekLockedFrom_EitherBeltIsTheSameAnswer(t *testing.T) {
	w := workweek.WeekOf(mustDate(t, "2026-06-17"))
	insert := &pgconn.PgError{Code: "TS001", ConstraintName: "shift_plan_week_is_open"}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"the INSERT-time belt", insert, true},
		{"the commit-time belt, as WithTenant returns it", fmt.Errorf("db: commit tx: %w", insert), true},
		{"the code alone", fmt.Errorf("x: %w", &pgconn.PgError{Code: "TS001"}), true},
		{"the constraint alone", &pgconn.PgError{Code: "P0001", ConstraintName: "shift_plan_week_is_open"}, true},
		{"the actor belt", &pgconn.PgError{Code: "42501"}, false},
		{"the counter-set refusal", &pgconn.PgError{Code: "TF001"}, false},
		{"not a database error", errors.New("boom"), false},
	} {
		got := weekLockedFrom(c.err, w)
		if (got != nil) != c.want {
			t.Errorf("%s: %v, want locked=%v", c.name, got, c.want)
			continue
		}
		var wl *WeekLockedError
		if got != nil && (!errors.Is(got, ErrWeekLocked) || !errors.As(got, &wl) || wl.Week != w) {
			t.Errorf("%s: %v does not name the week of %s", c.name, got, w)
		}
	}
}

// convertAll is a leave half whose Refusal converts every error it is given.
type convertAll struct{ LeavePlan }

var errConverted = errors.New("converted by the leave half")

func (convertAll) Refusal(error) error { return errConverted }

// TestWriteRefusal_ThePlanLockComesFirst (M17-23 round 2, R3): ReplaceDays' error tail asks the plan lock before the
// leave half. A leave half that converts EVERYTHING still never sees TS001 -- at the INSERT or at the commit it is
// ErrWeekLocked naming the week; any other error is the leave half's. MUTATION: ask the leave half first and the TS001
// rows answer errConverted.
func TestWriteRefusal_ThePlanLockComesFirst(t *testing.T) {
	w := workweek.WeekOf(mustDate(t, "2026-06-17"))
	insert := &pgconn.PgError{Code: "TS001", ConstraintName: "shift_plan_week_is_open"}
	boom := errors.New("boom")
	for _, c := range []struct {
		name   string
		err    error
		leave  LeavePlan
		locked bool
		want   error
	}{
		{"TS001 at the INSERT, a converting leave half", insert, convertAll{}, true, nil},
		{"TS001 at the commit, a converting leave half", fmt.Errorf("db: commit tx: %w", insert), convertAll{}, true, nil},
		{"TS001, no leave half", insert, nil, true, nil},
		{"any other error is the leave half's", boom, convertAll{}, false, errConverted},
		{"no leave half: the error as it is", boom, nil, false, boom},
	} {
		got := writeRefusal(c.err, w, c.leave)
		if c.locked {
			var wl *WeekLockedError
			if !errors.Is(got, ErrWeekLocked) || !errors.As(got, &wl) || wl.Week != w {
				t.Errorf("%s: %v, want ErrWeekLocked naming the week of %s", c.name, got, w)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestOtherKey_AKeptRowAlwaysCountsInTheClash (M17-14 round 2): a live row the write keeps as another unit's is never
// keyed as the target -- a mismatched pair (venue A, B's department) beside a write to B's department keeps the
// department in Unit.Key() but is keyed by its venue here, so shiftplan.Clash measures it. CONTROL: a row of a truly
// other unit keeps its own key.
func TestOtherKey_AKeptRowAlwaysCountsInTheClash(t *testing.T) {
	venueA, venueB, depB, depA := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	target := Unit{LocationID: venueB, DepartmentID: &depB}
	mismatched := Unit{LocationID: venueA, DepartmentID: &depB}
	if mismatched.Is(target) {
		t.Fatal("PREMISE: the mismatched pair is the target")
	}
	if got := otherKey(mismatched, target.Key()); got == target.Key() || got != [16]byte(venueA) {
		t.Errorf("the mismatched row is keyed %x, want its venue %x and never the target's key", got, venueA)
	}
	other := Unit{LocationID: venueA, DepartmentID: &depA}
	if got := otherKey(other, target.Key()); got != other.Key() {
		t.Errorf("CONTROL: another unit's row is keyed %x, want its own key %x", got, other.Key())
	}
}

// TestReplaceDays_ALabelAndSlicesTogetherAreInvalid (M17-23 choice 1): the domain's own check refuses a command that
// carries both, and a label without the leave half is ErrNoLabels -- before any read (no database is given).
func TestReplaceDays_ALabelAndSlicesTogetherAreInvalid(t *testing.T) {
	d := mustDate(t, "2026-06-15")
	both := ReplaceDays{EmployeeID: uuid.New(), Unit: Unit{LocationID: uuid.New()}, Dates: []workweek.Date{d},
		Slices: []shiftplan.Shift{{Start: 9 * 60, End: 17 * 60}}, Label: LabelSick}
	if err := both.check(); !errors.Is(err, ErrInvalid) {
		t.Errorf("a label and a slice: %v, want ErrInvalid", err)
	}
	unknown := both
	unknown.Slices, unknown.Label = nil, "holiday"
	if err := unknown.check(); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown label: %v, want ErrInvalid", err)
	}
	label := both
	label.Slices = nil
	if err := label.check(); err != nil {
		t.Fatalf("CONTROL: a label alone: %v", err)
	}
	svc := &Service{}
	if _, err := svc.ReplaceDays(context.Background(), testActor{tenant: uuid.New(), admin: uuid.New()}, label); !errors.Is(err, ErrNoLabels) {
		t.Errorf("a label without the leave half: %v, want ErrNoLabels", err)
	}
}
