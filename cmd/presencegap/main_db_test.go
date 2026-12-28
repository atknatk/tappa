package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/test/dbenv"
)

func appDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL is required (real Postgres)")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	return data
}

// kebabFactory is the seed fixture's first business (test/fixtures/seed.sql).
var kebabFactory = uuid.MustParse("10000000-0000-4000-8000-000000000001")

// errReadOnlyFailed carries readOnly's own failure out of the transaction, so the test fails after WithTenant has
// rolled back rather than from inside it.
type errReadOnlyFailed struct{ err error }

func (e errReadOnlyFailed) Error() string { return e.err.Error() }

// TestReadOnly_RefusesAWrite: after readOnly, a write in the same transaction is refused with 25006
// (read_only_sql_transaction). The control is the same statement without readOnly, refused for another reason
// (tappa_app cannot create in public), so the 25006 is the mode's and not the role's.
func TestReadOnly_RefusesAWrite(t *testing.T) {
	data := appDB(t)
	ctx := context.Background()
	write := func(ro bool) string {
		t.Helper()
		var code string
		err := data.WithTenant(ctx, kebabFactory, func(ctx context.Context, tx pgx.Tx) error {
			if ro {
				if err := readOnly(ctx, tx); err != nil {
					return errReadOnlyFailed{err}
				}
			}
			_, err := tx.Exec(ctx, "CREATE TABLE presencegap_probe (x int)")
			return err
		})
		var failed errReadOnlyFailed
		if errors.As(err, &failed) {
			t.Fatalf("readOnly: %v", failed.err)
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) {
			t.Fatalf("read-only %v: the write was not refused by Postgres: %v", ro, err)
		}
		code = pg.Code
		return code
	}
	if got := write(true); got != "25006" {
		t.Errorf("after readOnly, the write's SQLSTATE is %s; want 25006", got)
	}
	if got := write(false); got == "25006" {
		t.Errorf("CONTROL FAILED: without readOnly the write is refused with 25006 too, so the case proves nothing")
	}
}

// uuidText is any UUID's text form.
var uuidText = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// TestMeasure_PrintsCountsOnly: measure runs the 24 instants in its read-only transaction, and the line the command
// prints carries counts only -- no UUID, no timestamp.
func TestMeasure_PrintsCountsOnly(t *testing.T) {
	data := appDB(t)
	tally, err := measure(context.Background(), data, kebabFactory, time.Now().UTC(), 24)
	if err != nil {
		t.Fatalf("measure: %v", err)
	}
	if tally.Instants != 24 {
		t.Errorf("measured %d instants; want 24", tally.Instants)
	}
	line := tally.String()
	if uuidText.MatchString(line) || regexp.MustCompile(`\d{4}-\d{2}-\d{2}|\d{2}:\d{2}`).MatchString(line) {
		t.Errorf("the printed line %q carries an id or a time", line)
	}
	t.Logf("business 1 of 1: %v", tally)
}

// TestMeasure_AnUnknownBusinessIsRefused: a business the context cannot read is an error, not a zero tally.
func TestMeasure_AnUnknownBusinessIsRefused(t *testing.T) {
	data := appDB(t)
	_, err := measure(context.Background(), data, uuid.New(), time.Now().UTC(), 1)
	if err == nil {
		t.Fatal("measure of an unknown business returned no error; a zero tally would read as no gap")
	}
	if !errors.Is(err, errNoBusiness) {
		t.Errorf("measure of an unknown business = %v; want errNoBusiness", err)
	}
	if got := failureClass(err); got != "no_business" {
		t.Errorf("its printed class is %q; want no_business", got)
	}
}

// TestRun_AFailedBusinessPrintsItsClass: run's own stderr line for a business that fails is failureLine's -- the
// position and the class, nothing else -- and the measured business beside it still prints its counts. It pins the
// line run writes, not only the helper (a %v put back into run would turn this red).
func TestRun_AFailedBusinessPrintsItsClass(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL is required (real Postgres)")
	}
	t.Setenv("TAPPA_ENV", "dev")
	unknown := uuid.New()
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-hours", "1", kebabFactory.String(), unknown.String()}, &out, &errOut); code != 1 {
		t.Errorf("exit %d; want 1 (one business failed)", code)
	}
	if want := failureLine(2, 2, errNoBusiness) + "\n"; errOut.String() != want {
		t.Errorf("stderr %q; want exactly %q", errOut.String(), want)
	}
	if !strings.HasPrefix(out.String(), "business 1 of 2: 1 hourly instants: ") || uuidText.MatchString(out.String()) {
		t.Errorf("stdout %q; want the first business's counts and no id", out.String())
	}
}
