package ledger

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestParityDays_APersonWithNoCutoffIsUnbucketed (third eye N1): two people with a day's in and out each; the map holds
// one person's cutoff. That person is computed (one day, 480 minutes); the other's two punches are Unbucketed, with no
// day -- and no error, which a nil Cutoff handed to the engine would have been (ErrBadInput for everybody).
func TestParityDays_APersonWithNoCutoffIsUnbucketed(t *testing.T) {
	day, err := workweek.ParseDate("2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	zone := time.UTC
	at := func(h int) time.Time { return workweek.StartOfDay(day, zone).Add(time.Duration(h) * time.Hour) }
	known, missing, area := uuid.New(), uuid.New(), uuid.New()
	var punches []ParityPunch
	for _, p := range []uuid.UUID{known, missing} {
		punches = append(punches,
			ParityPunch{ID: uuid.New(), EmployeeID: p, At: at(9), LocationID: area, Direction: "in", Source: "auto", Class: parity.Counted},
			ParityPunch{ID: uuid.New(), EmployeeID: p, At: at(17), LocationID: area, Direction: "out", Source: "auto", Class: parity.Counted})
	}
	fiveAM := func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }
	got, err := ParityDays(punches, map[uuid.UUID]workweek.CutoffOf{known: fiveAM}, workweek.Range{From: day, Through: day}, zone, nil)
	if err != nil {
		t.Fatalf("one person's missing cutoff failed the call: %v", err)
	}
	k := got[known]
	if len(k.Days) != 1 || k.Days[0].TotalMinutes != 480 || k.Unbucketed != 0 {
		t.Errorf("the person with a cutoff: %d day(s), %+v, %d unbucketed; want one day of 480 minutes", len(k.Days), k.Days, k.Unbucketed)
	}
	m, ok := got[missing]
	if !ok {
		t.Fatal("the person with no cutoff has no result")
	}
	if len(m.Days) != 0 || m.Unbucketed != 2 {
		t.Errorf("the person with no cutoff: %d day(s), %d unbucketed; want no day and both punches unbucketed", len(m.Days), m.Unbucketed)
	}
}
