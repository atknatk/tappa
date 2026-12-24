package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// TestLogErrClass_NamesTheClassNeverTheText: each class wraps a message carrying a person's name, minutes and a venue,
// and the class alone comes back -- the wrapper never leaks through %T either, since the class is the outer type's name.
func TestLogErrClass_NamesTheClassNeverTheText(t *testing.T) {
	named := func(err error) error { return fmt.Errorf("read Ada Abela at Valletta, 2h 5m: %w", err) }
	for _, c := range []struct {
		err  error
		want string
	}{
		{named(context.Canceled), "canceled"},
		{named(context.DeadlineExceeded), "deadline"},
		{named(grid.ErrTooMany), "too_many"},
		{named(&pgconn.PgError{Code: "57014", Message: "Ada Abela"}), "sqlstate_57014"},
		{named(errors.New("down")), "*fmt.wrapError"},
	} {
		got := logErrClass(c.err)
		if got != c.want {
			t.Errorf("logErrClass(%q) = %q, want %q", c.err, got, c.want)
		}
		for _, h := range []string{"Ada", "Abela", "Valletta", "2h 5m"} {
			if strings.Contains(got, h) {
				t.Errorf("logErrClass(%q) = %q carries %q", c.err, got, h)
			}
		}
	}
}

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
	if !strings.Contains(line, "class=*fmt.wrapError") {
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
