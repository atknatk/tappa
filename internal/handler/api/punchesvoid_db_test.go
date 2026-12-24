package api

// punchesvoid_db_test.go -- GET /v1/punches answers a voided punch as its version 2 (M17-46, 00168; the guide's
// section 6.3), for the business's key and for an OAuth token of punches:read.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/oauth"
)

// void records b's owner voiding id, as tappa_app in b's context with the owner marked as the actor (00147's belt).
func (w *punchWorld) void(b punchBiz, id uuid.UUID) time.Time {
	w.r.t.Helper()
	var at time.Time
	if err := w.r.d.WithTenant(w.ctx, b.id, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, b.admin.String()); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, $3, $4) RETURNING created_at`,
			b.id, id, "a void the feed carries", b.admin).Scan(&at)
	}); err != nil {
		w.r.t.Fatalf("void %s: %v", id, err)
	}
	return at
}

// TestPunches_AVoidIsThePunchsVersion2 (M17-46, 00168; the guide's section 6.3): KF's ok tap voided BEFORE its
// switch opened answers once, as version 1; then, with the switch open, a voided tap answers twice in both of KF's
// scopes -- version 1 valid where it was, and later in the feed version 2 voided: the same id, the same employee,
// location, tag, channel, direction and punchTime, recordedAt the void's. The business's key and an OAuth token of
// punches:read read the same items. KM, of the same group, reads none of it.
func TestPunches_AVoidIsThePunchsVersion2(t *testing.T) {
	w := newPunchWorld(t)
	early := w.write(own(w.kf, "nfc", "in"))
	w.void(w.kf, early)
	// 00166's CHECK: the switch needs the RMS mark. Both are cleared again: 00166's Down refuses over a mark.
	w.exec(`UPDATE tenants SET rms_connected_at = now(), feed_corrections_from = now() WHERE id = $1`, w.kf.id)
	t.Cleanup(func() {
		if _, err := w.r.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, w.kf.id); err != nil {
			t.Errorf("clear the marks: %v", err)
		}
	})
	voided := w.write(own(w.kf, "qr", "out"))
	voidedAt := w.void(w.kf, voided)
	kept := w.write(own(w.kf, "nfc", "in"))

	token := w.r.connect(w.kf.id, w.kf.admin, w.r.app([]string{oauth.ScopePunchesRead}), oauth.ScopePunchesRead)
	byToken := w.kf
	byToken.raw = token.raw
	feed := w.feedOf(w.kf.id)
	for _, reader := range []struct {
		name string
		b    punchBiz
	}{{"key", w.kf}, {"token", byToken}} {
		for _, scope := range []string{"employer", "location"} {
			got := w.all(reader.b, scope, 1000)
			want := []string{pch(early), pch(voided), pch(voided), pch(kept)}
			if len(got) != len(want) || len(feed) != len(want) {
				t.Fatalf("%s scope=%s answers %v (the feed holds %d), want %v", reader.name, scope, ids(got), len(feed), want)
			}
			for i, p := range got {
				if p.ID != want[i] {
					t.Fatalf("%s scope=%s answers %v, want %v", reader.name, scope, ids(got), want)
				}
				if err := sameAsFeed(p, feed[i]); err != nil {
					t.Errorf("%s scope=%s item %d: %v", reader.name, scope, i, err)
				}
			}
			v1, v2 := got[1], got[2]
			if v1.Version != 1 || v1.Status != "valid" || v2.Version != 2 || v2.Status != "voided" {
				t.Errorf("%s scope=%s: the voided punch reads v%d %s then v%d %s, want v1 valid then v2 voided", reader.name, scope,
					v1.Version, v1.Status, v2.Version, v2.Status)
			}
			if !v2.PunchTime.Equal(v1.PunchTime) || v2.Channel != v1.Channel || v2.Direction != v1.Direction || v2.Employee.ID != v1.Employee.ID ||
				!eqStr(v2.Employee.ExternalRef, v1.Employee.ExternalRef) || !eqStr(v2.Location.ID, v1.Location.ID) ||
				!eqStr(v2.Location.Name, v1.Location.Name) || !eqStr(v2.TagID, v1.TagID) || !eqStr(v2.DirectionSource, v1.DirectionSource) {
				t.Errorf("%s scope=%s: version 2 %+v is not version 1's fields %+v", reader.name, scope, v2, v1)
			}
			if v2.RecordedAt.Before(voidedAt.Add(-time.Second)) || !v2.RecordedAt.After(v1.RecordedAt) {
				t.Errorf("%s scope=%s: version 2 recordedAt %v, want the void's (%v), after version 1's %v", reader.name, scope,
					v2.RecordedAt, voidedAt, v1.RecordedAt)
			}
			if got[0].Version != 1 || got[0].Status != "valid" {
				t.Errorf("%s scope=%s: the tap voided before the switch reads v%d %s, want v1 valid", reader.name, scope, got[0].Version, got[0].Status)
			}
		}
	}
	for _, scope := range []string{"employer", "location"} {
		if got := w.all(w.km, scope, 1000); len(got) != 0 {
			t.Errorf("KM scope=%s answers %v, want none of KF's own punches", scope, ids(got))
		}
	}
}

// TestPunches_AVoidOnAClosedSwitchLeavesTheAnswerByteForByte (acceptance 1, the byte half of the guard): on a business
// whose switch was never opened, GET /v1/punches answers the same bytes, for both scopes, before and after one of its
// punches is voided -- the void writes no event, so no page, cursor or delivery moves. CONTROL: with the switch open
// the next void changes the answer, and the new bytes name "voided".
func TestPunches_AVoidOnAClosedSwitchLeavesTheAnswerByteForByte(t *testing.T) {
	w := newPunchWorld(t)
	first := w.write(own(w.kf, "nfc", "in"))
	second := w.write(own(w.kf, "qr", "out"))
	page := func(scope string) string {
		rec := w.get(w.kf.raw, "scope="+scope+"&limit=1000")
		if rec.Code != http.StatusOK {
			t.Fatalf("scope=%s: %d %s", scope, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	before := map[string]string{"employer": page("employer"), "location": page("location")}
	w.void(w.kf, first)
	for scope, want := range before {
		if got := page(scope); got != want {
			t.Errorf("scope=%s: a void on a never-opened switch changed the answer:\n %s\nwant\n %s", scope, got, want)
		}
	}
	w.exec(`UPDATE tenants SET rms_connected_at = now(), feed_corrections_from = now() WHERE id = $1`, w.kf.id)
	t.Cleanup(func() {
		if _, err := w.r.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, w.kf.id); err != nil {
			t.Errorf("clear the marks: %v", err)
		}
	})
	w.void(w.kf, second)
	for scope, was := range before {
		if got := page(scope); got == was || !strings.Contains(got, `"status":"voided"`) {
			t.Errorf("CONTROL: scope=%s with the switch open the void did not reach the answer: %s", scope, got)
		}
	}
}
