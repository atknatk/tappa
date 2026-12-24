package retention

// wiring_test.go -- the M16-63 lens's pin: no product file imports this package yet. The leave view scan's exception
// for count.go (internal/db leaveOutsideCounters: "a count, never a record") holds because the counts go to the log and
// nowhere else; a caller that showed them, or anything built on them, would be outside what that exception read.
// Card B (Q13's wiring: the switch's source, the schedule, cmd/tappa) replaces this pin with its own wiring rule.

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const retentionImport = "github.com/atknatk/tappa/internal/domain/retention"

// importsRetention reports whether the Go source imports this package (under any name).
func importsRetention(name, src string) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		return false, err
	}
	for _, imp := range f.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path == retentionImport {
			return true, nil
		}
	}
	return false, nil
}

// retentionProductFiles are the repository's non-test Go files under cmd, internal and test, this package's own
// left out, by repository-relative path. Directories whose name starts with a dot are skipped (a nested checkout).
func retentionProductFiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	out := map[string]string{}
	for _, dir := range []string{"cmd", "internal", "test"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") ||
				strings.HasPrefix(rel, "internal/domain/retention/") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = string(b)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// TestRetentionWiring_NoProductFileImportsThePackage: no product file imports internal/domain/retention -- the dry
// run is not wired (card B). CONTROL: a planted file importing it, renamed, is found.
func TestRetentionWiring_NoProductFileImportsThePackage(t *testing.T) {
	if got, err := importsRetention("x.go", "package x\n\nimport r \""+retentionImport+"\"\n\nvar _ = r.NewCounter\n"); err != nil || !got {
		t.Fatalf("CONTROL FAILED: a file importing the package reads as %v (%v)", got, err)
	}
	files := retentionProductFiles(t)
	if len(files) < 500 {
		t.Fatalf("ANTI-VACUITY: %d product files read (570 when written)", len(files))
	}
	for rel, src := range files {
		got, err := importsRetention(rel, src)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		if got {
			t.Errorf("%s imports %s: the retention dry run is not wired until card B, which replaces this pin with its own rule", rel, retentionImport)
		}
	}
}
