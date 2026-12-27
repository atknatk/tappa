package tenant

// businesserase_test.go -- Q13-S5 (M16-61): the business eraser's rules that need no database -- the retry's bounds and
// its log, the closed error class, the queue, the order of the last transaction's statements, and the source and caller
// inventories over the repository's product Go. The behaviour on real Postgres is businesserase_db_test.go.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
)

// beFailingData answers every eraser transaction with the next error of errs (the last one repeats) and never runs
// fn: the retry loop's bounds without a database.
type beFailingData struct {
	errs  []error
	calls int
}

func (d *beFailingData) WithTenant(_ context.Context, _ uuid.UUID, _ db.TxFunc) error {
	i := min(d.calls, len(d.errs)-1)
	d.calls++
	return d.errs[i]
}

type beNoTrail struct{}

func (beNoTrail) RecordTx(context.Context, pgx.Tx, audit.Event) (uuid.UUID, error) {
	return uuid.Nil, nil
}

// beCanary is the text a database error carries in these tests: it must never reach a log line.
const beCanary = "canary-row-q13s5@example.test"

func bePgErr(code string) error {
	return &pgconn.PgError{Code: code, Message: beCanary, Detail: "Key (email)=(" + beCanary + ")"}
}

func beUnitEraser(t *testing.T, data Database, log *bytes.Buffer) *BusinessEraser {
	t.Helper()
	e, err := NewBusinessEraser(data, beNoTrail{}, slog.New(slog.NewTextHandler(log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	e.hooks.wait = func(int) time.Duration { return 0 }
	return e
}

// TestBusinessEraser_RetriesTheTwoClassesBoundedAndLogsOnlyTheClass (constraint 1): a 40001 and a 40P01 are retried --
// at most erasureAttempts runs, then the error -- every other error is returned at once, and the log carries the class
// and the attempt, never the error's text. CONTROL: the canary is in the error the eraser returns (the log is the one
// place it must not be).
func TestBusinessEraser_RetriesTheTwoClassesBoundedAndLogsOnlyTheClass(t *testing.T) {
	tenant, request := uuid.New(), uuid.New()
	other := errors.New("tenant test: not a retried class")
	for _, c := range []struct {
		name         string
		errs         []error
		wantAttempts int
		wantRetries  int
		wantClass    string
	}{
		{"a 40001 every time is given up after the bound", []error{bePgErr("40001")}, erasureAttempts, erasureAttempts - 1, "40001"},
		{"a 40P01 every time is given up after the bound", []error{bePgErr("40P01")}, erasureAttempts, erasureAttempts - 1, "40P01"},
		{"a 40P01, then another error: two runs", []error{bePgErr("40P01"), other}, 2, 1, "error"},
		{"a unique violation is not retried", []error{bePgErr("23505")}, 1, 0, "23505"},
		{"a plain error is not retried", []error{other}, 1, 0, "error"},
		{"no open request is not retried", []error{ErrNoOpenErasure}, 1, 0, "no_open_request"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var log bytes.Buffer
			data := &beFailingData{errs: c.errs}
			out, err := beUnitEraser(t, data, &log).Erase(context.Background(), tenant, request)
			if err == nil {
				t.Fatal("Erase succeeded over a database that never commits")
			}
			if out.Attempts != c.wantAttempts || data.calls != c.wantAttempts {
				t.Errorf("attempts %d, transactions begun %d, want %d", out.Attempts, data.calls, c.wantAttempts)
			}
			if got := erasureErrorClass(err); got != c.wantClass {
				t.Errorf("the class of %v is %q, want %q", err, got, c.wantClass)
			}
			if n := strings.Count(log.String(), "retrying"); n != c.wantRetries {
				t.Errorf("%d retry lines, want %d:\n%s", n, c.wantRetries, log.String())
			}
			if c.wantRetries > 0 && !strings.Contains(log.String(), "sqlstate="+c.errs[0].(*pgconn.PgError).Code) {
				t.Errorf("the retry line does not name the class:\n%s", log.String())
			}
			if strings.Contains(log.String(), "canary") || strings.Contains(log.String(), "@") {
				t.Errorf("the log carries the error's text:\n%s", log.String())
			}
			var pe *pgconn.PgError
			if errors.As(err, &pe) && !strings.Contains(pe.Message, beCanary) {
				t.Error("CONTROL: the canary is not in the returned error -- the log check proves nothing")
			}
		})
	}
	t.Run("a cancelled context stops the wait", func(t *testing.T) {
		var log bytes.Buffer
		e := beUnitEraser(t, &beFailingData{errs: []error{bePgErr("40001")}}, &log)
		e.hooks.wait = func(int) time.Duration { return time.Hour }
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		out, err := e.Erase(ctx, tenant, request)
		if !errors.Is(err, context.DeadlineExceeded) || out.Attempts != 1 {
			t.Errorf("Erase under a cancelled wait: %v after %d attempts, want the context's error after 1", err, out.Attempts)
		}
	})
	t.Run("the zero ids are no open request, and no transaction begins", func(t *testing.T) {
		data := &beFailingData{errs: []error{other}}
		for _, ids := range [][2]uuid.UUID{{uuid.Nil, request}, {tenant, uuid.Nil}} {
			if _, err := beUnitEraser(t, data, &bytes.Buffer{}).Erase(context.Background(), ids[0], ids[1]); !errors.Is(err, ErrNoOpenErasure) {
				t.Errorf("Erase(%v, %v): %v, want ErrNoOpenErasure", ids[0], ids[1], err)
			}
		}
		if data.calls != 0 {
			t.Errorf("%d transactions begun for a zero id", data.calls)
		}
	})
}

// TestBusinessEraser_TheBackoffGrows: each wait is longer than the one before, and the whole retry stays under a
// second and a half.
func TestBusinessEraser_TheBackoffGrows(t *testing.T) {
	var total time.Duration
	for a := 1; a < erasureAttempts; a++ {
		if erasureWait(a+1) <= erasureWait(a) {
			t.Errorf("wait %d (%v) is not longer than wait %d (%v)", a+1, erasureWait(a+1), a, erasureWait(a))
		}
		total += erasureWait(a)
	}
	if total <= 0 || total > 1500*time.Millisecond {
		t.Errorf("the retries wait %v in all", total)
	}
}

// TestBusinessEraser_TheIncompleteErrorNamesArmsOnly: the readback's refusal names the arms and is ErrErasureIncomplete.
func TestBusinessEraser_TheIncompleteErrorNamesArmsOnly(t *testing.T) {
	err := error(erasureIncomplete{arms: []string{"admin_invites", "employees"}})
	if !errors.Is(err, ErrErasureIncomplete) || erasureErrorClass(err) != "incomplete" {
		t.Errorf("%v is not ErrErasureIncomplete", err)
	}
	if !strings.Contains(err.Error(), "admin_invites") || strings.Contains(err.Error(), "@") {
		t.Errorf("the message %q", err.Error())
	}
}

// beQueueRunner records what the queue hands it.
type beQueueRunner struct {
	mu   sync.Mutex
	got  [][2]uuid.UUID
	err  error
	done chan struct{}
}

func (r *beQueueRunner) Erase(_ context.Context, tenantID, requestID uuid.UUID) (BusinessErasure, error) {
	r.mu.Lock()
	r.got = append(r.got, [2]uuid.UUID{tenantID, requestID})
	r.mu.Unlock()
	r.done <- struct{}{}
	return BusinessErasure{Attempts: 1}, r.err
}

// TestErasureQueue_HandsEachPairToTheRunnerAndNeverBlocks: Erase returns at once; a full queue drops the pair with a
// log line; Run hands the pairs in order and logs a failure by its class only; Confirm sends nothing.
func TestErasureQueue_HandsEachPairToTheRunnerAndNeverBlocks(t *testing.T) {
	var log bytes.Buffer
	var mu sync.Mutex
	q := NewErasureQueue(slog.New(slog.NewTextHandler(&lockedWriter{w: &log, mu: &mu}, nil)))
	pairs := make([][2]uuid.UUID, erasureQueueDepth+1)
	start := time.Now()
	for i := range pairs {
		pairs[i] = [2]uuid.UUID{uuid.New(), uuid.New()}
		q.Erase(pairs[i][0], pairs[i][1])
	}
	if time.Since(start) > time.Second {
		t.Errorf("Erase blocked: %v for %d pairs", time.Since(start), len(pairs))
	}
	mu.Lock()
	full := strings.Count(log.String(), "queue is full")
	mu.Unlock()
	if full != 1 {
		t.Errorf("%d drop lines, want 1 (the queue holds %d)", full, erasureQueueDepth)
	}
	r := &beQueueRunner{err: bePgErr("23505"), done: make(chan struct{}, len(pairs))}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { q.Run(ctx, r); close(stopped) }()
	for range erasureQueueDepth {
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
			t.Fatal("the runner was not handed every queued pair")
		}
	}
	cancel()
	<-stopped
	if !slices.Equal(r.got, pairs[:erasureQueueDepth]) {
		t.Error("the runner was handed the pairs out of order or not the queued ones")
	}
	q.Confirm(pairs[0][0], pairs[0][1])
	mu.Lock()
	out := log.String()
	mu.Unlock()
	if strings.Count(out, "class=23505") != erasureQueueDepth || strings.Contains(out, "canary") || strings.Contains(out, "@") {
		t.Errorf("the failure lines carry something but the class:\n%s", out)
	}
	if !strings.Contains(out, "nothing was sent") {
		t.Error("Confirm left no line")
	}
}

// beIdentUses lists the places of files that name ident (an identifier or a selector's name).
func beIdentUses(t *testing.T, files map[string]string, ident string) []string {
	t.Helper()
	var out []string
	for file, src := range files {
		if !strings.Contains(src, ident) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, d := range f.Decls {
			where := "<top>"
			var decl *ast.Ident
			if fd, ok := d.(*ast.FuncDecl); ok {
				where, decl = fd.Name.Name, fd.Name
				if fd.Recv != nil && len(fd.Recv.List) == 1 {
					typ := fd.Recv.List[0].Type
					if st, ok := typ.(*ast.StarExpr); ok {
						typ = st.X
					}
					if id, ok := typ.(*ast.Ident); ok {
						where = id.Name + "." + where
					}
				}
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && id.Name == ident && id != decl {
					out = append(out, file+":"+where)
				}
				return true
			})
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// TestBusinessEraser_IsTheOnlyCallerOfMarkErasureSource (constraint 4): over every product Go file of the repository
// (cmd, internal, test; tests and generated code left out), the one place that names MarkErasureSource is the eraser's
// beginErasure -- the 'erasure' source exists for the eraser alone (00187, ADR 0037's Q13-S4 note). CONTROL: a new
// caller written into the tree's text is named.
func TestBusinessEraser_IsTheOnlyCallerOfMarkErasureSource(t *testing.T) {
	files := personalRepoGo(t)
	want := []string{"internal/domain/tenant/businesserase.go:beginErasure"}
	if got := beIdentUses(t, files, "MarkErasureSource"); !slices.Equal(got, want) {
		t.Errorf("MarkErasureSource is named in %v, want %v alone", got, want)
	}
	files["internal/handler/zz_erasure.go"] = "package handler\nfunc sneak() { _ = tenant.MarkErasureSource(nil, nil, uuid.Nil) }\n"
	files["internal/domain/tenant/zz_value.go"] = "package tenant\nvar sneak = MarkErasureSource\n"
	got := beIdentUses(t, files, "MarkErasureSource")
	for _, c := range []string{"internal/handler/zz_erasure.go:sneak", "internal/domain/tenant/zz_value.go:<top>"} {
		if !slices.Contains(got, c) {
			t.Errorf("CONTROL: the caller %s is not named (%v)", c, got)
		}
	}
}

// TestBusinessEraser_IsTheIdentityFunctionsOnlyCaller: the two identity functions of 00186 (CLAUDE.md §4.5 (3)'s
// fifth exception, "Go tipiyle bağlı silici çağırır") are named by one product Go file, the eraser's; their two
// statements are used only by erasingTx's two methods, and an erasingTx is made only by beginErasure -- after
// MarkErasureSource has locked the approved, open request. CONTROL: a second caller is named.
func TestBusinessEraser_IsTheIdentityFunctionsOnlyCaller(t *testing.T) {
	files := personalRepoGo(t)
	callers := func(files map[string]string) []string {
		var out []string
		for file, src := range files {
			if strings.Contains(src, "identity_erase_member(") || strings.Contains(src, "identity_erase_tenant_invites(") {
				out = append(out, file)
			}
		}
		sort.Strings(out)
		return out
	}
	if got, want := callers(files), []string{"internal/domain/tenant/businesserase.go"}; !slices.Equal(got, want) {
		t.Errorf("the identity erase functions are named in %v, want %v alone", got, want)
	}
	for ident, want := range map[string][]string{
		"eraseMemberSQL":  {"internal/domain/tenant/businesserase.go:<top>", "internal/domain/tenant/businesserase.go:erasingTx.eraseMember"},
		"eraseInvitesSQL": {"internal/domain/tenant/businesserase.go:<top>", "internal/domain/tenant/businesserase.go:erasingTx.eraseInvites"},
		"erasingTx": {"internal/domain/tenant/businesserase.go:<top>", "internal/domain/tenant/businesserase.go:BusinessEraser.eraseMember",
			"internal/domain/tenant/businesserase.go:BusinessEraser.eraseTheRest", "internal/domain/tenant/businesserase.go:beginErasure",
			"internal/domain/tenant/businesserase.go:erasingTx.eraseInvites", "internal/domain/tenant/businesserase.go:erasingTx.eraseMember"},
	} {
		if got := beIdentUses(t, files, ident); !slices.Equal(got, want) {
			t.Errorf("%s is named in %v, want %v", ident, got, want)
		}
	}
	// Only beginErasure builds an erasingTx (a composite literal of the type).
	src := files["internal/domain/tenant/businesserase.go"]
	if n := strings.Count(src, "erasingTx{"); n != 2 { // beginErasure's two returns
		t.Errorf("erasingTx is built %d times in businesserase.go, want beginErasure's two returns", n)
	}
	files["internal/db/zz_erase.go"] = "package db\nconst q = `SELECT public.identity_erase_member($1, $2)`\n"
	if got := callers(files); !slices.Contains(got, "internal/db/zz_erase.go") {
		t.Errorf("CONTROL: a second caller is not named (%v)", got)
	}
}

// TestBusinessEraser_ATransactionErasesOneMembershipRow (constraint 2, the lock order): an eraser transaction holds at
// most ONE identity's locks -- eraseOnce asks ListAdminUsersToErase for one row (RowLimit 1) and calls eraseMember once,
// in no loop of the transaction's function, and eraseTheRest calls it not at all (the order test). CONTROL: a mutant
// that erases the listed rows in a loop is named.
func TestBusinessEraser_ATransactionErasesOneMembershipRow(t *testing.T) {
	src, err := os.ReadFile("businesserase.go")
	if err != nil {
		t.Fatal(err)
	}
	findings := func(src string) []string {
		f, err := parser.ParseFile(token.NewFileSet(), "businesserase.go", src, parser.SkipObjectResolution)
		if err != nil {
			return []string{err.Error()}
		}
		var out []string
		calls, limits := 0, 0
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "eraseOnce" {
				continue
			}
			var stack []ast.Node
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				switch x := n.(type) {
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "eraseMember" {
						calls++
						// Inside the transaction's function (the innermost FuncLit), no loop may enclose the call.
						for i := len(stack) - 1; i >= 0; i-- {
							if _, lit := stack[i].(*ast.FuncLit); lit {
								break
							}
							switch stack[i].(type) {
							case *ast.ForStmt, *ast.RangeStmt:
								out = append(out, "eraseMember is called in a loop of the transaction")
							}
						}
					}
				case *ast.KeyValueExpr:
					if k, ok := x.Key.(*ast.Ident); ok && k.Name == "RowLimit" {
						if v, ok := x.Value.(*ast.BasicLit); ok && v.Value == "1" {
							limits++
						} else {
							out = append(out, "ListAdminUsersToErase is not asked for one row")
						}
					}
				}
				stack = append(stack, n)
				return true
			})
		}
		if calls != 1 {
			out = append(out, fmt.Sprintf("eraseOnce calls eraseMember %d times, want 1", calls))
		}
		if limits != 1 {
			out = append(out, fmt.Sprintf("eraseOnce sets RowLimit %d times to 1, want once", limits))
		}
		return out
	}
	for _, f := range findings(string(src)) {
		t.Error(f)
	}
	mutant := strings.Replace(string(src), "\t\t\tmember = members[0]\n\t\t\treturn e.eraseMember(ctx, et, q, member, &step)",
		"\t\t\tfor _, m := range members {\n\t\t\t\tif err := e.eraseMember(ctx, et, q, m, &step); err != nil {\n\t\t\t\t\treturn err\n\t\t\t\t}\n\t\t\t}\n\t\t\tmember = members[0]\n\t\t\treturn nil", 1)
	if mutant == string(src) {
		t.Fatal("PREMISE: the mutation's anchor is not in businesserase.go")
	}
	if len(findings(mutant)) == 0 {
		t.Error("CONTROL: a loop over the listed rows is not named")
	}
}

// TestBusinessEraser_CompletedAtIsWrittenLastOverAReadBack (constraint 5): in the last transaction's function the
// statements run in this order -- the identity invitations' function, the readback (ReadErasureLeftovers, then
// CountAdminInvitesNotErased), the trail row, and CompleteBusinessDeletionRequest as the LAST call of the function;
// nothing else writes completed_at. CONTROL: the order check names a body with the completion moved before the readback.
func TestBusinessEraser_CompletedAtIsWrittenLastOverAReadBack(t *testing.T) {
	src, err := os.ReadFile("businesserase.go")
	if err != nil {
		t.Fatal(err)
	}
	order := func(src string) (calls []string, err error) {
		f, err := parser.ParseFile(token.NewFileSet(), "businesserase.go", src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "eraseTheRest" {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok {
						calls = append(calls, s.Sel.Name)
					}
				}
				return true
			})
		}
		return calls, nil
	}
	check := func(calls []string) []string {
		var out []string
		idx := func(name string) int { return slices.Index(calls, name) }
		for _, pair := range [][2]string{
			{"eraseInvites", "ReadErasureLeftovers"}, {"ReadErasureLeftovers", "CountAdminInvitesNotErased"},
			{"CountAdminInvitesNotErased", "RecordTx"}, {"RecordTx", "CompleteBusinessDeletionRequest"},
		} {
			if a, b := idx(pair[0]), idx(pair[1]); a < 0 || b < 0 || a > b {
				out = append(out, pair[0]+" does not run before "+pair[1])
			}
		}
		var writes []string
		for _, c := range calls {
			if c != "Errorf" && c != "New" && c != "String" && c != "add" {
				writes = append(writes, c)
			}
		}
		if len(writes) == 0 || writes[len(writes)-1] != "CompleteBusinessDeletionRequest" {
			out = append(out, "CompleteBusinessDeletionRequest is not the last call")
		}
		// The last transaction takes no identity's locks (the file's head: one identity a transaction).
		if slices.Contains(calls, "eraseMember") {
			out = append(out, "the last transaction erases a membership row")
		}
		return out
	}
	calls, err := order(string(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range check(calls) {
		t.Error(f)
	}
	mutant := strings.Replace(string(src), "\tleft, err := q.ReadErasureLeftovers(", "\t_, _ = q.CompleteBusinessDeletionRequest(ctx, store.CompleteBusinessDeletionRequestParams{})\n\tleft, err := q.ReadErasureLeftovers(", 1)
	if mutant == string(src) {
		t.Fatal("PREMISE: the mutation's anchor is not in businesserase.go")
	}
	if mc, err := order(mutant); err != nil || len(check(mc)) == 0 {
		t.Errorf("CONTROL: a completion before the readback is not named (%v)", err)
	}
	// Nothing else in the product writes completed_at: the one statement is CompleteBusinessDeletionRequest.
	files := personalRepoGo(t)
	if got, want := beIdentUses(t, files, "CompleteBusinessDeletionRequest"), []string{"internal/domain/tenant/businesserase.go:BusinessEraser.eraseTheRest"}; !slices.Equal(got, want) {
		t.Errorf("CompleteBusinessDeletionRequest is named in %v, want %v", got, want)
	}
}

// TestBusinessEraser_NamesNoRecordAndNoPlaqueTable (CLAUDE.md §4.3, K-D; plaque keys are never deleted): the eraser's
// statements -- businesserase.sql's bodies and every string of businesserase.go -- name none of transactions,
// punch_events, site_punches, leave_records, leave_steps, audit_log or tags. CONTROL: a planted statement is named.
func TestBusinessEraser_NamesNoRecordAndNoPlaqueTable(t *testing.T) {
	never := regexp.MustCompile(`(?i)\b(transactions|punch_events|site_punches|leave_records|leave_steps|audit_log|tags|billing_periods)\b`)
	sqlSrc, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "businesserase.sql"))
	if err != nil {
		t.Fatal(err)
	}
	statements := func(src string) []string {
		var out []string
		for _, body := range sqlcStatements(src) {
			out = append(out, body)
		}
		return out
	}
	scan := func(sqlSrc, goSrc string) []string {
		var out []string
		for _, b := range statements(sqlSrc) {
			if m := never.FindString(b); m != "" {
				out = append(out, "businesserase.sql names "+m)
			}
		}
		f, err := parser.ParseFile(token.NewFileSet(), "businesserase.go", goSrc, parser.SkipObjectResolution)
		if err != nil {
			return []string{err.Error()}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
				if m := never.FindString(l.Value); m != "" {
					out = append(out, "businesserase.go names "+m+" in "+l.Value)
				}
			}
			return true
		})
		return out
	}
	goSrc, err := os.ReadFile("businesserase.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(statements(string(sqlSrc))); n < 10 {
		t.Fatalf("ANTI-VACUITY: %d statements read from businesserase.sql", n)
	}
	for _, f := range scan(string(sqlSrc), string(goSrc)) {
		t.Error(f)
	}
	planted := string(sqlSrc) + "\n-- name: Sneak :exec\nDELETE FROM tags WHERE tenant_id = @tenant_id;\n"
	if got := scan(planted, string(goSrc)); len(got) == 0 {
		t.Error("CONTROL: a planted DELETE FROM tags is not named")
	}
}
