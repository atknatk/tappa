package tenant

// businesserase_test.go -- Q13-S5 (M16-61): the business eraser's rules that need no database -- the retry's bounds and
// its log, the closed error class, the queue, the one transaction and the order of its statements, and the source and caller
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
	"maps"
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
		{"the member cap is not retried", []error{ErrErasureMemberCap}, 1, 0, "member_cap"},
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

// TestBusinessEraser_TheBackoffGrowsWithJitter: each wait is a random share of attempt² x 50 ms, never under half of
// it -- pinned by its bounds over many draws, not by exact values -- the draws do vary (two deadlocked erasures do not
// retry in step), the bounds grow with the attempt, and the whole retry stays under a second and a half.
func TestBusinessEraser_TheBackoffGrowsWithJitter(t *testing.T) {
	var ceilings time.Duration
	for a := 1; a < erasureAttempts; a++ {
		lo, hi := time.Duration(a*a)*25*time.Millisecond, time.Duration(a*a)*50*time.Millisecond
		seen := map[time.Duration]bool{}
		for range 200 {
			w := erasureWait(a)
			if w < lo || w > hi {
				t.Fatalf("wait %d is %v, outside [%v, %v]", a, w, lo, hi)
			}
			seen[w] = true
		}
		if len(seen) < 2 {
			t.Errorf("wait %d drew one value in 200 draws: no jitter", a)
		}
		if a > 1 && hi <= ceilings {
			t.Errorf("wait %d's bound %v does not grow", a, hi)
		}
		ceilings = hi
	}
	var most time.Duration
	for a := 1; a < erasureAttempts; a++ {
		most += time.Duration(a*a) * 50 * time.Millisecond
	}
	if most > 1500*time.Millisecond {
		t.Errorf("the retries may wait %v in all", most)
	}
}

// TestBusinessEraser_TheDefaultWaitIsTheBackoff: with no test hook, a retry waits erasureWait(attempt) -- the wiring
// of the default is pinned, not only the function: at least its minimum (25 ms for the first retry) and not wildly more
// than its maximum. A mutant that waits 0 (in the function or in the default's wiring) returns in microseconds and is
// named here.
func TestBusinessEraser_TheDefaultWaitIsTheBackoff(t *testing.T) {
	e, err := NewBusinessEraser(&beFailingData{errs: []error{bePgErr("40P01"), errors.New("tenant test: stop")}}, beNoTrail{}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, err := e.Erase(context.Background(), uuid.New(), uuid.New())
	took := time.Since(start)
	if err == nil || out.Attempts != 2 {
		t.Fatalf("Erase: %v after %d attempts, want an error after 2", err, out.Attempts)
	}
	if took < 25*time.Millisecond || took > 5*time.Second {
		t.Errorf("one retry waited %v, want between erasureWait(1)'s minimum 25ms and far less than 5s", took)
	}
}

// TestErasureQueue_TheMemberCapIsAnEscalationLine: a refusal by the member cap is an error line of its own -- the class,
// the cap and the escalation -- never silent, never the error's text.
func TestErasureQueue_TheMemberCapIsAnEscalationLine(t *testing.T) {
	var log bytes.Buffer
	q := NewErasureQueue(slog.New(slog.NewTextHandler(&log, nil)))
	r := &beQueueRunner{err: fmt.Errorf("tenant: erase a business: %w", ErrErasureMemberCap), done: make(chan struct{}, 1)}
	q.runOne(context.Background(), r, erasureJob{tenantID: uuid.New(), requestID: uuid.New()})
	out := log.String()
	for _, want := range []string{"level=ERROR", "escalate", "class=member_cap", fmt.Sprintf("cap=%d", erasureMemberCap)} {
		if !strings.Contains(out, want) {
			t.Errorf("the line lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "more membership rows than an erasure erases") {
		t.Errorf("the line carries the error's text:\n%s", out)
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

// TestBusinessEraser_TheWholeErasureIsOneWithTenantCall (ADR 0051 §2.9.7, "tek transaction"): businesserase.go calls
// WithTenant once -- in eraseOnce, in no loop of it -- and the request's lock, the members' list and the whole rest
// (eraseTheRest: the employees, every membership row, the inventory and the completion) run inside that one call's
// function; eraseMember is called from eraseTheRest alone. CONTROL: a second WithTenant (the rest of the inventory in a
// transaction of its own) is named.
func TestBusinessEraser_TheWholeErasureIsOneWithTenantCall(t *testing.T) {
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
		calls := 0
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			var stack []ast.Node
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				if c, ok := n.(*ast.CallExpr); ok {
					if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "WithTenant" {
						calls++
						if fd.Name.Name != "eraseOnce" {
							out = append(out, "WithTenant is called in "+fd.Name.Name)
						}
						for _, up := range stack {
							switch up.(type) {
							case *ast.ForStmt, *ast.RangeStmt:
								out = append(out, "WithTenant is called in a loop of "+fd.Name.Name)
							}
						}
						// The one call's function holds the members, the rest and (through eraseTheRest) the completion.
						var inside []string
						for _, arg := range c.Args {
							if lit, ok := arg.(*ast.FuncLit); ok {
								ast.Inspect(lit, func(n ast.Node) bool {
									if c, ok := n.(*ast.CallExpr); ok {
										switch f := c.Fun.(type) {
										case *ast.SelectorExpr:
											inside = append(inside, f.Sel.Name)
										case *ast.Ident:
											inside = append(inside, f.Name)
										}
									}
									return true
								})
							}
						}
						for _, want := range []string{"beginErasure", "ListAdminUsersToErase", "eraseTheRest"} {
							if !slices.Contains(inside, want) {
								out = append(out, "the transaction's function does not call "+want)
							}
						}
					}
				}
				stack = append(stack, n)
				return true
			})
		}
		if calls != 1 {
			out = append(out, fmt.Sprintf("businesserase.go calls WithTenant %d times, want 1", calls))
		}
		return out
	}
	for _, f := range findings(string(src)) {
		t.Error(f)
	}
	anchor := "\t\tstep.Transactions = 1\n\t\treturn e.eraseTheRest(ctx, et, q, members, step)\n\t})"
	mutant := strings.Replace(string(src), anchor, "\t\treturn nil\n\t})\n\tif err == nil {\n\t\terr = e.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {\n\t\t\treturn e.eraseTheRest(ctx, erasingTx{tx: tx}, store.New(tx), nil, step)\n\t\t})\n\t}", 1)
	if mutant == string(src) {
		t.Fatal("PREMISE: the mutation's anchor is not in businesserase.go")
	}
	if len(findings(mutant)) == 0 {
		t.Error("CONTROL: the rest of the inventory in a second transaction is not named")
	}
	// The two names: BusinessEraser.eraseMember calls erasingTx.eraseMember (the identity call), eraseTheRest calls it.
	want := []string{"internal/domain/tenant/businesserase.go:BusinessEraser.eraseMember", "internal/domain/tenant/businesserase.go:BusinessEraser.eraseTheRest"}
	if got := beIdentUses(t, personalRepoGo(t), "eraseMember"); !slices.Equal(got, want) {
		t.Errorf("eraseMember is named in %v, want %v", got, want)
	}
}

// TestBusinessEraser_CompletedAtIsWrittenLastOverAReadBack (constraint 5): in the transaction's tail (eraseTheRest) the
// statements run in this order -- the employees, the open approval requests' withdrawal and the reset links BEFORE the
// membership rows (their identity locks cover the tail only), the membership rows before the identity invitations'
// function (B7-M3a), the
// readback (ReadErasureLeftovers, then CountAdminInvitesNotErased), the trail row, and CompleteBusinessDeletionRequest
// as the LAST call of the function; nothing else writes completed_at. CONTROL: the order check names a body with the completion moved before the readback.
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
					switch f := c.Fun.(type) {
					case *ast.SelectorExpr:
						calls = append(calls, f.Sel.Name)
					case *ast.Ident:
						calls = append(calls, f.Name)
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
			{"eraseEmployees", "eraseMember"}, {"WithdrawActivationRequestsForErasure", "eraseMember"},
			{"CancelLivePasswordResetsForErasure", "eraseMember"}, {"eraseMember", "eraseInvites"},
			{"WithdrawActivationRequestsForErasure", "ReadErasureLeftovers"},
			{"eraseInvites", "ReadErasureLeftovers"}, {"ReadErasureLeftovers", "CountAdminInvitesNotErased"},
			{"CountAdminInvitesNotErased", "RecordTx"}, {"RecordTx", "CompleteBusinessDeletionRequest"},
		} {
			if a, b := idx(pair[0]), idx(pair[1]); a < 0 || b < 0 || a > b {
				out = append(out, pair[0]+" does not run before "+pair[1])
			}
		}
		var writes []string
		for _, c := range calls {
			if c != "Errorf" && c != "New" && c != "String" && c != "int" && c != "len" {
				writes = append(writes, c)
			}
		}
		if len(writes) == 0 || writes[len(writes)-1] != "CompleteBusinessDeletionRequest" {
			out = append(out, "CompleteBusinessDeletionRequest is not the last call")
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

// beQueriesDir is db/queries from this package.
var beQueriesDir = filepath.Join("..", "..", "..", "db", "queries")

// beAllStatements is every named statement of db/queries, comment lines dropped.
func beAllStatements(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(beQueriesDir, "*.sql"))
	if err != nil || len(paths) < 10 {
		t.Fatalf("ANTI-VACUITY: %d query files (%v)", len(paths), err)
	}
	out := map[string]string{}
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for name, body := range sqlcStatements(string(src)) {
			out[name] = body
		}
	}
	return out
}

// beStoreCalls is every store method the erasure's transaction calls: the q.X(...) calls of businesserase.go and of
// unarchive.go's cutOldBonds (the employees' old bonds, reused).
func beStoreCalls(t *testing.T) []string {
	t.Helper()
	var out []string
	for file, fn := range map[string]string{"businesserase.go": "", "unarchive.go": "cutOldBonds"} {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); !ok || (fn != "" && fd.Name.Name != fn) {
				continue
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok {
						if x, ok := s.X.(*ast.Ident); ok && x.Name == "q" {
							out = append(out, s.Sel.Name)
						}
					}
				}
				return true
			})
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// TestBusinessEraser_NamesNoRecordAndNoPlaqueTable (CLAUDE.md §4.3, K-D; plaque keys are never deleted): the eraser's
// statements -- every statement its transaction runs, its own (businesserase.sql) and the reused ones of other query
// files (DeactivateEmployee, cutOldBonds' five, DisconnectOAuthGrant, ...), and every string of businesserase.go -- name
// none of transactions, punch_events, site_punches, leave_records, leave_steps, audit_log, tags or billing_periods (the
// trail row goes through internal/audit, not a statement of the eraser's). The behaviour test
// (TestBusinessEraserDB_EveryRowOfTheInventoryTakesItsErasedValue) counts the same tables before and after. CONTROL: a
// planted statement in businesserase.sql and a reused statement's body rewritten are named.
func TestBusinessEraser_NamesNoRecordAndNoPlaqueTable(t *testing.T) {
	never := regexp.MustCompile(`(?i)\b(transactions|punch_events|site_punches|leave_records|leave_steps|audit_log|tags|billing_periods)\b`)
	all := beAllStatements(t)
	calls := beStoreCalls(t)
	if len(calls) < 20 {
		t.Fatalf("ANTI-VACUITY: %d store calls read from the eraser (%v)", len(calls), calls)
	}
	for _, c := range []string{"DeactivateEmployee", "RevokeSessionsForEmployee", "DisconnectOAuthGrant", "WithdrawActivationRequestsForErasure"} {
		if !slices.Contains(calls, c) {
			t.Fatalf("PREMISE: %s is not among the eraser's store calls (%v)", c, calls)
		}
	}
	sqlSrc, err := os.ReadFile(filepath.Join(beQueriesDir, "businesserase.sql"))
	if err != nil {
		t.Fatal(err)
	}
	scan := func(own string, all map[string]string, goSrc string) []string {
		var out []string
		for name, b := range sqlcStatements(own) {
			if m := never.FindString(b); m != "" {
				out = append(out, "businesserase.sql's "+name+" names "+m)
			}
		}
		for _, name := range calls {
			b, ok := all[name]
			if !ok {
				out = append(out, "the eraser's store call "+name+" has no statement in db/queries")
				continue
			}
			if m := never.FindString(b); m != "" {
				out = append(out, "the reused statement "+name+" names "+m)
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
	if n := len(sqlcStatements(string(sqlSrc))); n < 10 {
		t.Fatalf("ANTI-VACUITY: %d statements read from businesserase.sql", n)
	}
	for _, f := range scan(string(sqlSrc), all, string(goSrc)) {
		t.Error(f)
	}
	planted := string(sqlSrc) + "\n-- name: Sneak :exec\nDELETE FROM tags WHERE tenant_id = @tenant_id;\n"
	if got := scan(planted, all, string(goSrc)); len(got) == 0 {
		t.Error("CONTROL: a planted DELETE FROM tags is not named")
	}
	rewritten := maps.Clone(all)
	rewritten["DeactivateEmployee"] = "DELETE FROM transactions WHERE tenant_id = @tenant_id"
	if got := scan(string(sqlSrc), rewritten, string(goSrc)); len(got) == 0 {
		t.Error("CONTROL: a reused statement rewritten to name transactions is not named")
	}
}

// TestBusinessEraser_NoQueryNamesTheIdentityFunctionsOrTheSource (M3): no db/queries statement and no Go string of
// internal/store names identity_erase_member, identity_erase_tenant_invites or MarkErasureSource's statement (the
// 'erasure' source, tappa.admin_actor_source) -- comments left out, statements and generated strings read. The two
// functions and the source are businesserase.go's and erasuresource.go's alone, never a store method a second caller
// could reach. CONTROL: a planted statement and a planted generated string are named.
func TestBusinessEraser_NoQueryNamesTheIdentityFunctionsOrTheSource(t *testing.T) {
	forbidden := regexp.MustCompile(`identity_erase_member|identity_erase_tenant_invites|admin_actor_source|'erasure'`)
	if !forbidden.MatchString(markErasureSourceSQL) || !forbidden.MatchString(eraseMemberSQL) || !forbidden.MatchString(eraseInvitesSQL) {
		t.Fatal("PREMISE: the pattern does not match the eraser's own three statements")
	}
	storeDir := filepath.Join("..", "..", "store")
	storeStrings := func() map[string][]string {
		paths, err := filepath.Glob(filepath.Join(storeDir, "*.go"))
		if err != nil || len(paths) < 10 {
			t.Fatalf("ANTI-VACUITY: %d store files (%v)", len(paths), err)
		}
		out := map[string][]string{}
		for _, p := range paths {
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
					var body []string
					for _, line := range strings.Split(l.Value, "\n") {
						if !strings.HasPrefix(strings.TrimSpace(line), "--") {
							body = append(body, line)
						}
					}
					out[filepath.Base(p)] = append(out[filepath.Base(p)], strings.Join(body, "\n"))
				}
				return true
			})
		}
		return out
	}
	scan := func(statements map[string]string, strs map[string][]string) []string {
		var out []string
		for name, b := range statements {
			if m := forbidden.FindString(b); m != "" {
				out = append(out, "db/queries' "+name+" names "+m)
			}
		}
		for file, ss := range strs {
			for _, s := range ss {
				if m := forbidden.FindString(s); m != "" {
					out = append(out, "internal/store/"+file+" names "+m)
				}
			}
		}
		return out
	}
	all, strs := beAllStatements(t), storeStrings()
	if n := len(strs["businesserase.sql.go"]); n < 10 {
		t.Fatalf("ANTI-VACUITY: %d strings read from internal/store/businesserase.sql.go", n)
	}
	for _, f := range scan(all, strs) {
		t.Error(f)
	}
	planted := maps.Clone(all)
	planted["Sneak"] = "SELECT public.identity_erase_member(@tenant_id, @id)"
	if got := scan(planted, strs); len(got) == 0 {
		t.Error("CONTROL: a planted statement calling identity_erase_member is not named")
	}
	plantedStore := maps.Clone(strs)
	plantedStore["zz_sneak.sql.go"] = []string{"`SELECT set_config('tappa.admin_actor_source', 'erasure', true)`"}
	if got := scan(all, plantedStore); len(got) == 0 {
		t.Error("CONTROL: a planted generated string setting the erasure source is not named")
	}
}
