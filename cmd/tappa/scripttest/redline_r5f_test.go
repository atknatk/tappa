package scripttest

import (
	"strings"
	"testing"
)

// r5fStatement is the statement R5f refuses, built from pieces so no reader of this file mistakes it for a use.
var r5fStatement = "SET " + "CONSTRAINTS"

// r5fClean is a tree whose every SET CONSTRAINTS is in one of R5f's three exclusions: a migration, a test file and a
// runbook (*.md).
func r5fClean() map[string]string {
	return map[string]string{
		"db/migrations/00099_x.sql":     r5fStatement + " ALL IMMEDIATE;\n",
		"internal/db/shiftplan_test.go": "package db\nconst q = `" + r5fStatement + " ALL IMMEDIATE`\n",
		"deploy/README.md":              "Run `" + r5fStatement + " ALL IMMEDIATE` before the manual commit.\n",
		"internal/domain/shifts/x.go":   "package shifts\n// The plan's deferred checks run at commit (00143).\nconst q = `SELECT 1`\n",
	}
}

// TestRedline_R5f_NoDeferredCheckIsFiredEarly pins redline-check.sh's R5f (M17-14; M17-12's second security round,
// hand-over (a)): outside the migrations and the tests, no product file says SET CONSTRAINTS -- the statement that
// would fire 00143's commit-time plan lock check while the week is still open and spend it. CONTROL: the three
// exclusions exit 0 and name no R5f.
func TestRedline_R5f_NoDeferredCheckIsFiredEarly(t *testing.T) {
	t.Parallel()
	out, code := redlineRun(t, r5fClean())
	if code != 0 || strings.Contains(out, "R5f") {
		t.Fatalf("CONTROL: the clean tree exits %d and names R5f:\n%s", code, out)
	}
	for _, c := range []struct {
		what, file, text string
	}{
		{"the plan's check by name, in Go", "internal/domain/shifts/y.go",
			"package shifts\nconst q = `" + r5fStatement + " planned_shifts_week_is_still_open IMMEDIATE`\n"},
		{"ALL, lower case", "internal/db/z.go", "package db\nconst q = \"" + strings.ToLower(r5fStatement) + " all immediate\"\n"},
		{"in a sqlc file", "db/queries/x.sql", "-- name: Early :exec\n" + r5fStatement + " ALL IMMEDIATE;\n"},
		{"across a line break", "internal/handler/w.go", "package handler\nconst q = `SET\n  CONSTRAINTS ALL IMMEDIATE`\n"},
		{"a script", "scripts/x.sh", "psql -c \"" + r5fStatement + " ALL IMMEDIATE\"\n"},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			files := r5fClean()
			files[c.file] = c.text
			out, code := redlineRun(t, files)
			if code == 0 {
				t.Errorf("exit 0, want non-zero:\n%s", out)
			}
			if section := failSection(out, "R5f"); !strings.Contains(section, c.file) {
				t.Errorf("R5f FAIL does not name %s:\n%s", c.file, out)
			}
		})
	}
}
