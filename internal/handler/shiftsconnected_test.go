package handler

// shiftsconnected_test.go -- the panel's side of the connected business (M17-44b choices 5 and 15; USER 2026-12-26:
// yes): the closure's 409 and its sentence, the unreadable mark's 503, the plan log's label for an entry the
// connected system wrote, and the Shifts page note that is not published yet.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// TestShiftAnswer_TheConnectedBusiness: the closure (shifts.ErrPlanFromRMS) is 409 with its sentence; an unreadable
// mark is 503 with the unavailable sentence, wrapped as the domain wraps it, never "open". CONTROL: a refusal the
// closure did not touch keeps its own answer.
func TestShiftAnswer_TheConnectedBusiness(t *testing.T) {
	for _, c := range []struct {
		what     string
		err      error
		status   int
		sentence string
	}{
		{"the closure", shifts.ErrPlanFromRMS, http.StatusConflict, shiftSentencePlanFromConnected},
		{"the closure, wrapped", fmt.Errorf("bulk: %w", shifts.ErrPlanFromRMS), http.StatusConflict, shiftSentencePlanFromConnected},
		{"the mark unreadable", fmt.Errorf("%w: %w", shifts.ErrConnectionUnavailable, errors.New("read failed")), http.StatusServiceUnavailable, shiftSentenceUnavailable},
		{"CONTROL: the write's own slices overlap", shifts.ErrSelfOverlap, http.StatusConflict, shiftSentenceSelfOverlap},
	} {
		if status, sentence := shiftAnswer(c.err); status != c.status || sentence != c.sentence {
			t.Errorf("%s: %d %q, want %d %q", c.what, status, sentence, c.status, c.sentence)
		}
	}
	// A copy and a template's application answer through the bulk map, which hands the closure to shiftAnswer.
	for _, act := range []shiftBulkAction{bulkCopy, bulkApply} {
		if status, sentence := shiftBulkAnswer(act, shifts.ErrPlanFromRMS); status != http.StatusConflict || sentence != shiftSentencePlanFromConnected {
			t.Errorf("the bulk action %v at a connected business: %d %q", act, status, sentence)
		}
	}
	if shiftSentencePlanFromConnected != "This business takes its shift plan from its connected system." {
		t.Errorf("the closure's sentence is %q, not the USER's (2026-12-26)", shiftSentencePlanFromConnected)
	}
}

// TestShifts_TheLogLabelsTheConnectedSystem (choice 15): an entry the connected system wrote names no member and is
// drawn as "by " + tenant.ConnectedSystemLabel, M17-47's shared label. CONTROL: a member's entry beside it keeps the member's name.
func TestShifts_TheLogLabelsTheConnectedSystem(t *testing.T) {
	grid := newGrid()
	at := time.Date(2026, 6, 16, 9, 30, 0, 0, time.UTC)
	grid.entries = []shifts.LogEntry{
		{ID: uuid.New(), Kind: shifts.LogReplaceDays, Unit: "Valletta", FromConnectedSystem: true, At: at, Created: 1},
		{ID: uuid.New(), Kind: shifts.LogReplaceDays, Unit: "Valletta", Writer: "Anna Vella", At: at, Created: 1},
	}
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), grid, nil, nil)
	rec := b.do(http.MethodGet, shiftsLogHref, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the log: %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"by " + tenant.ConnectedSystemLabel, "by Anna Vella"} {
		if !strings.Contains(body, want) {
			t.Errorf("the log lacks %q", want)
		}
	}
}

// TestShiftsConnectedNote_IsUnpublished: the Shifts page's note at a connected business is USER-approved 2026-12-26 (text page), word
// for word, and not drawn yet: the card (choice 5) gives its words but not its place on the page, so no template and no
// other handler file carries it. When the card places it, the page draws it and this test changes with it. CONTROL:
// the note is the approved text and its one home is shiftwrite.go.
func TestShiftsConnectedNote_IsUnpublished(t *testing.T) {
	if shiftsConnectedNote != "Your connected system plans the shifts for this business. Leave and days off are still set here." {
		t.Fatalf("the note is %q, not the approved text", shiftsConnectedNote)
	}
	var homes []string
	for _, root := range []string{filepath.Join("..", "..", "web", "templates"), "."} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || strings.HasSuffix(path, "_test.go") || !(strings.HasSuffix(path, ".go") || strings.HasSuffix(path, ".templ")) {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), "Your connected system plans the shifts") {
				homes = append(homes, filepath.ToSlash(path))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(homes) != 1 || homes[0] != "shiftwrite.go" {
		t.Errorf("the undrawn note is in %v, want shiftwrite.go alone", homes)
	}
}
