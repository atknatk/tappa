package scripttest

import (
	"strings"
	"testing"
)

// r5gName is the setting R5g guards, built from pieces so no reader of this file mistakes it for a use.
var r5gName = "tappa." + "hr_unit_weeks"

// r5gClean is a tree whose every mention of the week lock's declaration is one R5g allows: worklock.sql's one write,
// the migration's read and its catalogue guard, a comment, a test's own write, and worklock's call of the statement.
func r5gClean() map[string]string {
	return map[string]string{
		"db/queries/worklock.sql": "-- name: HoldUnitWeeks :one\n-- declares the set (" + r5gName + ")\n" +
			"SELECT set_config('" + r5gName + "', sqlc.arg('declaration')::text, true)::text AS declared;\n",
		"db/migrations/00099_x.sql": "SELECT pg_catalog.current_setting('" + r5gName + "', true);\n" +
			"SELECT 1 WHERE 'x' = '" + r5gName + "';\n",
		"internal/domain/worklock/worklock.go": "package worklock\n// Only this package writes " + r5gName + ".\n" +
			"func f() { _, _ = q.HoldUnitWeeks(ctx, p) }\n",
		"internal/db/worklock_test.go": "package db\nconst q = `SELECT set_config('" + r5gName + "', '#', true)`\n" +
			"func g() { _, _ = q.HoldUnitWeeks(ctx, p) }\n",
	}
}

// TestRedline_R5g_TheWeekDeclarationIsWorklocks pins redline-check.sh's R5g (M17-31, R5d's twin): the declaration
// 00161's belt reads is written in product code only by db/queries/worklock.sql's one statement, and that statement's
// method is called only from internal/domain/worklock -- a write elsewhere could declare a unit-week nobody checked and
// blind the belt. CONTROL: the clean tree exits 0 and names no R5g.
func TestRedline_R5g_TheWeekDeclarationIsWorklocks(t *testing.T) {
	t.Parallel()
	out, code := redlineRun(t, r5gClean())
	if code != 0 || strings.Contains(out, "R5g") {
		t.Fatalf("CONTROL: the clean tree exits %d and names R5g:\n%s", code, out)
	}
	for _, c := range []struct {
		what, file, text string
	}{
		{"set_config in another Go file", "internal/domain/manual/x.go",
			"package manual\nconst q = `SELECT set_config('" + r5gName + "', $1, true)`\n"},
		{"SET LOCAL in a sqlc file", "db/queries/x.sql", "-- name: Declare :exec\nSET LOCAL " + r5gName + " = '#';\n"},
		{"SET in a migration", "db/migrations/00098_y.sql", "SET " + r5gName + " = '#';\n"},
		{"set_config in a migration", "db/migrations/00097_z.sql", "SELECT set_config('" + r5gName + "', '#', true);\n"},
		{"a second write in worklock.sql", "db/queries/worklock.sql",
			"SELECT set_config('" + r5gName + "', '#', true);\nSELECT set_config('" + r5gName + "', '#a', true);\n"},
		{"the statement called outside worklock", "internal/domain/leave/y.go",
			"package leave\nfunc h() { _, _ = q.HoldUnitWeeks(ctx, p) }\n"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			files := r5gClean()
			files[c.file] = c.text
			out, code := redlineRun(t, files)
			if code == 0 {
				t.Errorf("exit 0, want non-zero:\n%s", out)
			}
			if section := failSection(out, "R5g"); !strings.Contains(section, c.file) {
				t.Errorf("R5g FAIL does not name %s:\n%s", c.file, out)
			}
		})
	}
}
