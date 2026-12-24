package tenant

// voiddirection_db_test.go -- M17-52 (Q109 (a), user decision 2026-12-22) on the tap screen's predicted direction:
// TapPage's open check-in is GetLastOpenTransaction's, so a voided record is not in the chain the button names. The
// card's two named examples, each run with the void and without it (the run without it is today's prediction); the
// engine is unchanged -- the prediction is tap.PredictDirection over whichever entry the read returns.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/test/fixtures"
)

// TestTapPageDB_AVoidedRecordIsNotInThePredictionsChain: (1) a voided check-in 20 minutes old -- "Clock in" (without
// the void, "Clock out"); (2) a check-in 8 hours old and a voided checkout 5 hours old -- "Clock out" (without the
// void, "Clock in").
func TestTapPageDB_AVoidedRecordIsNotInThePredictionsChain(t *testing.T) {
	ctx := context.Background()
	type row struct {
		typ string
		ago time.Duration
	}
	cases := []struct {
		name          string
		rows          []row
		voided, plain tap.Type
	}{
		{"(1) a voided check-in", []row{{"in", 20 * time.Minute}}, tap.TypeIn, tap.TypeOut},
		{"(2) a check-in and a voided checkout", []row{{"in", 8 * time.Hour}, {"out", 5 * time.Hour}},
			tap.TypeOut, tap.TypeIn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, void := range []bool{true, false} {
				f := newPredictionFixture(t, fixtures.BusinessDaySwitchOn())
				now := time.Now().UTC().Truncate(time.Microsecond)
				f.dir.clock = func() time.Time { return now }
				var last uuid.UUID
				writer := uuid.New()
				if err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
					for _, r := range tc.rows {
						at := now.Add(-r.ago)
						if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, created_at, verdict, channel, type, practice)
						                            VALUES ($1, $2, $3, $4, $4, 'ok', 'nfc', $5, false) RETURNING id`,
							f.tenantID, f.employeeID, f.locationID, at, r.typ).Scan(&last); err != nil {
							return err
						}
					}
					if !void {
						return nil
					}
					if _, err := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
					                           VALUES ($1, $2, 'M17-52 Owner', $3, $4, 'owner')`,
						writer, f.tenantID, "m1752-"+writer.String()[:12]+"@example.test", fixtures.UnusablePasswordHash); err != nil {
						return err
					}
					_, err := tx.Exec(ctx, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'M17-52', $3)`,
						f.tenantID, last, writer)
					return err
				}); err != nil {
					t.Fatalf("void %v: the scene: %v", void, err)
				}
				facts, err := f.dir.TapPage(ctx, f.tenantID, f.employeeID, f.locationID, true)
				if err != nil {
					t.Fatalf("void %v: %v", void, err)
				}
				want := tc.plain
				if void {
					want = tc.voided
				}
				if facts.Prediction == nil || facts.Prediction.Direction != want {
					t.Errorf("void %v: %+v, want %s", void, facts.Prediction, want)
				}
				// M17-52 Kabul ("Varlık ... iptal edilmiş in'i açık saymıyor"): the app's presence is the open check-in
				// the next tap would close -- none after a voided check-in, the unvoided one otherwise.
				home, err := f.dir.AppHome(ctx, f.tenantID, f.employeeID)
				if err != nil {
					t.Fatalf("void %v: the app home: %v", void, err)
				}
				switch since := now.Add(-tc.rows[0].ago); {
				case want == tap.TypeOut && (home.Presence == nil || !home.Presence.InSince.Equal(since)):
					t.Errorf("void %v: presence %+v, want the check-in of %v", void, home.Presence, since)
				case want == tap.TypeIn && home.Presence != nil:
					t.Errorf("void %v: presence %+v, want none (no open check-in)", void, home.Presence)
				}
			}
		})
	}
}
