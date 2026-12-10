package adminauth

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// THE ACTOR MARKER (M17-05; docs/plan/m17-ik.md M17-05, ADR 0052 "M17-05 uygulama notu").
//
// A panel write names, inside its own transaction, the admin it is made for: a transaction-local
// setting the database's triggers read (00126's scope arms today; M17-49's self-card belts next). It
// is an ATTRIBUTION, not an authentication -- 00097's plan_changed_by precedent -- so what matters is
// WHO may write it, and that is held three ways:
//
//   - THE TYPE. Actor has no exported field and no exported constructor: the only value that carries
//     an admin is the one Verify put into Resolved (Resolved.Actor) after TouchAdminSession proved the
//     session. A Resolved built by hand -- its exported fields filled -- carries the zero Actor, and Mark
//     refuses that. So code holding a bare uuid cannot make it the actor.
//   - THE ONE HELPER. Mark is the only Go code that writes the setting, and its statement is the one
//     redline-check.sh's R5d allows: the name appears in Go only inside this file's set_config, whose
//     third argument is the literal true (a parameter could pass false and leave the setting on the
//     pooled connection). Test files may set it (fail-closed tests need to); migrations only read it.
//   - THE TENANT. Mark writes only when the transaction's tenant context is the actor's own business:
//     an Actor of business A cannot be named in a transaction scoped to business B.

// ErrNoActor is a write handed no verified actor (the zero Actor), or one whose business is not the
// transaction's.
var ErrNoActor = errors.New("adminauth: no verified actor for this write")

// Actor is the admin a panel write is made for, as a verified session named them.
type Actor struct {
	tenantID    uuid.UUID
	adminUserID uuid.UUID
}

// TenantID is the actor's business.
func (a Actor) TenantID() uuid.UUID { return a.tenantID }

// AdminUserID is the actor's membership (admin_users.id) -- the audit row's actor.
func (a Actor) AdminUserID() uuid.UUID { return a.adminUserID }

// Valid reports whether a carries a verified admin (the zero Actor does not).
func (a Actor) Valid() bool { return a.tenantID != uuid.Nil && a.adminUserID != uuid.Nil }

// Actor is the session's verified admin; the zero Actor for a Resolved that Verify did not make.
func (r Resolved) Actor() Actor { return r.actor }

// markActorSQL is the one statement that writes the marker (R5d's allowed form). The WHERE binds it to
// the transaction's own tenant context: zero rows -- nothing written -- for any other.
const markActorSQL = `SELECT set_config('tappa.admin_actor', $2::text, true)
WHERE NULLIF(current_setting('app.tenant_id', true), '')::uuid = $1::uuid`

// Mark names a as the actor of tx: transaction-local, it ends with tx. tx must be scoped to a's own
// business (db.WithTenant). The zero Actor, or another business's, is ErrNoActor and writes nothing.
func (a Actor) Mark(ctx context.Context, tx pgx.Tx) error {
	if !a.Valid() {
		return ErrNoActor
	}
	var set string
	err := tx.QueryRow(ctx, markActorSQL, a.tenantID, a.adminUserID.String()).Scan(&set)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoActor
	}
	if err != nil {
		return fmt.Errorf("adminauth: mark the actor: %w", err)
	}
	return nil
}
