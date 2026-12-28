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

// TestOAuthServerDB_AnExchangeAfterANarrowingGrantsOnlyWhatTheAppStillHas: the owner consents to employees:read and
// employees:write; the operator narrows the app to employees:read before the code is exchanged (the registry row as
// op_set_oauth_client_scopes leaves it) and the client is authenticated afresh, as the token endpoint does on every
// call. The token response, the grant row, the access token row and the grant_created trail row carry [employees:read]
// alone. Narrowed to a set the consent shares nothing with, the exchange is invalid_grant, no grant is born and the
// business's earlier connection lives. CONTROL: with no narrowing the
// exchange answers both, in the response and in the grant row.
func TestOAuthServerDB_AnExchangeAfterANarrowingGrantsOnlyWhatTheAppStillHas(t *testing.T) {
	ctx := context.Background()
	both := []string{ScopeEmployeesRead, ScopeEmployeesWrite}

	t.Run("CONTROL no narrowing", func(t *testing.T) {
		w := newServerWorld(t)
		code, v := w.approve(both...)
		tok, err := w.srv.ExchangeCode(ctx, ctx, w.client, code, v, nil)
		if err != nil || !slices.Equal(tok.Scopes, both) {
			t.Fatalf("CONTROL: the exchange: %v, %v; want %v", tok.Scopes, err, both)
		}
		if got := liveGrantScopes(w); !slices.Equal(got, both) {
			t.Fatalf("CONTROL: the grant row's scopes %v, want %v", got, both)
		}
	})

	t.Run("narrowed between consent and exchange", func(t *testing.T) {
		w := newServerWorld(t)
		code, v := w.approve(both...)
		w.exec(`UPDATE oauth_clients SET allowed_scopes = $2 WHERE id = $1`, w.client.ID, []string{ScopeEmployeesRead, ScopeTimesheetsRead})
		narrowed, err := w.srv.AuthenticateClient(ctx, w.client.ID, w.secret)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := w.srv.ExchangeCode(ctx, ctx, narrowed, code, v, nil)
		want := []string{ScopeEmployeesRead}
		if err != nil || !slices.Equal(tok.Scopes, want) {
			t.Fatalf("the exchange after the narrowing: %v, %v; want %v", tok.Scopes, err, want)
		}
		if got := liveGrantScopes(w); !slices.Equal(got, want) {
			t.Fatalf("the grant row's scopes %v, want %v", got, want)
		}
		if n := w.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2
		                 AND detail->'scopes' = '["employees:read"]'::jsonb`, w.tenant, ActionGrantCreated); n != 1 {
			t.Fatalf("%d grant_created rows naming [employees:read] alone, want 1", n)
		}
		// The row, not the resolver: the resolver cuts a dropped scope at use anyway (00167), so only the row shows
		// what the exchange wrote.
		var access []string
		if err := w.owner.QueryRow(ctx, `SELECT t.scopes FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id
		                                 WHERE g.tenant_id = $1 AND g.client_id = $2 AND g.revoked_at IS NULL
		                                   AND t.kind = 'access'`, w.tenant, w.client.ID).Scan(&access); err != nil {
			t.Fatalf("the access token row: %v", err)
		}
		if !slices.Equal(Canonical(access), want) {
			t.Fatalf("the access token row's scopes %v, want %v", access, want)
		}
	})

	// The refusal sits before the supersede and commits the consumption: the business's live connection survives it,
	// and the code is spent -- re-widening the app does not let it be exchanged again.
	t.Run("narrowed to nothing the consent has", func(t *testing.T) {
		w := newServerWorld(t)
		w.connect(ScopeTimesheetsRead)
		code, v := w.approve(both...)
		w.exec(`UPDATE oauth_clients SET allowed_scopes = $2 WHERE id = $1`, w.client.ID, []string{ScopeTimesheetsRead})
		disjoint, err := w.srv.AuthenticateClient(ctx, w.client.ID, w.secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.srv.ExchangeCode(ctx, ctx, disjoint, code, v, nil); !is(err, ErrInvalidGrant) {
			t.Fatalf("an exchange with no consented scope left: %v, want invalid_grant", err)
		}
		if got := liveGrantScopes(w); !slices.Equal(got, []string{ScopeTimesheetsRead}) {
			t.Fatalf("the live grant after the refused exchange carries %v, want the earlier connection's [timesheets:read]", got)
		}
		if n := w.count(`SELECT count(*) FROM oauth_codes WHERE tenant_id = $1 AND consumed_at IS NOT NULL AND grant_id IS NULL`, w.tenant); n != 1 {
			t.Fatalf("%d spent code(s) without a grant after the refusal, want 1 (the refusal commits the consumption)", n)
		}
		w.exec(`UPDATE oauth_clients SET allowed_scopes = $2 WHERE id = $1`, w.client.ID, []string{ScopeEmployeesRead, ScopeEmployeesWrite, ScopeTimesheetsRead})
		widened, err := w.srv.AuthenticateClient(ctx, w.client.ID, w.secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.srv.ExchangeCode(ctx, ctx, widened, code, v, nil); !is(err, ErrInvalidGrant) {
			t.Fatalf("the refused code presented again after a re-widening: %v, want invalid_grant", err)
		}
		if got := liveGrantScopes(w); !slices.Equal(got, []string{ScopeTimesheetsRead}) {
			t.Fatalf("the live grant after the second presentation carries %v, want [timesheets:read]", got)
		}
	})
}

// liveGrantScopes is the scopes of the business's one live grant to the fixture app.
func liveGrantScopes(w *serverWorld) []string {
	w.t.Helper()
	var s []string
	if err := w.owner.QueryRow(context.Background(), `SELECT scopes FROM oauth_grants WHERE tenant_id = $1 AND client_id = $2
	                                                  AND revoked_at IS NULL`, w.tenant, w.client.ID).Scan(&s); err != nil {
		w.t.Fatalf("the live grant: %v", err)
	}
	return Canonical(s)
}

// TestOAuthAccessDB_TheConnectedAppsCardShowsOnlyWhatTheAppStillHas: the panel's "Connected apps" card lists a
// connection's scopes. After the operator narrows the app it lists the grant's scopes the app still has, not the
// consented set the resolver no longer honours. CONTROL: before the narrowing it lists both.
func TestOAuthAccessDB_TheConnectedAppsCardShowsOnlyWhatTheAppStillHas(t *testing.T) {
	w := newServerWorld(t)
	ctx := context.Background()
	both := []string{ScopeEmployeesRead, ScopeEmployeesWrite}
	w.connect(both...)
	scopesNow := func() []string {
		t.Helper()
		list, err := w.srv.ListConnectedApps(ctx, w.tenant, w.admin)
		if err != nil || len(list.Apps) != 1 {
			t.Fatalf("the list: %+v, %v", list, err)
		}
		return list.Apps[0].Scopes
	}
	if got := scopesNow(); !slices.Equal(got, both) {
		t.Fatalf("CONTROL: the card before the narrowing lists %v, want %v", got, both)
	}
	w.exec(`UPDATE oauth_clients SET allowed_scopes = $2 WHERE id = $1`, w.client.ID, []string{ScopeEmployeesRead, ScopeTimesheetsRead})
	if got, want := scopesNow(), []string{ScopeEmployeesRead}; !slices.Equal(got, want) {
		t.Fatalf("the card after the narrowing lists %v, want %v", got, want)
	}
}
