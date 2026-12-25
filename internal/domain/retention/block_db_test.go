package retention

// block_db_test.go -- deploy/README.md's Q13 dry-run block, read from the document and run as psql would send it
// [H63-d, H63-e]: its line for the distinctive business carries the same five figures as Counter.Count; its columns
// name no id and no name; a role under RLS, a missing variable, a day count that is no whole number in range and a
// negative one each stop it before a figure is printed.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// dryRunAnchor is the block's one anchor in deploy/README.md.
const dryRunAnchor = "SET LOCAL q13.after_days = :'after_days';"

// dryRunBlock is the block from its BEGIN READ ONLY to its ROLLBACK, unsubstituted.
func dryRunBlock(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	if n := strings.Count(doc, dryRunAnchor); n != 1 {
		t.Fatalf("PREMISE: deploy/README.md holds the anchor %d times, want once", n)
	}
	at := strings.Index(doc, dryRunAnchor)
	from := strings.LastIndex(doc[:at], "BEGIN READ ONLY;")
	end := strings.Index(doc[at:], "ROLLBACK;")
	if from < 0 || end < 0 {
		t.Fatal("PREMISE: the anchor is not inside a BEGIN READ ONLY; ... ROLLBACK; block")
	}
	block := doc[from : at+end+len("ROLLBACK;")]
	if n := strings.Count(block, ":'after_days'"); n != 1 {
		t.Fatalf("PREMISE: the block names the variable %d times, want once (the SET LOCAL)", n)
	}
	return block
}

// withDays is the block with psql's :'after_days' written as the quoted literal psql sends.
func withDays(block, days string) string {
	return strings.Replace(block, ":'after_days'", "'"+strings.ReplaceAll(days, "'", "''")+"'", 1)
}

// runDryRun sends the block in one simple-protocol message on a fresh connection (psql's way: one statement after
// the other, the first error stops the rest); it returns the results that arrived and the first error's SQLSTATE.
func runDryRun(t *testing.T, ctx context.Context, dsn, block string) ([]*pgconn.Result, string, string) {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	results, err := conn.PgConn().Exec(ctx, block).ReadAll()
	if err == nil {
		return results, "", ""
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Fatalf("the block: %v, want a server error or none", err)
	}
	return results, pg.Code, pg.Message
}

// dryRunLines is the block's output: the result with the six columns.
func dryRunLines(results []*pgconn.Result) *pgconn.Result {
	for _, r := range results {
		if len(r.FieldDescriptions) == 6 {
			return r
		}
	}
	return nil
}

// dryRunMatches runs the block as tappa_owner for 30 days, checks its shape -- the columns are a place and the five
// figures, none an id or a name, the places in order -- and returns how many lines carry the five figures of want.
func dryRunMatches(t *testing.T, ctx context.Context, want Counts) int {
	t.Helper()
	results, code, msg := runDryRun(t, ctx, os.Getenv("DATABASE_MIGRATE_URL"), withDays(dryRunBlock(t), "30"))
	if code != "" {
		t.Fatalf("the block as tappa_owner: SQLSTATE %s (%s), want it to run", code, msg)
	}
	out := dryRunLines(results)
	if out == nil {
		t.Fatal("the block printed no six-column result")
	}
	var names []string
	for _, f := range out.FieldDescriptions {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "place,left_people,undated_archived,personal_rows,leave_records,leave_steps" {
		t.Errorf("the columns are %v", names)
	}
	for _, n := range names {
		if n == "id" || strings.HasSuffix(n, "_id") || strings.Contains(n, "name") {
			t.Errorf("the column %q names an id or a name", n)
		}
	}
	wantLine := []int64{want.LeftPeople, want.UndatedArchived, want.PersonalRows, want.LeaveRecords, want.LeaveSteps}
	matches := 0
	for i, row := range out.Rows {
		if place, err := strconv.ParseInt(string(row[0]), 10, 64); err != nil || place != int64(i+1) {
			t.Errorf("line %d's place is %q, want %d (the lines in their order)", i, row[0], i+1)
		}
		same := true
		for j, v := range wantLine {
			n, err := strconv.ParseInt(string(row[j+1]), 10, 64)
			if err != nil {
				t.Fatalf("line %d column %d: %q is not a count", i, j+1, row[j+1])
			}
			same = same && n == v
		}
		if same {
			matches++
		}
	}
	return matches
}

// TestDryRunBlockDB_TheBlockCountsAsTheCounterDoes [H63-d]: the block's lines carrying this test's distinctive figures
// (8 / 4 / 6 / 12 / 14 -- not the count test's 7 / 3 / 5 / 11 / 13) grow by exactly one when its business is built,
// and that business's figures are the same five Counter.Count gives. The baseline is the block's own count before the
// business exists: leave rows cannot be deleted, so a database a run has used before already holds such a line.
func TestDryRunBlockDB_TheBlockCountsAsTheCounterDoes(t *testing.T) {
	w := newRTWorld(t)
	now, cutoff := w.dbClock(30)
	want := Counts{LeftPeople: 8, UndatedArchived: 4, PersonalRows: 6, LeaveRecords: 12, LeaveSteps: 14}
	before := dryRunMatches(t, w.ctx, want)
	b, built := w.distinctive(cutoff, 1)
	if built != want {
		t.Fatalf("PREMISE: the fixture builds %+v, want %+v", built, want)
	}
	got, err := w.counter.Count(w.ctx, b.tenant, now, 30)
	if err != nil || got != want {
		t.Fatalf("PREMISE: Count = %+v, %v; want %+v", got, err, want)
	}
	if after := dryRunMatches(t, w.ctx, want); after != before+1 {
		t.Errorf("%d lines carry the distinctive figures after the business is built, %d before; want one more", after, before)
	}
}

// TestDryRunBlockDB_TheBlockStopsBeforeAFigure [H63-e]: a role under RLS (42501), no variable (42601), a day count that
// is no whole number or not an int (22P02, the guard's own sentence), a negative one and one past 36500 days (22023)
// each stop the block
// before its SELECT; none of the errors repeats the value. CONTROL: the owner role with a day count runs it.
func TestDryRunBlockDB_TheBlockStopsBeforeAFigure(t *testing.T) {
	w := newRTWorld(t)
	block := dryRunBlock(t)
	app, owner := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	for _, c := range []struct {
		name, dsn, text, value, want, sentence string
	}{
		{"CONTROL: the owner role, 30 days", owner, withDays(block, "30"), "30", "", ""},
		{"CONTROL: the owner role, 0 days", owner, withDays(block, "0"), "0", "", ""},
		{"a role under RLS", app, withDays(block, "30"), "30", "42501", "neither superuser nor BYPASSRLS"},
		{"no variable", owner, block, "", "42601", ""},
		{"not a number", owner, withDays(block, "thirty"), "thirty", "22P02", "not a whole number of days"},
		{"a fraction", owner, withDays(block, "1.5"), "1.5", "22P02", "not a whole number of days"},
		{"past int", owner, withDays(block, "99999999999"), "99999999999", "22P02", "not a whole number of days"},
		{"empty", owner, withDays(block, ""), "", "22P02", "not a whole number of days"},
		{"negative", owner, withDays(block, "-1"), "-1", "22023", "negative"},
		{"CONTROL: the ceiling, 36500 days", owner, withDays(block, "36500"), "36500", "", ""},
		{"past the ceiling", owner, withDays(block, "36501"), "36501", "22023", "above 36500"},
		{"far past the ceiling (a cutoff out of the date range)", owner, withDays(block, "2000000000"), "2000000000", "22023", "above 36500"},
	} {
		t.Run(c.name, func(t *testing.T) {
			results, code, msg := runDryRun(t, w.ctx, c.dsn, c.text)
			if code != c.want {
				t.Fatalf("SQLSTATE %q (%s), want %q", code, msg, c.want)
			}
			if c.want == "" {
				if dryRunLines(results) == nil {
					t.Error("CONTROL: the block ran and printed no figures")
				}
				return
			}
			if dryRunLines(results) != nil {
				t.Error("the block printed figures before it stopped")
			}
			if c.sentence != "" && !strings.Contains(msg, c.sentence) {
				t.Errorf("the error is %q, want the guard's sentence (%q)", msg, c.sentence)
			}
			if len(c.value) > 1 && strings.Contains(msg, c.value) {
				t.Errorf("the error repeats the value: %s", msg)
			}
		})
	}
}
