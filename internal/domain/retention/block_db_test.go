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

// TestDryRunBlockDB_TheBlockCountsAsTheCounterDoes [H63-d]: exactly one line carries the distinctive business's five
// figures (7 / 3 / 5 / 11 / 13), the same five Counter.Count gives; the columns are a place and the five figures.
func TestDryRunBlockDB_TheBlockCountsAsTheCounterDoes(t *testing.T) {
	w := newRTWorld(t)
	now, cutoff := w.dbClock(30)
	b, want := w.distinctive(cutoff)
	got, err := w.counter.Count(w.ctx, b.tenant, now, 30)
	if err != nil || got != want {
		t.Fatalf("PREMISE: Count = %+v, %v; want %+v", got, err, want)
	}

	results, code, msg := runDryRun(t, w.ctx, os.Getenv("DATABASE_MIGRATE_URL"), withDays(dryRunBlock(t), "30"))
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
	wantLine := []int64{got.LeftPeople, got.UndatedArchived, got.PersonalRows, got.LeaveRecords, got.LeaveSteps}
	matches, previous := 0, int64(0)
	for i, row := range out.Rows {
		place, err := strconv.ParseInt(string(row[0]), 10, 64)
		if err != nil || place != int64(i+1) || place <= previous {
			t.Errorf("line %d's place is %q, want %d (the lines in their order)", i, row[0], i+1)
		}
		previous = place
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
	if matches != 1 {
		t.Errorf("%d lines carry the distinctive figures %v, want exactly one", matches, wantLine)
	}
}

// TestDryRunBlockDB_TheBlockStopsBeforeAFigure [H63-e]: a role under RLS (42501), no variable (42601), a day count that
// is no whole number or not an int (22P02, the guard's own sentence) and a negative one (22023) each stop the block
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
