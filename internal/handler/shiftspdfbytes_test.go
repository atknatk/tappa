package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/shifts"
)

// shiftsPDFPins are the Shifts PDF's bytes as sha256, pinned BEFORE M17-36's first commit moved the table layout and
// the faces into internal/pdf (card choice 1): the move is only a move when the three files are the bytes they were.
// Three fixtures cover what moved: the week with totals (the Daily Total row, the fills), the share copy over every
// label (the label styles, the wider day columns) and 60 people (the pages, the page label, the header per page).
// A deliberate change to the drawing updates the pins in its own commit and says why.
//
// The bytes are the toolchain's too (measured at the pin's own commit a8723d79: go1.27 writes other bytes than go1.26,
// and go1.26.2 and go1.26.12 write the same), so the pins are keyed by the Go minor version: go1.26 is go.mod's and
// CI's, go1.27 is the one a local default toolchain may be. Any other minor version fails until its bytes are
// measured at a8723d79 and added -- a pin that skipped would be green on a toolchain nobody measured.
var shiftsPDFPins = map[string]map[string]string{
	"go1.26": {
		"totals":    "5aed4846c896cc06186c783b223b31311256a9309bfcf5ac28a198cdc65d987e",
		"share":     "8836476ff850146fae1e43e02c24a1796a509cec692711b33e07d97cbcca9249",
		"two pages": "a2ea64d15e74eefc52777a968dd65042059436d0a9a1813c3ad0176cb1ef167f",
	},
	"go1.27": {
		"totals":    "9fef29eb9a1363fcf973aea667606d6580e26c3c6915d9e80605d1a59d5a8aa7",
		"share":     "726f78b8d4ef6f15e6eb599a5cb375f68be5bd00bba307dc07ee574bbe3fec82",
		"two pages": "ccae001180e8c6831a279576fa468878db25427ad49527497d1ffa4ec12acb6c",
	},
}

// goMinor is runtime.Version()'s "goX.Y": "go1.26.12" -> "go1.26".
func goMinor(v string) string {
	if parts := strings.SplitN(v, ".", 3); len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return v
}

func TestShiftsPDF_TheMoveKeepsTheBytes(t *testing.T) {
	pins, ok := shiftsPDFPins[goMinor(runtime.Version())]
	if !ok {
		t.Fatalf("no Shifts PDF pins for %s: measure them at a8723d79 on this toolchain and add them", runtime.Version())
	}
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
		if got := hex.EncodeToString(sum[:]); got != pins[name] {
			t.Errorf("%s: sha256 %s, pinned %s (%s)", name, got, pins[name], runtime.Version())
		}
	}
}
