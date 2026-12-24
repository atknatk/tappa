package adminauth

// announcement_db_test.go -- T21 (a) (migration 00165; kullanıcı kararı 2026-12-24 (duyuru onay), koordinatör iletti) against
// real Postgres, committed, on the application pool (prefWorld): the overtime announcement's dismissal is the membership's own
// -- one member's press hides it for that member alone, a person in two businesses dismisses each membership on its own --, the
// press is idempotent, only the writer's exact value reads as a dismissal, and a Resolved not made by Verify is refused.

import (
	"context"
	"errors"
	"testing"
	"time"
)

func (w *prefWorld) dismissed(r Resolved) bool {
	w.t.Helper()
	got, err := w.p.Dismissed(context.Background(), r, PrefOvertimeAnnouncement)
	if err != nil {
		w.t.Fatalf("Dismissed: %v", err)
	}
	return got
}

// TestAnnouncementDB_ADismissalIsTheMembershipsOwn: nothing stored reads as not dismissed; the owner's press hides it for the
// owner and not for a head-office manager of the same business; a second press keeps one row; one person's two memberships
// (ADR 0031) dismiss each on its own.
func TestAnnouncementDB_ADismissalIsTheMembershipsOwn(t *testing.T) {
	w := newPrefWorld(t)
	ctx := context.Background()
	head := w.person(w.tenant, "manager")
	o, h := w.resolved(w.owner1), w.resolved(head)
	if w.dismissed(o) || w.dismissed(h) {
		t.Fatal("PREMISE: a dismissal reads before any press")
	}
	if err := w.p.Dismiss(ctx, o, PrefOvertimeAnnouncement); err != nil {
		t.Fatal(err)
	}
	if !w.dismissed(o) {
		t.Error("the owner's own dismissal does not read")
	}
	if w.dismissed(h) {
		t.Error("the owner's dismissal hid the announcement from another membership of the business")
	}
	if err := w.p.Dismiss(ctx, o, PrefOvertimeAnnouncement); err != nil {
		t.Fatalf("a second press: %v", err)
	}
	if n := w.int(`SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1 AND key = 'announce.overtime'`, w.owner1); n != 1 {
		t.Errorf("%d rows after two presses, want 1", n)
	}
	if got := w.stored(w.owner1, "announce.overtime"); got != `{"dismissed": true}` {
		t.Errorf("the stored value is %s, want the writer's one value", got)
	}

	secondCo := w.tenant2("T21 Second Co")
	t.Cleanup(func() {
		if _, err := w.owner.Exec(context.Background(), `DELETE FROM admin_preferences WHERE tenant_id = $1`, secondCo); err != nil {
			t.Errorf("cleanup the second business's preferences: %v", err)
		}
	})
	here, there := w.linked(w.tenant, "active", "backfill", 48*time.Hour), w.linked(secondCo, "active", "backfill", 48*time.Hour)
	rh, rt := w.resolved(here), w.resolvedIn(secondCo, there)
	if err := w.p.Dismiss(ctx, rh, PrefOvertimeAnnouncement); err != nil {
		t.Fatal(err)
	}
	if !w.dismissed(rh) || w.dismissed(rt) {
		t.Errorf("one person's two memberships: here %v there %v, want true, false", w.dismissed(rh), w.dismissed(rt))
	}
}

// TestAnnouncementDB_OnlyTheWritersValueIsADismissal: a row under the key whose value is not exactly {"dismissed": true} reads
// as not dismissed (the announcement is drawn again -- the honest failure); a Resolved not made by Verify is refused both ways;
// a key outside the set is ErrPreferenceInvalid.
func TestAnnouncementDB_OnlyTheWritersValueIsADismissal(t *testing.T) {
	w := newPrefWorld(t)
	ctx := context.Background()
	for _, v := range []string{`{"dismissed": false}`, `{"dismissed": "true"}`, `{}`, `{"dismissed": true, "x": 1}`} {
		w.exec(`INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, 'announce.overtime', $3::text::jsonb)
		        ON CONFLICT (tenant_id, admin_user_id, key) DO UPDATE SET value = EXCLUDED.value`, w.tenant, w.owner1, v)
		if w.dismissed(w.resolved(w.owner1)) {
			t.Errorf("the stored value %s reads as a dismissal", v)
		}
	}
	forged := Resolved{TenantID: w.tenant, AdminUserID: w.owner1, Role: "owner"}
	if _, err := w.p.Dismissed(ctx, forged, PrefOvertimeAnnouncement); !errors.Is(err, ErrNoActor) {
		t.Errorf("Dismissed with a hand-made Resolved = %v, want ErrNoActor", err)
	}
	if err := w.p.Dismiss(ctx, forged, PrefOvertimeAnnouncement); !errors.Is(err, ErrNoActor) {
		t.Errorf("Dismiss with a hand-made Resolved = %v, want ErrNoActor", err)
	}
	if err := w.p.Dismiss(ctx, w.resolved(w.owner1), AnnouncementKey("announce.payroll")); !errors.Is(err, ErrPreferenceInvalid) {
		t.Errorf("Dismiss of an unknown key = %v, want ErrPreferenceInvalid", err)
	}
}
