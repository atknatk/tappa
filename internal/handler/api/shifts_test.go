package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
)

// failingShifts is a reader whose read fails -- the RMS mark or the rows unreadable (S7).
type failingShifts struct{}

func (failingShifts) Shifts(context.Context, uuid.UUID, ledger.ShiftsQuery) (ledger.ShiftsPage, error) {
	return ledger.ShiftsPage{}, errors.New("ledger: shifts: read the RMS mark: the database is gone")
}

// TestShifts_TheCursorRoundTrips: a cursor the handler writes is the one it reads, the day, the minute and the id
// included, and its parts are the card's widths (choice 7).
func TestShifts_TheCursorRoundTrips(t *testing.T) {
	t.Parallel()
	c := ledger.ShiftsCursor{WorkDate: ledger.Date{Year: 2026, Month: time.November, Day: 2}, Start: 22*60 + 30, ID: uuid.New()}
	bind := shiftsBinding(uuid.New(), c.WorkDate, c.WorkDate, uuid.Nil)
	v := formatShiftsCursor(c, bind)
	parts := strings.Split(strings.TrimPrefix(v, shiftsCursorPrefix), "_")
	if !strings.HasPrefix(v, shiftsCursorPrefix) || len(parts) != 4 || parts[0] != "20261102" || parts[1] != "1350" || len(parts[2]) != 32 || len(parts[3]) != 16 {
		t.Fatalf("the cursor %q", v)
	}
	got, gotBind, ok := parseShiftsCursor(v)
	if !ok || got != c || gotBind != bind {
		t.Fatalf("parse(%q) = %+v %q %v, want %+v %q", v, got, gotBind, ok, c, bind)
	}
	for _, bad := range []string{"", "shc_", v + "_", "SHC_" + strings.TrimPrefix(v, shiftsCursorPrefix),
		shiftsCursorPrefix + "2026110_1350_" + parts[2] + "_" + parts[3], shiftsCursorPrefix + "20261102_+350_" + parts[2] + "_" + parts[3],
		shiftsCursorPrefix + "20261102_1440_" + parts[2] + "_" + parts[3], shiftsCursorPrefix + "20260229_1350_" + parts[2] + "_" + parts[3],
		shiftsCursorPrefix + "20261102_1350_" + parts[2] + "_" + strings.ToUpper(parts[3]) + "X"} {
		if _, _, ok := parseShiftsCursor(bad); ok {
			t.Errorf("parse(%q) is accepted", bad)
		}
	}
}

// TestShifts_AnUnreadableReadIs503 (S7): the mark or the rows unreadable is 503 unavailable, never a page that guesses
// `authoritative`; the log carries the class, not the location value or the cursor.
func TestShifts_AnUnreadableReadIs503(t *testing.T) {
	t.Parallel()
	r := newRig(t, known(uuid.New(), uuid.New()), func(c *Config) { c.Shifts = failingShifts{} })
	rec := r.do("GET", "/v1/shifts?from=2026-11-02&to=2026-11-08&location=SECRET-REF", "Bearer "+liveKey(t), "", nil)
	if rec.Code != http.StatusServiceUnavailable || problemOf(t, rec).Code != CodeUnavailable {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if out := r.logs.String(); strings.Contains(out, "SECRET-REF") || !strings.Contains(out, `"class":"database"`) {
		t.Errorf("the log line (want class database, no location): %s", out)
	}
}

// brokenShifts answers a page that breaks the reader's contract: no zone, or more rows with no next cursor.
type brokenShifts struct{ page ledger.ShiftsPage }

func (b brokenShifts) Shifts(context.Context, uuid.UUID, ledger.ShiftsQuery) (ledger.ShiftsPage, error) {
	return b.page, nil
}

// TestShifts_APageWithoutItsZoneOrCursorIs503 (choice 10.7, never a guess): a page without its zone is not answered in
// UTC, and a page that says there is more without saying where it continues is not answered as the last one -- both are
// 503 unavailable, logged by the class page_incomplete. CONTROL: the same page whole is 200.
func TestShifts_APageWithoutItsZoneOrCursorIs503(t *testing.T) {
	t.Parallel()
	next := &ledger.ShiftsCursor{WorkDate: ledger.Date{Year: 2026, Month: time.November, Day: 2}, ID: uuid.New()}
	for _, c := range []struct {
		name string
		page ledger.ShiftsPage
		want int
	}{
		{"CONTROL: the page whole", ledger.ShiftsPage{Authoritative: true, Zone: time.UTC, HasMore: true, Next: next}, http.StatusOK},
		{"no zone", ledger.ShiftsPage{Authoritative: true}, http.StatusServiceUnavailable},
		{"more without a cursor", ledger.ShiftsPage{Authoritative: true, Zone: time.UTC, HasMore: true}, http.StatusServiceUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, known(uuid.New(), uuid.New()), func(cfg *Config) { cfg.Shifts = brokenShifts{page: c.page} })
			rec := r.do("GET", "/v1/shifts?from=2026-11-02&to=2026-11-08", "Bearer "+liveKey(t), "", nil)
			if rec.Code != c.want {
				t.Fatalf("%d %s, want %d", rec.Code, rec.Body.String(), c.want)
			}
			if c.want == http.StatusOK {
				return
			}
			if problemOf(t, rec).Code != CodeUnavailable || strings.Contains(rec.Body.String(), "timeZone") {
				t.Errorf("the answer: %s", rec.Body.String())
			}
			if out := r.logs.String(); !strings.Contains(out, `"class":"page_incomplete"`) {
				t.Errorf("the log line: %s", out)
			}
		})
	}
}

// TestShifts_TheParameterRule (choice 10.4): the timesheet's rule with location -- each name once, nothing else, the
// range 1..31 days -- refused before the reader is asked.
func TestShifts_TheParameterRule(t *testing.T) {
	t.Parallel()
	r := newRig(t, known(uuid.New(), uuid.New()), func(c *Config) { c.Shifts = failingShifts{} })
	key := "Bearer " + liveKey(t)
	for _, q := range []string{
		"", "from=2026-11-02", "to=2026-11-08", "from=2026-11-08&to=2026-11-02", "from=2026-11-01&to=2026-12-02",
		"from=2026-11-02&to=2026-11-31", "from=2026-11-02&to=2026-11-08&from=2026-11-02", "from=2026-11-02&to=2026-11-08&page=2",
		"from=2026-11-02&to=2026-11-08&limit=0", "from=2026-11-02&to=2026-11-08&limit=1001", "from=2026-11-02&to=2026-11-08&location=",
		"from=2026-11-02&to=2026-11-08&cursor=", "from=2026-11-02&to=2026-11-08&%zz",
	} {
		rec := r.do("GET", "/v1/shifts?"+q, key, "", nil)
		if rec.Code != http.StatusBadRequest || problemOf(t, rec).Code != CodeInvalidRequest {
			t.Errorf("%q: %d %s", q, rec.Code, rec.Body.String())
		}
	}
	// 31 days is the bound, inclusive: past the parameters, the (failing) reader is asked.
	if rec := r.do("GET", "/v1/shifts?from=2026-11-01&to=2026-12-01", key, "", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("31 days: %d %s", rec.Code, rec.Body.String())
	}
}
