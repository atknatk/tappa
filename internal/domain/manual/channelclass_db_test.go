package manual

// channelclass_db_test.go -- M17-50 fix round 2: the review queue's and the badge's channel class measured on
// BOTH sides, against the database (CountPendingFlagged, ListFlaggedForReview).

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/fixtures"
)

// classWorld writes, in a manual world's business, one flagged record per tap channel (nfc, qr, qr_live -- no
// writer, as the tap path writes them) and one pending manual record (a branch manager's), and returns their ids.
func classWorld(t *testing.T, w *manualWorld) (taps map[string]uuid.UUID, manual uuid.UUID) {
	t.Helper()
	var home uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `SELECT location_id FROM employees WHERE id = $1`, w.employee).Scan(&home); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 7)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	uid := strings.ToUpper(hex.EncodeToString(b))
	if err := fixtures.LoadPlaque(w.ctx, w.owner, fixtures.Plaque{UID: uid, TenantID: w.km, Wall: home}); err != nil {
		t.Fatalf("a plaque: %v", err)
	}
	taps = map[string]uuid.UUID{}
	for ch, c := range map[string]struct {
		sql  string
		args []any
	}{
		"nfc": {`INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, verdict, channel, type, sun_valid, ctr)
		         VALUES ($1, $2, $3, $4, now() - interval '5 hours', 'flag', 'nfc', 'in', true, 2) RETURNING id`, []any{w.km, w.employee, home, uid}},
		"qr": {`INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, verdict, channel, type)
		        VALUES ($1, $2, $3, $4, now() - interval '4 hours', 'flag', 'qr', 'in') RETURNING id`, []any{w.km, w.employee, home, uid}},
		"qr_live": {`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		             VALUES ($1, $2, $3, now() - interval '3 hours', 'flag', 'qr_live', 'in') RETURNING id`, []any{w.km, w.employee, home}},
	} {
		var id uuid.UUID
		if err := w.owner.QueryRow(w.ctx, c.sql, c.args...).Scan(&id); err != nil {
			t.Fatalf("a flagged %s record: %v", ch, err)
		}
		taps[ch] = id
	}
	branch := w.admin("manager", "locations", "active")
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                                   VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'out', $4, 0) RETURNING id`,
		w.km, w.employee, home, branch).Scan(&manual); err != nil {
		t.Fatalf("a pending manual record: %v", err)
	}
	return taps, manual
}

// TestQueueDB_TheChannelClassShowsEachSidesFlags (the card's "Kanal ayrımı SQL'de", both halves): a flagged nfc,
// qr and qr_live record are in the tap class's queue and its badge, and not in the manual class's; the pending
// manual record is the other way round; the both class has all four; an unknown class has none. The queue
// (ListFlaggedForReview) and the badge (CountPendingFlagged) are read separately.
func TestQueueDB_TheChannelClassShowsEachSidesFlags(t *testing.T) {
	w := newManualWorld(t)
	taps, manual := classWorld(t, w)
	reader, err := ledger.NewReader(w.rec.data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		class        ledger.ChannelClass
		tap, manualR bool
		n            int
	}{
		{ledger.ChannelsTap, true, false, 3},
		{ledger.ChannelsManual, false, true, 1},
		{ledger.ChannelsBoth, true, true, 4},
		{"", false, false, 0},
	} {
		q, err := reader.Queue(w.ctx, w.km, c.class, permission.ViewAll(), nil)
		if err != nil {
			t.Fatal(err)
		}
		in := func(id uuid.UUID) bool {
			return slices.ContainsFunc(q.Records, func(r ledger.Record) bool { return r.ID == id })
		}
		for ch, id := range taps {
			if in(id) != c.tap {
				t.Errorf("the %q queue shows the flagged %s record: %v, want %v", c.class, ch, in(id), c.tap)
			}
		}
		if in(manual) != c.manualR {
			t.Errorf("the %q queue shows the pending manual record: %v, want %v", c.class, in(manual), c.manualR)
		}
		if len(q.Records) != c.n {
			t.Errorf("the %q queue holds %d records, want %d", c.class, len(q.Records), c.n)
		}
		p, err := reader.Pending(w.ctx, w.km, c.class, permission.ViewAll())
		if err != nil {
			t.Fatal(err)
		}
		if p.N != c.n {
			t.Errorf("the %q badge counts %d, want %d", c.class, p.N, c.n)
		}
	}
}
