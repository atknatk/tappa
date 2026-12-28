// Command presencegap prints the presence ↔ parity gap of the businesses it is given (M17-32 B6, M17-37): how often
// the presence readers (who is "inside" now, by the check-in chain) and the parity (who has an open day) disagree,
// counted at hourly instants. It is the shadow measurement's tool: production's number comes from here, the seed
// fixture's from TestPresenceGap_MeasuredOnTheFixture, and both run the same function (ledger.MeasurePresenceGap).
//
//	presencegap [-hours N] BUSINESS_ID...
//
// The runbook is deploy/README.md, "M17-37 — varlık ↔ parity farkı ölçümü".
//
// ============================================================================
// WHY A COMMAND AND NOT A QUERY
// ============================================================================
// The parity's side of the gap is the parity engine's answer (the 5-minute repeat filter, the dated business day,
// the counted class); a SQL twin would be a second parity engine, which ADR 0052 K1's single path forbids. So the
// number is the product's own code, run once, on demand.
//
// ============================================================================
// WHAT IT CAN TOUCH
// ============================================================================
//   - It connects as the application does, with the application's role (tappa_app, NOBYPASSRLS; db.New refuses a
//     privileged role in a hardened environment), but reads only TAPPA_ENV and DATABASE_URL (config.LoadDatabase):
//     no key, KEK, mail or operator secret, so the Job that runs it carries one secret. It reads one business at a
//     time, inside db.WithTenant, so RLS scopes every statement to that business.
//   - Every business's transaction is READ ONLY before the first read: SET TRANSACTION READ ONLY, read back, and a
//     measurement whose transaction is not read-only is refused, not run. That guarantee is this binary's, not the
//     role's: tappa_app can write, so the image that runs must be the one built from this file (the runbook builds
//     it from a named commit).
//   - It prints counts only (ledger.PresenceGapTally's String): no business, person, id, name or time. The
//     businesses are named on the command line and printed by their position in it (M17-02's method: only
//     numbers leave the production boundary).
//
// It is not in the deployed image: the Dockerfile's app stage copies /src/bin/tappa, which make build builds from
// ./cmd/tappa alone. The runbook builds it into a throwaway image for one Job and deletes both.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	// The image is FROM scratch, which has no zoneinfo; a business's zone must still load (cmd/tappa embeds the
	// same database for the same reason).
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main without the process: 0 when every business was measured, 1 when one was not, 2 on a usage error.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	// The flag package's own messages quote what it was given ("flag provided but not defined: -<value>", "invalid
	// value \"<value>\" for flag -hours"), and a mistyped business id would reach the Job's log that way. So they are
	// discarded and a fixed line is printed instead.
	fs := flag.NewFlagSet("presencegap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hours := fs.Int("hours", 24, "")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(stderr, "presencegap: the flags do not parse; usage: %s\n", usage)
		return 2
	}
	ids, err := businesses(fs.Args())
	if err != nil {
		fmt.Fprintln(stderr, "presencegap:", err)
		return 2
	}
	if *hours < 1 || *hours > ledger.MaxPresenceGapHours {
		fmt.Fprintf(stderr, "presencegap: -hours %d; want 1..%d\n", *hours, ledger.MaxPresenceGapHours)
		return 2
	}

	cfg, err := config.LoadDatabase()
	if err != nil {
		fmt.Fprintln(stderr, "presencegap: config:", err)
		return 1
	}
	data, err := db.New(ctx, cfg)
	if err != nil {
		fmt.Fprintln(stderr, "presencegap: database:", err)
		return 1
	}
	defer data.Close()

	end := time.Now().UTC()
	failed := 0
	for i, id := range ids {
		tally, err := measure(ctx, data, id, end, *hours)
		if err != nil {
			fmt.Fprintln(stderr, failureLine(i+1, len(ids), err))
			failed++
			continue
		}
		fmt.Fprintf(stdout, "business %d of %d: %v\n", i+1, len(ids), tally)
	}
	if failed > 0 {
		return 1
	}
	return 0
}

// usage is the one usage line; it quotes nothing the command was given.
const usage = "presencegap [-hours N] BUSINESS_ID ... (N in 1..1344)"

// businesses parses the command line's business ids. A refused argument is named by its position, not echoed.
func businesses(args []string) ([]uuid.UUID, error) {
	if len(args) == 0 {
		return nil, errors.New("no business named; usage: " + usage)
	}
	seen := map[uuid.UUID]bool{}
	ids := make([]uuid.UUID, 0, len(args))
	for i, a := range args {
		id, err := uuid.Parse(a)
		if err != nil || id == uuid.Nil {
			return nil, fmt.Errorf("argument %d is not a business id", i+1)
		}
		if seen[id] {
			return nil, fmt.Errorf("argument %d repeats an earlier business", i+1)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// A business's failure is printed as its position and one of these closed classes, never as the error's text: a
// measurement error can wrap a database or engine error whose text this command has not measured (a server message
// can quote what it read), so the text stays inside the process -- the way a gate refusal is logged by its bare class.
var (
	errNoBusiness      = errors.New("no such business (or not readable in its own context)")
	errZoneUnread      = errors.New("the business's zone could not be read")
	errZoneUnloadable  = errors.New("the business's zone does not load")
	errReadOnlyRefused = errors.New("the transaction could not be made read-only; nothing was measured")
	// errNotReadOnly: the transaction did not become read-only, so nothing is measured in it.
	errNotReadOnly = errors.New("the transaction is not read-only; nothing was measured")
)

// failureClass is a business failure's printed class, a closed word: one per sentinel of this command, "cancelled",
// or "measurement_failed". It is not the sentinel's own sentence, so the line differs from err's text in every case
// and a %v put back into run shows (TestRun_AFailedBusinessPrintsItsClass). No branch returns err's text.
func failureClass(err error) string {
	// Cancellation first: a step cut short by it (the read-only switch, say) wraps its sentinel around the
	// context's error, and "cancelled" is the truer class.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "cancelled"
	}
	for _, c := range []struct {
		err  error
		word string
	}{
		{errNoBusiness, "no_business"},
		{errZoneUnread, "zone_unread"},
		{errZoneUnloadable, "zone_unloadable"},
		{errReadOnlyRefused, "read_only_refused"},
		{errNotReadOnly, "not_read_only"},
	} {
		if errors.Is(err, c.err) {
			return c.word
		}
	}
	return "measurement_failed"
}

// failureLine is the stderr line for business i of n.
func failureLine(i, n int, err error) string {
	return fmt.Sprintf("presencegap: business %d of %d: not measured (class %s)", i, n, failureClass(err))
}

// measure is one business's tally, in one READ ONLY transaction under its tenant context.
func measure(ctx context.Context, data *db.DB, tenantID uuid.UUID, end time.Time, hours int) (ledger.PresenceGapTally, error) {
	var tally ledger.PresenceGapTally
	err := data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := readOnly(ctx, tx); err != nil {
			return err
		}
		clock, err := store.New(tx).GetTenantClock(ctx, tenantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoBusiness
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errZoneUnread, err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return errZoneUnloadable
		}
		tally, err = ledger.MeasurePresenceGap(ctx, tx, tenantID, zone, end, hours)
		return err
	})
	return tally, err
}

// readOnly makes tx READ ONLY and reads the mode back. It runs after WithTenant's set_config, which PostgreSQL
// allows for this direction: only a switch to READ WRITE after a query is refused (measured on Postgres 17: SET
// TRANSACTION READ ONLY after a SELECT is accepted and transaction_read_only reads on). It holds for every statement
// after it (TestReadOnly_RefusesAWrite measures a write refused with 25006).
func readOnly(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SET TRANSACTION READ ONLY"); err != nil {
		return fmt.Errorf("%w: %w", errReadOnlyRefused, err)
	}
	var ro string
	if err := tx.QueryRow(ctx, "SHOW transaction_read_only").Scan(&ro); err != nil {
		return fmt.Errorf("%w: %w", errReadOnlyRefused, err)
	}
	if ro != "on" {
		return errNotReadOnly
	}
	return nil
}
