package planwire

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestPlanwire_LinksOnlyItsFourDependencies (M17-44b): the wire's closure is the standard library, uuid, workweek and
// shiftplan -- never internal/domain/shifts (the day labels' entry point, Q94), no driver and no HTTP.
//
// POSITIVE CONTROL: internal/domain/shifts' own closure is flagged, so the listing sees the module's packages and the
// check reads the forbidden one.
func TestPlanwire_LinksOnlyItsFourDependencies(t *testing.T) {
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
	allowed := []string{module + "planwire", module + "domain/workweek", module + "domain/shiftplan", "github.com/google/uuid"}
	findings := func(deps [][2]string) []string {
		var bad []string
		for _, d := range deps {
			switch {
			case slices.Contains(allowed, d[0]):
			case d[1] != "true":
				bad = append(bad, d[0]+" (not the standard library or one of the four)")
			// uuid itself links database/sql/driver (its Scanner and Valuer) and net (its node id): measured in CI,
			// run 51918043328. No driver and no HTTP: database/sql, net/http and os/exec stay forbidden.
			case slices.Contains([]string{"database/sql", "net/http", "os/exec"}, d[0]):
				bad = append(bad, d[0]+" (a database or network package)")
			}
		}
		return bad
	}
	if bad := findings(list(module + "planwire")); len(bad) > 0 {
		t.Errorf("planwire links %v", bad)
	}
	if bad := findings(list(module + "domain/shifts")); !slices.ContainsFunc(bad, func(s string) bool { return strings.Contains(s, "pgx") }) {
		t.Errorf("CONTROL: internal/domain/shifts' closure was not flagged: %v", bad)
	}
}

// TestPlanwire_EveryKindHasItsWord: the closed words the surface logs and maps by are one per kind and distinct; a
// value outside the set is "unknown".
func TestPlanwire_EveryKindHasItsWord(t *testing.T) {
	seen := map[string]bool{}
	for k := NotConnected; k <= ClashesElsewhere; k++ {
		w := k.String()
		if w == "unknown" || seen[w] {
			t.Errorf("kind %d: word %q", k, w)
		}
		seen[w] = true
	}
	if len(seen) != len(kindNames) {
		t.Errorf("%d kinds walked, %d named", len(seen), len(kindNames))
	}
	if Kind(0).String() != "unknown" || (ClashesElsewhere+1).String() != "unknown" {
		t.Error("a kind outside the set has a word")
	}
	cause := errors.New("cause")
	if f := (&Failure{Class: ClassNoTrail, Err: cause}); !errors.Is(f, cause) {
		t.Error("a Failure does not unwrap to its cause")
	}
}
