package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
)

func mrStr(s string) *string { return &s }

// TestManualStatus_FromItsThreeFacts is M17-53 choice 2: the status is the record's verdict, its one review's outcome and
// whether it is voided -- voided over everything, and a shape the manual writers cannot produce refused, never "counted".
func TestManualStatus_FromItsThreeFacts(t *testing.T) {
	tests := []struct {
		name    string
		verdict string
		review  *string
		voided  bool
		want    ManualRecordStatus
		wantErr bool
	}{
		{name: "ok is counted", verdict: "ok", want: ManualCounted},
		{name: "flag with no decision is awaiting", verdict: "flag", want: ManualAwaiting},
		{name: "flag approved is counted", verdict: "flag", review: mrStr("approved"), want: ManualCounted},
		{name: "flag rejected is rejected", verdict: "flag", review: mrStr("rejected"), want: ManualRejected},
		{name: "voided ok is voided", verdict: "ok", voided: true, want: ManualVoided},
		{name: "voided over an approval", verdict: "flag", review: mrStr("approved"), voided: true, want: ManualVoided},
		{name: "voided over an open flag", verdict: "flag", voided: true, want: ManualVoided},
		{name: "reject is no manual verdict", verdict: "reject", wantErr: true},
		{name: "ignored is no manual verdict", verdict: "ignored", wantErr: true},
		{name: "an unknown review outcome", verdict: "flag", review: mrStr("maybe"), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := manualStatus(tc.verdict, tc.review, tc.voided)
			if tc.wantErr {
				if !errors.Is(err, ErrManualRecordShape) {
					t.Fatalf("manualStatus = %q, %v; want ErrManualRecordShape", got, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("manualStatus = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestManualRecordOf_NamesAPeersVenueByTheHoldingAnswer is M17-53 choice 3: an own venue is named by its own row; a
// peer's venue by holding_site_locations' answer, with no company; once the membership has ended the function answers
// nothing and the location keeps its id with no name.
func TestManualRecordOf_NamesAPeersVenueByTheHoldingAnswer(t *testing.T) {
	emp, own, peer, peerTenant := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	in := "in"
	base := store.ListManualRecordsPageRow{ID: uuid.New(), EmployeeID: &emp, Type: &in, Verdict: "ok",
		OccurredAt: time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC), CreatedAt: time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)}
	sites := map[uuid.UUID]db.HoldingSiteLocation{peer: {SiteTenantID: peerTenant, LocationID: peer, Name: "Peer venue", ExternalRef: mrStr("peer-ref")}}

	tests := []struct {
		name     string
		row      func() store.ListManualRecordsPageRow
		sites    map[uuid.UUID]db.HoldingSiteLocation
		wantID   uuid.UUID
		wantName *string
		wantRef  *string
		wantPeer bool
	}{
		{name: "own venue", row: func() store.ListManualRecordsPageRow {
			r := base
			r.LocationID, r.LocationName, r.LocationExternalRef = &own, mrStr("Own venue"), mrStr("own-ref")
			return r
		}, sites: sites, wantID: own, wantName: mrStr("Own venue"), wantRef: mrStr("own-ref")},
		{name: "peer venue in a live membership", row: func() store.ListManualRecordsPageRow {
			r := base
			r.SiteTenantID, r.SiteLocationID = &peerTenant, &peer
			return r
		}, sites: sites, wantID: peer, wantName: mrStr("Peer venue"), wantRef: mrStr("peer-ref"), wantPeer: true},
		{name: "peer venue after the membership ended", row: func() store.ListManualRecordsPageRow {
			r := base
			r.SiteTenantID, r.SiteLocationID = &peerTenant, &peer
			return r
		}, sites: map[uuid.UUID]db.HoldingSiteLocation{}, wantID: peer, wantPeer: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec, err := manualRecordOf(tc.row(), tc.sites)
			if err != nil {
				t.Fatal(err)
			}
			l := rec.Location
			if l.ID == nil || *l.ID != tc.wantID || l.AtPeer != tc.wantPeer {
				t.Fatalf("location = %+v; want id %v, at peer %v", l, tc.wantID, tc.wantPeer)
			}
			if !mrSame(l.Name, tc.wantName) || !mrSame(l.ExternalRef, tc.wantRef) {
				t.Fatalf("location name %v ref %v; want %v %v", mrShow(l.Name), mrShow(l.ExternalRef), mrShow(tc.wantName), mrShow(tc.wantRef))
			}
			if rec.Employee.ID != emp || rec.Direction != "in" || rec.Status != ManualCounted {
				t.Fatalf("record = %+v", rec)
			}
		})
	}
}

func mrSame(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func mrShow(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// mrCountingDB counts the transactions the reader opens; none opens one in these tests.
type mrCountingDB struct{ opened int }

func (d *mrCountingDB) WithTenant(context.Context, uuid.UUID, db.TxFunc) error {
	d.opened++
	return errors.New("no database in this test")
}

type mrOpenSwitch struct{}

func (mrOpenSwitch) OpenedFrom(context.Context, pgx.Tx, uuid.UUID) (time.Time, bool, error) {
	return time.Time{}, true, nil
}

// TestManualRecords_RefusesBeforeOpeningATransaction is M17-53 choice 4 and the read's arguments: with no switch wired
// the read is closed (never an empty page), and a page of no records or a read with no bound is refused -- none of them
// opens a transaction. CONTROL: a wired switch and a good query reach the database.
func TestManualRecords_RefusesBeforeOpeningATransaction(t *testing.T) {
	day := Date{Year: 2026, Month: time.November, Day: 10}
	good := ManualRecordsQuery{From: day, To: day, Limit: 10, Bound: time.Second}
	tests := []struct {
		name    string
		wire    bool
		q       func() ManualRecordsQuery
		wantErr error
	}{
		{name: "no switch wired", q: func() ManualRecordsQuery { return good }, wantErr: ErrManualRecordsClosed},
		{name: "no bound", wire: true, q: func() ManualRecordsQuery { q := good; q.Bound = 0; return q }, wantErr: ErrManualRecordsUnbounded},
		{name: "a page of zero", wire: true, q: func() ManualRecordsQuery { q := good; q.Limit = 0; return q }},
		{name: "a page above the most", wire: true, q: func() ManualRecordsQuery { q := good; q.Limit = ManualRecordsMaxLimit + 1; return q }},
		{name: "a page that would wrap int32", wire: true, q: func() ManualRecordsQuery { q := good; q.Limit = 1 << 32; return q }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := &mrCountingDB{}
			r, err := NewReader(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wire {
				r.UseCorrectionsSwitch(mrOpenSwitch{})
			}
			_, err = r.ManualRecords(context.Background(), uuid.New(), tc.q())
			if err == nil {
				t.Fatal("the read was not refused")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v; want %v", err, tc.wantErr)
			}
			if data.opened != 0 {
				t.Fatalf("a refused read opened %d transactions", data.opened)
			}
		})
	}
	t.Run("CONTROL: a wired switch and a good query reach the database", func(t *testing.T) {
		data := &mrCountingDB{}
		r, err := NewReader(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.UseCorrectionsSwitch(mrOpenSwitch{})
		if _, err := r.ManualRecords(context.Background(), uuid.New(), good); err == nil || data.opened != 1 {
			t.Fatalf("err %v, opened %d; want the database's error and one transaction", err, data.opened)
		}
	})
}
