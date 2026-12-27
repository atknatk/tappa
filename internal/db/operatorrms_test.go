package db

// operatorrms_test.go -- migration 00166 (M17-42; ADR 0054, ADR 0021 §2 v 7): the connected
// business's two operator-set marks on tenants -- rms_connected_at and feed_corrections_from --, their
// one writer each (op_set_rms_connected, op_set_feed_corrections), the overview's two new columns, the
// tenants CHECK that keeps the feed shut on a business that is not connected, and the Down that
// refuses while a business is marked. Every test but the race runs in opTx's transaction and is rolled
// back. The race (TestOpSetRMSConnected_AClearAndAnOpenRaceToOneSerialOutcome) commits its businesses
// and marks -- two connections cannot race inside one transaction -- and clears every mark in its
// cleanup while it still holds the operator-tables lock shared; the operator E2E tests clear theirs too,
// and the Down walks set committed marks aside inside their own transaction (opRMSMarkSetAsideSQL).

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	op00166File = "00166_mark_a_connected_business.sql"

	rmsRefusal  = "op_set_rms_connected: change refused"
	feedRefusal = "op_set_feed_corrections: change refused"

	// The business's own audit_log actions (K6) of 00166's two writers.
	opRMSSetAction      = "tenant.rms_connected_set"
	opRMSClearedAction  = "tenant.rms_connected_cleared"
	opFeedOpenedAction  = "tenant.feed_corrections_opened"
	opFeedClosedAction  = "tenant.feed_corrections_closed"
	opRMSTenantDetail   = `{"actor_kind": "operator"}`
	opRMSFeedCheck      = "tenants_feed_corrections_need_rms"
	opRMSFeedCheckDef   = `CHECK (((feed_corrections_from IS NULL) OR (rms_connected_at IS NOT NULL)))`
	opRMSShapeName      = "operator_audit_log_rms_shape"
	opRMSDownRefusalTag = "migration 00166 (M17-42) Down"
)

// opRMSDownTables are the tables 00166's Down names (downTables), sorted.
var opRMSDownTables = []string{"operator_audit_log", "tenants"}

// opRMSMarks is a business's two marks as the owner reads them.
type opRMSMarks struct{ rms, feed *time.Time }

func opRMSOf(t *testing.T, ctx context.Context, q opQuerier, tenant uuid.UUID) opRMSMarks {
	t.Helper()
	var m opRMSMarks
	if err := q.QueryRow(ctx, `SELECT rms_connected_at, feed_corrections_from FROM public.tenants WHERE id = $1`, tenant).Scan(&m.rms, &m.feed); err != nil {
		t.Fatalf("read the business's marks: %v", err)
	}
	return m
}

// opRMSSet and opFeedSet are the PRODUCT's accessors, run as tappa_operator in a savepoint.
func opRMSSet(t *testing.T, ctx context.Context, tx pgx.Tx, hash string, tenant uuid.UUID, on bool) error {
	t.Helper()
	return opAs(t, ctx, tx, "tappa_operator", func(sp pgx.Tx) error { return SetRMSConnected(ctx, sp, hash, tenant, on) })
}

func opFeedSet(t *testing.T, ctx context.Context, tx pgx.Tx, hash string, tenant uuid.UUID, on bool) error {
	t.Helper()
	return opAs(t, ctx, tx, "tappa_operator", func(sp pgx.Tx) error { return SetFeedCorrections(ctx, sp, hash, tenant, on) })
}

// opRMSActions counts 00166's four actions in every business's audit_log the test can see (REPEATABLE
// READ: only this transaction's writes move it).
func opRMSActions(t *testing.T, ctx context.Context, q opQuerier) int64 {
	t.Helper()
	return opInt(t, ctx, q, `SELECT count(*) FROM public.audit_log WHERE action IN ($1, $2, $3, $4)`,
		opRMSSetAction, opRMSClearedAction, opFeedOpenedAction, opFeedClosedAction)
}

// opWithin reports whether at is set and inside [start, end].
func opWithin(at *time.Time, start, end time.Time) bool {
	return at != nil && !at.Before(start) && !at.After(end)
}

// ---------------------------------------------------------------- catalogue --

// TestOperator00166_TheColumnsTheCheckAndTheWriters pins 00166's catalogue at HEAD:
//   - tenants.rms_connected_at and feed_corrections_from: timestamptz, NULL allowed, no DEFAULT, the
//     LAST two columns; no index names either (00063's rule for the suspension: an index decides HOT
//     by the previous state); tenants_feed_corrections_need_rms is exactly the invariant, validated;
//   - op_set_rms_connected and op_set_feed_corrections: (session, tenant, on) returning void, owned by
//     tappa_opdefiner, SECURITY DEFINER, proconfig the search path alone, one overload, EXECUTE for
//     tappa_operator and nobody else of the product roles (not PUBLIC, tappa_app or tappa_resolver);
//   - operator_audit_log_rms_shape names exactly the four kinds, validated;
//   - the forward, frozen-clock and foreign-EXECUTE scans raise nothing and walked the new functions.
func TestOperator00166_TheColumnsTheCheckAndTheWriters(t *testing.T) {
	ctx, tx := opTx(t)
	// 00182 (M16-51, Q13-S2) adds staff_password_signin after 00166's two columns: the last two before it are 00166's.
	rows, err := tx.Query(ctx, `SELECT attname, format_type(atttypid, atttypmod), attnotnull, atthasdef FROM pg_attribute
	                             WHERE attrelid = 'public.tenants'::regclass AND attnum > 0 AND NOT attisdropped
	                               AND attname <> 'staff_password_signin' ORDER BY attnum DESC LIMIT 2`)
	if err != nil {
		t.Fatal(err)
	}
	type col struct {
		name, typ       string
		notNull, hasDef bool
	}
	cols, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (col, error) {
		var c col
		return c, r.Scan(&c.name, &c.typ, &c.notNull, &c.hasDef)
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []col{{"feed_corrections_from", "timestamp with time zone", false, false}, {"rms_connected_at", "timestamp with time zone", false, false}}; !slices.Equal(cols, want) {
		t.Errorf("tenants' last two columns are %+v, want %+v", cols, want)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i WHERE i.indrelid = 'public.tenants'::regclass
	                            AND pg_get_indexdef(i.indexrelid) ~ '(rms_connected_at|feed_corrections_from)'`); n != 0 {
		t.Errorf("%d index(es) on tenants name a mark column, want none", n)
	}
	if def, valid := opConstraint(t, ctx, tx, "tenants", opRMSFeedCheck); def != opRMSFeedCheckDef || !valid {
		t.Errorf("%s is %s (validated %v), want %s, validated", opRMSFeedCheck, def, valid, opRMSFeedCheckDef)
	}
	shape, valid := opConstraint(t, ctx, tx, "operator_audit_log", opRMSShapeName)
	if lists := opQuotedArrays(shape); len(lists) != 1 || !slices.Equal(lists[0], opRMSKinds) || !valid {
		t.Errorf("%s names %v (validated %v), want exactly %v, validated", opRMSShapeName, lists, valid, opRMSKinds)
	}

	for _, fn := range []string{"op_set_rms_connected", "op_set_feed_corrections"} {
		var args, result, owner string
		var retset, secdef bool
		var config []string
		if err := tx.QueryRow(ctx, `
			SELECT pg_get_function_identity_arguments(p.oid), pg_get_function_result(p.oid),
			       pg_get_userbyid(p.proowner), p.proretset, p.prosecdef, p.proconfig
			  FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
			 WHERE n.nspname = 'public' AND p.proname = $1`, fn).Scan(&args, &result, &owner, &retset, &secdef, &config); err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		if args != "p_session text, p_tenant_id uuid, p_on boolean" || result != "void" || owner != "tappa_opdefiner" || !secdef || retset {
			t.Errorf("%s(%s) returns %s, owner %s, definer %v, set-returning %v", fn, args, result, owner, secdef, retset)
		}
		if len(config) != 1 || config[0] != "search_path=pg_catalog, pg_temp" {
			t.Errorf("%s: proconfig %v", fn, config)
		}
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE pronamespace = 'public'::regnamespace AND proname = $1`, fn); n != 1 {
			t.Errorf("%d functions named %s; an overload would be a second door", n, fn)
		}
		for who, may := range map[string]bool{"public": false, "tappa_app": false, "tappa_resolver": false, "tappa_feedwriter": false, "tappa_operator": true} {
			var got bool
			if err := tx.QueryRow(ctx, `SELECT has_function_privilege($1::text, ('public.' || $2::text || '(text, uuid, boolean)')::regprocedure, 'EXECUTE')`, who, fn).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != may {
				t.Errorf("has_function_privilege(%s, %s, EXECUTE) = %v, want %v", who, fn, got, may)
			}
		}
	}

	findings, names, err := opForwardFindings(ctx, tx)
	if err != nil {
		t.Fatalf("forward scan: %v", err)
	}
	for _, fn := range []string{"op_set_rms_connected", "op_set_feed_corrections", "op_read_tenant_detail"} {
		if !slices.Contains(names, fn) {
			t.Errorf("anti-vacuity: the forward scan did not walk %s", fn)
		}
	}
	for _, f := range findings {
		t.Error(f)
	}
	clock, _, err := opFrozenClockFindings(ctx, tx)
	if err != nil {
		t.Fatalf("frozen-clock scan: %v", err)
	}
	for _, f := range clock {
		t.Error(f)
	}
	foreign, err := opDefinerForeignExecFindings(ctx, tx)
	if err != nil {
		t.Fatalf("definer EXECUTE scan: %v", err)
	}
	for _, f := range foreign {
		t.Errorf("tappa_opdefiner may EXECUTE %s", f)
	}
}

// TestOperator00166_TheBodiesAreTheEarlierOnesWithTheirEdits -- 00166 replaces op_begin_read and
// op_read_audit whole and re-creates op_read_tenant_detail: undoing its edits gives 00107's Up bodies
// (the two log functions) and 00063's (the overview) byte for byte; its Down gives each back verbatim
// (the overview's whole CREATE statement); and the live bodies are the newest migration's.
func TestOperator00166_TheBodiesAreTheEarlierOnesWithTheirEdits(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, op00166File)
	up107, _ := opMigrationSections(t, "00107_register_oauth_clients_from_the_operator.sql")
	up63, _ := opMigrationSections(t, op00063File)
	beginIndent, auditIndent := strings.Repeat(" ", 51), strings.Repeat(" ", 60)
	for _, c := range []struct {
		fn, create, earlier string
		edits               [][2]string
	}{
		{"op_begin_read", "CREATE OR REPLACE FUNCTION", up107, [][2]string{{
			beginIndent + "'oauth_client_disabled') THEN",
			beginIndent + "'oauth_client_disabled', 'rms_connected_set',\n" + beginIndent + "'rms_connected_cleared',\n" +
				beginIndent + "'feed_corrections_opened',\n" + beginIndent + "'feed_corrections_closed') THEN"}}},
		{"op_read_audit", "CREATE OR REPLACE FUNCTION", up107, [][2]string{{
			auditIndent + "'oauth_client_disabled')\n",
			auditIndent + "'oauth_client_disabled', 'rms_connected_set',\n" + auditIndent + "'rms_connected_cleared',\n" +
				auditIndent + "'feed_corrections_opened',\n" + auditIndent + "'feed_corrections_closed')\n"}}},
		{"op_read_tenant_detail", "CREATE FUNCTION", up63, [][2]string{
			{"                   suspension_reason text)\n",
				"                   suspension_reason text, rms_connected_at timestamptz,\n                   feed_corrections_from timestamptz)\n"},
			{"               t.api_enabled_at, t.api_code, t.suspended_at, t.suspension_reason\n",
				"               t.api_enabled_at, t.api_code, t.suspended_at, t.suspension_reason,\n               t.rms_connected_at, t.feed_corrections_from\n"},
		}},
	} {
		_, mine := opBodyOf(t, up, c.create, c.fn)
		_, earlier := opBodyOf(t, c.earlier, c.create, c.fn)
		_, back := opBodyOf(t, down, c.create, c.fn)
		if undone, missing := opUndo(mine, c.edits); len(missing) > 0 || undone != earlier {
			t.Errorf("00166's %s is not the earlier statement with its edits (edits not held exactly once: %v)", c.fn, missing)
		}
		if back != earlier {
			t.Errorf("00166's Down does not give %s back verbatim", c.fn)
		}
		var live string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = $1 AND pronamespace = 'public'::regnamespace`, c.fn).Scan(&live); err != nil {
			t.Fatal(err)
		}
		if live != opNewestUpBody(t, c.fn) {
			t.Errorf("the live %s is not its newest migration's body", c.fn)
		}
	}
}

// ------------------------------------------------------------------ behaviour --

// TestOpSetRMSConnected_TheArgumentsAndTheSessionAreRefusedFirst: for both writers, a NULL business
// and a NULL switch are the one 22023 with the constant message and no field carrying a value; a dead
// session (every row of opDeadSessions) is 28000 with op_touch_session's message, before the arguments;
// the customer's role and the resolver calling either are 42501. Nothing is written by any of them: no
// mark, no business row, no operator row.
func TestOpSetRMSConnected_TheArgumentsAndTheSessionAreRefusedFirst(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	f := opSuspTenant(t, ctx, tx, "m1742 args "+opToken(t), "", "")
	actions := opRMSActions(t, ctx, tx)
	for _, w := range []struct {
		name, sql, refusal string
	}{
		{"op_set_rms_connected", setRMSConnectedSQL, rmsRefusal},
		{"op_set_feed_corrections", setFeedCorrectionsSQL, feedRefusal},
	} {
		for _, c := range []struct {
			what       string
			tenant, on any
		}{
			{"a NULL business", nil, true},
			{"a NULL switch", f.id, nil},
			{"both NULL", nil, nil},
		} {
			opWantClean(t, opExecAs(t, ctx, tx, "tappa_operator", w.sql, hash, c.tenant, c.on), sqlstateInvalidParameter, w.refusal,
				w.name+": "+c.what, hash, f.id.String())
		}
		for _, d := range opDeadSessions(t, ctx, tx) {
			opWantClean(t, opExecAs(t, ctx, tx, "tappa_operator", w.sql, d.hash, nil, nil), sqlstateInvalidAuthorization, touchRefusal00026,
				w.name+": "+d.name+" (the session before the arguments)", d.hash)
			opWantClean(t, opExecAs(t, ctx, tx, "tappa_operator", w.sql, d.hash, f.id, true), sqlstateInvalidAuthorization, touchRefusal00026,
				w.name+": "+d.name, d.hash, f.id.String())
		}
		for _, role := range []string{"tappa_app", "tappa_resolver"} {
			opWant(t, opExecAs(t, ctx, tx, role, w.sql, hash, f.id, true), sqlstateInsufficientPrivi, w.name+" as "+role)
		}
	}
	if m := opRMSOf(t, ctx, tx, f.id); m.rms != nil || m.feed != nil {
		t.Errorf("a refused call marked the business: %v / %v", m.rms, m.feed)
	}
	if d := opRMSActions(t, ctx, tx) - actions; d != 0 {
		t.Errorf("refused calls wrote %d business row(s)", d)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM operator_audit_log WHERE session_id = $1`, session); n != 0 {
		t.Errorf("refused calls wrote %d operator row(s) on the live session", n)
	}
}

// TestOpSetRMSConnected_TheMarksTheirRulesAndTheirRows walks one business through every transition,
// through the PRODUCT's accessors, with the caller's TimeZone far from UTC. At each step it reads the
// marks, the business's audit_log rows of each action and the operator rows of each kind (EXACTLY the
// rms shape: the session, the operator, the business, detail {}):
//   - mark connected: rms_connected_at inside the call; one 'tenant.rms_connected_set' row -- the
//     operator as actor, the business as target, `at` EQUAL to the mark (one clock read), detail
//     {"actor_kind": "operator"} --; one 'rms_connected_set' operator row;
//   - mark again: the FIRST instant is kept; a second row of each (the row says the act was applied);
//   - open the feed: feed_corrections_from inside the call; one 'tenant.feed_corrections_opened' row;
//   - clear the connection while the feed is open: REFUSED as a write that does not happen -- nil, both
//     marks unchanged, no 'tenant.rms_connected_cleared' row, the 'rms_connected_cleared' operator row;
//   - open again while open: the instant is kept;
//   - close, then open: the new instant is the second call's, later than the first;
//   - close, clear: both NULL; one 'tenant.feed_corrections_closed' row per close, one cleared row;
//   - open the feed on a business that is not connected: REFUSED the same way -- nil, NULL, no opened
//     row, the 'feed_corrections_opened' operator row.
func TestOpSetRMSConnected_TheMarksTheirRulesAndTheirRows(t *testing.T) {
	ctx, tx := opTx(t)
	if _, err := tx.Exec(ctx, `SET LOCAL TimeZone = 'Pacific/Kiritimati'`); err != nil {
		t.Fatal(err)
	}
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	f := opSuspTenant(t, ctx, tx, "m1742 marks "+opToken(t), "", "")
	want := func(step string, actions map[string]int, kinds map[string]int64) {
		t.Helper()
		for action, n := range actions {
			trail := opTenantTrail(t, ctx, tx, f.id, action)
			if len(trail) != n {
				t.Errorf("%s: %d %q row(s), want %d", step, len(trail), action, n)
				continue
			}
			for _, r := range trail {
				if r.actor == nil || *r.actor != a.id || r.target == nil || *r.target != f.id.String() || r.detail != opRMSTenantDetail {
					t.Errorf("%s: a %q row names actor %v, target %v, detail %s; want the operator, the business, %s", step, action, r.actor, r.target, r.detail, opRMSTenantDetail)
				}
			}
		}
		for kind, n := range kinds {
			if got := opSuspOperatorRows(t, ctx, tx, kind, session, f.id); got != n {
				t.Errorf("%s: %d %q operator row(s) of the exact shape, want %d", step, got, kind, n)
			}
		}
	}
	call := func(step string, fn func() error) (time.Time, time.Time) {
		t.Helper()
		start := opClock(t, ctx, tx)
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		return start, opClock(t, ctx, tx)
	}

	start, end := call("mark", func() error { return opRMSSet(t, ctx, tx, hash, f.id, true) })
	first := opRMSOf(t, ctx, tx, f.id)
	if !opWithin(first.rms, start, end) || first.feed != nil {
		t.Fatalf("after the mark the business holds %v / %v; want a time inside [%v, %v] and no feed", first.rms, first.feed, start, end)
	}
	if trail := opTenantTrail(t, ctx, tx, f.id, opRMSSetAction); len(trail) != 1 || !trail[0].at.Equal(*first.rms) {
		t.Errorf("the mark's business row is %+v; want one, `at` equal to the mark %v", trail, first.rms)
	}
	want("mark", map[string]int{opRMSSetAction: 1}, map[string]int64{"rms_connected_set": 1})

	call("mark again", func() error { return opRMSSet(t, ctx, tx, hash, f.id, true) })
	if m := opRMSOf(t, ctx, tx, f.id); m.rms == nil || !m.rms.Equal(*first.rms) {
		t.Errorf("a second mark moved the instant to %v; want the first %v", m.rms, first.rms)
	}
	want("mark again", map[string]int{opRMSSetAction: 2}, map[string]int64{"rms_connected_set": 2})

	start, end = call("open", func() error { return opFeedSet(t, ctx, tx, hash, f.id, true) })
	opened := opRMSOf(t, ctx, tx, f.id)
	if !opWithin(opened.feed, start, end) || !opSameTime(opened.rms, first.rms) {
		t.Fatalf("after the opening the business holds %v / %v; want the mark kept and a feed time inside [%v, %v]", opened.rms, opened.feed, start, end)
	}
	want("open", map[string]int{opFeedOpenedAction: 1}, map[string]int64{"feed_corrections_opened": 1})

	call("clear while open", func() error { return opRMSSet(t, ctx, tx, hash, f.id, false) })
	if m := opRMSOf(t, ctx, tx, f.id); m.rms == nil || !m.rms.Equal(*first.rms) || m.feed == nil || !m.feed.Equal(*opened.feed) {
		t.Errorf("clearing the connection while the feed is open left %v / %v; want both kept", m.rms, m.feed)
	}
	want("clear while open", map[string]int{opRMSClearedAction: 0}, map[string]int64{"rms_connected_cleared": 1})

	call("open again while open", func() error { return opFeedSet(t, ctx, tx, hash, f.id, true) })
	if m := opRMSOf(t, ctx, tx, f.id); m.feed == nil || !m.feed.Equal(*opened.feed) {
		t.Errorf("opening an open feed moved its instant to %v; want %v kept", m.feed, opened.feed)
	}
	want("open again while open", map[string]int{opFeedOpenedAction: 2}, map[string]int64{"feed_corrections_opened": 2})

	call("close", func() error { return opFeedSet(t, ctx, tx, hash, f.id, false) })
	if m := opRMSOf(t, ctx, tx, f.id); m.feed != nil || m.rms == nil {
		t.Errorf("after the close the business holds %v / %v; want the mark kept and no feed", m.rms, m.feed)
	}
	start, end = call("re-open", func() error { return opFeedSet(t, ctx, tx, hash, f.id, true) })
	reopened := opRMSOf(t, ctx, tx, f.id)
	if !opWithin(reopened.feed, start, end) || !reopened.feed.After(*opened.feed) {
		t.Errorf("the re-opened feed holds %v; want the new call's instant inside [%v, %v], after the first %v", reopened.feed, start, end, opened.feed)
	}
	want("re-open", map[string]int{opFeedOpenedAction: 3, opFeedClosedAction: 1}, map[string]int64{"feed_corrections_opened": 3, "feed_corrections_closed": 1})

	call("close again", func() error { return opFeedSet(t, ctx, tx, hash, f.id, false) })
	call("clear", func() error { return opRMSSet(t, ctx, tx, hash, f.id, false) })
	if m := opRMSOf(t, ctx, tx, f.id); m.rms != nil || m.feed != nil {
		t.Errorf("after the close and the clear the business holds %v / %v; want both NULL", m.rms, m.feed)
	}
	want("clear", map[string]int{opRMSClearedAction: 1, opFeedClosedAction: 2}, map[string]int64{"rms_connected_cleared": 2, "feed_corrections_closed": 2})

	call("open unconnected", func() error { return opFeedSet(t, ctx, tx, hash, f.id, true) })
	if m := opRMSOf(t, ctx, tx, f.id); m.rms != nil || m.feed != nil {
		t.Errorf("opening the feed on a business that is not connected left %v / %v; want both NULL", m.rms, m.feed)
	}
	want("open unconnected", map[string]int{opFeedOpenedAction: 3}, map[string]int64{"feed_corrections_opened": 4})
}

// TestOpSetRMSConnected_AnUnknownBusinessIsTheSameVoid: for an id no business has, both writers answer
// nil in both directions, write the operator row naming that id, and no business row anywhere -- the
// same answer a business that exists gets (ADR 0021 §2 v 7: no state oracle).
func TestOpSetRMSConnected_AnUnknownBusinessIsTheSameVoid(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	ghost := uuid.New()
	actions := opRMSActions(t, ctx, tx)
	for _, on := range []bool{true, false} {
		if err := opRMSSet(t, ctx, tx, hash, ghost, on); err != nil {
			t.Errorf("SetRMSConnected(unknown, %v): %v, want nil", on, err)
		}
		if err := opFeedSet(t, ctx, tx, hash, ghost, on); err != nil {
			t.Errorf("SetFeedCorrections(unknown, %v): %v, want nil", on, err)
		}
	}
	for _, k := range opRMSKinds {
		if n := opSuspOperatorRows(t, ctx, tx, k, session, ghost); n != 1 {
			t.Errorf("%d %q operator row(s) naming the unknown id, want 1", n, k)
		}
	}
	if d := opRMSActions(t, ctx, tx) - actions; d != 0 {
		t.Errorf("calls on an unknown id wrote %d business row(s)", d)
	}
}

// TestOpReadTenantDetail_ReturnsTheNamedBusinessesMarks: the SHIPPED overview statement, scanned by
// this file and by the product's phase two, returns each business's own two marks -- a connected
// business with its feed open, one connected with the feed closed, one with neither -- and a business
// is never given another's.
func TestOpReadTenantDetail_ReturnsTheNamedBusinessesMarks(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	tok := opToken(t)
	xact := opCommittedXact(t, ctx)
	open := opSuspTenant(t, ctx, tx, "m1742 read open "+tok, "", "")
	connected := opSuspTenant(t, ctx, tx, "m1742 read connected "+tok, "", "")
	plain := opSuspTenant(t, ctx, tx, "m1742 read plain "+tok, "", "")
	if _, err := tx.Exec(ctx, `UPDATE public.tenants SET rms_connected_at = '2026-11-01 08:00:00.123456+00', feed_corrections_from = '2026-11-02 09:00:00.654321+00' WHERE id = $1`, open.id); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE public.tenants SET rms_connected_at = '2026-10-01 07:00:00+00' WHERE id = $1`, connected.id); err != nil {
		t.Fatal(err)
	}
	for _, f := range []opSuspFixture{open, connected, plain} {
		m := opRMSOf(t, ctx, tx, f.id)
		same := func(o TenantOverview) bool {
			return o.ID == f.id && opSameTime(o.RMSConnectedAt, m.rms) && opSameTime(o.FeedCorrectionsFrom, m.feed)
		}
		rows, err := opReadDetailHead(t, ctx, tx, hash, opForgeDetail(t, ctx, tx, session, a.id, f.id, xact), f.id)
		if err != nil || len(rows) != 1 || !same(rows[0]) {
			t.Errorf("%s: the overview (this file's scan) read %d row(s), err %v; want its own marks %v / %v", f.name, len(rows), err, m.rms, m.feed)
		}
		raw := opForgeDetail(t, ctx, tx, session, a.id, f.id, xact)
		var o TenantOverview
		if err := opAs(t, ctx, tx, "tappa_operator", func(sp pgx.Tx) error {
			var e error
			o, e = readTenantDetail(ctx, sp, hash, readTicket{v: &raw}, f.id)
			return e
		}); err != nil || !same(o) {
			t.Errorf("%s: the overview (the product's scan) read %+v, err %v; want its own marks", f.name, o, err)
		}
	}
}

// ---------------------------------------------------------- who writes what --

// TestOperator00166_OnlyTheDefinerWritesTheMarks: tappa_app READS both marks of its own business
// (its table-level SELECT) and writes neither -- setting, clearing, one alone beside its own name, and
// a business born marked are each 42501; CONTROL: it reads its marks and saves its name. tappa_operator
// reads and writes nothing of tenants directly (42501). No role tappa_app, tappa_operator or an M11
// definer can become reaches an UPDATE or INSERT on a mark column. tappa_opdefiner's tenants lists are
// HEAD's: SELECT and UPDATE each end with the two marks, no INSERT.
func TestOperator00166_OnlyTheDefinerWritesTheMarks(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct{ role, priv, want string }{
		{"tappa_app", "UPDATE", opAppTenantsUpd},
		{"tappa_app", "INSERT", opAppTenantsIns},
		{"tappa_opdefiner", "SELECT", opDefinerTenantsSelHead},
		{"tappa_opdefiner", "UPDATE", opDefinerTenantsUpdHead},
		{"tappa_opdefiner", "INSERT", ""},
		{"tappa_operator", "SELECT", ""},
		{"tappa_operator", "UPDATE", ""},
	} {
		if got := opColumns(t, ctx, tx, c.role, "tenants", c.priv); got != c.want {
			t.Errorf("%s %s on tenants = (%s), want (%s)", c.role, c.priv, got, c.want)
		}
	}
	reachRows, err := tx.Query(ctx, `
		SELECT who.rolname || ' -> ' || r.rolname || ' ' || c.col || ' ' || p.priv
		  FROM pg_roles who JOIN pg_roles r ON pg_has_role(who.oid, r.oid, 'MEMBER')
		 CROSS JOIN unnest(ARRAY['rms_connected_at', 'feed_corrections_from']) AS c (col)
		 CROSS JOIN unnest(ARRAY['UPDATE', 'INSERT']) AS p (priv)
		 WHERE who.rolname IN ('tappa_app', 'tappa_operator', 'tappa_holdingdefiner', 'tappa_feedwriter', 'tappa_resolver')
		   AND has_column_privilege(r.oid, 'public.tenants', c.col, p.priv)
		 ORDER BY 1`)
	if err != nil {
		t.Fatalf("read the roles that reach the marks' writes: %v", err)
	}
	reach, err := pgx.CollectRows(reachRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read the roles that reach the marks' writes: %v", err)
	}
	if len(reach) != 0 {
		t.Errorf("roles tappa_app, tappa_operator or an M11 definer can use write a mark column: %v", reach)
	}

	f := opSuspTenant(t, ctx, tx, "m1742 grants "+opToken(t), "", "")
	asApp := func(sql string, args ...any) error {
		t.Helper()
		return opAs(t, ctx, tx, "tappa_app", func(sp pgx.Tx) error {
			if _, err := sp.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, f.id.String()); err != nil {
				return err
			}
			_, err := sp.Exec(ctx, sql, args...)
			return err
		})
	}
	for _, probe := range []struct {
		what, sql string
		args      []any
	}{
		{"marking itself connected", `UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, []any{f.id}},
		{"opening its own feed", `UPDATE tenants SET feed_corrections_from = clock_timestamp() WHERE id = $1`, []any{f.id}},
		{"clearing both", `UPDATE tenants SET rms_connected_at = NULL, feed_corrections_from = NULL WHERE id = $1`, []any{f.id}},
		{"a mark beside its own name", `UPDATE tenants SET name = name, rms_connected_at = rms_connected_at WHERE id = $1`, []any{f.id}},
		{"a business born marked", `INSERT INTO tenants (id, name, vat_number, business_type, structure, rms_connected_at)
		                            VALUES ($1, 'm1742 x', $2, 'cafe', 'single', clock_timestamp())`, []any{uuid.New(), "VAT-M1742-X-" + uuid.NewString()}},
	} {
		opWant(t, asApp(probe.sql, probe.args...), sqlstateInsufficientPrivi, "tappa_app: "+probe.what)
	}
	if err := opAs(t, ctx, tx, "tappa_app", func(sp pgx.Tx) error {
		if _, err := sp.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, f.id.String()); err != nil {
			return err
		}
		var rms, feed *time.Time
		if err := sp.QueryRow(ctx, `SELECT rms_connected_at, feed_corrections_from FROM tenants WHERE id = $1`, f.id).Scan(&rms, &feed); err != nil {
			return err
		}
		_, err := sp.Exec(ctx, `UPDATE tenants SET name = 'm1742 renamed' WHERE id = $1`, f.id)
		return err
	}); err != nil {
		t.Fatalf("CONTROL: tappa_app cannot read its own marks or save its own name (%v); the refusals above would not be the missing grants", err)
	}
	for _, probe := range []string{
		`SELECT rms_connected_at FROM public.tenants LIMIT 1`,
		`UPDATE public.tenants SET rms_connected_at = NULL WHERE false`,
	} {
		opWant(t, opExecAs(t, ctx, tx, "tappa_operator", probe), sqlstateInsufficientPrivi, "tappa_operator: "+probe)
	}
}

// TestOperator00166_TheCheckRefusesAFeedWithoutAConnection: the CHECK is the belt for every writer, the
// owner included (it bypasses RLS and holds every grant): opening the feed on a business that is not
// connected, and clearing the connection of a business whose feed is open, are 23514 naming
// tenants_feed_corrections_need_rms. CONTROL: both set, then both cleared in one statement, pass.
func TestOperator00166_TheCheckRefusesAFeedWithoutAConnection(t *testing.T) {
	ctx, tx := opTx(t)
	f := opSuspTenant(t, ctx, tx, "m1742 check "+opToken(t), "", "")
	opWantConstraint(t, opTry(t, ctx, tx, `UPDATE public.tenants SET feed_corrections_from = clock_timestamp() WHERE id = $1`, f.id),
		opRMSFeedCheck, "the owner opening the feed of a business that is not connected")
	opWantConstraint(t, opTry(t, ctx, tx, `INSERT INTO public.tenants (id, name, vat_number, business_type, structure, feed_corrections_from)
	                                        VALUES ($1, 'm1742 born open', $2, 'cafe', 'single', clock_timestamp())`, uuid.New(), "VAT-M1742-O-"+uuid.NewString()),
		opRMSFeedCheck, "the owner writing a business born with an open feed and no connection")
	if err := opTry(t, ctx, tx, `UPDATE public.tenants SET rms_connected_at = clock_timestamp(), feed_corrections_from = clock_timestamp() WHERE id = $1`, f.id); err != nil {
		t.Fatalf("CONTROL: both marks in one statement: %v", err)
	}
	opWantConstraint(t, opTry(t, ctx, tx, `UPDATE public.tenants SET rms_connected_at = NULL WHERE id = $1`, f.id),
		opRMSFeedCheck, "the owner clearing the connection while the feed is open")
	if err := opTry(t, ctx, tx, `UPDATE public.tenants SET rms_connected_at = NULL, feed_corrections_from = NULL WHERE id = $1`, f.id); err != nil {
		t.Fatalf("CONTROL: both cleared in one statement: %v", err)
	}
}

// TestOperator00166_TheRMSShapeAndTheLogKnowTheKinds: a row of each of the four kinds is refused by
// operator_audit_log_rms_shape (23514) when it names no business, names an account, carries a scope or
// a page, or carries a detail; the exact shape is accepted. op_begin_read accepts each kind as the
// log's filter (op_read_audit's list knows it).
func TestOperator00166_TheRMSShapeAndTheLogKnowTheKinds(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	tenant := uuid.New()
	for _, k := range opRMSKinds {
		for _, c := range []struct{ what, cols, vals string }{
			{"no business", "", ""},
			{"an account", ", target_tenant_id, target_admin_id", ", $3, $2"},
			{"a scope", ", target_tenant_id, target_scope", ", $3, 'tenant_detail'"},
			{"a page", ", target_tenant_id, page_number, page_size", ", $3, 1, 50"},
			{"a detail", ", target_tenant_id, detail", ", $3, '{\"rms\": \"x\"}'::jsonb"},
		} {
			sql := `INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id` + c.cols + `) VALUES ($4, $1, $2` + c.vals + `)`
			args := []any{session, a.id, tenant, k}
			if !strings.Contains(sql, "$3") {
				sql = strings.Replace(sql, "$4", "$3", 1)
				args = []any{session, a.id, k}
			}
			opWantConstraint(t, opTry(t, ctx, tx, sql, args...), opRMSShapeName, k+" with "+c.what)
		}
		if err := opTry(t, ctx, tx, `INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id) VALUES ($1, $2, $3, $4)`,
			k, session, a.id, tenant); err != nil {
			t.Errorf("CONTROL: %s of the exact shape: %v", k, err)
		}
		if _, err := opBegin(t, ctx, tx, hash, operatorAuditReadKind, opLogParams(k, 1, 50)); err != nil {
			t.Errorf("an audit read filtered to %q: %v", k, err)
		}
	}
}

// TestOperator00166_RLSKeepsEachBusinesssMarks is CLAUDE.md §8's isolation test for the two columns:
// as tappa_app in business A's context, a read of tenants WITHOUT a tenant filter sees A's row alone --
// never B's marks, B marked and A not; CONTROL: in B's context the same read sees B's marks.
func TestOperator00166_RLSKeepsEachBusinesssMarks(t *testing.T) {
	ctx, tx := opTx(t)
	tok := opToken(t)
	a := opSuspTenant(t, ctx, tx, "m1742 rls A "+tok, "", "")
	b := opSuspTenant(t, ctx, tx, "m1742 rls B "+tok, "", "")
	if _, err := tx.Exec(ctx, `UPDATE public.tenants SET rms_connected_at = clock_timestamp(), feed_corrections_from = clock_timestamp() WHERE id = $1`, b.id); err != nil {
		t.Fatal(err)
	}
	read := func(as uuid.UUID) (ids []uuid.UUID, marked int) {
		t.Helper()
		if err := opAs(t, ctx, tx, "tappa_app", func(sp pgx.Tx) error {
			if _, err := sp.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, as.String()); err != nil {
				return err
			}
			rows, err := sp.Query(ctx, `SELECT id, rms_connected_at IS NOT NULL AND feed_corrections_from IS NOT NULL FROM tenants`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id uuid.UUID
				var m bool
				if err := rows.Scan(&id, &m); err != nil {
					return err
				}
				ids = append(ids, id)
				if m {
					marked++
				}
			}
			return rows.Err()
		}); err != nil {
			t.Fatalf("read tenants as tappa_app: %v", err)
		}
		return ids, marked
	}
	if ids, marked := read(a.id); !slices.Equal(ids, []uuid.UUID{a.id}) || marked != 0 {
		t.Errorf("in A's context tappa_app sees %v (%d marked), want A's row alone, unmarked", ids, marked)
	}
	if ids, marked := read(b.id); !slices.Equal(ids, []uuid.UUID{b.id}) || marked != 1 {
		t.Errorf("CONTROL: in B's context tappa_app sees %v (%d marked), want B's row, marked", ids, marked)
	}
}

// ------------------------------------------------------------------------ Down --

// TestOperator00166_TheDownRefusesAMarkAndOtherwiseGivesBack00165 is the card's migration criteria, in
// this test's transaction (rolled back), with the tables the Down names locked first (lockForDowns)
// and committed marks set aside inside it:
//   - (a) a business marked connected, and one with its feed open: the Down is 55000 naming 00166 and
//     changes nothing (the columns, the writers and the kind CHECK stay);
//   - (c) a runner that is neither superuser nor BYPASSRLS (tappa_app): the Down is 42501 before it
//     reads or locks anything, and changes nothing;
//   - (b) with no mark: the Down takes no strong lock outside the tables it names, drops the two
//     columns, the CHECK, the two writers and the rms shape; the overview reads 00063's columns; the
//     kind CHECK is 00107's twenty-six, VALIDATED with none of the four kinds' rows, NOT VALID with one
//     (the row stays); tappa_opdefiner's tenants lists are 00063's; and the Up runs again to HEAD's
//     catalogue. 00167 (M17-43) replaces the kind CHECK and two of the bodies again, so (b) walks 00167's Down
//     first and its Up last (TestEmployment00167_TheDown holds those two); (a) and (c) run at HEAD.
func TestOperator00166_TheDownRefusesAMarkAndOtherwiseGivesBack00165(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, op00166File)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, opRMSDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00166's Down, want %v", got, opRMSDownTables)
	}
	// 00167 replaces op_begin_read and op_read_audit on top of 00166's, and 00173 (M17-44) replaces 00167's two op_*
	// scope functions and its CHECKs, and 00175 (M17-45) 00173's, and 00176 (M17-47) 00175's -- whose belt also reads
	// 00166's rms_connected_at: goose's order walks 00176's Down, then 00175's, 00173's and 00167's, before 00166's,
	// and their Ups after. Since Q13-S2, 00185 (M16-55, written as 00121) replaces the two bodies and the kind CHECK on
	// top of 00167's: its Down runs first and its Up last.
	up167, down167 := opMigrationSections(t, employmentFile)
	up173, down173 := opMigrationSections(t, shiftsReadFile)
	up175, down175 := opMigrationSections(t, leaveReadFile)
	up176, down176 := opMigrationSections(t, weekLockAPIFile)
	up177, down177 := opMigrationSections(t, shiftsWriteScopeFile)
	up185, down185 := opMigrationSections(t, businessDeletionFile)
	walked := slices.Concat(opRMSDownTables, downTables(down167), downTables(down173), downTables(down175), downTables(down176), downTables(down177),
		downTables(down185))
	slices.Sort(walked)
	walked = slices.Compact(walked)
	lockForDowns(t, ctx, tx, walked)
	aiExec(t, ctx, tx, opRMSMarkSetAsideSQL)
	aiExec(t, ctx, tx, employmentSetAsideSQL)
	aiExec(t, ctx, tx, shiftsReadSetAsideSQL)
	aiExec(t, ctx, tx, leaveReadSetAsideSQL)
	aiExec(t, ctx, tx, weekLockAPISetAsideSQL)
	aiExec(t, ctx, tx, shiftsWriteScopeSetAsideSQL)
	aiExec(t, ctx, tx, businessDeletionSetAsideSQL)
	a := opNewActive(t, ctx, tx)
	_, session := opNewSession(t, ctx, tx, a.id, true)

	type schema struct {
		columns, writers, checks, shapes int64
		detail, kinds                    string
		kindsValid                       bool
		sel, upd                         string
	}
	read := func(q pgx.Tx) schema {
		t.Helper()
		var s schema
		s.columns = opInt(t, ctx, q, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.tenants'::regclass
		                               AND attname IN ('rms_connected_at', 'feed_corrections_from') AND NOT attisdropped`)
		s.writers = opInt(t, ctx, q, `SELECT count(*) FROM pg_proc WHERE proname IN ('op_set_rms_connected', 'op_set_feed_corrections')`)
		s.checks = opInt(t, ctx, q, `SELECT count(*) FROM pg_constraint WHERE conname = $1`, opRMSFeedCheck)
		s.shapes = opInt(t, ctx, q, `SELECT count(*) FROM pg_constraint WHERE conname = $1`, opRMSShapeName)
		// The name is resolved when the read RUNS (to_regprocedure of a parameter), not when it is parsed:
		// a '…'::regprocedure literal is folded to an OID at parse time, and pgx's statement cache keeps
		// that parse, so after the Down drops and re-creates the function the cached read asked about
		// the dropped OID and got NULL (CI, run 51686051617). A missing function reads as a marker that
		// matches no shape, so the snapshot still tells it apart.
		if err := q.QueryRow(ctx, `SELECT coalesce(pg_get_function_result(to_regprocedure($1)), '(no such function)')`,
			"public.op_read_tenant_detail(text, text, uuid)").Scan(&s.detail); err != nil {
			t.Fatal(err)
		}
		s.kinds, s.kindsValid = opConstraint(t, ctx, q, "operator_audit_log", "operator_audit_log_kind_check")
		s.sel = opColumns(t, ctx, q, "tappa_opdefiner", "tenants", "SELECT")
		s.upd = opColumns(t, ctx, q, "tappa_opdefiner", "tenants", "UPDATE")
		return s
	}
	atHead := func(s schema, when string) {
		t.Helper()
		if s.columns != 2 || s.writers != 2 || s.checks != 1 || s.shapes != 1 || s.detail != opReadDetailResultHead ||
			s.kinds != opKindCheckDef(opAuditKinds) || !s.kindsValid || s.sel != opDefinerTenantsSelHead || s.upd != opDefinerTenantsUpdHead {
			t.Errorf("%s: %+v; want 00166's catalogue", when, s)
		}
	}
	clearKinds := func(q pgx.Tx) {
		t.Helper()
		opMustHoldTheTablesLockExclusive(t, ctx, q)
		for _, s := range []string{
			`ALTER TABLE public.operator_audit_log DISABLE TRIGGER operator_audit_log_append_only`,
			`DELETE FROM public.operator_audit_log WHERE kind = ANY ($1)`,
			`ALTER TABLE public.operator_audit_log ENABLE TRIGGER operator_audit_log_append_only`,
		} {
			var err error
			if strings.Contains(s, "$1") {
				_, err = q.Exec(ctx, s, slices.Concat(opRMSKinds, []string{"oauth_client_scopes_changed"}, opAuditKindsAddedBy[opBusinessDeletionMigration]))
			} else {
				_, err = q.Exec(ctx, s)
			}
			if err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	atHead(read(tx), "at HEAD")

	// (a) A mark: refused, nothing changed.
	for _, c := range []struct{ what, sql string }{
		{"a business marked connected", `UPDATE public.tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`},
		{"a business with its feed open", `UPDATE public.tenants SET rms_connected_at = clock_timestamp(), feed_corrections_from = clock_timestamp() WHERE id = $1`},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			f := opSuspTenant(t, ctx, sp, "m1742 down "+opToken(t), "", "")
			if _, err := sp.Exec(ctx, c.sql, f.id); err != nil {
				t.Fatal(err)
			}
			err := holdingNestedRun(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, opRMSDownRefusalTag) {
				t.Fatalf("the Down over %s answered %v, want 55000 naming 00166", c.what, err)
			}
			atHead(read(sp), "after the refused Down over "+c.what)
		})
	}

	// (c) The runner guard: as tappa_app, refused before anything is read or locked.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, opRMSDownRefusalTag+": the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00166's runner guard", err)
		}
		atHead(read(sp), "after the Down as tappa_app")
	})

	// (b) No mark: the Down gives 00165's catalogue back, and the Up takes HEAD's again.
	for _, withRow := range []bool{false, true} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			clearKinds(sp)
			var row uuid.UUID
			if withRow {
				named := uuid.New()
				row = opLogInsert(t, ctx, sp, opLogRow{kind: "rms_connected_set", session: &session, actor: &a.id, tenant: &named})
			}
			opRunSection(t, ctx, sp, down185, "00185 Down")
			opRunSection(t, ctx, sp, down177, "00177 Down")
			opRunSection(t, ctx, sp, down176, "00176 Down")
			opRunSection(t, ctx, sp, down175, "00175 Down")
			opRunSection(t, ctx, sp, down173, "00173 Down")
			opRunSection(t, ctx, sp, down167, "00167 Down")
			opRunSection(t, ctx, sp, down, "00166 Down")
			if extra := strongTableLocksOutside(t, ctx, sp, walked); len(extra) > 0 {
				t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
			}
			s := read(sp)
			wantKinds := opKindCheckDef(opAuditKinds107)
			if withRow {
				wantKinds += " NOT VALID"
			}
			if s.columns != 0 || s.writers != 0 || s.checks != 0 || s.shapes != 0 || s.detail != opReadDetailResult63 ||
				s.kinds != wantKinds || s.kindsValid == withRow || s.sel != opDefinerTenantsSel63 || s.upd != opDefinerTenantsUpd63 {
				t.Errorf("after the Down (a row of the four kinds: %v): %+v; want 00165's catalogue, kinds %s", withRow, s, wantKinds)
			}
			if withRow && opInt(t, ctx, sp, `SELECT count(*) FROM public.operator_audit_log WHERE id = $1`, row) != 1 {
				t.Error("the Down removed an operator row (operator_audit_log is append-only)")
			}
			if withRow {
				return
			}
			opRunSection(t, ctx, sp, up, "00166 Up again")
			opRunSection(t, ctx, sp, up167, "00167 Up again")
			opRunSection(t, ctx, sp, up173, "00173 Up again")
			opRunSection(t, ctx, sp, up175, "00175 Up again")
			opRunSection(t, ctx, sp, up176, "00176 Up again")
			opRunSection(t, ctx, sp, up177, "00177 Up again")
			opRunSection(t, ctx, sp, up185, "00185 Up again")
			atHead(read(sp), "after the Up again")
		})
	}
}

// ------------------------------------------------------------------- the race --

// The race's two calls: clear the connection and open the feed. A real call runs as tappa_operator
// (holdingCall); a mutant runs as the owner, through a copy of the writer in the caller's own pg_temp
// (opRMSPlantMutant) -- the owner is the bootstrap superuser, so the copy needs no grant.
const (
	opRMSRaceClearSQL = `SELECT public.op_set_rms_connected($1, $2, false)`
	opRMSRaceOpenSQL  = `SELECT public.op_set_feed_corrections($1, $2, true)`
	opRMSMutClearSQL  = `SELECT pg_temp.m1742_mutant_clear($1, $2, false)`
	opRMSMutOpenSQL   = `SELECT pg_temp.m1742_mutant_open($1, $2, true)`
)

// opRMSGuard is one guard of the two writers a CONTROL removes from its copy -- each a text of the
// live body (pg_proc.prosrc) and what it becomes; a replacement that does not find its text exactly
// once fails the test, so a CONTROL can never run an unchanged copy.
type opRMSGuard struct{ name, from, to string }

var (
	// The row lock both writers take before their UPDATE.
	opRMSLockGuard = opRMSGuard{"the row lock FOR NO KEY UPDATE",
		"          WHERE t.id = p_tenant_id\n            FOR NO KEY UPDATE;",
		"          WHERE t.id = p_tenant_id;"}
	// The state predicate in each UPDATE's own WHERE: the clear writes only while the feed is closed,
	// the open only on a connected business.
	opRMSClearPredicate = opRMSGuard{"the clear's `feed_corrections_from IS NULL`",
		"                 WHERE t.id = p_tenant_id\n                   AND t.feed_corrections_from IS NULL;",
		"                 WHERE t.id = p_tenant_id;"}
	opRMSOpenPredicate = opRMSGuard{"the open's `rms_connected_at IS NOT NULL`",
		"                 WHERE t.id = p_tenant_id\n                   AND t.rms_connected_at IS NOT NULL;",
		"                 WHERE t.id = p_tenant_id;"}
	// The handler that turns a CHECK refusal (23514) into the writer's constant 22023: aimed at a
	// SQLSTATE nothing raises, so the CHECK's own error reaches the caller.
	opRMSHandlerGuard = opRMSGuard{"the integrity_constraint_violation handler",
		"        WHEN integrity_constraint_violation THEN",
		"        WHEN SQLSTATE 'ZZ966' THEN"}
)

// opRMSPlantMutant creates, on c's own session, pg_temp copies of the two LIVE writers' bodies with
// guards removed -- m1742_mutant_clear (op_set_rms_connected's) and m1742_mutant_open
// (op_set_feed_corrections's), SECURITY INVOKER. Nothing is planted in the shared catalogue: a
// pg_temp function is visible to its own session alone and goes with the connection. (A mutant
// planted by CREATE OR REPLACE in a transaction that rolls back cannot carry this race: the other
// caller does not see an uncommitted function, and the first caller must COMMIT its UPDATE for the
// second to re-read it -- which would commit the mutant into the catalogue every parallel package
// shares.)
func opRMSPlantMutant(t *testing.T, ctx context.Context, owner, c *pgx.Conn, guards ...opRMSGuard) {
	t.Helper()
	for fn, copyName := range map[string]string{"op_set_rms_connected": "m1742_mutant_clear", "op_set_feed_corrections": "m1742_mutant_open"} {
		var body string
		if err := owner.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid = to_regprocedure('public.'||$1||'(text,uuid,boolean)')`, fn).Scan(&body); err != nil {
			t.Fatalf("read %s's live body: %v", fn, err)
		}
		for _, g := range guards {
			if g == opRMSClearPredicate && fn != "op_set_rms_connected" || g == opRMSOpenPredicate && fn != "op_set_feed_corrections" {
				continue
			}
			if n := strings.Count(body, g.from); n != 1 {
				t.Fatalf("PREMISE: %s's live body holds %s %d time(s), want once -- the CONTROL would not remove it", fn, g.name, n)
			}
			body = strings.Replace(body, g.from, g.to, 1)
		}
		if strings.Contains(body, "$mut$") {
			t.Fatal("PREMISE: the body carries the copy's dollar quote")
		}
		if _, err := c.Exec(ctx, `CREATE FUNCTION pg_temp.`+copyName+`(p_session text, p_tenant_id uuid, p_on boolean)
		    RETURNS void LANGUAGE plpgsql VOLATILE SET search_path = pg_catalog, pg_temp AS $mut$`+body+`$mut$`); err != nil {
			t.Fatalf("plant %s: %v", copyName, err)
		}
	}
}

// opRMSCallAsOwner runs one statement in a READ COMMITTED transaction of its own on c, as the
// connection's role (the owner), and commits -- the mutants' holdingCall.
func opRMSCallAsOwner(ctx context.Context, c *pgx.Conn, sql string, args ...any) error {
	tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '20s'`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// opRMSRace is one race's set-up: a committed fixture, the two callers' connections and sessions and
// a third connection that holds the business's row while both callers come to wait on it.
type opRMSRace struct {
	f             *holdingLive
	clear, open   *pgx.Conn
	clearH, openH string
	holder        *pgx.Conn
	mutant        bool
	clearS, openS string
	tenants       []uuid.UUID
}

func opRMSRaceOn(t *testing.T, f *holdingLive, guards ...opRMSGuard) *opRMSRace {
	t.Helper()
	r := &opRMSRace{f: f, clear: f.conn(t), open: f.conn(t), holder: f.connect(t, f.ctx),
		clearS: opRMSRaceClearSQL, openS: opRMSRaceOpenSQL}
	// One operator session per caller: calls of ONE session queue on op_touch_session's row and
	// could never race (holdingops_test.go's measured note).
	r.clearH, _ = f.newSession(t, f.ctx)
	r.openH, _ = f.newSession(t, f.ctx)
	if len(guards) > 0 {
		r.mutant, r.clearS, r.openS = true, opRMSMutClearSQL, opRMSMutOpenSQL
		opRMSPlantMutant(t, f.ctx, f.owner, r.clear, guards...)
		opRMSPlantMutant(t, f.ctx, f.owner, r.open, guards...)
	}
	return r
}

// opRMSRaceRound is one round's outcome: each caller's error and the business's state after both.
type opRMSRaceRound struct {
	tenant              uuid.UUID
	clearErr, openErr   error
	connected, feedOpen bool
	broken              int64 // businesses with a feed and no connection: the invariant, measured
	opened, cleared     int64 // the business's own audit rows of the two writes
	opRows              map[string]int64
}

// round commits a new business that is connected with its feed closed, holds its row from the third
// connection, starts both calls, waits until both wait on the row (pg_locks), releases it, and reads
// what the two calls left. The order the two then take is the lock queue's, not the test's: either
// may go first, and a round's checks accept both serial outcomes.
func (r *opRMSRace) round(t *testing.T) opRMSRaceRound {
	t.Helper()
	ctx, f := r.f.ctx, r.f
	tenant := f.tenant(t, "Europe/Malta", nil)
	if _, err := f.owner.Exec(ctx, `UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, tenant); err != nil {
		t.Fatalf("mark the race's business connected: %v", err)
	}
	r.tenants = append(r.tenants, tenant)
	hold, err := r.holder.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `SELECT 1 FROM tenants WHERE id = $1 FOR UPDATE`, tenant); err != nil {
		t.Fatalf("hold the business's row: %v", err)
	}
	call := holdingCall
	if r.mutant {
		call = opRMSCallAsOwner
	}
	out := opRMSRaceRound{tenant: tenant}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); out.clearErr = call(ctx, r.clear, r.clearS, r.clearH, tenant) }()
	go func() { defer wg.Done(); out.openErr = call(ctx, r.open, r.openS, r.openH, tenant) }()
	opRMSWaitForBoth(t, f, r.clear, r.open)
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	m := opRMSOf(t, ctx, f.owner, tenant)
	out.connected, out.feedOpen = m.rms != nil, m.feed != nil
	out.broken = opInt(t, ctx, f.owner, `SELECT count(*) FROM tenants WHERE id = $1 AND feed_corrections_from IS NOT NULL AND rms_connected_at IS NULL`, tenant)
	out.opened = opInt(t, ctx, f.owner, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`, tenant, opFeedOpenedAction)
	out.cleared = opInt(t, ctx, f.owner, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`, tenant, opRMSClearedAction)
	out.opRows = map[string]int64{}
	for _, kind := range []string{"rms_connected_cleared", "feed_corrections_opened"} {
		out.opRows[kind] = opInt(t, ctx, f.owner, `SELECT count(*) FROM operator_audit_log WHERE target_tenant_id = $1 AND kind = $2`, tenant, kind)
	}
	return out
}

// opRMSWaitForBoth waits until both callers' connections wait on a lock (pg_locks, not granted):
// the interleave is the held row, not a sleep. A caller that never comes to wait within 5 s is
// reported and the round goes on, so its outcome is still checked.
func opRMSWaitForBoth(t *testing.T, f *holdingLive, a, b *pgx.Conn) {
	t.Helper()
	pids := []uint32{a.PgConn().PID(), b.PgConn().PID()}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if opInt(t, f.ctx, f.owner, `SELECT count(DISTINCT pid) FROM pg_locks WHERE NOT granted AND pid = ANY($1)`, pids) == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("the two callers did not both come to wait on the held row within 5 s -- the round did not interleave")
}

// opRMSRaceFindings is the race's check: a round is right when neither caller saw an error, the
// business holds one of the two serial outcomes -- (connected, feed open): the open applied and the
// clear a no-op; or (not connected, feed closed): the clear applied and the open a no-op --, the
// invariant holds, the business's own audit rows are exactly the change that happened, and each
// accepted call left its operator row. It returns what is wrong, each finding naming the SQLSTATE
// a caller saw, so a CONTROL can say which guard's absence it caught.
func opRMSRaceFindings(o opRMSRaceRound) []string {
	var out []string
	for who, err := range map[string]error{"the clear": o.clearErr, "the open": o.openErr} {
		if err == nil {
			continue
		}
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			out = append(out, who+" answered SQLSTATE "+pg.Code+" ("+pg.ConstraintName+")")
		} else {
			out = append(out, who+" answered "+err.Error())
		}
	}
	if o.broken != 0 {
		out = append(out, "the invariant is broken: a feed without a connection")
	}
	switch {
	case o.connected && o.feedOpen:
		if o.opened != 1 || o.cleared != 0 {
			out = append(out, "(connected, feed open) with the wrong trail")
		}
	case !o.connected && !o.feedOpen:
		if o.cleared != 1 || o.opened != 0 {
			out = append(out, "(not connected, feed closed) with the wrong trail")
		}
	default:
		out = append(out, "the end state is neither serial outcome")
	}
	if o.clearErr == nil && o.opRows["rms_connected_cleared"] != 1 || o.openErr == nil && o.opRows["feed_corrections_opened"] != 1 {
		out = append(out, "an accepted call left no operator row")
	}
	slices.Sort(out)
	return out
}

// opRMSRaceFixture is the committed fixture of the race tests: holdingLive's (an operator, its
// session, its connections, the operator-tables lock SHARED -- the exclusive holders, the Down walks
// among them, wait for it), and a cleanup that clears both marks of every business the rounds made
// BEFORE that lock goes: 00166's Down refuses while a business is marked, and the walks set committed
// marks aside only inside their own transaction (opRMSMarkSetAsideSQL).
func opRMSRaceFixture(t *testing.T) (*holdingLive, *[]*opRMSRace) {
	t.Helper()
	f := holdingLiveFixture(t)
	races := &[]*opRMSRace{}
	t.Cleanup(func() {
		var ids []uuid.UUID
		for _, r := range *races {
			ids = append(ids, r.tenants...)
		}
		if _, err := f.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = ANY($1)`, ids); err != nil {
			t.Errorf("cleanup: clear the race's marks: %v", err)
		}
	})
	return f, races
}

// TestOpSetRMSConnected_AClearAndAnOpenRaceToOneSerialOutcome: on a business that is connected with
// its feed closed, "clear the connection" (op_set_rms_connected off) and "open the feed"
// (op_set_feed_corrections on) race from two operator sessions on two connections, sixteen rounds,
// each interleaved by a third connection holding the business's row until both callers wait on it.
// Every round ends in one of the two serial outcomes, neither caller sees 22023 or 23514, the
// invariant holds, and the business's audit rows are the change that happened (opRMSRaceFindings).
// -race.
//
// WHAT ORDERS THE RACE, measured by reading the two bodies (00166 §8, §9): each writer takes
// `PERFORM … WHERE t.id = p_tenant_id FOR NO KEY UPDATE`, then writes with ONE UPDATE whose own
// WHERE carries the state predicate -- the clear `AND t.feed_corrections_from IS NULL`, the open `AND
// t.rms_connected_at IS NOT NULL`. In READ COMMITTED an UPDATE that waits on a row lock re-evaluates
// its WHOLE WHERE on the newest row version once the holder commits (EvalPlanQual), so the second
// writer's predicate sees the first's change with or without the explicit lock: the lock alone is
// not the guard. The LOCK-NOT-LOAD-BEARING case (below) removes it and expects the race still right;
// it is a measured claim about the product, not a control.
//
// CONTROL A removes the lock AND both predicates: the second writer's UPDATE then applies on the
// first's result, its new row breaks tenants_feed_corrections_need_rms, and the writer's handler
// turns the 23514 into 22023 -- every round the check is red on a caller's 22023.
// CONTROL B removes the lock, both predicates AND that handler: the CHECK is the last guard -- the
// 23514 naming it reaches the caller and the invariant still holds in every round.
func TestOpSetRMSConnected_AClearAndAnOpenRaceToOneSerialOutcome(t *testing.T) {
	f, races := opRMSRaceFixture(t)
	run := func(rounds int, guards ...opRMSGuard) []opRMSRaceRound {
		r := opRMSRaceOn(t, f, guards...)
		*races = append(*races, r)
		var out []opRMSRaceRound
		for i := 0; i < rounds; i++ {
			out = append(out, r.round(t))
		}
		return out
	}

	// The product: every round right; both outcomes are reachable, but which one a round takes is the
	// lock queue's -- not asserted.
	outcomes := map[bool]int{}
	for i, o := range run(16) {
		if fs := opRMSRaceFindings(o); len(fs) != 0 {
			t.Errorf("round %d: %v", i, fs)
		}
		outcomes[o.connected]++
	}
	t.Logf("the product's rounds: %d ended connected with the feed open, %d not connected", outcomes[true], outcomes[false])

	// LOCK-NOT-LOAD-BEARING: the explicit row lock alone removed -- the predicates keep the race right.
	// Not a control: it shows the lock is not what guards the race (the lock is B14's FOUND and the
	// clock-after-lock order, ADR 0021 §2 vii).
	for i, o := range run(8, opRMSLockGuard) {
		if fs := opRMSRaceFindings(o); len(fs) != 0 {
			t.Errorf("lock-not-load-bearing (no FOR NO KEY UPDATE), round %d: %v -- the explicit lock is a guard after all; the ADR 0021 M17-42 note must say so", i, fs)
		}
	}

	// CONTROL A: the lock and both predicates removed -- the check is red on the translated CHECK.
	for i, o := range run(4, opRMSLockGuard, opRMSClearPredicate, opRMSOpenPredicate) {
		fs := opRMSRaceFindings(o)
		if !slices.ContainsFunc(fs, func(s string) bool { return strings.Contains(s, "SQLSTATE 22023") }) {
			t.Errorf("CONTROL A (no lock, no predicates), round %d: findings %v, want a caller's 22023 -- the check would not see the guards go", i, fs)
		}
		if o.broken != 0 {
			t.Errorf("CONTROL A, round %d: the invariant broke", i)
		}
	}

	// CONTROL B: every guard but the CHECK removed -- the database still refuses the break.
	for i, o := range run(4, opRMSLockGuard, opRMSClearPredicate, opRMSOpenPredicate, opRMSHandlerGuard) {
		fs := opRMSRaceFindings(o)
		if !slices.ContainsFunc(fs, func(s string) bool { return strings.Contains(s, "SQLSTATE 23514 ("+opRMSFeedCheck+")") }) {
			t.Errorf("CONTROL B (only the CHECK left), round %d: findings %v, want a caller's 23514 naming %s", i, fs, opRMSFeedCheck)
		}
		if o.broken != 0 || slices.Contains(fs, "the end state is neither serial outcome") {
			t.Errorf("CONTROL B, round %d: the invariant broke with only the CHECK left: %v", i, fs)
		}
	}
}
