package ledger

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// repoRoot is the module root, two directories above this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod at %s: %v", root, err)
	}
	return root
}

// callersOf answers which functions of f call a method named method (x.method(...)), as "Recv.Func" or "Func".
func callersOf(f *ast.File, method string) []string {
	var out []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		found := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == method {
					found = true
				}
			}
			return true
		})
		if found {
			out = append(out, name)
		}
	}
	return out
}

// sourceFiles parses dir's non-test Go files.
func sourceFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*ast.File{}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = f
	}
	if len(out) == 0 {
		t.Fatalf("no source in %s: the scan has gone blind", dir)
	}
	return out
}

func callersIn(files map[string]*ast.File, method string) []string {
	var out []string
	for _, f := range files {
		out = append(out, callersOf(f, method)...)
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// TestParityKey_OnlyTheClosedListAsks is M17-32 choice 1's scan: the parity release switch is asked by a closed
// list of functions, by name, so no reader can put the two algorithms on one page (ADR 0052 §6).
//
//   - the switch (config.ParitySwitch.On) is handed out only in cmd/tappa's wiring, to void.New, Reader.UseParity
//     and claim.Service.UseParity (M17-33);
//   - in this package the switch field is called only by UsesParity, and UsesParity only by the readers that open
//     the request's transaction (Hours, Timesheet, OwnHours, Anomalies and The Pass's widgets);
//   - in internal/domain/void the switch is asked only by the void gate (run); the docket's reader (Voids) shows any
//     void that exists.
//
// The tap path (internal/domain/checkin) is not on the list: the tap does not ask. Each later card (M17-31, M17-34,
// M17-35, M17-36, M17-30) adds its own line in its own commit.
//
// POSITIVE CONTROL: a reader that calls the switch field itself is found.
func TestParityKey_OnlyTheClosedListAsks(t *testing.T) {
	probe, err := parser.ParseFile(token.NewFileSet(), "probe.go", `package p
func (r *Reader) Sneak(id [16]byte) bool { return r.parity(id) }
func (r *Reader) Fine() int { return 1 }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := callersOf(probe, "parity"); !slices.Equal(got, []string{"Sneak"}) {
		t.Fatalf("POSITIVE CONTROL FAILED: the scan found %v; want [Sneak]", got)
	}

	root := repoRoot(t)
	ledgerFiles := sourceFiles(t, ".")
	if got, want := callersIn(ledgerFiles, "parity"), []string{"UsesParity"}; !slices.Equal(got, want) {
		t.Errorf("the switch field is called by %v; want only %v", got, want)
	}
	if got, want := callersIn(ledgerFiles, "UsesParity"), []string{"Anomalies", "Hours", "OwnHours", "Timesheet", "passWidgets"}; !slices.Equal(got, want) {
		t.Errorf("UsesParity is called by %v; want the closed list %v", got, want)
	}
	voidFiles := sourceFiles(t, filepath.Join(root, "internal", "domain", "void"))
	// Voids (the docket's reader) does not ask since the M17-29 security review: an existing void is shown whatever
	// the switch says (ADR 0053 2.6).
	if got, want := callersIn(voidFiles, "on"), []string{"run"}; !slices.Equal(got, want) {
		t.Errorf("the void package asks the switch in %v; want %v", got, want)
	}
	// M17-34: the Work Hours page asks once, where it decides the page exists (its switch is UsesParity, wired in
	// cmd/tappa); the week lock asks in its own service (FD-1); the grid's reader never asks -- it reads what it is
	// given a key for. M17-40 (choice 1): the Overtime page asks the same way, once, where it decides the page exists
	// (overtimeOn; its switch is UsesParity, wired in cmd/tappa) -- the overtime reader it calls never asks.
	if got, want := callersIn(sourceFiles(t, filepath.Join(root, "internal", "handler")), "on"), []string{"overtimeOn", "workHoursOn"}; !slices.Equal(got, want) {
		t.Errorf("the panel asks the switch in %v; want %v", got, want)
	}
	if got := callersIn(sourceFiles(t, filepath.Join(root, "internal", "domain", "workhours", "grid")), "on"); len(got) > 0 {
		t.Errorf("the Work Hours grid's reader asks the switch in %v; the page asks, the reader does not", got)
	}
	// The tap path and the presence readers outside this package (the app's presence, tap.PredictDirection,
	// decide.go) do not ask: they stay on the recorded direction (ADR 0052 K1).
	// M17-47 (ADR 0054 D6): the one named exception -- checkin's weekFacts asks it for the tap engine's week lock step
	// (ok -> flag in a locked week), never for the direction; the switch is the week lock's own, handed in by
	// cmd/tappa's UseWeekLockSwitch(records.UsesParity).
	for _, pkg := range []string{"checkin", "tap", "tenant"} {
		files := sourceFiles(t, filepath.Join(root, "internal", "domain", pkg))
		for _, m := range []string{"UsesParity", "UseParity", "parity"} {
			var want []string
			if pkg == "checkin" && m == "parity" {
				want = []string{"weekFacts"}
			}
			if got := callersIn(files, m); !slices.Equal(got, want) {
				t.Errorf("internal/domain/%s calls %s in %v, want %v: the tap path and the presence readers do not ask the switch", pkg, m, got, want)
			}
		}
	}

	// Where the switch value is handed out (B3 of the M17-32 review): every `<x>.Parity.On` outside internal/config
	// in any position, and every reference to config.ParitySwitch.
	var handed []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".tools", "mobile", "android":
				return filepath.SkipDir
			}
			// A nested checkout (a worktree under the repository) is another tree, not this one (T218 (a)).
			if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && path != root {
				return filepath.SkipDir
			}
			if rel, _ := filepath.Rel(root, path); rel == filepath.Join("internal", "config") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, h := range parityHandOffs(f) {
			handed = append(handed, rel+" -> "+h)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(handed)
	main := filepath.Join("cmd", "tappa", "main.go")
	// M17-33 added the claim service's hand-off (its anchor follows the same switch as the hours).
	// M17-47 (ADR 0054 D6): the sandbox's own tap service (internal/sandbox's New, the tap page's code over the /v1
	// runner) takes the week lock step's switch from the configuration it is built with -- production's tap page gets the
	// same switch through records.UsesParity, which is not a hand-off of the value.
	want := []string{main + " -> claims.UseParity", main + " -> records.UseParity", main + " -> void.New",
		filepath.Join("internal", "sandbox", "sandbox.go") + " -> taps.UseWeekLockSwitch"}
	if !slices.Equal(handed, want) {
		t.Errorf("the switch is handed to %v; want %v", handed, want)
	}
}

// parityHandOffs is every use of the switch in f (B3 of the M17-32 review): `<x>.Parity.On` as an argument names
// its callee ("New", "x.UseParity"); called directly it is "call"; anywhere else -- a method value assigned,
// returned, put in a literal -- "value"; and every `config.ParitySwitch` is "config.ParitySwitch". A use the scan
// cannot place is still a line, never skipped.
func parityHandOffs(f *ast.File) []string {
	var out []string
	isOn := func(e ast.Expr) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "On" {
			return false
		}
		inner, ok := sel.X.(*ast.SelectorExpr)
		return ok && inner.Sel.Name == "Parity"
	}
	placed := map[ast.Expr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if isOn(x.Fun) {
				out = append(out, "call")
				placed[x.Fun] = true
			}
			for _, arg := range x.Args {
				if !isOn(arg) {
					continue
				}
				callee := "?"
				if fs, ok := x.Fun.(*ast.SelectorExpr); ok {
					callee = fs.Sel.Name
					if id, ok := fs.X.(*ast.Ident); ok {
						callee = id.Name + "." + callee
					}
				} else if id, ok := x.Fun.(*ast.Ident); ok {
					callee = id.Name
				}
				out = append(out, callee)
				placed[arg] = true
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == "config" && x.Sel.Name == "ParitySwitch" {
				out = append(out, "config.ParitySwitch")
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && isOn(e) && !placed[e] {
			out = append(out, "value")
		}
		return true
	})
	sort.Strings(out)
	return out
}

// TestParityKey_TheHandOffScanSeesEveryShape is parityHandOffs' POSITIVE CONTROL: an argument, a direct call, a
// method value and a type reference are each a line.
func TestParityKey_TheHandOffScanSeesEveryShape(t *testing.T) {
	probe, err := parser.ParseFile(token.NewFileSet(), "probe.go", `package p
import "github.com/atknatk/tappa/internal/config"
func wire(cfg *config.Config, r *Reader, id [16]byte) bool {
	r.UseParity(cfg.Parity.On)
	f := cfg.Parity.On
	_ = f
	var s config.ParitySwitch
	_ = s
	return cfg.Parity.On(id)
}
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, want := parityHandOffs(probe), []string{"call", "config.ParitySwitch", "r.UseParity", "value"}
	if !slices.Equal(got, want) {
		t.Fatalf("POSITIVE CONTROL FAILED: the scan found %v; want %v", got, want)
	}
}

// TestParityPath_CallsNoChainArithmetic: the parity path's functions call neither accumulate nor the chain's
// statements -- one algorithm per request (M17-32's acceptance: "accumulate'i parity yolunda hiçbir okuyucu
// çağırmıyor").
func TestParityPath_CallsNoChainArithmetic(t *testing.T) {
	files := sourceFiles(t, ".")
	parityFuncs := map[string]bool{
		"readCountable": true, "countableEvents": true, "parityReport": true, "computeParity": true,
		"parityWindow": true, "parityArrival": true, "timesheetParity": true, "leftOpenParity": true,
		"parityAnomalyLists": true, "readCutoffs": true, "ParityDays": true, "parityPunches": true,
	}
	chain := []string{"accumulate", "ListWorkedShiftEvents", "ListTimesheetShiftEvents", "ListWorkedShiftEventsForEmployee",
		"ListOpenCheckIns", "ListCheckoutsWithoutCheckIn", "chainWeek", "timesheetChain", "leftOpenAt"}
	seen := 0
	for name, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !parityFuncs[fn.Name.Name] {
				continue
			}
			seen++
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var callee string
				switch x := call.Fun.(type) {
				case *ast.Ident:
					callee = x.Name
				case *ast.SelectorExpr:
					callee = x.Sel.Name
				}
				if slices.Contains(chain, callee) {
					t.Errorf("%s: %s calls the chain's %s", name, fn.Name.Name, callee)
				}
				return true
			})
		}
	}
	if seen != len(parityFuncs) {
		t.Fatalf("found %d of the %d parity functions: the scan has gone blind or a function was renamed", seen, len(parityFuncs))
	}
}

// parityValue is a line that gives TAPPA_PARITY_TENANTS a value: `KEY=x`, `KEY: x`, `value: x` after the key.
var parityValue = regexp.MustCompile(`TAPPA_PARITY_TENANTS\s*[:=]\s*["']?[0-9a-fA-F]`)

// TestParityKey_TheValueIsNotInTheRepository is M17-32 choice 1's "the value is not written": a business id is a
// customer's trace in a public repository. No file under deploy/, .github/ or the env example gives the key a
// value; the value comes from a Secret (deploy.yml reads secrets at step level, CLAUDE.md §10).
//
// POSITIVE CONTROL: the pattern finds a value in both shapes.
func TestParityKey_TheValueIsNotInTheRepository(t *testing.T) {
	for _, line := range []string{
		"TAPPA_PARITY_TENANTS=0f8e2a8c-0000-4000-8000-000000000000",
		`  TAPPA_PARITY_TENANTS: "0f8e2a8c-0000-4000-8000-000000000000"`,
	} {
		if !parityValue.MatchString(line) {
			t.Fatalf("POSITIVE CONTROL FAILED: %q is not seen as a value", line)
		}
	}
	for _, line := range []string{"TAPPA_PARITY_TENANTS=", "  - name: TAPPA_PARITY_TENANTS"} {
		if parityValue.MatchString(line) {
			t.Fatalf("POSITIVE CONTROL FAILED: %q is seen as a value", line)
		}
	}

	root := repoRoot(t)
	read := 0
	scan := func(path string) {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		read++
		s := bufio.NewScanner(f)
		s.Buffer(make([]byte, 1<<20), 1<<20)
		for n := 1; s.Scan(); n++ {
			if parityValue.MatchString(s.Text()) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d gives TAPPA_PARITY_TENANTS a value; it comes from a Secret, never the repository", rel, n)
			}
		}
	}
	for _, dir := range []string{"deploy", ".github"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				// A nested checkout is another tree, not this one (T218 (a)).
				if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && path != root {
					return filepath.SkipDir
				}
				return nil
			}
			scan(path)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	scan(filepath.Join(root, ".env.example"))
	if read < 3 {
		t.Fatalf("read %d files: the scan has gone blind", read)
	}
}
