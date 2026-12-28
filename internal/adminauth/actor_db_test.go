package adminauth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/permission"
)

// TestActor_OnlyVerifyMakesOne (M17-05): the Actor a panel write is made for comes from Verify alone. A
// Resolved built by hand -- every exported field filled -- carries the zero Actor; Memberships.Change,
// Scopes.Set and Mark refuse it with ErrNoActor and read nothing. The session Verify proved carries its
// own business and membership.
func TestActor_OnlyVerifyMakesOne(t *testing.T) {
	forged := Resolved{TenantID: uuid.New(), AdminUserID: uuid.New(), Role: "owner"}
	if forged.Actor().Valid() {
		t.Fatal("a hand-built Resolved carries a valid Actor")
	}
	d := testDB(t)
	m := testManager(t, d)
	w := newIDWorld(t, ownerConn(t), true)
	ta := w.tenant("M17-05 Actor Co")
	a := w.linked(ta, "active", "backfill", 48*time.Hour)
	in, err := m.AuthenticatePerson(context.Background(), w.email, w.pw, uuid.Nil, generousBudget())
	if err != nil || in.Session == nil {
		t.Fatalf("AuthenticatePerson = %+v, %v", in, err)
	}
	r, err := m.Verify(context.Background(), in.Session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Actor(); !got.Valid() || got.TenantID() != ta || got.AdminUserID() != a {
		t.Errorf("Verify's Actor = %s/%s (valid %v), want the session's %s/%s", got.TenantID(), got.AdminUserID(), got.Valid(), ta, a)
	}

	mw := newMemberWorld(t)
	sw := newScopeWorld(t)
	if _, err := mw.s.Change(context.Background(), forged.Actor(), mw.owner1, MemberDisable); !errors.Is(err, ErrNoActor) {
		t.Errorf("Change with the zero Actor = %v, want ErrNoActor", err)
	}
	if _, err := sw.sc.Set(context.Background(), forged.Actor(), sw.owner1, permission.Scope{Mode: permission.ModeAll}); !errors.Is(err, ErrNoActor) {
		t.Errorf("Set with the zero Actor = %v, want ErrNoActor", err)
	}
	if err := d.WithTenant(context.Background(), ta, func(ctx context.Context, tx pgx.Tx) error {
		return forged.Actor().Mark(ctx, tx)
	}); !errors.Is(err, ErrNoActor) {
		t.Errorf("Mark of the zero Actor = %v, want ErrNoActor", err)
	}
}

// TestActor_MarkWritesOnlyInItsOwnBusinessAndOnlyForTheTransaction: Mark names the actor in a transaction
// scoped to the actor's own business -- the setting reads the membership's id there -- and is ErrNoActor,
// writing nothing, in a transaction scoped to another business; the setting does not outlive its
// transaction (set_config's third argument is the literal true: the next transaction on the pool reads
// none).
func TestActor_MarkWritesOnlyInItsOwnBusinessAndOnlyForTheTransaction(t *testing.T) {
	d := testDB(t)
	w := newMemberWorld(t)
	other := w.tenant2("M17-05 Elsewhere Co")
	actor := testActor(w.tenant, w.owner1)
	read := func(ctx context.Context, tx pgx.Tx) string {
		var v string
		if err := tx.QueryRow(ctx, `SELECT coalesce(current_setting('tappa.admin_actor', true), '')`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := d.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if err := actor.Mark(ctx, tx); err != nil {
			return err
		}
		if got := read(ctx, tx); got != w.owner1.String() {
			t.Errorf("the marked transaction reads %q, want the actor's id", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.WithTenant(context.Background(), other, func(ctx context.Context, tx pgx.Tx) error {
		err := actor.Mark(ctx, tx)
		if got := read(ctx, tx); got != "" {
			t.Errorf("another business's transaction reads %q after the refused mark, want nothing", got)
		}
		return err
	}); !errors.Is(err, ErrNoActor) {
		t.Errorf("Mark in another business's transaction = %v, want ErrNoActor", err)
	}
	// The pool hands the connection back: no later transaction inherits the marker.
	for i := 0; i < 4; i++ {
		if err := d.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			if got := read(ctx, tx); got != "" {
				t.Errorf("a later transaction reads the marker %q", got)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
