package ledger

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// parityAskers is THE CLOSED LIST of every place outside this package that asks the parity switch (security LOW 1 and
// third eye N2 of the M17-32 review): each use of a `.UsesParity` selector in product code -- a call or a method value
// -- as "file -> function", with why. It starts EMPTY: on M17-32 only this package asks. A card that adds an asker
// (M17-31's snapshot, M17-34's Work Hours) adds its own line here in the same change; an unlisted asker and a stale
// line are both red.
var parityAskers = map[string]string{}

// claimParityAskers is the same closed list for the claim package's own switch (M17-33's `s.parity` field, its
// UseParity): every use of a `.parity` selector in internal/domain/claim's product code, as "file -> function". EMPTY
// on M17-32, where the claim has no switch; M17-33 adds its one asker (parityFor).
var claimParityAskers = map[string]string{
	"internal/domain/claim/claim.go -> Service.UseParity": "the setter: cmd/tappa's wiring hands the switch in (M17-33 choice 1)",
	"internal/domain/claim/claim.go -> Service.parityFor": "the one question: does this business judge its claims on the parity day (M17-33 choice 1)",
}

// selectorUses is every use of a selector named name in f, by enclosing function ("Recv.Func", "Func", or "<package
// scope>" outside any function): a call, a method value, any position -- a use the scan cannot place is still a line.
func selectorUses(f *ast.File, name string) []string {
	var out []string
	for _, decl := range f.Decls {
		where := "<package scope>"
		if fd, ok := decl.(*ast.FuncDecl); ok {
			where = fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				t := fd.Recv.List[0].Type
				if st, ok := t.(*ast.StarExpr); ok {
					t = st.X
				}
				if id, ok := t.(*ast.Ident); ok {
					where = id.Name + "." + where
				}
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
				out = append(out, where)
			}
			return true
		})
	}
	return out
}

// askersIn walks the product Go files under dir (tests, vendored and non-Go trees skipped; skip names directories to
// leave out, relative to root) and returns every use of the selector, as "file -> function", sorted.
func askersIn(t *testing.T, root, dir, name string, skip ...string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".tools", "mobile", "android":
				return filepath.SkipDir
			}
			if slices.Contains(skip, rel) {
				return filepath.SkipDir
			}
			// A nested checkout (a worktree under the repository) is another tree, not this one (T218 (a)).
			if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, w := range selectorUses(f, name) {
			out = append(out, filepath.ToSlash(rel)+" -> "+w)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// closedListFindings compares the found uses with a closed list: every unlisted use and every stale line.
func closedListFindings(found []string, list map[string]string, what string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range found {
		seen[f] = true
		if _, ok := list[f]; !ok {
			out = append(out, f+" asks "+what+" and is not on the closed list")
		}
	}
	for k := range list {
		if !seen[k] {
			out = append(out, "the closed list holds "+k+", which asks no "+what+" (stale)")
		}
	}
	sort.Strings(out)
	return out
}

// TestParitySwitch_EveryAskerIsOnTheClosedList: the whole repository's product code outside this package, scanned for
// `.UsesParity`, matches parityAskers; internal/domain/claim, scanned for `.parity`, matches claimParityAskers.
// ANTI-VACUITY: the scan reads this package's own askers (the report, the anomaly page, the floor, My hours, the
// timesheet) when this package is not skipped.
func TestParitySwitch_EveryAskerIsOnTheClosedList(t *testing.T) {
	root := repoRoot(t)
	ledgerDir := filepath.Join("internal", "domain", "ledger")
	if own := askersIn(t, root, filepath.Join(root, ledgerDir), "UsesParity"); len(own) < 5 {
		t.Fatalf("ANTI-VACUITY: the scan finds %v in this package, want its five askers at least", own)
	}
	for _, f := range closedListFindings(askersIn(t, root, root, "UsesParity", ledgerDir), parityAskers, "UsesParity") {
		t.Error(f)
	}
	claimDir := filepath.Join(root, "internal", "domain", "claim")
	if _, err := os.Stat(claimDir); err != nil {
		t.Fatalf("ANTI-VACUITY: no claim package at %s: %v", claimDir, err)
	}
	for _, f := range closedListFindings(askersIn(t, root, claimDir, "parity"), claimParityAskers, "the claim's parity switch") {
		t.Error(f)
	}
}

// TestParitySwitch_TheScanSeesAHandlerProbe is the POSITIVE CONTROL: a handler file that calls UsesParity and takes it
// as a method value is two unlisted lines; a stale entry is one finding; a listed asker is none.
func TestParitySwitch_TheScanSeesAHandlerProbe(t *testing.T) {
	probe, err := parser.ParseFile(token.NewFileSet(), "probe.go", `package handler
func (h *Hours) page(r *ledger.Reader, id [16]byte) bool {
	ask := r.UsesParity
	_ = ask
	return r.UsesParity(id)
}
var asked = reader.UsesParity
`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, w := range selectorUses(probe, "UsesParity") {
		found = append(found, "internal/handler/probe.go -> "+w)
	}
	want := []string{"internal/handler/probe.go -> Hours.page", "internal/handler/probe.go -> Hours.page", "internal/handler/probe.go -> <package scope>"}
	if !slices.Equal(found, want) {
		t.Fatalf("the probe's uses %v; want %v", found, want)
	}
	if got := closedListFindings(found, map[string]string{}, "UsesParity"); len(got) != 3 {
		t.Errorf("an empty list: %d findings %v, want the three unlisted uses", len(got), got)
	}
	listed := map[string]string{"internal/handler/probe.go -> Hours.page": "the probe", "internal/handler/probe.go -> <package scope>": "the probe"}
	if got := closedListFindings(found, listed, "UsesParity"); len(got) != 0 {
		t.Errorf("a listed asker: %v, want no finding", got)
	}
	listed["internal/handler/gone.go -> Old"] = "stale"
	if got := closedListFindings(found, listed, "UsesParity"); len(got) != 1 || !strings.Contains(got[0], "stale") {
		t.Errorf("a stale line: %v, want the one stale finding", got)
	}
	claim, err := parser.ParseFile(token.NewFileSet(), "claim.go", `package claim
func (s *Service) sneak(id [16]byte) bool { return s.parity != nil && s.parity(id) }
`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := selectorUses(claim, "parity"); !slices.Equal(got, []string{"Service.sneak", "Service.sneak"}) {
		t.Errorf("the claim probe's uses %v; want two in Service.sneak", got)
	}
}
