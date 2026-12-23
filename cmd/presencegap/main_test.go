package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/ledger"
)

// TestUsage_NamesTheBound: the fixed usage line states the measurement's own bound.
func TestUsage_NamesTheBound(t *testing.T) {
	if !strings.Contains(usage, "1.."+strconv.Itoa(ledger.MaxPresenceGapHours)+")") {
		t.Errorf("usage %q does not name 1..%d", usage, ledger.MaxPresenceGapHours)
	}
}

// TestRun_RefusesBeforeConnecting: every usage error is answered before config.Load, with exit 2, and a refused
// argument is named by its position and a refused flag by a fixed line -- the command never echoes what it was
// given.
func TestRun_RefusesBeforeConnecting(t *testing.T) {
	const id = "10000000-0000-4000-8000-000000000001"
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no business", nil, "no business named"},
		{"not an id", []string{id, "kebab-factory"}, "argument 2 is not a business id"},
		{"the nil id", []string{"00000000-0000-0000-0000-000000000000"}, "argument 1 is not a business id"},
		{"a repeat", []string{id, strings.ToUpper(id)}, "argument 2 repeats an earlier business"},
		{"no hours", []string{"-hours", "0", id}, "-hours 0; want 1..1344"},
		{"too many hours", []string{"-hours", "1345", id}, "-hours 1345; want 1..1344"},
		{"an unknown flag", []string{"-tenant", id}, "the flags do not parse"},
		{"an id typed as a flag", []string{"-" + id}, "the flags do not parse"},
		{"an id as the hours", []string{"-hours=" + id, id}, "the flags do not parse"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(context.Background(), tc.args, &out, &errOut); code != 2 {
				t.Errorf("exit %d; want 2 (stderr %q)", code, errOut.String())
			}
			if !strings.Contains(errOut.String(), tc.want) {
				t.Errorf("stderr %q; want it to say %q", errOut.String(), tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("stdout %q; a refusal prints no count", out.String())
			}
			if strings.Contains(errOut.String(), "kebab-factory") || strings.Contains(errOut.String(), id[:8]) {
				t.Errorf("stderr %q echoes an argument", errOut.String())
			}
		})
	}
}

// TestFailureLine_PrintsTheClassOnly: a business's failure line is its position and a closed class. The wrapped text
// -- here a server message quoting an id and a value, the shape a Postgres error can take -- never reaches stderr,
// whichever class the error falls in.
func TestFailureLine_PrintsTheClassOnly(t *testing.T) {
	const leak = "10000000-0000-4000-8000-0000000000aa"
	server := &pgconn.PgError{Code: "XX000", Message: "unexpected value for " + leak, Detail: "Key (id)=(" + leak + ")"}
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"no business", errNoBusiness, "no_business"},
		{"the zone's read, wrapping a server error", fmt.Errorf("%w: %w", errZoneUnread, server), "zone_unread"},
		{"a zone that does not load", errZoneUnloadable, "zone_unloadable"},
		{"read-only refused, wrapping a server error", fmt.Errorf("%w: %w", errReadOnlyRefused, server), "read_only_refused"},
		{"not read-only", errNotReadOnly, "not_read_only"},
		{"cancelled", fmt.Errorf("measure: %w", context.Canceled), "cancelled"},
		{"out of time", fmt.Errorf("measure: %w", context.DeadlineExceeded), "cancelled"},
		{"a read-only switch cut short", fmt.Errorf("%w: %w", errReadOnlyRefused, context.Canceled), "cancelled"},
		{"a bare server error", fmt.Errorf("presence gap: the last open check-in: %w", server), "measurement_failed"},
		{"an engine error", errors.New("presence gap: instant 3 of 24: {Inside:1}; an only-count is larger than its set " + leak), "measurement_failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := failureLine(2, 3, tc.err)
			if want := "presencegap: business 2 of 3: not measured (class " + tc.want + ")"; got != want {
				t.Errorf("failureLine = %q; want %q", got, want)
			}
			if strings.Contains(got, leak) || strings.Contains(got, "Key (id)") || strings.Contains(got, "unexpected value") {
				t.Errorf("failureLine = %q carries the wrapped text", got)
			}
		})
	}
}
