package adminauth

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/permission"
)

// scope_test.go -- M17-03 (ADR 0052 Ç1): Verify reads the membership's scope after the session is
// proved, and a scope that cannot be read ends the request as ErrScopeUnavailable -- never as "not
// signed in" and never as "all". Scripted (suspension_test.go's scriptedDB); the database half is
// scope_db_test.go.

func scopeManager(t *testing.T, data *scriptedDB) *Manager {
	t.Helper()
	m, err := New(data, &config.Config{SessionHMACKey: config.NewKey([]byte("0123456789abcdef0123456789abcdef"))})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func scopeVerify(t *testing.T, m *Manager) (Resolved, error) {
	t.Helper()
	tok, err := newToken()
	if err != nil {
		t.Fatal(err)
	}
	return m.Verify(context.Background(), tok)
}

// TestVerify_CarriesTheScopeTheReaderReturned: an owner's and a head-office manager's 'all', a branch
// manager's locations, and a branch manager with none -- each carried as the reader answered it.
// MUTATION (measured): the Scope line removed from Verify's Resolved -> the branch cases red.
func TestVerify_CarriesTheScopeTheReaderReturned(t *testing.T) {
	l1, l2 := uuid.New(), uuid.New()
	for _, c := range []struct {
		name  string
		role  string
		scope scopeScript
		want  permission.Scope
	}{
		{"an owner", "owner", scopeScript{mode: "all"}, permission.Scope{Mode: permission.ModeAll}},
		{"head office", "manager", scopeScript{mode: "all"}, permission.Scope{Mode: permission.ModeAll}},
		{"a branch manager", "manager", scopeScript{mode: "locations", locations: []uuid.UUID{l1, l2}},
			permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{l1, l2}}},
		{"a branch manager with no scope", "manager", scopeScript{mode: "locations"}, permission.Scope{Mode: permission.ModeLocations}},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := &scriptedDB{tenant: uuid.New(), admin: uuid.New(), session: uuid.New(), role: c.role, scope: c.scope}
			res, err := scopeVerify(t, scopeManager(t, data))
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if res.Scope.Mode != c.want.Mode || !slices.Equal(res.Scope.Locations, c.want.Locations) {
				t.Errorf("Verify carries %+v, the reader returned %+v", res.Scope, c.want)
			}
			if data.scopeStatements != 1 {
				t.Errorf("Verify read the scope %d times, want once", data.scopeStatements)
			}
		})
	}
}

// TestVerify_AScopeThatCannotBeReadIsUnavailableNeverAll: the scope read failing -- a database error,
// no row (pgx.ErrNoRows), a mode this build does not know, or locations on an 'all' membership, through
// the statement or through the injected reader -- is ErrScopeUnavailable: not ErrNoSession (an outage is
// not a sign-out) and not pgx.ErrNoRows (which a caller would read as one), and no Resolved is carried
// (nothing that could act as 'all'). MUTATION (measured): Verify ignoring the read's error -> red.
func TestVerify_AScopeThatCannotBeReadIsUnavailableNeverAll(t *testing.T) {
	for _, c := range []struct {
		name  string
		scope scopeScript
	}{
		{"a database error", scopeScript{err: errors.New("connection reset by peer")}},
		{"no row", scopeScript{err: pgx.ErrNoRows}},
		{"a mode this build does not know", scopeScript{mode: "everything"}},
		{"locations on an 'all' membership", scopeScript{mode: "all", locations: []uuid.UUID{uuid.New()}}},
	} {
		for _, role := range []string{"owner", "manager"} {
			t.Run(role+"/"+c.name, func(t *testing.T) {
				data := &scriptedDB{tenant: uuid.New(), admin: uuid.New(), session: uuid.New(), role: role, scope: c.scope}
				res, err := scopeVerify(t, scopeManager(t, data))
				if !errors.Is(err, ErrScopeUnavailable) {
					t.Fatalf("Verify = %v, want ErrScopeUnavailable", err)
				}
				if errors.Is(err, ErrNoSession) || errors.Is(err, pgx.ErrNoRows) {
					t.Errorf("a failed scope read reads as signed out: %v", err)
				}
				if res.AdminUserID != uuid.Nil || res.Scope.Mode != "" || res.Role != "" {
					t.Errorf("a failed scope read still carried a Resolved: %+v", res)
				}
			})
		}
	}
	// The injected reader (the hook production never sets): the same answer.
	data := &scriptedDB{tenant: uuid.New(), admin: uuid.New(), session: uuid.New(), role: "manager"}
	m := scopeManager(t, data)
	m.scopeFn = func(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (permission.Scope, error) {
		return permission.Scope{}, errors.New("injected")
	}
	if _, err := scopeVerify(t, m); !errors.Is(err, ErrScopeUnavailable) {
		t.Errorf("Verify with a failing injected reader = %v, want ErrScopeUnavailable", err)
	}
	// CONTROL: the session itself not found is still ErrNoSession, and the scope is never read.
	gone := &scriptedDB{tenant: uuid.New(), admin: uuid.New(), session: uuid.New(), role: "owner", script: touchScript{err: pgx.ErrNoRows}}
	if _, err := scopeVerify(t, scopeManager(t, gone)); !errors.Is(err, ErrNoSession) || errors.Is(err, ErrScopeUnavailable) {
		t.Errorf("CONTROL: an ended session = %v, want ErrNoSession", err)
	}
	if gone.scopeStatements != 0 {
		t.Errorf("CONTROL: the scope was read %d times for a session that did not prove", gone.scopeStatements)
	}
}

// TestNormalScope: what Set accepts -- 'all' without locations, 'locations' with distinct non-zero ids
// (sorted, duplicates dropped, an empty list allowed: "nothing") -- and nothing else.
func TestNormalScope(t *testing.T) {
	a, b := uuid.MustParse("0a000000-0000-4000-8000-00000000000a"), uuid.MustParse("0b000000-0000-4000-8000-00000000000b")
	for _, c := range []struct {
		name string
		in   permission.Scope
		want permission.Scope
		err  error
	}{
		{"all", permission.Scope{Mode: permission.ModeAll}, permission.Scope{Mode: permission.ModeAll}, nil},
		{"all with a location", permission.Scope{Mode: permission.ModeAll, Locations: []uuid.UUID{a}}, permission.Scope{}, ErrScopeInvalid},
		{"locations, unsorted, repeated", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{b, a, b}},
			permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{a, b}}, nil},
		{"locations, none", permission.Scope{Mode: permission.ModeLocations}, permission.Scope{Mode: permission.ModeLocations}, nil},
		{"locations with the zero id", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{uuid.Nil}}, permission.Scope{}, ErrScopeInvalid},
		{"no mode", permission.Scope{}, permission.Scope{}, ErrScopeInvalid},
		{"an unknown mode", permission.Scope{Mode: "everything"}, permission.Scope{}, ErrScopeInvalid},
	} {
		got, err := normalScope(c.in)
		if !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: err %v, want %v", c.name, err, c.err)
			continue
		}
		if got.Mode != c.want.Mode || !slices.Equal(got.Locations, c.want.Locations) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
