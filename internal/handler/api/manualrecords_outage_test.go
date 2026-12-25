package api

// manualrecords_outage_test.go -- guide §9.5's "Three edges of the read" bound to the surface: a read the domain cannot
// complete is the whole read's 503 unavailable, never a page that leaves a record out and never the closed switch's 404.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/oauth"
)

// failingManual is an opened business whose read ends in err (nil: an empty page).
type failingManual struct{ err error }

func (failingManual) ManualRecordsOpen(context.Context, uuid.UUID, time.Duration) (bool, error) {
	return true, nil
}

func (f failingManual) ManualRecords(context.Context, uuid.UUID, ledger.ManualRecordsQuery) (ledger.ManualRecordsPage, error) {
	return ledger.ManualRecordsPage{}, f.err
}

// TestManualRecords_AReadThatCannotCompleteIsTheWholeReads503: one record whose verdict and review name no status, a
// truncated holding_site_locations answer and the statement bound's cancellation (SQLSTATE 57014, query_canceled --
// what db.BoundStatements' statement_timeout raises) each answer 503 unavailable for the whole read -- no records, no
// 404. CONTROL: the same request with no failure is 200, so the route ran.
//
// MUTANT (by reading): the handler's last case mapping these to a 200 page or to problemManualRecordsClosed -> red.
func TestManualRecords_AReadThatCannotCompleteIsTheWholeReads503(t *testing.T) {
	const path = "/v1/manual-records?from=2026-11-01&to=2026-11-30"
	get := func(t *testing.T, err error) (int, Code) {
		t.Helper()
		r := newRig(t, unknown, func(c *Config) { c.ManualRecords = failingManual{err: err} })
		r.grants.set(grantOf(oauth.ScopeManualRecordsRead))
		w := r.do(http.MethodGet, path, "Bearer "+accessToken(t), "", nil)
		if w.Code == http.StatusOK {
			return w.Code, ""
		}
		return w.Code, problemOf(t, w).Code
	}
	if code, _ := get(t, nil); code != http.StatusOK {
		t.Fatalf("CONTROL: an opened business's read with no failure: %d, want 200", code)
	}
	for name, err := range map[string]error{
		"a record without a status":            fmt.Errorf("ledger: manual records: %w", ledger.ErrManualRecordShape),
		"a truncated partner venues answer":    fmt.Errorf("ledger: manual records: %w", db.ErrHoldingSiteLocationsTruncated),
		"the statement bound's cancellation":   fmt.Errorf("ledger: manual records: %w", &pgconn.PgError{Code: "57014"}),
		"a database failure of any other kind": errors.New("ledger: manual records: the connection is gone"),
	} {
		t.Run(name, func(t *testing.T) {
			if code, problem := get(t, err); code != http.StatusServiceUnavailable || problem != CodeUnavailable {
				t.Fatalf("%d %q, want 503 %q", code, problem, CodeUnavailable)
			}
		})
	}
}
