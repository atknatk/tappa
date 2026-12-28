package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestReports_TheParityPathSaysItsDayAndItsUnplacedRecords is M17-32 choices 7 and 8 on the report screen: a week
// read through the parity path says hours count on the business day, and a record no business day could hold is
// said with its number -- never dropped (§4.6). The chain's page carries neither sentence (its golden is
// TestHoldinglessPanels_AreByteIdenticalToTheGolden, unchanged).
func TestReports_TheParityPathSaysItsDayAndItsUnplacedRecords(t *testing.T) {
	render := func(v ReportsView) string {
		var b bytes.Buffer
		if err := AdminReports(v).Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	const day, unplaced, started = "Hours count on", "could not be placed on a business day", "A shift"
	chain := render(holdinglessReports())
	if strings.Contains(chain, day) || strings.Contains(chain, unplaced) || !strings.Contains(chain, started) {
		t.Error("the chain path's page changed its attribution sentence or says the parity's")
	}
	v := holdinglessReports()
	v.Parity, v.Unbucketed = true, 2
	got := render(v)
	if !strings.Contains(got, day) || strings.Contains(got, "counts on the day it STARTED") {
		t.Error("the parity page does not say hours count on the business day")
	}
	if !strings.Contains(got, "2 records could not be placed on a business day, so the total is incomplete.") {
		t.Error("the parity page does not say the unplaced records with their number")
	}
}
