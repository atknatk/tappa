package parity

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestParity_LinksOnlyTheStandardLibraryAndWorkweek measures the package's purity with the toolchain's own
// listing, in the form of TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek (M17-27 choice 1: no database,
// no HTTP, no tap, ledger, store, tenant or leave package -- `go list -deps`): every package in its closure is
// the standard library's or internal/domain/workweek, and none of them is database/sql, net, net/http or
// os/exec.
//
// POSITIVE CONTROLS: internal/db's closure holds pgx, so the check can see a driver; net/http's and
// database/sql's own closures are flagged by name, so the forbidden list is read; and this package's closure
// holds workweek, so the listing sees the module's own packages.
func TestParity_LinksOnlyTheStandardLibraryAndWorkweek(t *testing.T) {
	const module = "github.com/atknatk/tappa/internal/"
	list := func(pkg string) [][2]string {
		t.Helper()
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{.Standard}}", pkg)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v", pkg, err)
		}
		var deps [][2]string
		for _, line := range strings.Fields(string(out)) {
			path, std, ok := strings.Cut(line, "|")
			if !ok {
				t.Fatalf("go list printed %q", line)
			}
			deps = append(deps, [2]string{path, std})
		}
		return deps
	}
	allowed := module + "domain/workweek"
	findings := func(self string, deps [][2]string) []string {
		var bad []string
		for _, d := range deps {
			switch {
			case d[0] == self, d[0] == allowed:
			case d[1] != "true":
				bad = append(bad, d[0]+" (not the standard library)")
			case slices.Contains([]string{"database/sql", "database/sql/driver", "net", "net/http", "os/exec"}, d[0]):
				bad = append(bad, d[0]+" (a database or network package)")
			}
		}
		return bad
	}

	control := findings(module+"db", list(module+"db"))
	if !slices.ContainsFunc(control, func(s string) bool { return strings.Contains(s, "jackc/pgx") }) {
		t.Fatalf("POSITIVE CONTROL FAILED: internal/db's closure shows no pgx (%d findings); the check is blind", len(control))
	}
	for _, pkg := range []string{"net/http", "database/sql"} {
		if bad := findings("", list(pkg)); !slices.Contains(bad, pkg+" (a database or network package)") {
			t.Fatalf("POSITIVE CONTROL FAILED: %s's own closure is not flagged as %s (%v); the forbidden list is blind", pkg, pkg, bad)
		}
	}
	self := module + "domain/parity"
	deps := list(self)
	if !slices.ContainsFunc(deps, func(d [2]string) bool { return d[0] == allowed }) {
		t.Fatalf("POSITIVE CONTROL FAILED: the closure of %s does not show %s; the listing has gone blind", self, allowed)
	}
	if len(deps) < 5 {
		t.Fatalf("the closure of %s has %d packages; the listing has gone blind", self, len(deps))
	}
	if bad := findings(self, deps); len(bad) > 0 {
		t.Errorf("%s must link the standard library and workweek only; it links %v", self, bad)
	}
}
