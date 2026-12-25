package oauth

// narrow_db_test.go -- M17-43 S4 (the lens's LOW 4): a narrowing of an app's allowed scopes takes effect at refresh,
// not only at use. The resolver already cuts a dropped scope from an old token (00167); without this the token
// response of the next refresh would still list it.

import (
	"context"
	"slices"
	"testing"
)

// TestOAuthServerDB_ARefreshAfterANarrowingMintsOnlyWhatTheAppStillHas: a grant of employees:read and employees:write;
// the app is narrowed to employees:read (the registry row as op_set_oauth_client_scopes leaves it), and the client is
// authenticated afresh, as the token endpoint does on every call. Asking for the dropped scope is invalid_scope and
// rolls back; the plain refresh answers [employees:read] alone. Narrowed to a set the grant shares nothing with, the
// refresh is invalid_scope. CONTROL: before the narrowing a refresh answers both.
func TestOAuthServerDB_ARefreshAfterANarrowingMintsOnlyWhatTheAppStillHas(t *testing.T) {
	w := newServerWorld(t)
	ctx := context.Background()
	t0 := w.connect(ScopeEmployeesRead, ScopeEmployeesWrite)
	t1, err := w.srv.Refresh(ctx, ctx, w.client, t0.Refresh, nil)
	if want := []string{ScopeEmployeesRead, ScopeEmployeesWrite}; err != nil || !slices.Equal(t1.Scopes, want) {
		t.Fatalf("CONTROL: the refresh before the narrowing: %v, %v; want %v", t1.Scopes, err, want)
	}

	w.exec(`UPDATE oauth_clients SET allowed_scopes = $2 WHERE id = $1`, w.client.ID, []string{ScopeEmployeesRead})
	narrowed, err := w.srv.AuthenticateClient(ctx, w.client.ID, w.secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.Refresh(ctx, ctx, narrowed, t1.Refresh, []string{ScopeEmployeesWrite}); !is(err, ErrInvalidScope) {
		t.Fatalf("asking for the dropped scope: %v, want invalid_scope", err)
	}
	t2, err := w.srv.Refresh(ctx, ctx, narrowed, t1.Refresh, nil)
	if want := []string{ScopeEmployeesRead}; err != nil || !slices.Equal(t2.Scopes, want) {
		t.Fatalf("the refresh after the narrowing: %v, %v; want %v", t2.Scopes, err, want)
	}

	w.exec(`UPDATE oauth_clients SET allowed_scopes = $2 WHERE id = $1`, w.client.ID, []string{ScopeTimesheetsRead})
	disjoint, err := w.srv.AuthenticateClient(ctx, w.client.ID, w.secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.Refresh(ctx, ctx, disjoint, t2.Refresh, nil); !is(err, ErrInvalidScope) {
		t.Fatalf("a refresh with no scope of the grant left: %v, want invalid_scope", err)
	}
}
