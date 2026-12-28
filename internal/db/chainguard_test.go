package db

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestChainGuarded_ReadsTheVoidAntiJoinsPlans is chainGuarded's control on the plans CI printed for tappa_app
// (run 50998035488, testdata/chainplans): after M17-29's void anti-join every chain scan of the copy sits under a
// row-security guard whose subtree also holds a transaction_voids scan under that table's OWN guard. The real plans
// pass; the same plan with one transaction_voids guard deleted, and the same plan with no guard at all, do not -- so
// the rule that admitted the void scan admits only a scan guarded on its own, and the premise still needs a guard.
func TestChainGuarded_ReadsTheVoidAntiJoinsPlans(t *testing.T) {
	t.Parallel()
	scan := regexp.MustCompile(`(?:Index Only Scan Backward|Index Only Scan|Index Scan Backward|Index Scan|Bitmap Heap Scan|Seq Scan)(?: using \S+)? on ` + chainCopy + ` ([a-z]+)(?:_\d+)?\b`)
	lookups := map[string][]string{
		"ListOpenCheckIns":            {"n", "p"},
		"CountMaskedOpenCheckIns":     {"n", "p"},
		"ListCheckoutsWithoutCheckIn": {"pv", "i"},
	}
	files, err := filepath.Glob(filepath.Join("testdata", "chainplans", "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 6 {
		t.Fatalf("PREMISE: %d plans in testdata/chainplans, want 6 (three statements x two plan modes)", len(files))
	}
	scans := func(plan []string, want []string) []int {
		var out []int
		for i, line := range plan {
			if m := scan.FindStringSubmatch(line); m != nil {
				for _, a := range want {
					if m[1] == a {
						out = append(out, i)
					}
				}
			}
		}
		return out
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(f)
		stmt, _, _ := strings.Cut(name, "_")
		want, ok := lookups[stmt]
		if !ok {
			t.Fatalf("%s names no statement this test knows", name)
		}
		plan := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		at := scans(plan, want)
		if len(at) < len(want) {
			t.Fatalf("PREMISE: %s has %d lookup scans, want at least %d", name, len(at), len(want))
		}
		for _, i := range at {
			if !chainGuarded(plan, i) {
				t.Errorf("%s: the real plan's scan %q is refused", name, strings.TrimSpace(plan[i]))
			}
		}

		// The first transaction_voids guard deleted: that scan is now a foreign relation under the copy's guard.
		cut := -1
		for i, line := range plan {
			if strings.Contains(line, "on transaction_voids ") {
				for j := i - 1; j >= 0; j-- {
					if strings.Contains(plan[j], "One-Time Filter:") && strings.Contains(plan[j], chainPolicy) {
						cut = j
						break
					}
				}
				break
			}
		}
		if cut < 0 {
			t.Fatalf("PREMISE: %s holds no guarded transaction_voids scan", name)
		}
		unguarded := append(append([]string{}, plan[:cut]...), plan[cut+1:]...)
		refused := false
		for _, i := range scans(unguarded, want) {
			if !chainGuarded(unguarded, i) {
				refused = true
			}
		}
		if !refused {
			t.Errorf("CONTROL: %s with a transaction_voids scan's own guard deleted still passes every scan", name)
		}

		// No guard anywhere: the RLS premise must refuse every scan.
		var bare []string
		for _, line := range plan {
			if !strings.Contains(line, chainPolicy) {
				bare = append(bare, line)
			}
		}
		for _, i := range scans(bare, want) {
			if chainGuarded(bare, i) {
				t.Errorf("CONTROL: %s with no row-security predicate passes the scan %q", name, strings.TrimSpace(bare[i]))
			}
		}
	}
}
