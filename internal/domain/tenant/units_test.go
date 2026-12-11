package tenant

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestResolveUnits_TheLatestStartThenTheNewestRowThenTheLargestID is the resolver's rule over rows already
// read (M17-08 = workweek.Resolve, per employee): of the rows in force on the day, the latest start; on the
// same start the newest created_at, then the largest id (byte order -- PostgreSQL's for uuid). A day before
// a person's first row leaves them out; the answer does not depend on the order of the rows.
func TestResolveUnits_TheLatestStartThenTheNewestRowThenTheLargestID(t *testing.T) {
	d := func(s string) workweek.Date {
		v, err := workweek.ParseDate(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	t0 := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	p, q := uuid.New(), uuid.New()
	low := uuid.MustParse("10000000-0000-4000-8000-000000000000")
	high := uuid.MustParse("f0000000-0000-4000-8000-000000000000")
	venueA, venueB, venueC, venueD := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	rows := []UnitAssignment{
		{ID: uuid.New(), EmployeeID: p, Unit: Unit{LocationID: venueA}, EffectiveFrom: d("2026-06-01"), CreatedAt: t0},
		{ID: uuid.New(), EmployeeID: p, Unit: Unit{LocationID: venueB}, EffectiveFrom: d("2026-06-29"), CreatedAt: t0.Add(time.Hour)},
		// Same start, newer: wins over venueB.
		{ID: low, EmployeeID: p, Unit: Unit{LocationID: venueC}, EffectiveFrom: d("2026-06-29"), CreatedAt: t0.Add(2 * time.Hour)},
		// Same start, same instant, larger id: wins over venueC.
		{ID: high, EmployeeID: p, Unit: Unit{LocationID: venueD}, EffectiveFrom: d("2026-06-29"), CreatedAt: t0.Add(2 * time.Hour)},
		{ID: uuid.New(), EmployeeID: q, Unit: Unit{LocationID: venueA}, EffectiveFrom: d("2026-07-06"), CreatedAt: t0},
	}
	for _, c := range []struct {
		name    string
		day     string
		p, q    uuid.UUID // the venue expected; uuid.Nil = absent
		shuffle bool
	}{
		{"before p's first row", "2026-05-31", uuid.Nil, uuid.Nil, false},
		{"p's first Monday", "2026-06-01", venueA, uuid.Nil, false},
		{"the Sunday before the move", "2026-06-28", venueA, uuid.Nil, false},
		{"the move's Monday: newest, then the largest id", "2026-06-29", venueD, uuid.Nil, false},
		{"a month's last day (June)", "2026-06-30", venueD, uuid.Nil, false},
		{"q from its Monday", "2026-07-06", venueD, venueA, false},
		{"the order of the rows does not matter", "2026-06-29", venueD, uuid.Nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := append([]UnitAssignment(nil), rows...)
			if c.shuffle {
				r := rand.New(rand.NewPCG(1, 2))
				for i := 0; i < 20; i++ {
					r.Shuffle(len(in), func(i, j int) { in[i], in[j] = in[j], in[i] })
					got := ResolveUnits(in, d(c.day))
					if got[p].LocationID != c.p {
						t.Fatalf("shuffle %d: p is in %s, want %s", i, got[p].LocationID, c.p)
					}
				}
				return
			}
			got := ResolveUnits(in, d(c.day))
			for _, who := range []struct {
				id   uuid.UUID
				want uuid.UUID
			}{{p, c.p}, {q, c.q}} {
				r, ok := got[who.id]
				switch {
				case who.want == uuid.Nil && ok:
					t.Errorf("%s is in %s, want absent", who.id, r.LocationID)
				case who.want != uuid.Nil && (!ok || r.LocationID != who.want):
					t.Errorf("%s is in %s (present %v), want %s", who.id, r.LocationID, ok, who.want)
				}
			}
		})
	}
}

// TestUnit_KeyIsTheDepartmentElseTheVenue: a unit is the department's when there is one, else the venue's.
func TestUnit_KeyIsTheDepartmentElseTheVenue(t *testing.T) {
	venue, dept := uuid.New(), uuid.New()
	if got := (Unit{LocationID: venue}).Key(); got != venue {
		t.Errorf("a venue unit's key = %s, want the venue %s", got, venue)
	}
	if got := (Unit{LocationID: venue, DepartmentID: &dept}).Key(); got != dept {
		t.Errorf("a department unit's key = %s, want the department %s", got, dept)
	}
}

// TestSameUnit_ThePairAndNoVenue: the same pair is the same unit; another department of the same venue, or
// the venue without its department, is not; no venue is no unit -- equal only to no venue.
func TestSameUnit_ThePairAndNoVenue(t *testing.T) {
	v1, v2, d1, d2 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, c := range []struct {
		name                   string
		aLoc, aDep, bLoc, bDep *uuid.UUID
		want                   bool
	}{
		{"the same venue", &v1, nil, &v1, nil, true},
		{"the same venue and department", &v1, &d1, &v1, &d1, true},
		{"another venue", &v1, nil, &v2, nil, false},
		{"another department", &v1, &d1, &v1, &d2, false},
		{"the venue without its department", &v1, &d1, &v1, nil, false},
		{"no venue to a venue", nil, nil, &v1, nil, false},
		{"a venue to no venue", &v1, nil, nil, nil, false},
		{"no venue either side", nil, nil, nil, nil, true},
	} {
		if got := sameUnit(c.aLoc, c.aDep, c.bLoc, c.bDep); got != c.want {
			t.Errorf("%s: sameUnit = %v, want %v", c.name, got, c.want)
		}
	}
}
