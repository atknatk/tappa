package api

// manualrecords_db_test.go -- GET /v1/manual-records over the REAL chain, the shipped switch and the database (M17-53,
// acceptance 4 and 5, the card's "OAuth own_only" and "switch closed / open / closed / reopened" tests): what an
// OAuth token, the employer's key and the site's key each list when a record sits at a holding peer's venue, and what
// the operator's switch lets through as it is opened, closed and opened again. The ledger's manualrecords_db_test.go
// proves the read with the switch and own_only handed in; this file proves the surface hands them in.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/oauth"
)

// openManualRecords opens b's switch from a closed one the way the operator's two op_* leave it: the RMS connection
// first, the feed's corrections from the database's clock (00166's CHECK needs the first for the second). The writer is
// this fixture's SQL, not op_set_feed_corrections: on an open switch the operator keeps the instant, this moves it. Both
// marks are cleared when the test ends -- 00166's Down refuses over a mark, as every test of this package that sets one
// leaves none behind.
func (w *punchWorld) openManualRecords(b punchBiz) {
	w.r.t.Helper()
	t := w.r.t
	t.Cleanup(func() {
		if _, err := w.r.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, b.id); err != nil {
			t.Errorf("cleanup the switch: %v", err)
		}
	})
	w.exec(`UPDATE tenants SET rms_connected_at = coalesce(rms_connected_at, clock_timestamp()), feed_corrections_from = clock_timestamp() WHERE id = $1`, b.id)
}

// closeManualRecords is op_set_feed_corrections off: the switch's instant is gone.
func (w *punchWorld) closeManualRecords(b punchBiz) {
	w.r.t.Helper()
	w.exec(`UPDATE tenants SET feed_corrections_from = NULL WHERE id = $1`, b.id)
}

// manualRecordsGet is one GET of the range around today (a day each side, so the business's zone cannot move a record
// written a few minutes ago out of it).
func (w *punchWorld) manualRecordsGet(raw string) *httptest.ResponseRecorder {
	w.r.t.Helper()
	now := time.Now().UTC()
	path := "/v1/manual-records?from=" + now.AddDate(0, 0, -1).Format(time.DateOnly) + "&to=" + now.AddDate(0, 0, 1).Format(time.DateOnly)
	return w.r.do(http.MethodGet, path, raw, "")
}

// manualRecordsListed is the records raw lists, by id, from a page decoded under the contract's keys alone.
func (w *punchWorld) manualRecordsListed(raw string) map[string]manualRecordBody {
	w.r.t.Helper()
	rec := w.manualRecordsGet(raw)
	if rec.Code != http.StatusOK {
		w.r.t.Fatalf("GET /v1/manual-records: %d %s", rec.Code, rec.Body.String())
	}
	var p manualRecordsPage
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		w.r.t.Fatalf("the answer %q is not a page of manual records: %v", rec.Body.String(), err)
	}
	if p.HasMore || p.NextCursor != nil {
		w.r.t.Fatalf("one page holds the test's records, yet hasMore %v nextCursor %v", p.HasMore, p.NextCursor)
	}
	out := make(map[string]manualRecordBody, len(p.Data))
	for _, m := range p.Data {
		out[m.ID] = m
	}
	return out
}

func manualRecordIDs(m map[string]manualRecordBody) []string {
	out := make([]string, 0, len(m))
	for id := range m {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func sortedPunchIDs(ids ...uuid.UUID) []string {
	out := pchs(ids...)
	slices.Sort(out)
	return out
}

// TestManualRecordsAPI_APeerVenueRecordNeverLeavesThroughAToken (acceptance 4, OA-4; ADR 0047 §8.5): KF and KM are
// holding peers, both switches open. KF's owner enters a manual record at KF's own venue and one at KM's venue; KM's
// owner one at KM's own. KF's OAuth token with manual-records:read lists KF's own record alone -- the handler hands the
// token's own_only to the read, and nothing else keeps the peer's venue (its name, its reference) off the token's
// answer. KF's API key lists both, the peer's under KM's venue name (CONTROL: the record is there to be left out). KM's
// key lists KM's own record alone: the site never sees the employer's record at its venue (the card leaves the site's
// reading of a peer's staff out of scope).
func TestManualRecordsAPI_APeerVenueRecordNeverLeavesThroughAToken(t *testing.T) {
	w := newPunchWorld(t)
	w.openManualRecords(w.kf)
	w.openManualRecords(w.km)
	kfOwn := w.write(punchRow{employer: w.kf, verdict: "ok", channel: "manual", kind: "in", ago: 3 * time.Minute})
	kfAtKM := w.write(punchRow{employer: w.kf, site: &w.km, verdict: "ok", channel: "manual", kind: "out", ago: 2 * time.Minute})
	kmOwn := w.write(punchRow{employer: w.km, verdict: "ok", channel: "manual", kind: "in", ago: time.Minute})
	read := []string{oauth.ScopeManualRecordsRead}
	c := w.r.seedPendingGrant(w.kf.id, w.kf.admin, w.r.app(read), read...) // its sentence waits for the USER

	if got, want := manualRecordIDs(w.manualRecordsListed(c.raw)), sortedPunchIDs(kfOwn); !slices.Equal(got, want) {
		t.Errorf("KF's token lists %v; want KF's own record alone %v", got, want)
	}
	if body := w.manualRecordsGet(c.raw).Body.String(); strings.Contains(body, w.km.code+" Venue") || strings.Contains(body, w.km.code+"-LOC") {
		t.Errorf("KF's token answer names KM's venue: %s", body)
	}

	key := w.manualRecordsListed(w.kf.raw)
	if got, want := manualRecordIDs(key), sortedPunchIDs(kfOwn, kfAtKM); !slices.Equal(got, want) {
		t.Fatalf("CONTROL: KF's key lists %v; want KF's two records %v", got, want)
	}
	if l := key[pch(kfAtKM)].Location; l.Name == nil || *l.Name != w.km.code+" Venue" {
		t.Errorf("CONTROL: KF's key names the peer record's venue %+v; want %q", l, w.km.code+" Venue")
	}

	if got, want := manualRecordIDs(w.manualRecordsListed(w.km.raw)), sortedPunchIDs(kmOwn); !slices.Equal(got, want) {
		t.Errorf("KM's key lists %v; want KM's own record alone %v (KF's record at KM's venue is KF's)", got, want)
	}
}

// TestManualRecordsAPI_TheSwitchClosedOpenedClosedAndReopened (acceptance 5, the switch's real column read through the
// shipped chain; its writer is the fixture's SQL, op_set_feed_corrections is internal/db's): before the operator opens it the route is 404 -- not an empty page; opened, the record entered after is
// listed; closed, 404 again; opened again, the switch's instant is the new one, so the first window's record and the
// one entered while it was closed are no longer listed and only the record entered after the reopening is (the card:
// closing and reopening moves _from to the new instant).
func TestManualRecordsAPI_TheSwitchClosedOpenedClosedAndReopened(t *testing.T) {
	w := newPunchWorld(t)
	notFound := func(when string) {
		t.Helper()
		rec := w.manualRecordsGet(w.kf.raw)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s; want the closed switch's 404", when, rec.Code, rec.Body.String())
		}
		if p := problemOf(t, rec); p.Code != CodeNotFound || p.Message != problemManualRecordsClosed.Message {
			t.Fatalf("%s: %s is not the closed switch's problem", when, rec.Body.String())
		}
	}
	notFound("never opened")
	beforeOpen := w.write(punchRow{employer: w.kf, verdict: "ok", channel: "manual", kind: "in", ago: 4 * time.Minute})

	w.openManualRecords(w.kf)
	first := w.write(punchRow{employer: w.kf, verdict: "ok", channel: "manual", kind: "out", ago: 3 * time.Minute})
	if got, want := manualRecordIDs(w.manualRecordsListed(w.kf.raw)), sortedPunchIDs(first); !slices.Equal(got, want) {
		t.Fatalf("opened: %v; want the record entered after the opening alone %v (not %v)", got, want, pch(beforeOpen))
	}

	w.closeManualRecords(w.kf)
	notFound("closed")
	whileClosed := w.write(punchRow{employer: w.kf, verdict: "ok", channel: "manual", kind: "in", ago: 2 * time.Minute})

	w.openManualRecords(w.kf)
	again := w.write(punchRow{employer: w.kf, verdict: "ok", channel: "manual", kind: "out", ago: time.Minute})
	if got, want := manualRecordIDs(w.manualRecordsListed(w.kf.raw)), sortedPunchIDs(again); !slices.Equal(got, want) {
		t.Fatalf("reopened: %v; want the record entered after the reopening alone %v (not %v, %v)", got, want, pch(first), pch(whileClosed))
	}
}
