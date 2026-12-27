package scripttest

import (
	"strings"
	"testing"
)

// The two allowed lines, exactly as the product writes them (internal/adminauth/actor.go's markActorSQL,
// internal/apikey/writes.go's markAPISourceSQL).
const (
	r5dHelperLine = "const markActorSQL = `SELECT set_config('tappa.admin_actor', $2::text, true)`\n"
	r5dRunnerLine = "const markAPISourceSQL = `SELECT set_config('tappa.admin_actor_source', 'api', true)`\n"
	// Q13-S4 (00187): the business eraser's one writer of the source, internal/domain/tenant/erasuresource.go's
	// markErasureSourceSQL -- its marker line as the product writes it.
	r5dErasureLine = "SELECT set_config('tappa.admin_actor_source', 'erasure', true) FROM open_request`\n"
)

// r5dClean is a tree whose every mention of the two names is allowed: the one helper, the runner, a
// migration that READS the actor (a code line with current_setting, and a comment naming it in that form --
// since the audit's second round a comment counts like code), a migration
// that sets the source (R5B_SET_CONFIG lists it), and a test file setting the actor -- the rule's two
// exceptions.
func r5dClean() map[string]string {
	return map[string]string{
		"internal/adminauth/actor.go": "package adminauth\n" + r5dHelperLine,
		"internal/apikey/writes.go":   "package apikey\n" + r5dRunnerLine,
		"internal/domain/tenant/erasuresource.go": "package tenant\nconst markErasureSourceSQL = `WITH open_request AS MATERIALIZED (SELECT 1)\n" +
			r5dErasureLine,
		"db/migrations/00099_x.sql": "-- the trigger reads current_setting('tappa.admin_actor', true) (a comment names it in the read form)\n" +
			"SELECT NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;\n" +
			"SELECT pg_catalog.set_config('tappa.admin_actor_source', 'migration', true);\n" +
			// 00126's catalogue guard: the names as data in pg_db_role_setting's check.
			"SELECT 1 FROM s WHERE pg_catalog.lower(k) IN ('tappa.admin_actor', 'tappa.admin_actor_source');\n",
		"internal/db/x_test.go": "package db\nconst q = `SELECT set_config('tappa.admin_actor', $1, true)`\n",
	}
}

// TestRedline_R5d_TheActorMarkerIsTheOneHelpers pins redline-check.sh's R5d (M17-05): the actor marker
// appears in the product only in internal/adminauth/actor.go, once, as set_config(..., $n, true) -- the
// third argument the literal true; the source marker only in the /v1 write runner, as set_config(...,
// 'api', true), in the business eraser's setter (Q13-S4, internal/domain/tenant/erasuresource.go), once, as
// set_config(..., 'erasure', true), and in the migrations; a migration only READS the actor; a test file may set either (the
// two exceptions). CONTROL: the clean tree exits 0 and names no R5d. Every violation below -- the name
// elsewhere in Go (four spellings PostgreSQL accepts), in a sqlc file, a script, a deploy file and the root
// Makefile; the helper's third argument a parameter; a second write in the helper; the source outside the
// runner; the actor in the runner; a migration writing the actor -- is named under R5d FAIL with a
// non-zero exit. The audit's first round added the shapes counting by LINE let through: a second write on
// the allowed form's line (runner, helper, migration), a migration's SET LOCAL or function SET clause with
// current_setting only in a comment or elsewhere on the line. The second round added the shapes the
// comment strip let through: a `--` inside a string, a string's next line starting with `--`, and a
// comment naming the actor outside the read form (a cheap false positive, accepted).
func TestRedline_R5d_TheActorMarkerIsTheOneHelpers(t *testing.T) {
	t.Parallel()
	out, code := redlineRun(t, r5dClean())
	if code != 0 || strings.Contains(out, "R5d") {
		t.Fatalf("CONTROL: the clean tree exits %d and names R5d:\n%s", code, out)
	}
	set := func(name string) string { return "SELECT set_config('" + name + "', $1, true)" }
	for _, c := range []struct {
		what  string
		files map[string]string
		named string // the file the R5d section must name
	}{
		{"the actor set in another Go file", map[string]string{"internal/domain/tenant/x.go": "package tenant\nconst q = `" + set("tappa.admin_actor") + "`\n"}, "internal/domain/tenant/x.go"},
		{"an upper-case spelling", map[string]string{"internal/handler/x.go": "package handler\nconst q = `" + set("TAPPA.ADMIN_ACTOR") + "`\n"}, "internal/handler/x.go"},
		{"a quoted spelling", map[string]string{"internal/handler/y.go": "package handler\nconst q = `SET LOCAL \"tappa\".\"admin_actor\" = 'x'`\n"}, "internal/handler/y.go"},
		{"a spaced spelling", map[string]string{"internal/handler/z.go": "package handler\n// tappa . admin_actor\n"}, "internal/handler/z.go"},
		{"a sqlc statement", map[string]string{"db/queries/x.sql": "-- name: Sneak :exec\n" + set("tappa.admin_actor") + ";\n"}, "db/queries/x.sql"},
		{"a script", map[string]string{"scripts/x.sh": "psql -c \"" + set("tappa.admin_actor") + "\"\n"}, "scripts/x.sh"},
		{"a deploy file", map[string]string{"deploy/x.yaml": "# " + set("tappa.admin_actor") + "\n"}, "deploy/x.yaml"},
		{"the root Makefile", map[string]string{"Makefile": "all:\n\tpsql -c \"" + set("tappa.admin_actor") + "\"\n"}, "Makefile"},
		{"the helper's third argument a parameter", map[string]string{"internal/adminauth/actor.go": "package adminauth\nconst q = `SELECT set_config('tappa.admin_actor', $2::text, $3)`\n"}, "internal/adminauth/actor.go"},
		{"a second write in the helper", map[string]string{"internal/adminauth/actor.go": "package adminauth\n" + r5dHelperLine +
			"const again = `SELECT set_config('tappa.admin_actor', $1, true)`\n"}, "internal/adminauth/actor.go"},
		{"the source outside the runner", map[string]string{"internal/handler/w.go": "package handler\n" + r5dRunnerLine}, "internal/handler/w.go"},
		{"the actor in the runner", map[string]string{"internal/apikey/writes.go": "package apikey\n" + r5dRunnerLine +
			"const q = `" + set("tappa.admin_actor") + "`\n"}, "internal/apikey/writes.go"},
		{"a migration writing the actor", map[string]string{"db/migrations/00098_y.sql": "SELECT pg_catalog.set_config('tappa.admin_actor', 'x', true);\n"}, "db/migrations/00098_y.sql"},
		// The audit's first round, each reproduced before the fix:
		{"the actor beside the allowed source form on one runner line", map[string]string{"internal/apikey/writes.go": "package apikey\n" +
			"const q = `SELECT set_config('tappa.admin_actor_source', 'api', true), set_config('tappa.admin_actor', $1, true)`\n"}, "internal/apikey/writes.go"},
		{"a migration's SET LOCAL with current_setting in its comment", map[string]string{"db/migrations/00097_z.sql": "SET LOCAL tappa.admin_actor = '00000000-0000-0000-0000-000000000001'; -- mirrors current_setting\n"}, "db/migrations/00097_z.sql"},
		{"a function's SET clause in a migration", map[string]string{"db/migrations/00096_w.sql": "CREATE FUNCTION f() RETURNS void LANGUAGE sql SET tappa.admin_actor = 'x' AS $$ SELECT 1 $$;\n"}, "db/migrations/00096_w.sql"},
		{"the actor set beside the source on one migration line", map[string]string{"db/migrations/00095_v.sql": "SELECT pg_catalog.set_config('tappa.admin_actor_source', 'm', true), pg_catalog.set_config('tappa.admin_actor', 'x', true);\n"}, "db/migrations/00095_v.sql"},
		{"a migration reading another name in current_setting's place", map[string]string{"db/migrations/00094_u.sql": "SELECT current_setting('app.tenant_id', true), 'tappa.admin_actor';\n"}, "db/migrations/00094_u.sql"},
		{"a SET LOCAL beside the catalogue guard's form", map[string]string{"db/migrations/00093_t.sql": "SELECT 1 FROM s WHERE k IN ('tappa.admin_actor', 'tappa.admin_actor_source'); SET LOCAL tappa.admin_actor = 'y';\n"}, "db/migrations/00093_t.sql"},
		// The audit's second round, reproduced before the fix: cutting the line at its first `--` cut inside a
		// string, and skipping a line that starts with `--` skipped the next line of a string spanning two.
		{"a '--' inside a string before a SET LOCAL", map[string]string{"db/migrations/00092_s.sql": "SELECT '--'; SET LOCAL tappa.admin_actor = '11111111-1111-1111-1111-111111111111';\n"}, "db/migrations/00092_s.sql"},
		{"a string's second line starting with '--'", map[string]string{"db/migrations/00091_r.sql": "SELECT 'a\n-- '; SET LOCAL tappa.admin_actor = 'x';\n"}, "db/migrations/00091_r.sql"},
		{"a comment naming the actor outside the read form", map[string]string{"db/migrations/00090_q.sql": "-- SET LOCAL tappa.admin_actor here\nSELECT 1;\n"}, "db/migrations/00090_q.sql"},
		// Q13-S4 (00187): the eraser's source is the second writer, in its one file, in its one form, once.
		{"the erasure source outside its setter", map[string]string{"internal/domain/tenant/x.go": "package tenant\nconst q = `" + r5dErasureLine}, "internal/domain/tenant/x.go"},
		{"the erasure source in the /v1 runner", map[string]string{"internal/apikey/writes.go": "package apikey\n" + r5dRunnerLine +
			"const e = `" + r5dErasureLine}, "internal/apikey/writes.go"},
		{"the api source in the eraser's setter", map[string]string{"internal/domain/tenant/erasuresource.go": "package tenant\n" + r5dRunnerLine}, "internal/domain/tenant/erasuresource.go"},
		{"a second erasure write in the setter", map[string]string{"internal/domain/tenant/erasuresource.go": "package tenant\nconst a = `" + r5dErasureLine +
			"const b = `" + r5dErasureLine}, "internal/domain/tenant/erasuresource.go"},
		{"the setter's value a parameter", map[string]string{"internal/domain/tenant/erasuresource.go": "package tenant\nconst q = `SELECT set_config('tappa.admin_actor_source', $1, true)`\n"}, "internal/domain/tenant/erasuresource.go"},
		{"the setter's third argument a parameter", map[string]string{"internal/domain/tenant/erasuresource.go": "package tenant\nconst q = `SELECT set_config('tappa.admin_actor_source', 'erasure', $2)`\n"}, "internal/domain/tenant/erasuresource.go"},
		{"the actor set in the eraser's setter", map[string]string{"internal/domain/tenant/erasuresource.go": "package tenant\nconst a = `" + r5dErasureLine +
			"const q = `" + set("tappa.admin_actor") + "`\n"}, "internal/domain/tenant/erasuresource.go"},
		{"two allowed writes on one helper line", map[string]string{"internal/adminauth/actor.go": "package adminauth\n" +
			"const q = `SELECT set_config('tappa.admin_actor', $2::text, true), set_config('tappa.admin_actor', $3::text, true)`\n"}, "internal/adminauth/actor.go"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			files := r5dClean()
			for k, v := range c.files {
				files[k] = v
			}
			out, code := redlineRun(t, files)
			section := failSection(out, "R5d")
			if code == 0 {
				t.Errorf("exit 0, want non-zero:\n%s", out)
			}
			if !strings.Contains(section, c.named) {
				t.Errorf("R5d FAIL does not name %s:\n%s", c.named, out)
			}
		})
	}
}

// r5eClean is the shipped tree's set_config calls outside the migrations, as the product writes them
// (internal/db/tenant.go, lockwait.go, internal/adminauth/actor.go, internal/apikey/writes.go), a migration
// (R5b's, not R5e's) and a test file building a name from pieces -- R5e's two exclusions.
func r5eClean() map[string]string {
	return map[string]string{
		"internal/db/tenant.go": "package db\n" +
			"// The context is set with set_config('app.tenant_id', $1, true): the third argument.\n" +
			"const a = \"SELECT set_config('app.tenant_id', $1, true)\"\n" +
			"const b = \"SELECT set_config('statement_timeout', $1, true), set_config('jit', 'off', true)\"\n",
		"internal/db/lockwait.go":     "package db\nconst c = \"SELECT set_config('lock_timeout', $1, true)\"\n",
		"internal/adminauth/actor.go": "package adminauth\n" + r5dHelperLine,
		"internal/apikey/writes.go":   "package apikey\n" + r5dRunnerLine,
		// M17-56: the employee's own request marker, in its one helper.
		"internal/domain/leave/request.go": "package leave\n" + r5dRequesterLine,
		"db/migrations/00099_x.sql":        "SELECT pg_catalog.set_config('lock_timeout', '1s', true);\n",
		"internal/db/y_test.go":            "package db\nconst q = \"SELECT set_config('app.' || 'tenant_id', $1, true)\"\n",
		// M16-63: the retention dry run's read-only mark, in its one permitted form (the value 'on').
		"db/queries/retention.sql": "-- name: MarkRetentionReadOnly :exec\nSELECT pg_catalog.set_config('transaction_read_only', 'on', true);\n",
	}
}

// TestRedline_R5e_EverySetConfigNamesAListedSetting pins redline-check.sh's R5e (M17-05, the audit's second
// round): outside the migrations every set_config( in the product takes ONE plain string literal from
// R5E_SET_CONFIG as its first argument. R5c and R5d read the NAME and miss a name built from pieces --
// both shapes below exited 0 before R5e (reproduced). CONTROL: the shipped tree's calls (and a test file
// and a migration, R5e's exclusions) exit 0 and name no R5e.
func TestRedline_R5e_EverySetConfigNamesAListedSetting(t *testing.T) {
	t.Parallel()
	out, code := redlineRun(t, r5eClean())
	if code != 0 || strings.Contains(out, "R5e") {
		t.Fatalf("CONTROL: the clean tree exits %d and names R5e:\n%s", code, out)
	}
	for _, c := range []struct {
		what, file, text string
	}{
		{"a Go concatenation of the actor's name", "internal/handler/x.go",
			"package handler\nconst q = \"SELECT set_config('tappa.\" + \"admin_actor', $1, true)\"\n"},
		{"an SQL concatenation inside a Go string", "internal/domain/tenant/x.go",
			"package tenant\nconst q = `SELECT set_config('tappa.' || 'admin_actor', $1, true)`\n"},
		{"the name as a parameter", "internal/db/x.go", "package db\nconst q = `SELECT set_config($1, $2, true)`\n"},
		{"a literal off the list, in a sqlc file", "db/queries/x.sql", "-- name: Sneak :exec\nSELECT set_config('search_path', 'zz', true);\n"},
		{"a quoted \"set_config\"", "internal/handler/y.go",
			"package handler\nconst q = `SELECT \"set_config\"('tappa.admin' || '_actor', $1, true)`\n"},
		{"a second call off the list on a listed line", "internal/db/z.go",
			"package db\nconst q = `SELECT set_config('app.tenant_id', $1, true), set_config('role', 'x', true)`\n"},
		{"the first argument on the next line", "internal/db/w.go", "package db\nconst q = `SELECT set_config(\n'app.tenant_id', $1, true)`\n"},
		{"a script", "scripts/x.sh", "psql -c \"SELECT set_config('tappa.' || 'admin_actor', 'x', true)\"\n"},
		// M16-63: transaction_read_only is on the list for 'on' alone -- turning it off, or from a parameter, is red.
		{"transaction_read_only turned off", "db/queries/y.sql",
			"-- name: Loosen :exec\nSELECT set_config('transaction_read_only', 'off', true);\n"},
		{"transaction_read_only from a parameter", "internal/db/v.go",
			"package db\nconst q = `SELECT set_config('transaction_read_only', $1, true)`\n"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			files := r5eClean()
			files[c.file] = c.text
			out, code := redlineRun(t, files)
			if code == 0 {
				t.Errorf("exit 0, want non-zero:\n%s", out)
			}
			if section := failSection(out, "R5e"); !strings.Contains(section, c.file) {
				t.Errorf("R5e FAIL does not name %s:\n%s", c.file, out)
			}
		})
	}
}

// r5dRequesterLine is internal/domain/leave/request.go's markRequesterSQL as the product writes it (M17-56).
const r5dRequesterLine = "const markRequesterSQL = `SELECT set_config('tappa.leave_requester', $2::text, true)\nWHERE NULLIF(current_setting('app.tenant_id', true), '')::uuid = $1::uuid`\n"

// r5dRequesterClean is a tree whose every mention of the request marker is allowed: the one helper, a migration that
// READS it (a code line and a comment in the read form) and names it as data in its catalogue guard, and a test file
// setting it.
func r5dRequesterClean() map[string]string {
	return map[string]string{
		"internal/domain/leave/request.go": "package leave\n" + r5dRequesterLine,
		"db/migrations/00180_x.sql": "-- the belt reads current_setting('tappa.leave_requester', true)\n" +
			"SELECT NULLIF(pg_catalog.current_setting('tappa.leave_requester', true), '');\n" +
			"SELECT 1 FROM s WHERE pg_catalog.lower(k) IN ('tappa.leave_requester');\n",
		"internal/domain/leave/x_test.go": "package leave\nconst q = `SELECT set_config('tappa.leave_requester', $1, true)`\n",
	}
}

// TestRedline_R5d_TheRequesterMarkerIsTheOneHelpers pins redline-check.sh's requester rule (R5d's, M17-56, U5-e): the
// employee's request marker appears in the product only in internal/domain/leave/request.go, once, as
// set_config(..., $n, true); a migration only READS it (or names it in its catalogue guard); a test file may set it.
// CONTROL: the clean tree exits 0 and names no R5d. Every violation below is named under R5d FAIL with a non-zero exit.
func TestRedline_R5d_TheRequesterMarkerIsTheOneHelpers(t *testing.T) {
	t.Parallel()
	out, code := redlineRun(t, r5dRequesterClean())
	if code != 0 || strings.Contains(out, "R5d") {
		t.Fatalf("CONTROL: the clean tree exits %d and names R5d:\n%s", code, out)
	}
	set := "SELECT set_config('tappa.leave_requester', $1, true)"
	for _, c := range []struct {
		what  string
		files map[string]string
		named string
	}{
		{"the marker set in the staff page", map[string]string{"internal/handler/myleave/x.go": "package myleave\nconst q = `" + set + "`\n"}, "internal/handler/myleave/x.go"},
		{"the marker set elsewhere in the leave package", map[string]string{"internal/domain/leave/leave.go": "package leave\nconst q = `" + set + "`\n"}, "internal/domain/leave/leave.go"},
		{"an upper-case spelling", map[string]string{"internal/handler/x.go": "package handler\nconst q = `SET LOCAL TAPPA.LEAVE_REQUESTER = 'x'`\n"}, "internal/handler/x.go"},
		{"a quoted spelling", map[string]string{"internal/handler/y.go": "package handler\nconst q = `SET \"tappa\".\"leave_requester\" = 'x'`\n"}, "internal/handler/y.go"},
		{"a sqlc statement", map[string]string{"db/queries/x.sql": "-- name: Sneak :exec\n" + set + ";\n"}, "db/queries/x.sql"},
		{"a deploy file", map[string]string{"deploy/x.yaml": "# " + set + "\n"}, "deploy/x.yaml"},
		{"the helper's third argument a parameter", map[string]string{"internal/domain/leave/request.go": "package leave\nconst q = `SELECT set_config('tappa.leave_requester', $2::text, $3)`\n"}, "internal/domain/leave/request.go"},
		{"a second write in the helper", map[string]string{"internal/domain/leave/request.go": "package leave\n" + r5dRequesterLine +
			"const again = `" + set + "`\n"}, "internal/domain/leave/request.go"},
		{"a migration writing the marker", map[string]string{"db/migrations/00181_y.sql": "SET LOCAL tappa.leave_requester = 'x';\n"}, "db/migrations/00181_y.sql"},
		{"a migration comment outside the read form", map[string]string{"db/migrations/00182_z.sql": "-- SET LOCAL tappa.leave_requester here\nSELECT 1;\n"}, "db/migrations/00182_z.sql"},
		{"a function's SET clause in a migration", map[string]string{"db/migrations/00183_w.sql": "CREATE FUNCTION f() RETURNS void LANGUAGE sql SET tappa.leave_requester = 'x' AS $$ SELECT 1 $$;\n"}, "db/migrations/00183_w.sql"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			files := r5dRequesterClean()
			for k, v := range c.files {
				files[k] = v
			}
			out, code := redlineRun(t, files)
			if code == 0 {
				t.Errorf("exit 0, want non-zero:\n%s", out)
			}
			if section := failSection(out, "R5d"); !strings.Contains(section, c.named) {
				t.Errorf("R5d FAIL does not name %s:\n%s", c.named, out)
			}
		})
	}
}
