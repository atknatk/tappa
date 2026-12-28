package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// TestLogErrClass_NamesTheClassNeverTheText: each class sits under wrappers whose text carries a person's name,
// minutes and a venue, and the class alone comes back -- a wrapped custom failure by its own type, not the wrapper's.
func TestLogErrClass_NamesTheClassNeverTheText(t *testing.T) {
	named := func(err error) error { return fmt.Errorf("read Ada Abela at Valletta, 2h 5m: %w", err) }
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"canceled", named(context.Canceled), "canceled"},
		{"deadline", named(context.DeadlineExceeded), "deadline"},
		{"read cap", named(grid.ErrTooMany), "too_many"},
		{"postgres", named(&pgconn.PgError{Code: "57014", Message: "Ada Abela"}), "sqlstate_57014"},
		{"connection", logClassWrap{"dial Ada Abela at Valletta, 2h 5m", logClassWrap{"retry", &pgconn.ConnectError{}}}, "connect"},
		{"custom type", named(named(logClassProbe{})), "handler.logClassProbe"},
		{"plain text", named(errors.New("Ada Abela, 2h 5m")), "*errors.errorString"},
		{"joined", named(errors.Join(logClassProbe{}, errors.New("Valletta"))), "handler.logClassProbe"},
	} {
		got := logErrClass(c.err)
		if got != c.want {
			t.Errorf("%s: logErrClass = %q, want %q", c.name, got, c.want)
		}
		for _, h := range []string{"Ada", "Abela", "Valletta", "2h 5m"} {
			if strings.Contains(got, h) {
				t.Errorf("%s: logErrClass = %q carries %q", c.name, got, h)
			}
		}
	}
}

// logClassProbe is a custom failure whose text names a person and minutes.
type logClassProbe struct{}

func (logClassProbe) Error() string { return "Ada Abela's annual leave, 2h 5m" }

// logClassWrap wraps without asking the inner error's text: a hand-built pgconn.ConnectError has no inner error, and
// its Error() would dereference it.
type logClassWrap struct {
	msg   string
	inner error
}

func (w logClassWrap) Error() string { return w.msg }
func (w logClassWrap) Unwrap() error { return w.inner }

// TestBranchSelector_LogsTheReadByItsClass: the header's branch selector (scope.go, every panel page) reads a branch
// manager's venues; when that read fails with an error whose text names a person, minutes and a venue, the line keeps its
// message, names the class, and carries none of that text -- and the page still answers as before (the chrome draws no
// selector, the status is the page's own).
func TestBranchSelector_LogsTheReadByItsClass(t *testing.T) {
	var buf bytes.Buffer
	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome,
		venueErr: fmt.Errorf("read Ada Abela at Valletta, 2h 5m: %w", errors.New("down")), log: &buf}
	otGET(t, newOvertimeWorld(t, o, otRows(), otFigures()), otJune, http.StatusOK)
	var line string
	for _, l := range strings.Split(buf.String(), "\n") {
		if strings.Contains(l, "panel: could not read the branches for the selector") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("PREMISE: the selector's read failure logged no line: %s", buf.String())
	}
	if !strings.Contains(line, "class=*errors.errorString") {
		t.Errorf("the selector's line names no class: %s", line)
	}
	if strings.Contains(line, "err=") {
		t.Errorf("the selector's line carries the error's text attribute: %s", line)
	}
	out := strings.ToLower(buf.String())
	for _, h := range []string{"ada", "abela", "valletta", "2h 5m"} {
		if strings.Contains(out, h) {
			t.Errorf("the log carries %q: %s", h, out)
		}
	}
}

// TestWorkDay_TheColumnlessReReadLogsTheClass: the modal's columns read fails with an error whose text names a person,
// minutes and a venue; the day is read once more without them (200), and the line saying so names the class alone.
func TestWorkDay_TheColumnlessReReadLogsTheClass(t *testing.T) {
	var logs bytes.Buffer
	w := newWDWorldLogged(t, "owner", ownerScope(), false, wdDay(), slog.New(slog.NewTextHandler(&logs, nil)))
	w.day.columnsErr = fmt.Errorf("read Ada Abela at Valletta, 2h 5m: %w", errors.New("down"))
	q := wdQuery(gridVenue, whPersonA, "unit")
	q.Set("columns", "1")
	if res := w.hx(http.MethodGet, workDayHref+"?"+q.Encode(), nil, nil); res.Code != http.StatusOK {
		t.Fatalf("PREMISE: the modal with the columns' read down: %d; want 200", res.Code)
	}
	var line string
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, "columns did not read; reading the day without them") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("PREMISE: the columnless re-read logged no line: %s", logs.String())
	}
	if !strings.Contains(line, "class=*errors.errorString") || strings.Contains(line, "err=") {
		t.Errorf("the re-read's line is not its class alone: %s", line)
	}
	out := strings.ToLower(logs.String())
	for _, h := range []string{"ada", "abela", "valletta", "2h 5m"} {
		if strings.Contains(out, h) {
			t.Errorf("the log carries %q: %s", h, out)
		}
	}
}
