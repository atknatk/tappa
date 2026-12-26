package tenant

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// Connected reports whether the operator marked the business connected to its system of record (M17-42's mark,
// tenants.rms_connected_at, migration 00166) -- the panel's read of the mark (M17-55, U9): on a connected business the
// Work Hours and Overtime pages, the card's Work hours section and the work-hours files say that the figures there
// are for information. One plain read in its own transaction (GetTenantRMSConnected), as each of those pages' reads is
// its own; a business with no row is an error, never "not connected" -- the page answers its failure, the sentence is
// never drawn or dropped by a guess.
func (s *Staff) Connected(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	if tenantID == uuid.Nil {
		return false, errors.New("tenant: tenant id is required")
	}
	var connected bool
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		connected, err = store.New(tx).GetTenantRMSConnected(ctx, tenantID)
		return err
	})
	if err != nil {
		return false, wrap("connected", err)
	}
	return connected, nil
}
