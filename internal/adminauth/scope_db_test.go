package adminauth

// scope_db_test.go -- M17-03 (ADR 0052 Ç1; migration 00122) against real Postgres, committed, on the
// application pool (memberWorld): Scopes.Set's order (the owners' lock, the target's, the mode, the
// rows, one trail row), the database refusing what the panel's matrix would refuse, the owners being
// read after their lock, a promotion ending the scope in its own transaction, and Verify carrying the
// membership's scope.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/permission"
)

// scopeWorld is a memberWorld with the scope service, its business's venues and a cleanup that leaves
// no scope behind (00122's Down refuses over a scope; the tenant and its rows stay, as every world here
// leaves them).
type scopeWorld struct {
	*memberWorld
	sc *Scopes
}

func newScopeWorld(t *testing.T) *scopeWorld {
	t.Helper()
	w := &scopeWorld{memberWorld: newMemberWorld(t)}
	d := testDB(t)
	trail, err := audit.New(d)
	if err != nil {
		t.Fatal(err)
	}
	if w.sc, err = NewScopes(d, trail); err != nil {
		t.Fatal(err)
	}
	tenant := w.tenant
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM admin_user_scopes WHERE tenant_id = $1`,
			`UPDATE admin_users SET scope_mode = 'all' WHERE tenant_id = $1 AND scope_mode = 'locations'`,
		} {
			// The maintenance path (M17-05): 'locations' -> 'all' is a widening 00126 refuses unmarked.
			if err := w.execAside(sql, tenant); err != nil {
				t.Errorf("cleanup %s: %v", sql, err)
			}
		}
	})
	return w
}

func (w *scopeWorld) venue() uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, $3)`, id, w.tenant, "M17-03 Venue "+id.String()[:8])
	return id
}

// state is a membership's mode, generation and the locations of its stored rows (every generation).
func (w *scopeWorld) state(row uuid.UUID) (string, int, []uuid.UUID) {
	w.t.Helper()
	var mode string
	var gen int
	if err := w.owner.QueryRow(context.Background(), `SELECT scope_mode, scope_gen FROM admin_users WHERE id = $1`, row).Scan(&mode, &gen); err != nil {
		w.t.Fatal(err)
	}
	rows, err := w.owner.Query(context.Background(), `SELECT location_id FROM admin_user_scopes WHERE admin_user_id = $1 ORDER BY location_id`, row)
	if err != nil {
		w.t.Fatal(err)
	}
	locs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		w.t.Fatal(err)
	}
	return mode, gen, locs
}

// read is the one reader, as the product runs it.
func (w *scopeWorld) read(row uuid.UUID) permission.Scope {
	w.t.Helper()
	var s permission.Scope
	if err := testDB(w.t).WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var e error
		s, e = ReadScope(ctx, tx, w.tenant, row)
		return e
	}); err != nil {
		w.t.Fatalf("ReadScope: %v", err)
	}
	return s
}

func sortedIDs(ids ...uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// trailDetail splits a details() row and decodes its detail.
func trailDetail(t *testing.T, row string) (actor, target string, detail map[string]any) {
	t.Helper()
	parts := strings.SplitN(row, "|", 3)
	if len(parts) != 3 {
		t.Fatalf("a trail row %q is not actor|target|detail", row)
	}
	if err := json.Unmarshal([]byte(parts[2]), &detail); err != nil {
		t.Fatalf("decode the detail %q: %v", parts[2], err)
	}
	return parts[0], parts[1], detail
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// TestScopes_SetWritesTheModeThenTheRowsAndOneTrailRow: an owner makes its manager a branch manager of
// two venues (the request unsorted and repeated), narrows it to one, and makes it head office again --
// each a single change, read back by the one reader, and a single trail row naming the membership, the
// two modes and the two location lists; never a name or an address. Asking for the scope it already has
// changes nothing and writes no row.
func TestScopes_SetWritesTheModeThenTheRowsAndOneTrailRow(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	m := w.person(w.tenant, "manager")
	l1, l2 := w.venue(), w.venue()
	both := sortedIDs(l1, l2)

	ch, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l2, l1, l2}})
	if err != nil {
		t.Fatalf("Set(branch of two) = %v", err)
	}
	if ch.From.Mode != permission.ModeAll || ch.To.Mode != permission.ModeLocations || !slices.Equal(ch.To.Locations, both) {
		t.Errorf("the change = %+v, want all -> locations %v", ch, both)
	}
	if mode, gen, locs := w.state(m); mode != "locations" || gen != 1 || !slices.Equal(locs, both) {
		t.Errorf("stored %s / %d / %v, want locations / 1 / %v", mode, gen, locs, both)
	}
	if got := w.read(m); got.Mode != permission.ModeLocations || !slices.Equal(got.Locations, both) {
		t.Errorf("the reader answers %+v", got)
	}

	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l2}}); err != nil {
		t.Fatalf("Set(narrow) = %v", err)
	}
	if mode, gen, locs := w.state(m); mode != "locations" || gen != 1 || !slices.Equal(locs, []uuid.UUID{l2}) {
		t.Errorf("after narrowing: %s / %d / %v, want locations / 1 / [%s]", mode, gen, locs, l2)
	}
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeAll}); err != nil {
		t.Fatalf("Set(head office) = %v", err)
	}
	if mode, _, locs := w.state(m); mode != "all" || len(locs) != 0 {
		t.Errorf("head office: %s / %v, want all and no row", mode, locs)
	}
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeAll}); !errors.Is(err, ErrMemberUnchanged) {
		t.Errorf("Set(the scope it has) = %v, want ErrMemberUnchanged", err)
	}

	rows := w.details(w.tenant, ActionMembershipScopeChanged)
	if len(rows) != 3 {
		t.Fatalf("%d trail rows, want 3 (the unchanged ask writes none): %q", len(rows), rows)
	}
	want := []struct {
		from, to       string
		fromLs, toLocs []uuid.UUID
	}{
		{"all", "locations", nil, both},
		{"locations", "locations", both, []uuid.UUID{l2}},
		{"locations", "all", []uuid.UUID{l2}, nil},
	}
	for i, r := range rows {
		actor, target, d := trailDetail(t, r)
		if actor != w.owner1.String() || target != m.String() || d["outcome"] != "ok" || d["mode_from"] != want[i].from || d["mode_to"] != want[i].to {
			t.Errorf("trail row %d = %s", i, r)
		}
		if got := strs(d["locations_from"]); strings.Join(got, ",") != strings.Join(idStrings(want[i].fromLs), ",") {
			t.Errorf("trail row %d locations_from = %v", i, got)
		}
		if got := strs(d["locations_to"]); strings.Join(got, ",") != strings.Join(idStrings(want[i].toLocs), ",") {
			t.Errorf("trail row %d locations_to = %v", i, got)
		}
		if d["rows_removed"] != float64(len(want[i].fromLs)) {
			t.Errorf("trail row %d rows_removed = %v, want %d", i, d["rows_removed"], len(want[i].fromLs))
		}
		for _, leak := range []string{"@", "M14-16 Person", w.email} {
			if strings.Contains(r, leak) {
				t.Errorf("trail row %d names %q", i, leak)
			}
		}
	}
}

// TestScopes_ASetClearsTheRowsOfAnEarlierGeneration (M17-03 audit): a branch manager with a row at L is
// refused and revived -- the revival moves the generation, the reader shows an empty scope, and the old
// row still holds L's RESTRICT key (L cannot be deleted). Setting the very scope the reader shows
// ('locations', none) removes that row anyway, writes one trail row saying it removed one row, and L can
// then be deleted. Asking again changes nothing (ErrMemberUnchanged, no second trail row). MUTATION
// (measured): Set's early "the visible scope is the same" return restored -> the first Set answers
// ErrMemberUnchanged and L stays blocked, red.
func TestScopes_ASetClearsTheRowsOfAnEarlierGeneration(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	m := w.person(w.tenant, "manager")
	l := w.venue()
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l}}); err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, m)
	w.exec(`UPDATE admin_users SET unlinked_at = NULL WHERE id = $1`, m)
	if mode, gen, locs := w.state(m); mode != "locations" || gen != 2 || !slices.Equal(locs, []uuid.UUID{l}) {
		t.Fatalf("PREMISE: after the revival %s / %d / stored %v, want locations / 2 / the old row at L", mode, gen, locs)
	}
	if got := w.read(m); got.Mode != permission.ModeLocations || len(got.Locations) != 0 {
		t.Fatalf("PREMISE: the reader shows %+v, want an empty branch scope", got)
	}
	if _, err := w.owner.Exec(ctx, `DELETE FROM locations WHERE id = $1`, l); err == nil {
		t.Fatal("PREMISE: L was deleted while an old scope row names it")
	}

	before := len(w.details(w.tenant, ActionMembershipScopeChanged))
	ch, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations})
	if err != nil {
		t.Fatalf("Set(the empty scope the reader shows, an old row left) = %v, want the old row cleared", err)
	}
	if ch.RowsRemoved != 1 {
		t.Errorf("the change removed %d rows, want 1 (the old generation's)", ch.RowsRemoved)
	}
	if _, _, locs := w.state(m); len(locs) != 0 {
		t.Errorf("rows left after the Set: %v", locs)
	}
	rows := w.details(w.tenant, ActionMembershipScopeChanged)
	if len(rows) != before+1 {
		t.Fatalf("%d new trail rows, want 1", len(rows)-before)
	}
	_, target, d := trailDetail(t, rows[len(rows)-1])
	if target != m.String() || d["mode_from"] != "locations" || d["mode_to"] != "locations" || d["rows_removed"] != float64(1) ||
		len(strs(d["locations_from"])) != 0 || len(strs(d["locations_to"])) != 0 {
		t.Errorf("the trail row = %s, want locations -> locations, no visible venue, one row removed", rows[len(rows)-1])
	}
	if _, err := w.owner.Exec(ctx, `DELETE FROM locations WHERE id = $1`, l); err != nil {
		t.Errorf("L is still held after the Set: %v", err)
	}
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations}); !errors.Is(err, ErrMemberUnchanged) {
		t.Errorf("asking for the same scope again = %v, want ErrMemberUnchanged", err)
	}
	if n := len(w.details(w.tenant, ActionMembershipScopeChanged)); n != before+1 {
		t.Errorf("the unchanged ask wrote a trail row (%d rows, want %d)", n, before+1)
	}
}

// TestScopes_TheDatabaseRefusesWhatTheMatrixWouldRefuse: an owner the person REFUSED (role owner,
// status active, unlinked_at stamped -- the panel's own lock still lists it) is refused by the writes'
// own predicate (ErrScopeRefused); a manager actor never gets past the owners' lock; an owner target and
// the actor itself are refused; a venue of another business is refused and the mode written before it is
// rolled back with it. Nothing is written and no trail row lands for any of them. Asking for the scope the
// target already has is no way around the predicate: the refused owner on a head-office manager, and an
// owner on another owner, each asking for 'all', are ErrScopeRefused, not ErrMemberUnchanged (Set runs the
// delete before it decides "nothing to do"). MUTATION (measured): an early `sameScope(from, want)` return
// before the delete restored -> those two answer ErrMemberUnchanged, red.
func TestScopes_TheDatabaseRefusesWhatTheMatrixWouldRefuse(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	m, peer := w.person(w.tenant, "manager"), w.person(w.tenant, "manager")
	owner2, ghost := w.person(w.tenant, "owner"), w.person(w.tenant, "owner")
	w.refuse(ghost)
	l := w.venue()
	elsewhere := uuid.New()
	other := w.tenant2("M17-03 Elsewhere Co")
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-03 Elsewhere')`, elsewhere, other)
	branch := permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l}}

	for _, c := range []struct {
		name          string
		actor, target uuid.UUID
		scope         permission.Scope
		want          error
	}{
		{"a refused owner as the actor", ghost, m, branch, ErrScopeRefused},
		{"a manager as the actor", peer, m, branch, ErrMemberNotOwner},
		{"another owner as the target", w.owner1, owner2, branch, ErrScopeRefused},
		// The scope asked for is the one the target already has: Set still runs the delete (it clears
		// every generation), and the delete's predicate refuses -- a refusal, never "unchanged".
		{"a refused owner asking for the scope the manager already has", ghost, m, permission.Scope{Mode: permission.ModeAll}, ErrScopeRefused},
		{"another owner as the target, asking for the scope it already has", w.owner1, owner2, permission.Scope{Mode: permission.ModeAll}, ErrScopeRefused},
		{"the actor itself as the target", w.owner1, w.owner1, branch, ErrScopeRefused},
		{"a venue of another business", w.owner1, m, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{elsewhere}}, ErrScopeRefused},
		{"no such membership", w.owner1, uuid.New(), branch, ErrMemberUnknown},
		{"not a scope", w.owner1, m, permission.Scope{Mode: permission.ModeAll, Locations: []uuid.UUID{l}}, ErrScopeInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := w.snapshot(`SELECT coalesce(string_agg(scope_mode || scope_gen::text, ',' ORDER BY id), '') FROM admin_users WHERE tenant_id = $1`, w.tenant)
			if _, err := w.sc.Set(ctx, testActor(w.tenant, c.actor), c.target, c.scope); !errors.Is(err, c.want) {
				t.Fatalf("Set = %v, want %v", err, c.want)
			}
			if after := w.snapshot(`SELECT coalesce(string_agg(scope_mode || scope_gen::text, ',' ORDER BY id), '') FROM admin_users WHERE tenant_id = $1`, w.tenant); after != before {
				t.Errorf("a refused change moved a mode: %s -> %s", before, after)
			}
			if n := w.int(`SELECT count(*) FROM admin_user_scopes WHERE tenant_id = $1`, w.tenant); n != 0 {
				t.Errorf("a refused change left %d scope rows", n)
			}
		})
	}
	if n := len(w.details(w.tenant, ActionMembershipScopeChanged)); n != 0 {
		t.Errorf("the refusals wrote %d trail rows", n)
	}
	// CONTROL: the same owner on the same manager goes through.
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, branch); err != nil {
		t.Errorf("CONTROL: the owner on its manager = %v", err)
	}
}

// TestScopes_TheOwnersAreReadAfterTheirLock: while Set holds the business's active owners' rows (its
// first statement), refusing the actor's own row -- the UPDATE identity_unlink_backfilled makes -- waits
// for it; Set, which read the owners who can sign in INSIDE its writes, after the lock, goes through, and
// the refusal lands after it. Once the refusal is committed, the same owner's next Set is refused by the
// writes' own predicate (the panel's lock still lists the row: role owner, status active). MUTATION
// (reasoned, not run): reading the set before the lock would let the refusal slip between the read and
// the write.
func TestScopes_TheOwnersAreReadAfterTheirLock(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	m := w.person(w.tenant, "manager")
	l := w.venue()
	blocker := ownerConn(t)
	// Bounded: a wait that never ends is a failure here, not a hang.
	if _, err := blocker.Exec(ctx, `SET statement_timeout = '30s'`); err != nil {
		t.Fatal(err)
	}
	var blockerPID uint32
	if err := blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&blockerPID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := w.owner.Exec(context.Background(), `UPDATE admin_users SET unlinked_at = NULL WHERE id = $1`, w.owner1); err != nil {
			t.Errorf("cleanup: clear the refusal: %v", err)
		}
	})

	locked, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	releaseSet := func() { once.Do(func() { close(release) }) }
	// Registered after the world's: it runs first, so Set never holds its locks past the test.
	t.Cleanup(releaseSet)
	w.sc.beforeWrite = func() {
		close(locked)
		<-release
	}
	setDone := make(chan error, 1)
	go func() {
		_, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l}})
		setDone <- err
	}()
	select {
	case <-locked:
	case err := <-setDone:
		t.Fatalf("Set returned before its hook: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("Set never reached its hook")
	}
	refuseDone := make(chan error, 1)
	go func() {
		_, err := blocker.Exec(ctx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, w.owner1)
		refuseDone <- err
	}()
	waited := false
	for i := 0; i < 300 && !waited; i++ {
		var n int
		if err := w.owner.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE pid = $1 AND wait_event_type = 'Lock'`, blockerPID).Scan(&n); err != nil {
			releaseSet()
			t.Fatal(err)
		}
		waited = n == 1
		if !waited {
			select {
			case err := <-refuseDone:
				releaseSet()
				<-setDone
				t.Fatalf("the refusal of the actor's row did not wait for Set's lock (it returned %v)", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	if !waited {
		releaseSet()
		<-setDone
		t.Fatal("the refusal of the actor's row is not waiting on a lock")
	}
	releaseSet()
	if err := <-setDone; err != nil {
		t.Fatalf("Set under the owners' lock = %v, want it done (the actor could sign in when it locked)", err)
	}
	if err := <-refuseDone; err != nil {
		t.Fatalf("the refusal after Set: %v", err)
	}
	if mode, _, locs := w.state(m); mode != "locations" || !slices.Equal(locs, []uuid.UUID{l}) {
		t.Errorf("after Set: %s / %v", mode, locs)
	}

	w.sc.beforeWrite = nil
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeAll}); !errors.Is(err, ErrScopeRefused) {
		t.Errorf("the refused owner's next Set = %v, want ErrScopeRefused", err)
	}
}

// TestMemberships_APromotionEndsTheScopeInTheSameTransaction: promoting a branch manager makes it an
// owner with mode 'all' and NO scope row, in the promotion's transaction, and the trail row says which
// scope it ended; promoting a head-office manager writes exactly the trail row it wrote before M17-03; a
// promotion that fails (a disabled manager) leaves the scope as it was.
func TestMemberships_APromotionEndsTheScopeInTheSameTransaction(t *testing.T) {
	w := newScopeWorld(t)
	ctx := context.Background()
	branchMgr, headMgr, idle := w.person(w.tenant, "manager"), w.person(w.tenant, "manager"), w.person(w.tenant, "manager")
	l := w.venue()
	for _, m := range []uuid.UUID{branchMgr, idle} {
		if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), m, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l}}); err != nil {
			t.Fatal(err)
		}
	}
	w.exec(`UPDATE admin_users SET status = 'disabled' WHERE id = $1`, idle)

	if _, err := w.s.Change(ctx, testActor(w.tenant, w.owner1), branchMgr, MemberMakeOwner); err != nil {
		t.Fatalf("promote the branch manager = %v", err)
	}
	if mode, _, locs := w.state(branchMgr); w.roleStatus(branchMgr) != "owner/active" || mode != "all" || len(locs) != 0 {
		t.Errorf("the promoted branch manager is %s, %s, rows %v; want owner/active, all, none", w.roleStatus(branchMgr), mode, locs)
	}
	if _, err := w.s.Change(ctx, testActor(w.tenant, w.owner1), headMgr, MemberMakeOwner); err != nil {
		t.Fatalf("promote the head-office manager = %v", err)
	}
	rows := w.details(w.tenant, ActionMembershipPromoted)
	if len(rows) != 2 {
		t.Fatalf("%d promotion rows, want 2: %q", len(rows), rows)
	}
	_, target, d := trailDetail(t, rows[0])
	if target != branchMgr.String() || d["scope_mode_from"] != "locations" || d["scope_rows_removed"] != float64(1) ||
		strings.Join(strs(d["scope_locations_from"]), ",") != l.String() {
		t.Errorf("the branch manager's promotion row = %s", rows[0])
	}
	if want := w.owner1.String() + "|" + headMgr.String() + `|{"role": "owner", "outcome": "ok"}`; rows[1] != want {
		t.Errorf("the head-office manager's promotion row = %q, want %q (unchanged by M17-03)", rows[1], want)
	}

	if _, err := w.s.Change(ctx, testActor(w.tenant, w.owner1), idle, MemberMakeOwner); !errors.Is(err, ErrMemberUnchanged) {
		t.Fatalf("promote a disabled manager = %v, want ErrMemberUnchanged", err)
	}
	if mode, _, locs := w.state(idle); mode != "locations" || !slices.Equal(locs, []uuid.UUID{l}) {
		t.Errorf("a failed promotion changed the scope: %s / %v", mode, locs)
	}
}

// TestVerifyDB_CarriesTheMembershipsScope: Verify reads the membership's scope after the session is
// proved -- a linked manager's branch scope, then (set again by the owner) its empty one, then head
// office -- and an owner's 'all'.
func TestVerifyDB_CarriesTheMembershipsScope(t *testing.T) {
	d := testDB(t)
	m := testManager(t, d)
	w := newScopeWorld(t)
	ctx := context.Background()
	row := w.linked(w.tenant, "active", "backfill", 48*time.Hour)
	w.exec(`UPDATE admin_users SET role = 'manager' WHERE id = $1`, row)
	l := w.venue()
	if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), row, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l}}); err != nil {
		t.Fatal(err)
	}
	in, err := m.AuthenticatePerson(ctx, w.email, w.pw, w.tenant, generousBudget())
	if err != nil || in.Session == nil {
		t.Fatalf("AuthenticatePerson = %+v, %v", in, err)
	}
	for _, step := range []struct {
		name string
		set  *permission.Scope
		want permission.Scope
	}{
		{"a branch manager", nil, permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l}}},
		{"its scope emptied", &permission.Scope{Mode: permission.ModeLocations}, permission.Scope{Mode: permission.ModeLocations}},
		{"head office", &permission.Scope{Mode: permission.ModeAll}, permission.Scope{Mode: permission.ModeAll}},
	} {
		if step.set != nil {
			if _, err := w.sc.Set(ctx, testActor(w.tenant, w.owner1), row, *step.set); err != nil {
				t.Fatalf("%s: Set = %v", step.name, err)
			}
		}
		r, err := m.Verify(ctx, in.Session.Token)
		if err != nil || r.AdminUserID != row {
			t.Fatalf("%s: Verify = %+v, %v", step.name, r, err)
		}
		if r.Scope.Mode != step.want.Mode || !slices.Equal(r.Scope.Locations, step.want.Locations) {
			t.Errorf("%s: Verify carries %+v, want %+v", step.name, r.Scope, step.want)
		}
	}
}
