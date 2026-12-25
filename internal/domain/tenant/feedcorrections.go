package tenant

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// FeedCorrections is M17-46's per-business switch as GET /v1/manual-records reads it (M17-53; the card's choice 4):
// whether the operator opened the business's corrections (tenants.feed_corrections_from, migration 00166) and since
// when. It is ledger.CorrectionsSwitch's implementation; the read runs in the caller's transaction, so it shares that
// transaction's statement bound and the page's READ COMMITTED view of the business.
//
// A business with no row -- one that does not exist, or one RLS hides -- is an error, never "open" and never "closed":
// a closed answer would be a 404 that tells the caller something about a business it cannot see.
type FeedCorrections struct{}

// OpenedFrom answers the opening instant and true, or the zero time and false while the switch is closed.
func (FeedCorrections) OpenedFrom(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (time.Time, bool, error) {
	if tenantID == uuid.Nil {
		return time.Time{}, false, errors.New("tenant: tenant id is required")
	}
	from, err := store.New(tx).GetTenantFeedCorrectionsFrom(ctx, tenantID)
	if err != nil {
		return time.Time{}, false, wrap("feed corrections", err)
	}
	if from == nil {
		return time.Time{}, false, nil
	}
	return *from, true, nil
}
