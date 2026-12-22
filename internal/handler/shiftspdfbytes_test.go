package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/atknatk/tappa/internal/domain/shifts"
)

// shiftsPDFPins are the Shifts PDF's bytes as sha256, pinned BEFORE M17-36's first commit moved the table layout and
// the faces into internal/pdf (card choice 1): the move is only a move when the three files are the bytes they were.
// Three fixtures cover what moved: the week with totals (the Daily Total row, the fills), the share copy over every
// label (the label styles, the wider day columns) and 60 people (the pages, the page label, the header per page).
// A deliberate change to the drawing updates the pins in its own commit and says why.
var shiftsPDFPins = map[string]string{
	"totals":    "9fef29eb9a1363fcf973aea667606d6580e26c3c6915d9e80605d1a59d5a8aa7",
	"share":     "726f78b8d4ef6f15e6eb599a5cb375f68be5bd00bba307dc07ee574bbe3fec82",
	"two pages": "ccae001180e8c6831a279576fa468878db25427ad49527497d1ffa4ec12acb6c",
}

func TestShiftsPDF_TheMoveKeepsTheBytes(t *testing.T) {
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatal(err)
	}
	long := gridWeek()
	base := long.People[0]
	long.People = nil
	for i := range 60 {
		p := base
		p.Name = fmt.Sprintf("Person %02d", i)
		long.People = append(long.People, p)
	}
	for name, c := range map[string]struct {
		grid shifts.Grid
		v    scheduleVariant
	}{
		"totals":    {gridWeek(), scheduleWithTotals},
		"share":     {leaveWeek(), scheduleShare},
		"two pages": {long, scheduleWithTotals},
	} {
		b, err := schedulePDF(faces, c.grid, c.v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != shiftsPDFPins[name] {
			t.Errorf("%s: sha256 %s, pinned %s", name, got, shiftsPDFPins[name])
		}
	}
}
