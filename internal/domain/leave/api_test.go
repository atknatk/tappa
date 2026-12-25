package leave

// api_test.go -- /v1's approved leave read without a database (M17-45 choice 4): the class column's reading refuses
// anything but the three classes, a row of an unknown class fails, a cancellation turns the status, and the query's
// bounds are refused before the statement.

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// TestAPIClassOf_TheThreeAndNothingElse: the CASE's three texts are their classes; the empty text (a code outside the
// CASE, through the statement's COALESCE), a type code and an upper-case class are each ErrAPIUnknownClass -- never a
// default.
func TestAPIClassOf_TheThreeAndNothingElse(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want APIClass
	}{
		{"rest", "rest", APIClassRest},
		{"unpaid", "unpaid", APIClassUnpaid},
		{"paid", "paid", APIClassPaid},
		{"the empty text (a code outside the CASE)", "", ""},
		{"a type code", "annual", ""},
		{"an upper-case class", "PAID", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := apiClassOf(c.in)
			if c.want == "" {
				if !errors.Is(err, ErrAPIUnknownClass) || got != "" {
					t.Errorf("%q, %v; want ErrAPIUnknownClass", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("%q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// TestAPIEntryOf_TheRowAsTheReadAnswersIt: a row's dates, person and class are the entry's; a cancelled step's instant
// turns the status to cancelled in UTC; a row whose class is the empty text (a code outside the CASE) is refused.
func TestAPIEntryOf_TheRowAsTheReadAnswersIt(t *testing.T) {
	ref := "E-1"
	day := func(d workweek.Date) pgtype.Date {
		return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	from, through := workweek.Date{Year: 2027, Month: time.March, Day: 1}, workweek.Date{Year: 2027, Month: time.March, Day: 3}
	row := store.ListApprovedLeaveForAPIRow{ID: uuid.New(), EmployeeID: uuid.New(), EmployeeExternalRef: &ref,
		StartDate: day(from), EndDate: day(through), Class: "paid"}
	e, err := apiEntryOf(row)
	if err != nil || e.Class != APIClassPaid || e.Status != APIApproved || e.CancelledAt != nil || e.From != from ||
		e.Through != through || e.Employee.ID != row.EmployeeID || e.Employee.ExternalRef != &ref || e.Employee.EmployeeCode != nil {
		t.Fatalf("an approved row: %+v, %v", e, err)
	}
	at := time.Date(2027, time.March, 4, 10, 0, 0, 0, time.FixedZone("CET", 3600))
	row.CancelledAt = &at
	if e, err = apiEntryOf(row); err != nil || e.Status != APICancelled || e.CancelledAt == nil || !e.CancelledAt.Equal(at) ||
		e.CancelledAt.Location() != time.UTC {
		t.Fatalf("a cancelled row: %+v, %v", e, err)
	}
	row.Class = ""
	if _, err := apiEntryOf(row); !errors.Is(err, ErrAPIUnknownClass) {
		t.Fatalf("a row of no class: %v, want ErrAPIUnknownClass", err)
	}
}

// TestAPIQuery_TheBoundsAreRefusedBeforeTheStatement: 1..31 days, 1..1000 records, a statement bound, real dates, and a
// cursor inside [from - 365 days, to]; each bound's first value outside is refused, its last inside passes.
func TestAPIQuery_TheBoundsAreRefusedBeforeTheStatement(t *testing.T) {
	from := workweek.Date{Year: 2027, Month: time.March, Day: 1}
	ok := APIQuery{From: from, To: from.AddDays(APIMaxDays - 1), Limit: APIMaxLimit, Bound: time.Second}
	if err := ok.check(); err != nil {
		t.Fatalf("CONTROL: 31 days, 1000 records: %v", err)
	}
	at := func(d workweek.Date) *APICursor { return &APICursor{Start: d, ID: uuid.New()} }
	for _, c := range []struct {
		name  string
		edit  func(q *APIQuery)
		valid bool
	}{
		{"one day", func(q *APIQuery) { q.To = q.From }, true},
		{"32 days", func(q *APIQuery) { q.To = q.From.AddDays(APIMaxDays) }, false},
		{"to before from", func(q *APIQuery) { q.To = q.From.AddDays(-1) }, false},
		{"an unreal date", func(q *APIQuery) { q.To = workweek.Date{Year: 2027, Month: time.February, Day: 30} }, false},
		{"one record", func(q *APIQuery) { q.Limit = 1 }, true},
		{"no record", func(q *APIQuery) { q.Limit = 0 }, false},
		{"1001 records", func(q *APIQuery) { q.Limit = APIMaxLimit + 1 }, false},
		{"no bound", func(q *APIQuery) { q.Bound = 0 }, false},
		{"a cursor at the floor", func(q *APIQuery) { q.After = at(APIFloor(q.From)) }, true},
		{"a cursor the day before the floor", func(q *APIQuery) { q.After = at(APIFloor(q.From).AddDays(-1)) }, false},
		{"a cursor on the last day", func(q *APIQuery) { q.After = at(q.To) }, true},
		{"a cursor the day after", func(q *APIQuery) { q.After = at(q.To.AddDays(1)) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := ok
			c.edit(&q)
			err := q.check()
			if (err == nil) != c.valid {
				t.Errorf("%v, want valid %v", err, c.valid)
			}
			if err != nil && !errors.Is(err, ErrAPIRange) && !errors.Is(err, ErrAPIUnbounded) {
				t.Errorf("%v is neither the range's nor the bound's refusal", err)
			}
		})
	}
	if n := (workweek.Range{From: APIFloor(from), Through: from}).Days(); n != 366 {
		t.Errorf("the floor reaches %d days back, want a 366-day record's", n)
	}
}
