package tenant

// staffpasswordsignin.go -- the owner's "staff may sign in to the app with a password" switch (M16-51,
// ADR 0051 §2.8, Q56 (b)). Existing businesses start off, a new one is switched on by its registration
// (signup.Provision); it opens nothing alone -- the business must also be in TAPPA_STAFF_PASSWORD_TENANTS.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// ActionStaffPasswordSigninUpdated is the trail's name for the switch's change.
const ActionStaffPasswordSigninUpdated = "tenant.staff_password_signin_updated"

// ErrStaffPasswordSigninNotPermitted: the actor is not an active owner of this business (one error for a
// manager, a disabled owner and a stranger -- the brand gate's rule).
var ErrStaffPasswordSigninNotPermitted = errors.New("tenant: the staff app sign-in switch is reserved for an active owner")

type staffPasswordSigninDetail struct {
	Before bool `json:"before"`
	After  bool `json:"after"`
}

// SetStaffPasswordSignin writes the switch and its audit row in ONE transaction, the owner read from
// admin_users inside it (the domain does not take the handler's word). A press that changes nothing
// still writes its row (Accounts.Save's rule).
func (a *Accounts) SetStaffPasswordSignin(ctx context.Context, tenantID, actorID uuid.UUID, on bool) error {
	if err := requireActor(tenantID, actorID); err != nil {
		return err
	}
	err := a.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		if err := mayEditBrand(ctx, q, tenantID, actorID); err != nil {
			if errors.Is(err, ErrBrandNotPermitted) {
				return ErrStaffPasswordSigninNotPermitted
			}
			return err
		}
		before, err := q.GetTenantStaffPasswordSigninForUpdate(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("lock the switch: %w", err)
		}
		n, err := q.SetTenantStaffPasswordSignin(ctx, store.SetTenantStaffPasswordSigninParams{StaffPasswordSignin: on, TenantID: tenantID})
		if err != nil {
			return fmt.Errorf("write the switch: %w", err)
		}
		if n != 1 {
			return fmt.Errorf("write the switch: %d rows changed, want 1", n)
		}
		_, err = a.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID,
			ActorID:  &actorID,
			Action:   ActionStaffPasswordSigninUpdated,
			Target:   tenantID.String(),
			Detail:   staffPasswordSigninDetail{Before: before, After: on},
		})
		return err
	})
	if errors.Is(err, ErrStaffPasswordSigninNotPermitted) {
		return ErrStaffPasswordSigninNotPermitted
	}
	if err != nil {
		return fmt.Errorf("tenant: staff app sign-in switch: %w", err)
	}
	a.log.Info("tenant staff app sign-in switch updated", "tenant_id", tenantID, "actor_id", actorID, "on", on)
	return nil
}

// StaffPasswordSigninOn reads the owner's switch (M16-52's T59 (a)): one row in the business's own
// context. It opens nothing alone (TAPPA_STAFF_PASSWORD_TENANTS is the other half, asked first).
func (a *Accounts) StaffPasswordSigninOn(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	if tenantID == uuid.Nil {
		return false, errors.New("tenant: staff app sign-in switch: no business")
	}
	var on bool
	err := a.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		on, e = store.New(tx).GetTenantStaffPasswordSignin(ctx, tenantID)
		return e
	})
	if err != nil {
		return false, fmt.Errorf("tenant: read the staff app sign-in switch: %w", err)
	}
	return on, nil
}
