package tenant

// staffpasswordsignin_db_test.go -- the owner's staff app sign-in switch (M16-51, ADR 0051 §2.8, Q56 (b)):
// the switch and its audit row are one transaction; a manager, a disabled owner and another business's
// owner are refused and change nothing.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestStaffPasswordSigninDB_OnlyAnActiveOwnerSwitchesItWithItsTrailRow(t *testing.T) {
	ctx := context.Background()
	f := newBrandFixture(t)
	accounts, err := NewAccounts(f.data, f.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	read := func(tenantID uuid.UUID) (on bool, details []string) {
		t.Helper()
		if err := f.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT staff_password_signin FROM tenants WHERE id = $1`, tenantID).Scan(&on); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2 ORDER BY at, id`,
				tenantID, ActionStaffPasswordSigninUpdated)
			if err != nil {
				return err
			}
			details, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return on, details
	}
	want := func(details []string, js ...string) {
		t.Helper()
		if len(details) != len(js) {
			t.Fatalf("%d trail rows, want %d", len(details), len(js))
		}
		for i := range js {
			if canonicalJSON(t, details[i]) != canonicalJSON(t, js[i]) {
				t.Fatalf("trail row %d: detail %s, want %s", i, details[i], js[i])
			}
		}
	}

	if on, details := read(f.tenant); on || len(details) != 0 {
		t.Fatalf("PREMISE: an existing business: on %v, %d rows; want off and none", on, len(details))
	}
	for name, actor := range map[string]uuid.UUID{"manager": f.manager, "disabled owner": f.disabled, "foreign owner": f.foreignOwner} {
		if err := accounts.SetStaffPasswordSignin(ctx, f.tenant, actor, true); !errors.Is(err, ErrStaffPasswordSigninNotPermitted) {
			t.Fatalf("%s: err %v, want ErrStaffPasswordSigninNotPermitted", name, err)
		}
	}
	if on, details := read(f.tenant); on || len(details) != 0 {
		t.Fatalf("after three refusals: on %v, %d rows; want unchanged and none", on, len(details))
	}
	if err := accounts.SetStaffPasswordSignin(ctx, f.tenant, f.owner, true); err != nil {
		t.Fatal(err)
	}
	on, details := read(f.tenant)
	if !on {
		t.Fatal("the owner's press did not switch it on")
	}
	want(details, `{"before":false,"after":true}`)
	// A press that changes nothing still writes its row; switching off writes the reverse.
	if err := accounts.SetStaffPasswordSignin(ctx, f.tenant, f.owner, true); err != nil {
		t.Fatal(err)
	}
	if err := accounts.SetStaffPasswordSignin(ctx, f.tenant, f.owner, false); err != nil {
		t.Fatal(err)
	}
	on, details = read(f.tenant)
	if on {
		t.Fatal("the owner's second press did not switch it off")
	}
	want(details, `{"before":false,"after":true}`, `{"before":true,"after":true}`, `{"before":true,"after":false}`)
	var actor uuid.UUID
	if err := f.data.WithTenant(ctx, f.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT DISTINCT actor_id FROM audit_log WHERE tenant_id = $1 AND action = $2`,
			f.tenant, ActionStaffPasswordSigninUpdated).Scan(&actor)
	}); err != nil {
		t.Fatal(err)
	}
	if actor != f.owner {
		t.Fatal("the trail rows do not name the owner who pressed")
	}
	if on, details := read(f.foreign); on || len(details) != 0 {
		t.Fatal("the other business's switch or trail moved")
	}
}
