package db

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// voidFlagReaderExceptions are the queries that read a 'flag' verdict and deliberately keep a voided record, each with
// why (M17-29 choice 6: a voided record leaves every queue and every count of what waits; a history view keeps it).
var voidFlagReaderExceptions = map[string]string{
	"CountPanelTransactionsByVerdict": "the transactions page's verdict tabs are a history view: a voided record stays " +
		"in the history, its docket carries the void line",
}

var (
	voidQueryName  = regexp.MustCompile(`(?m)^-- name: (\w+)`)
	voidFlagFilter = regexp.MustCompile(`verdict\s*=\s*'flag'|verdict\s+IN\s*\([^)]*'flag'`)
)

// TestVoidReaders_EveryFlagReaderDropsAVoidedRecord: every sqlc query that reads a 'flag' verdict names
// transaction_voids (its anti-join) or is on voidFlagReaderExceptions; an exception the queries no longer hold, or one
// that now names the table, is stale. ANTI-VACUITY: the scan finds the queue's two readers.
func TestVoidReaders_EveryFlagReaderDropsAVoidedRecord(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("PREMISE: no query files (%v)", err)
	}
	var readers []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		marks := voidQueryName.FindAllStringSubmatchIndex(src, -1)
		for i, m := range marks {
			end := len(src)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			name, body := src[m[2]:m[3]], src[m[1]:end]
			if !voidFlagFilter.MatchString(body) {
				continue
			}
			readers = append(readers, name)
			_, excepted := voidFlagReaderExceptions[name]
			names := strings.Contains(body, "transaction_voids")
			switch {
			case !names && !excepted:
				t.Errorf("%s (%s) reads a 'flag' verdict and does not drop a voided record: add the anti-join "+
					"(NOT EXISTS ... transaction_voids) or name it in voidFlagReaderExceptions with why", name, filepath.Base(f))
			case names && excepted:
				t.Errorf("%s names transaction_voids and is still on voidFlagReaderExceptions: the exception is stale", name)
			}
		}
	}
	for name := range voidFlagReaderExceptions {
		if !slices.Contains(readers, name) {
			t.Errorf("voidFlagReaderExceptions names %s, which no longer reads a 'flag' verdict", name)
		}
	}
	for _, want := range []string{"CountPendingFlagged", "ListFlaggedForReview"} {
		if !slices.Contains(readers, want) {
			t.Errorf("ANTI-VACUITY: the scan did not find %s", want)
		}
	}
}
