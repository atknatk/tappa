package db

// fazf_populated_test.go -- Faz F's migrations (00166 M17-42, 00167 M17-43, 00168 M17-46, since M17-44 00173 and,
// since M17-45, 00175)
// walked Down to 00165 and Up again over a POPULATED database: CI's, after `make seed` and with every row the parallel
// packages committed before this test's snapshot. The empty database is CI's own `make migrate`; this is the other
// half. Everything runs in opTx's ONE transaction, rolled back at the end: 00166's Down drops two tenants columns, and a
// committed walk would spend attnums (CLAUDE.md §6).

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// fzFiles are Faz F's migrations, oldest first: the Downs run newest first, the Ups oldest first. 00173 (M17-44) rewrites
// 00167's four scope CHECKs and its two op_* scope functions, so 00167's Down can only follow 00173's and the catalogue
// is HEAD's again only after 00173's Up; 00175 (M17-45) rewrites 00173's the same way and adds the approved leave's
// period index on leave_records; 00176 (M17-47) rewrites 00175's the same way, adds work_week_locks.source and its two
// CHECKs, and rewrites the week lock's belt, which reads 00166's rms_connected_at; 00177 (M17-44b) rewrites 00176's
// scope places the same way and creates nothing. 00178 (M17-44b's plan half) stays applied, as 00174 does: it touches
// none of these files' objects, and its Down takes the plan tables' ACCESS EXCLUSIVE lock (TestShiftsWrite00178_TheDown
// is its own proof).
//
// "NEWEST FIRST" IS THE ORDER WITHIN fzFiles, NOT GOOSE'S ORDER OVER THE CHAIN. The walk runs 00173's Down while 00174
// (M17-44's period index on planned_shifts) stays applied, where goose would take 00174 back first, after 00175. That is
// harmless: 00174 creates one index on planned_shifts and touches nothing these five files create, drop or rewrite. It is
// left out on purpose, because its Down takes planned_shifts' ACCESS EXCLUSIVE lock and no scope walk locks the plan. Its
// own populated proof is TestShifts00174_TheIndexGoesBackOverAPopulatedPlan. A file added to fzFiles goes in goose's
// place in this list. Since Q13-S2, 00185 (M16-55, written as 00121) is the newest: it replaces op_begin_read,
// op_read_audit and the audit kind CHECK on top of 00167's, so its Down runs first and its Up last; 00182-00184
// (M16-51) stay applied, as 00174 and 00178 do -- they touch none of these files' objects.
var fzFiles = []string{op00166File, employmentFile, fvFile, shiftsReadFile, leaveReadFile, weekLockAPIFile, shiftsWriteScopeFile,
	businessDeletionFile}

// fzCounted are the tables the walk touches whose rows are counted, each with the column naming its business ("" =
// tenant-less: oauth_clients is the operator's register, ADR 0047).
var fzCounted = []struct{ table, business string }{
	{"tenants", "id"},
	{"employees", "tenant_id"},
	{"employee_unit_assignments", "tenant_id"},
	{"punch_events", "tenant_id"},
	{"oauth_clients", ""},
	{"oauth_grants", "tenant_id"},
	{"oauth_codes", "tenant_id"},
	{"oauth_tokens", "tenant_id"},
	{"work_week_locks", "tenant_id"},
}

// fzNew are the objects the Ups create and the Downs drop (punch_events_v1 is the other way round: 00168's Up replaces
// it, its Down brings it back; 00173 creates and drops nothing, it rewrites; 00175 rewrites and adds one index). The
// catalogue at 00165 holds none of them; HEAD's holds every one.
var fzNew = []string{
	"tenants.rms_connected_at ", "tenants.feed_corrections_from ",
	"tenants.tenants_feed_corrections_need_rms ", "operator_audit_log.operator_audit_log_rms_shape ",
	"operator_audit_log.operator_audit_log_oauth_client_scopes_shape ", "punch_events.punch_events_version_status ",
	"op_set_rms_connected(", "op_set_feed_corrections(", "op_set_oauth_client_scopes(",
	"transaction_voids.transaction_voids_punch_feed ",
	"leave_records." + leaveReadIndex + " ",
	"work_week_locks.source ", "work_week_locks.work_week_locks_source_known ",
	"work_week_locks.work_week_locks_panel_names_an_actor ",
}

// fzCatalogue is what the migrations create or replace, read from the catalogue: the two columns with their
// grants, the constraints by name with their text (NOT VALID left out: a kind CHECK goes back NOT VALID over an audit
// row of a later kind, and the Ups ignore the flag too), the functions with their owner, body md5, grants and
// SECURITY DEFINER flag, the void trigger, 00175's index with its definition, and 00168's own surface (fvSurface).
func fzCatalogue(t *testing.T, ctx context.Context, q opQuerier) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(fvStr(t, ctx, q, `
		SELECT coalesce(string_agg('tenants.' || attname || ' ' || format_type(atttypid, atttypmod) || ' ' ||
		                           coalesce((SELECT string_agg(a::text, ',' ORDER BY a::text) FROM unnest(attacl) AS a), '-'),
		                           E'\n' ORDER BY attname), '')
		  FROM pg_attribute WHERE attrelid = 'public.tenants'::regclass AND NOT attisdropped
		   AND attname IN ('rms_connected_at', 'feed_corrections_from')`) + "\n")
	b.WriteString(fvStr(t, ctx, q, `
		SELECT coalesce(string_agg(conrelid::regclass::text || '.' || conname || ' ' || replace(pg_get_constraintdef(oid), ' NOT VALID', ''),
		                           E'\n' ORDER BY conrelid::regclass::text, conname), '')
		  FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		   AND conname IN ('tenants_feed_corrections_need_rms', 'operator_audit_log_kind_check', 'operator_audit_log_rms_shape',
		                   'operator_audit_log_oauth_client_scopes_shape', 'employee_unit_assignments_source_known',
		                   'oauth_clients_allowed_scopes_shape', 'oauth_codes_scopes_shape', 'oauth_grants_scopes_shape',
		                   'oauth_tokens_scopes_shape', 'admin_preferences_key_known', 'punch_events_version_status',
		                   'punch_events_v1', 'work_week_locks_source_known', 'work_week_locks_panel_names_an_actor')`) + "\n")
	// 00176's column with its type, NOT NULL, DEFAULT and grants, beside actor_id (NOT NULL at 00165, nullable at HEAD).
	b.WriteString(fvStr(t, ctx, q, `
		SELECT coalesce(string_agg('work_week_locks.' || a.attname || ' ' || format_type(a.atttypid, a.atttypmod) || ' notnull=' ||
		                           a.attnotnull::text || ' ' || coalesce(pg_get_expr(d.adbin, d.adrelid), '-') || ' ' ||
		                           coalesce((SELECT string_agg(x::text, ',' ORDER BY x::text) FROM unnest(a.attacl) AS x), '-'),
		                           E'\n' ORDER BY a.attname), '')
		  FROM pg_attribute AS a LEFT JOIN pg_attrdef AS d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		 WHERE a.attrelid = 'public.work_week_locks'::regclass AND NOT a.attisdropped AND a.attname IN ('source', 'actor_id')`) + "\n")
	b.WriteString(fvStr(t, ctx, q, `
		SELECT coalesce(string_agg(p.oid::regprocedure::text || ' ' || pg_get_userbyid(p.proowner) || ' ' || md5(p.prosrc) || ' ' ||
		                           coalesce((SELECT string_agg(a::text, ',' ORDER BY a::text) FROM unnest(p.proacl) AS a), '-') || ' ' ||
		                           p.prosecdef::text, E'\n' ORDER BY p.oid::regprocedure::text), '')
		  FROM pg_proc AS p WHERE p.pronamespace = 'public'::regnamespace
		   AND p.proname IN ('op_begin_read', 'op_read_audit', 'op_read_tenant_detail', 'op_set_rms_connected',
		                     'op_set_feed_corrections', 'op_set_oauth_client_scopes', 'op_register_oauth_client',
		                     'resolve_oauth_token_by_hash', 'tappa_hr_unit_assignment_week_is_open', 'punch_feed',
		                     'work_week_locks_belt')`) + "\n")
	b.WriteString(fvStr(t, ctx, q, `
		SELECT coalesce(string_agg(tgrelid::regclass::text || '.' || tgname || ' ' || tgenabled::text || ' ' || tgfoid::regproc::text,
		                           E'\n' ORDER BY tgname), '')
		  FROM pg_trigger WHERE tgname = 'transaction_voids_punch_feed'`) + "\n")
	b.WriteString(fvStr(t, ctx, q, `
		SELECT coalesce(string_agg(tablename || '.' || indexname || ' ' || indexdef, E'\n' ORDER BY indexname), '')
		  FROM pg_indexes WHERE schemaname = 'public' AND indexname = '`+leaveReadIndex+`'`) + "\n")
	b.WriteString(fvSurface(t, ctx, q))
	return b.String()
}

// fzCounts reads, for every counted table, the seed businesses' rows and the whole table's, as the owner.
func fzCounts(t *testing.T, ctx context.Context, q opQuerier, seed []uuid.UUID) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, c := range fzCounted {
		out[c.table+" all"] = opInt(t, ctx, q, `SELECT count(*) FROM public.`+c.table)
		if c.business != "" {
			out[c.table+" seed"] = opInt(t, ctx, q, `SELECT count(*) FROM public.`+c.table+` WHERE `+c.business+` = ANY ($1::uuid[])`, seed)
		}
	}
	return out
}

// fzSummary appends one line to the CI job's summary when the runner offers one (GITHUB_STEP_SUMMARY), the handler
// package's overtimePageSummary pattern: `make test` runs without -v, so a passing test's log is not printed, and this
// line is what shows the walk RAN (not skipped) and on how many rows. Best-effort, never a failure.
func fzSummary(t *testing.T, line string) {
	t.Helper()
	t.Log(line)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Logf("the CI summary: %v", err)
		return
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Logf("close the CI summary: %v", err)
		}
	}()
	if _, err := fmt.Fprintln(f, line); err != nil {
		t.Logf("write the CI summary: %v", err)
	}
}

// fzCountsLine prints a count map in key order.
func fzCountsLine(m map[string]int64) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if b.Len() > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s %d", k, m[k])
	}
	return b.String()
}

// TestFazF_TheMigrationsRunOnAPopulatedDatabase: on CI's seeded database, with the tables the sections lock taken
// first, the seed carries nothing any of the Downs refuses over (a seed row that did would be a FINDING,
// and the walk stops: nothing of the seed is set aside); the rows the parallel packages committed are set aside the
// way every other walk does (opAtVersion, aiLaterMigrations); a CONTROL world (fvWorld: a business, its people and
// their units, an ok tap and its version 1 event) is planted, and so is an OAUTH CONTROL. The seed holds no OAuth row,
// so without it the scope CHECKs could be rewritten and validated over empty tables. The OAuth CONTROL is an app, a grant
// with its refresh and access tokens, and a code, all with scopes of the set at 00165; the PREMISE is that each of the
// four oauth_* tables holds its rows. A row carrying shifts:read is tried in two savepoints: over it 00175's Down succeeds
// and leaves 00173's CHECKs VALID, and 00173's Down refuses (55000, nothing changed), so it cannot ride the walk, and each
// savepoint takes it back. Then 00176, 00175, 00173, 00168, 00167 and 00166 go Down -- the catalogue is 00165's, none of
// the migrations' objects left -- and 00166, 00167, 00168, 00173, 00175 and 00176 go Up again. After it the catalogue is HEAD's,
// every counted table holds the same rows (the seed's and the whole table's), both CONTROLs' rows are byte for byte
// what they were, the four scope CHECKs are VALID with HEAD's text, and a void of the CONTROL's tap with its business's
// switch open writes the punch's version 2 (00168 works again over the populated rows).
func TestFazF_TheMigrationsRunOnAPopulatedDatabase(t *testing.T) {
	ctx, tx := opTx(t)
	var lock []string
	sections := map[string][2]string{}
	for _, f := range fzFiles {
		up, down := opMigrationSections(t, f)
		sections[f] = [2]string{up, down}
		lock = append(lock, downTables(down)...)
		lock = append(lock, downTables(up)...)
	}
	slices.Sort(lock)
	lock = slices.Compact(lock)
	// Before any snapshot (lockForDowns says why): the counts below and after the walk then read one snapshot, and no
	// writer of these tables can run in between.
	lockForDowns(t, ctx, tx, lock)

	seed := []uuid.UUID{fixtures.TenantKF, fixtures.TenantKM}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM public.tenants WHERE id = ANY ($1::uuid[])`, seed); n != 2 {
		// The one skip besides opTx's DSN check, and like it a failure in CI (dbenv): CI loads the seed before the tests.
		dbenv.Skipf(t, "the seed is not loaded (%d of its two businesses): run make seed", n)
		return
	}

	// What each Down refuses over, read in the seed's businesses only. A hit is not set aside: it is the finding.
	for _, c := range []struct{ migration, what, sql string }{
		{"00166", "a seed business marked connected or with its correction feed open",
			`SELECT count(*) FROM public.tenants WHERE id = ANY ($1::uuid[]) AND (rms_connected_at IS NOT NULL OR feed_corrections_from IS NOT NULL)`},
		{"00167", "a seed unit row written from /v1",
			`SELECT count(*) FROM public.employee_unit_assignments WHERE tenant_id = ANY ($1::uuid[]) AND source = 'api'`},
		{"00167", "a seed grant, code or token carrying one of the three new scopes",
			`SELECT (SELECT count(*) FROM public.oauth_grants WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + employmentNewScopes + `)
			      + (SELECT count(*) FROM public.oauth_codes WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + employmentNewScopes + `)
			      + (SELECT count(*) FROM public.oauth_tokens WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + employmentNewScopes + `)`},
		{"00168", "a seed void's event",
			`SELECT count(*) FROM public.punch_events WHERE tenant_id = ANY ($1::uuid[]) AND (version <> 1 OR status <> 'valid')`},
		{"00168", "a seed dismissal of " + fvKey,
			`SELECT count(*) FROM public.admin_preferences WHERE tenant_id = ANY ($1::uuid[]) AND key = '` + fvKey + `'`},
		{"00173", "a seed grant, code or token carrying shifts:read",
			`SELECT (SELECT count(*) FROM public.oauth_grants WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + shiftsReadScope + `)
			      + (SELECT count(*) FROM public.oauth_codes WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + shiftsReadScope + `)
			      + (SELECT count(*) FROM public.oauth_tokens WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + shiftsReadScope + `)`},
		{"00175", "a seed grant, code or token carrying leave:read",
			`SELECT (SELECT count(*) FROM public.oauth_grants WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + leaveReadScope + `)
			      + (SELECT count(*) FROM public.oauth_codes WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + leaveReadScope + `)
			      + (SELECT count(*) FROM public.oauth_tokens WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + leaveReadScope + `)`},
		{"00176", "a seed grant, code or token carrying weeks:write",
			`SELECT (SELECT count(*) FROM public.oauth_grants WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + weeksWriteScope + `)
			      + (SELECT count(*) FROM public.oauth_codes WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + weeksWriteScope + `)
			      + (SELECT count(*) FROM public.oauth_tokens WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + weeksWriteScope + `)`},
		{"00176", "a seed week lock from the connected system",
			`SELECT count(*) FROM public.work_week_locks WHERE tenant_id = ANY ($1::uuid[]) AND source = 'api'`},
		{"00185", "a seed business deletion request open or completed",
			`SELECT count(*) FROM public.business_deletion_requests WHERE tenant_id = ANY ($1::uuid[]) AND cancelled_at IS NULL`},
		{"00177", "a seed grant, code or token carrying shifts:write",
			`SELECT (SELECT count(*) FROM public.oauth_grants WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + shiftsWriteScope + `)
			      + (SELECT count(*) FROM public.oauth_codes WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + shiftsWriteScope + `)
			      + (SELECT count(*) FROM public.oauth_tokens WHERE tenant_id = ANY ($1::uuid[]) AND scopes && ` + shiftsWriteScope + `)`},
	} {
		if n := opInt(t, ctx, tx, c.sql, seed); n != 0 {
			t.Errorf("FINDING: the seed carries %d of %s, which %s's Down refuses over; the walk stops here and sets nothing of the seed aside", n, c.what, c.migration)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	// The rows outside the seed that the Downs refuse over -- committed by other packages' tests -- are set aside in
	// this transaction, as every walk does; the rollback brings them back.
	opRunSection(t, ctx, tx, businessDeletionSetAsideSQL, "set aside the rows 00185's Down refuses over")
	opRunSection(t, ctx, tx, shiftsWriteScopeSetAsideSQL, "set aside the rows 00177's Down refuses over")
	opRunSection(t, ctx, tx, weekLockAPISetAsideSQL, "set aside the rows 00176's Down refuses over")
	opRunSection(t, ctx, tx, leaveReadSetAsideSQL, "set aside the rows 00175's Down refuses over")
	opRunSection(t, ctx, tx, shiftsReadSetAsideSQL, "set aside the rows 00173's Down refuses over")
	opRunSection(t, ctx, tx, fvSetAsideSQL, "set aside the rows 00168's Down refuses over")
	opRunSection(t, ctx, tx, employmentSetAsideSQL, "set aside the rows 00167's Down refuses over")
	opRunSection(t, ctx, tx, opRMSMarkSetAsideSQL, "clear the marks 00166's Down refuses over")

	// THE CONTROL: a world the walk must leave as it is.
	w, r := fvWorld(t, ctx, tx)
	// A panel lock event of the CONTROL's business (as the owner: 00161's belt binds tappa_app alone): 00176's Up gives
	// it source 'panel' and validates the two CHECKs over it; the walk must leave it as it was.
	aiExec(t, ctx, tx, weekLockEventSQL, w.km, w.kmVenue, "2026-11-02", "lock", w.owner)
	control := func(q opQuerier) string {
		t.Helper()
		return fvStr(t, ctx, q, `SELECT jsonb_build_object(
			'events',   (SELECT jsonb_agg(to_jsonb(e) ORDER BY e.seq) FROM public.punch_events AS e WHERE e.punch_id = $1),
			'record',   (SELECT to_jsonb(x) FROM public.transactions AS x WHERE x.id = $1),
			'employee', (SELECT to_jsonb(p) FROM public.employees AS p WHERE p.id = $2),
			'units',    (SELECT jsonb_agg(to_jsonb(u) ORDER BY u.id) FROM public.employee_unit_assignments AS u WHERE u.employee_id = $2),
			'business', (SELECT to_jsonb(b) FROM public.tenants AS b WHERE b.id = $3),
			'locks',    (SELECT jsonb_agg(to_jsonb(l) ORDER BY l.id) FROM public.work_week_locks AS l WHERE l.tenant_id = $3))::text`, r, w.eOther, w.km)
	}
	controlBefore := control(tx)
	if !strings.Contains(controlBefore, `"version": 1`) || !strings.Contains(controlBefore, `"employee": {`) ||
		!strings.Contains(controlBefore, `"source": "panel"`) {
		t.Fatalf("PREMISE: the CONTROL holds no version 1 event or no employee row: %s", controlBefore)
	}

	// THE OAUTH CONTROL. Its scopes are the app's own and belong to the set at 00165: 00167's three, 00173's shifts:read,
	// 00175's leave:read, 00176's weeks:write and 00177's shifts:write are left out, because those Downs refuse over them. It is planted after the set-aside, which
	// would take none of it anyway.
	ow := newOAuthWorld(t, ctx, tx)
	oauthOld := []string{"timesheets:read", "employees:read", "employees:write"}
	ow.grant(t, ctx, tx, oauthOld)
	aiExec(t, ctx, tx, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
	                    VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		ow.tenant, randHash(t), ow.client, ow.owner, oauthGoodRedirect, oauthOld, strings.Repeat("c", 43))
	for table, n := range map[string]int64{
		"oauth_clients": opInt(t, ctx, tx, `SELECT count(*) FROM public.oauth_clients WHERE id = $1`, ow.client),
		"oauth_grants":  opInt(t, ctx, tx, `SELECT count(*) FROM public.oauth_grants WHERE tenant_id = $1`, ow.tenant),
		"oauth_codes":   opInt(t, ctx, tx, `SELECT count(*) FROM public.oauth_codes WHERE tenant_id = $1`, ow.tenant),
		"oauth_tokens":  opInt(t, ctx, tx, `SELECT count(*) FROM public.oauth_tokens WHERE tenant_id = $1`, ow.tenant),
	} {
		if n == 0 {
			t.Fatalf("PREMISE: the OAuth CONTROL left %s empty", table)
		}
	}
	oauthControl := func(q opQuerier) string {
		t.Helper()
		return fvStr(t, ctx, q, `SELECT jsonb_build_object(
			'app',    (SELECT to_jsonb(c) FROM public.oauth_clients AS c WHERE c.id = $1),
			'grants', (SELECT jsonb_agg(to_jsonb(g) ORDER BY g.id) FROM public.oauth_grants AS g WHERE g.tenant_id = $2),
			'codes',  (SELECT jsonb_agg(to_jsonb(k) ORDER BY k.id) FROM public.oauth_codes AS k WHERE k.tenant_id = $2),
			'tokens', (SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id) FROM public.oauth_tokens AS x WHERE x.tenant_id = $2))::text`,
			ow.client, ow.tenant)
	}
	oauthBefore := oauthControl(tx)
	scopeChecks := func(q opQuerier) map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, c := range shiftsReadScopeChecks {
			def, valid := opConstraint(t, ctx, q, c[0], c[1])
			if !valid {
				t.Errorf("%s is not VALID", c[1])
			}
			out[c[1]] = def
		}
		return out
	}
	headChecks := scopeChecks(tx)
	if t.Failed() {
		t.FailNow() // PREMISE: at HEAD every scope CHECK is VALID
	}

	head := fzCatalogue(t, ctx, tx)
	for _, o := range fzNew {
		if !strings.Contains(head, o) {
			t.Fatalf("PREMISE: HEAD's catalogue holds no %q:\n%s", o, head)
		}
	}
	before := fzCounts(t, ctx, tx, seed)
	t.Logf("rows before the walk: %v", before)
	if before["tenants seed"] != 2 || before["employees seed"] == 0 {
		t.Fatalf("PREMISE: the seed's rows are %v, want its two businesses and their people", before)
	}

	// 00175's Down keeps a shifts:read row valid (batch 10's note): a row carrying shifts:read cannot ride the walk --
	// 00173's Down refuses over it (55000) -- so it is tried in a savepoint. Over it 00175's Down, the walk's first,
	// succeeds, and afterwards the row is still there and every scope CHECK (00173's again) is VALID with shifts:read
	// and without leave:read. The savepoint takes the row and the Down back, so the walk runs from HEAD without it. No
	// leave_records row is written in this transaction before an index-building Up, so no deferred trigger event is
	// pending when 00175's CREATE INDEX runs (55006, the trap 00174's populated test met on planned_shifts).
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		ow := newOAuthWorld(t, ctx, sp)
		aiExec(t, ctx, sp, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
		                    VALUES ($1, $2, $3, $4, $5, '{shifts:read}', $6)`,
			ow.tenant, randHash(t), ow.client, ow.owner, oauthGoodRedirect, strings.Repeat("c", 43))
		if err := opTry(t, ctx, sp, sections[leaveReadFile][1]); err != nil {
			t.Fatalf("00175's Down over a populated database with a shifts:read row: %v, want it to succeed", err)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM public.oauth_codes WHERE tenant_id = $1 AND scopes && `+shiftsReadScope, ow.tenant); n != 1 {
			t.Errorf("after 00175's Down the shifts:read rows are %d, want the one planted", n)
		}
		for _, c := range shiftsReadScopeChecks {
			def, valid := opConstraint(t, ctx, sp, c[0], c[1])
			if !valid || !strings.Contains(def, "shifts:read") || strings.Contains(def, "leave:read") {
				t.Errorf("after 00175's Down %s is %q (valid %v), want 00173's VALID CHECK with shifts:read and without leave:read", c[1], def, valid)
			}
		}
	})
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM public.oauth_codes WHERE scopes && `+shiftsReadScope); n != 0 {
		t.Fatalf("PREMISE: the savepoint left %d shifts:read rows for the walk", n)
	}
	if got := fzCatalogue(t, ctx, tx); got != head {
		t.Fatalf("PREMISE: after the savepoint the catalogue is not HEAD's:\n%s", got)
	}

	// The row carrying shifts:read, a second time: 00173's Down is tried over it in a savepoint at HEAD, 00175 still
	// applied -- its refusal is its first look after the lock (00173's Down), so 00175's bodies in place change nothing. It
	// must refuse (55000, naming 00173 and "Nothing was changed.") and leave the catalogue, the counts and both CONTROLs as
	// they were. The savepoint then takes the row back, so the walk runs without it.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
		                    VALUES ($1, $2, $3, $4, $5, '{shifts:read}', $6)`,
			ow.tenant, randHash(t), ow.client, ow.owner, oauthGoodRedirect, strings.Repeat("c", 43))
		planted := fzCounts(t, ctx, sp, seed) // before's, and the one code more
		err := opTry(t, ctx, sp, sections[shiftsReadFile][1])
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState ||
			!strings.Contains(pg.Message, "migration 00173 Down: an app, a grant, a code or a token carries shifts:read") ||
			!strings.Contains(pg.Message, "Nothing was changed.") {
			t.Fatalf("00173's Down over a populated database with a shifts:read row answered %v, want 55000 naming its refusal", err)
		}
		if got := fzCatalogue(t, ctx, sp); got != head {
			t.Errorf("the refused Down changed the catalogue:\n%s\nwant HEAD's\n%s", got, head)
		}
		if got := scopeChecks(sp); !maps.Equal(got, headChecks) {
			t.Errorf("the refused Down left the scope CHECKs %v, want HEAD's %v", got, headChecks)
		}
		if planted["oauth_codes all"] != before["oauth_codes all"]+1 {
			t.Fatalf("PREMISE: with the shifts:read row the codes are %d, want %d", planted["oauth_codes all"], before["oauth_codes all"]+1)
		}
		if got := fzCounts(t, ctx, sp, seed); !maps.Equal(got, planted) {
			t.Errorf("the refused Down left the rows %v, want %v", got, planted)
		}
		if got := control(sp); got != controlBefore {
			t.Error("CONTROL: the refused Down changed the planted rows")
		}
	})
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM public.oauth_codes WHERE tenant_id = $1 AND scopes && `+shiftsReadScope, ow.tenant); n != 0 {
		t.Fatalf("PREMISE: the savepoint left %d shifts:read rows for the walk", n)
	}
	if got := oauthControl(tx); got != oauthBefore {
		t.Fatalf("PREMISE: after the savepoint the OAuth CONTROL is\n %s\nwant\n %s", got, oauthBefore)
	}

	for i := len(fzFiles) - 1; i >= 0; i-- {
		opRunSection(t, ctx, tx, sections[fzFiles[i]][1], fzFiles[i]+" Down")
	}
	at165 := fzCatalogue(t, ctx, tx)
	for _, o := range fzNew {
		if strings.Contains(at165, o) {
			t.Errorf("at 00165 the catalogue still holds %q", o)
		}
	}
	if !strings.Contains(at165, "punch_events.punch_events_v1 ") {
		t.Errorf("at 00165 punch_events_v1 is not back:\n%s", at165)
	}
	if mid := fzCounts(t, ctx, tx, seed); !maps.Equal(mid, before) {
		t.Errorf("at 00165 the rows are %v, want %v", mid, before)
	}
	if got := oauthControl(tx); got != oauthBefore {
		t.Errorf("OAUTH CONTROL: at 00165 the planted rows are\n %s\nwant\n %s", got, oauthBefore)
	}

	for _, f := range fzFiles {
		opRunSection(t, ctx, tx, sections[f][0], f+" Up")
	}
	if again := fzCatalogue(t, ctx, tx); again != head {
		t.Errorf("after the walk the catalogue is\n%s\nwant HEAD's\n%s", again, head)
	}
	after := fzCounts(t, ctx, tx, seed)
	t.Logf("rows after the walk: %v", after)
	if !maps.Equal(after, before) {
		t.Errorf("after the walk the rows are %v, want %v", after, before)
	}
	if got := control(tx); got != controlBefore {
		t.Errorf("CONTROL: the walk changed the planted rows:\n %s\nwant\n %s", got, controlBefore)
	}
	if got := oauthControl(tx); got != oauthBefore {
		t.Errorf("OAUTH CONTROL: the walk changed the planted rows:\n %s\nwant\n %s", got, oauthBefore)
	}
	if got := scopeChecks(tx); !maps.Equal(got, headChecks) {
		t.Errorf("after the walk the scope CHECKs are %v, want HEAD's %v", got, headChecks)
	}

	defer func() {
		verdict := "PASS"
		if t.Failed() {
			verdict = "FAIL"
		}
		fzSummary(t, fmt.Sprintf("Faz F walk (00176..00166 Down to 00165, Up again) on the populated database: RAN, %s; "+
			"rows before the walk: %s; after: %s", verdict, fzCountsLine(before), fzCountsLine(after)))
	}()
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.km, "now()")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the CONTROL's void after the walk")
		if ev := fvEventsOf(t, ctx, sp, r); len(ev) != 2 || ev[1].version != 2 || ev[1].status != "voided" {
			t.Errorf("after the walk the CONTROL's void wrote %+v, want its version 1 and a version 2 'voided'", ev)
		}
	})
}
