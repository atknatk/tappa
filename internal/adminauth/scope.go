package adminauth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// A PANEL MANAGER'S LOCATION SCOPE (M17-03, ADR 0052 Ç1; migration 00122).
//
// A membership carries an explicit mode: an owner is unscoped ('all', always -- the database holds it),
// a manager is head office ('all') or a branch manager ('locations', and then only the locations its
// current scope generation names -- an EMPTY list is "nothing", fail-closed). Every panel request reads
// it once, after the session is proved (Verify), into Resolved.Scope; a read that fails ends the request
// with a 503 (ErrScopeUnavailable), never with "everything". Applying it to the panel's surfaces is
// M17-04's; until then nothing reads Resolved.Scope but its tests, and every manager is 'all'.
//
// WHO MAY CHANGE IT: an owner who can sign in, on a manager -- never on itself or another owner (the
// user's decision of 2026-12-09: widening a membership stays an owner's). The panel decides that with
// internal/permission (ActManagerScope); the database says it again in every write's own predicate
// (internal/db/adminscope.go). Scopes.Set is the one writer; M17-04 opens the page that calls it.

// ErrScopeUnavailable: the membership's scope could not be read. A panel request that meets it ends
// with a 503 -- never as signed out (an outage would read as a lost password) and never as "everything".
var ErrScopeUnavailable = errors.New("adminauth: the membership's scope could not be read")

// ScopeUnavailable classifies a failed scope read inside a write (M17-04 audit D5): the write's own transaction reads
// the actor's scope, and a failure there is the same outage as Verify's -- the panel answers 503, never 500 and never
// "all". The cause is kept as text (scopeUnavailable's reason).
func ScopeUnavailable(cause error) error { return scopeUnavailable(cause) }

// scopeUnavailable classifies a failed scope read. The cause is kept as TEXT, not wrapped: a cause of
// pgx.ErrNoRows must not let a caller's errors.Is(err, pgx.ErrNoRows) read a 503 as "signed out".
func scopeUnavailable(cause error) error {
	return fmt.Errorf("%w (%v)", ErrScopeUnavailable, cause)
}

// ReadScope is the ONE Go reader of a membership's scope: the sqlc reader ReadAdminScope (which counts
// only the current generation's rows) in the caller's tenant transaction. A mode the code does not know,
// or locations on an 'all' membership, is an error -- never a scope.
func ReadScope(ctx context.Context, tx pgx.Tx, tenantID, adminUserID uuid.UUID) (permission.Scope, error) {
	a, err := ReadActor(ctx, tx, tenantID, adminUserID)
	return a.Scope, err
}

// ReadActor is ReadScope with the membership's role (M17-04): the matrix's actor from ONE row of ONE statement, so
// the role and the scope a decision reads are the same snapshot.
func ReadActor(ctx context.Context, tx pgx.Tx, tenantID, adminUserID uuid.UUID) (permission.Actor, error) {
	return ReadActorOn(ctx, store.New(tx), tenantID, adminUserID)
}

// ReadActorOn is ReadActor on the caller's queries (a week lock's unit-week read, which is handed queries, not the
// transaction -- tenant.InScope).
func ReadActorOn(ctx context.Context, q *store.Queries, tenantID, adminUserID uuid.UUID) (permission.Actor, error) {
	row, err := q.ReadAdminScope(ctx, store.ReadAdminScopeParams{TenantID: tenantID, AdminUserID: adminUserID})
	if err != nil {
		return permission.Actor{}, fmt.Errorf("adminauth: read scope: %w", err)
	}
	role := permission.Role(row.Role)
	switch permission.Mode(row.ScopeMode) {
	case permission.ModeAll:
		if len(row.Locations) != 0 {
			return permission.Actor{}, errors.New("adminauth: read scope: an 'all' membership answered locations")
		}
		return permission.Actor{Role: role, Scope: permission.Scope{Mode: permission.ModeAll}}, nil
	case permission.ModeLocations:
		return permission.Actor{Role: role, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: row.Locations}}, nil
	}
	return permission.Actor{}, errors.New("adminauth: read scope: a mode this build does not know")
}

// The trail's action for a scope change (its target is the membership's id).
const ActionMembershipScopeChanged = "admin.membership.scope_changed"

var (
	// ErrScopeRefused: a write's own predicate refused it -- the actor is not an owner who can sign in,
	// the target is the actor or an owner, or a location is not this business's. Nothing was changed.
	ErrScopeRefused = errors.New("adminauth: the scope change was refused")
	// ErrScopeInvalid: the scope asked for is not one (an unknown mode, 'all' with locations, a zero id).
	ErrScopeInvalid = errors.New("adminauth: not a scope")
)

// ScopeChange is what one Set did.
type ScopeChange struct {
	Member   uuid.UUID
	From, To permission.Scope
	// RowsRemoved is every scope row the change deleted, of every generation (the visible ones and any
	// a revival left behind).
	RowsRemoved int
}

// Scopes sets a manager's scope.
type Scopes struct {
	data  MembershipDatabase
	trail membershipTrail
	// beforeWrite runs after the owners' and the target's locks and before the first write (tests only).
	beforeWrite func()
}

// NewScopes builds the service.
func NewScopes(data MembershipDatabase, trail *audit.Recorder) (*Scopes, error) {
	if data == nil {
		return nil, errors.New("adminauth: nil database")
	}
	if trail == nil {
		return nil, errors.New("adminauth: nil audit recorder")
	}
	return &Scopes{data: data, trail: trail}, nil
}

// normalScope checks a requested scope and returns it with its locations sorted and unique.
func normalScope(to permission.Scope) (permission.Scope, error) {
	switch to.Mode {
	case permission.ModeAll:
		if len(to.Locations) != 0 {
			return permission.Scope{}, ErrScopeInvalid
		}
		return permission.Scope{Mode: permission.ModeAll}, nil
	case permission.ModeLocations:
		locs := slices.Clone(to.Locations)
		if slices.Contains(locs, uuid.Nil) {
			return permission.Scope{}, ErrScopeInvalid
		}
		slices.SortFunc(locs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		return permission.Scope{Mode: permission.ModeLocations, Locations: slices.Compact(locs)}, nil
	}
	return permission.Scope{}, ErrScopeInvalid
}

// sameScope reports whether two read or normalised scopes say the same thing.
func sameScope(a, b permission.Scope) bool {
	return a.Mode == b.Mode && slices.Equal(a.Locations, b.Locations)
}

// Set makes memberID's scope `to` on behalf of actorID -- one transaction, in this order:
//
//  1. the business's active owners' rows, locked (LockActiveAdminOwners: Memberships.Change's lock, the
//     same id order) -- the actor must be among them;
//  2. the target's row, locked (LockAdminMember);
//  3. the scope as it stands (ReadScope);
//  4. THE MODE FIRST (when it changes; 'all' -> 'locations' starts a new generation), then every scope
//     row of the target removed -- every generation, also when the visible scope does not change, so a
//     revival's leftover rows release their venues -- then the new rows written; each write's own
//     predicate reads the owners who can sign in (resolve_admin_owners_by_tenant), AFTER the locks of 1
//     and 2, so an unlink or a relink of the actor's row cannot slip between the check and the write;
//     the visible scope unchanged with no leftover row removed is ErrMemberUnchanged (rolled back);
//  5. the scope read again and compared (a belt: the rows written are the rows counted), and one trail
//     row naming the membership, the two modes and the two location lists -- never a name or an address.
//
// The caller (the panel, M17-04) has already decided the actor may manage scopes (internal/permission,
// ActManagerScope). The actor is the verified session's (M17-05, as Memberships.Change): it is marked
// first in the transaction, because 00126's two arms refuse a scope row's INSERT and a 'locations' ->
// 'all' unless the transaction names an owner; the zero Actor is ErrNoActor.
func (s *Scopes) Set(ctx context.Context, actor Actor, memberID uuid.UUID, to permission.Scope) (ScopeChange, error) {
	if !actor.Valid() {
		return ScopeChange{}, ErrNoActor
	}
	tenantID, actorID := actor.TenantID(), actor.AdminUserID()
	if memberID == uuid.Nil {
		return ScopeChange{}, ErrMemberUnknown
	}
	want, err := normalScope(to)
	if err != nil {
		return ScopeChange{}, err
	}
	out := ScopeChange{Member: memberID, To: want}
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := actor.Mark(ctx, tx); err != nil {
			return err
		}
		q := store.New(tx)
		owners, err := q.LockActiveAdminOwners(ctx, tenantID)
		if err != nil {
			return err
		}
		if !slices.Contains(owners, actorID) {
			return ErrMemberNotOwner
		}
		if _, err := q.LockAdminMember(ctx, store.LockAdminMemberParams{TenantID: tenantID, ID: memberID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrMemberUnknown
			}
			return err
		}
		from, err := ReadScope(ctx, tx, tenantID, memberID)
		if err != nil {
			return err
		}
		out.From = from
		if s.beforeWrite != nil {
			s.beforeWrite()
		}
		if from.Mode != want.Mode {
			if _, err := db.SetAdminScopeMode(ctx, tx, tenantID, actorID, memberID, string(want.Mode)); err != nil {
				return refused(err)
			}
		}
		// EVERY ROW OF THE TARGET GOES, EVERY GENERATION (M17-03 audit): a revival moves the generation and
		// leaves the old rows behind -- not counted, but still holding their venues' RESTRICT key. So the
		// delete runs even when the scope asked for is the one the reader shows, and only then is "nothing
		// to do" decided: the visible scope unchanged AND no row of an earlier generation removed. That case
		// returns ErrMemberUnchanged, which rolls the delete and the re-insert back -- nothing was changed.
		removed, err := db.DeleteAdminScopeRows(ctx, tx, tenantID, actorID, memberID)
		if err != nil {
			return refused(err)
		}
		for _, loc := range want.Locations {
			if _, err := db.InsertAdminScopeRow(ctx, tx, tenantID, actorID, memberID, loc); err != nil {
				return refused(err)
			}
		}
		if sameScope(from, want) && removed == int64(len(from.Locations)) {
			return ErrMemberUnchanged
		}
		out.RowsRemoved = int(removed)
		after, err := ReadScope(ctx, tx, tenantID, memberID)
		if err != nil {
			return err
		}
		if !sameScope(after, want) {
			return fmt.Errorf("adminauth: set scope: the scope read back is not the one written")
		}
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &actorID, Target: memberID.String(),
			Action: ActionMembershipScopeChanged,
			Detail: scopeDetail{
				Outcome:       "ok",
				ModeFrom:      string(from.Mode),
				ModeTo:        string(want.Mode),
				LocationsFrom: idStrings(from.Locations),
				LocationsTo:   idStrings(want.Locations),
				RowsRemoved:   int(removed),
			},
		})
		return err
	})
	if err != nil {
		for _, known := range []error{ErrNoActor, ErrMemberUnknown, ErrMemberNotOwner, ErrMemberUnchanged, ErrScopeRefused} {
			if errors.Is(err, known) {
				return ScopeChange{}, known
			}
		}
		return ScopeChange{}, fmt.Errorf("adminauth: set scope: %w", err)
	}
	return out, nil
}

// Read is memberID's scope as the matrix reads it (ReadScope, the one reader), for the Managers page (M17-04). An
// unknown membership is ErrMemberUnknown; any other failure is an error, never "all".
func (s *Scopes) Read(ctx context.Context, tenantID, memberID uuid.UUID) (permission.Scope, error) {
	var out permission.Scope
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = ReadScope(ctx, tx, tenantID, memberID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return permission.Scope{}, ErrMemberUnknown
	}
	if err != nil {
		return permission.Scope{}, fmt.Errorf("adminauth: read a member's scope: %w", err)
	}
	return out, nil
}

// scopeDetail is the trail row's detail: fixed words and ids, never a name or an address. Both lists
// are written even when empty (a branch manager with no scope is a fact worth reading).
type scopeDetail struct {
	Outcome       string   `json:"outcome"`
	ModeFrom      string   `json:"mode_from"`
	ModeTo        string   `json:"mode_to"`
	LocationsFrom []string `json:"locations_from"`
	LocationsTo   []string `json:"locations_to"`
	// RowsRemoved counts every scope row the change deleted, of every generation: more than
	// len(locations_from) means rows of an earlier generation (a revival's) were cleared too -- every
	// scope-row deletion leaves a trail.
	RowsRemoved int `json:"rows_removed"`
}

func idStrings(ids []uuid.UUID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.String())
	}
	return out
}

// refused turns a scope write's "no row" (its predicate refused it) into ErrScopeRefused.
func refused(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrScopeRefused
	}
	return err
}
