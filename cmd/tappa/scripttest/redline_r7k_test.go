package scripttest

import (
	"strings"
	"testing"
)

// TestRedline_R7k_ThePersonalFieldsAreNotLogged pins redline-check.sh's personal-data log arm (M17-05,
// ADR 0052 K6, CLAUDE.md §7): a log, slog or fmt call naming one of the card's personal fields -- by its
// column name or its Go name, in a key or in the message -- is an R7 FAIL with a non-zero exit, each of the
// nine names the arm takes (the greetings flag since the M17 Phase A audit); the same names outside a log call (a field error's name, a struct field) and
// the bare `address` / `phone` the arm deliberately leaves out (measured noise) are not -- the narrow `.Address`
// field selector is in. CONTROL: the clean tree exits 0.
func TestRedline_R7k_ThePersonalFieldsAreNotLogged(t *testing.T) {
	t.Parallel()
	clean := map[string]string{
		"internal/domain/tenant/card.go": "package tenant\n" +
			"func f() error { return cardFieldErr(\"birth_date\") }\n" +
			"type P struct{ PassportNumber, IDCardNumber *string }\n" +
			"func g() { slog.Info(\"the e-mail address was refused\"); log.Printf(\"phone paired\") }\n",
	}
	if out, code := redlineRun(t, clean); code != 0 || strings.Contains(out, "Kisisel veri alani") {
		t.Fatalf("CONTROL: the clean tree exits %d and names the personal-data arm:\n%s", code, out)
	}
	// Each probe's field name is built from two pieces so this file -- which the rule scans -- does not
	// carry the shape it probes (R5c's test does the same).
	for _, line := range []string{
		`slog.Info("card saved", "birth` + `_date", d)`,
		`log.Printf("refused %v", p.Pass` + `portNumber)`,
		`fmt.Errorf("bad id_ca` + `rd_number %q", v)`,
		`slog.Warn("x", "nation` + `ality", n)`,
		`slog.Info("x", "phone` + `_primary", p)`,
		`fmt.Sprintf("%s", p.Greeting` + `Language)`,
		`slog.Debug("x", "nick` + `name", n)`,
		`log.Println("gen` + `der", g)`,
		`slog.Info("x", "greetings` + `_enabled", on)`,
		`fmt.Errorf("bad %v", p.Greetings` + `Enabled)`,
		// The narrow Go selector (1. audit round): a field access, upper case -- the bare word stays out.
		`slog.Info("moved", "to", p.Addr` + `ess)`,
	} {
		t.Run(line, func(t *testing.T) {
			t.Parallel()
			out, code := redlineRun(t, map[string]string{"internal/domain/tenant/leak.go": "package tenant\nfunc h() { " + line + " }\n"})
			if code == 0 || !strings.Contains(failSection(out, "R7"), "internal/domain/tenant/leak.go") {
				t.Errorf("%s: exit %d, R7 does not name the file:\n%s", line, code, out)
			}
		})
	}
}
