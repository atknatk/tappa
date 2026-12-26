package db

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/test/dbenv"
)

// poolStatementCalls is one call per function of this package that runs a statement on the customer
// pool (d.quiet()), keyed by the function's name. TestPoolStatements_GoThroughQuiet holds the keys to
// the source in both directions, so a new statement is measured by
// TestPoolStatements_AConnectFailureCarriesOnlyItsClass the day it is written.
var poolStatementCalls = map[string]func(context.Context, *DB) error{
	"WithTenant": func(ctx context.Context, d *DB) error {
		return d.WithTenant(ctx, uuid.New(), func(context.Context, pgx.Tx) error { return nil })
	},
	"GetTagByUID": func(ctx context.Context, d *DB) error {
		_, err := d.GetTagByUID(ctx, "04A1B2C3D4E5F6")
		return err
	},
	"GetEmployeeBySessionHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetEmployeeBySessionHash(ctx, "h")
		return err
	},
	"GetInviteByCodeHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetInviteByCodeHash(ctx, "h")
		return err
	},
	"GetAdminByEmail": func(ctx context.Context, d *DB) error {
		_, err := d.GetAdminByEmail(ctx, "a@b.example")
		return err
	},
	"GetAdminSessionByTokenHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetAdminSessionByTokenHash(ctx, "h")
		return err
	},
	"GetPasswordResetByTokenHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetPasswordResetByTokenHash(ctx, "h")
		return err
	},
	"GetAPIKeyByHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetAPIKeyByHash(ctx, "h")
		return err
	},
	"GetAppDeviceByID": func(ctx context.Context, d *DB) error {
		_, err := d.GetAppDeviceByID(ctx, uuid.New())
		return err
	},
	"GetLiveQRDisplayByPairingCodeHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetLiveQRDisplayByPairingCodeHash(ctx, "h")
		return err
	},
	"GetLiveQRDisplayBySessionHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetLiveQRDisplayBySessionHash(ctx, "h")
		return err
	},
	"GetLiveQRDisplayByID": func(ctx context.Context, d *DB) error {
		_, err := d.GetLiveQRDisplayByID(ctx, uuid.New())
		return err
	},
	// M16-51 (migration 00182): the two staff password resolvers.
	"ResolveStaffPasswordTargets": func(ctx context.Context, d *DB) error {
		_, err := d.ResolveStaffPasswordTargets(ctx, "nobody@example.test", []uuid.UUID{uuid.New()}, false)
		return err
	},
	"ResolveStaffSigninCandidates": func(ctx context.Context, d *DB) error {
		_, err := d.ResolveStaffSigninCandidates(ctx, "nobody@example.test", []uuid.UUID{uuid.New()}, false)
		return err
	},
	"GetOAuthClient": func(ctx context.Context, d *DB) error {
		_, err := d.GetOAuthClient(ctx, uuid.New(), nil)
		return err
	},
	"GetOAuthCodeByHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetOAuthCodeByHash(ctx, "h")
		return err
	},
	"GetOAuthTokenByHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetOAuthTokenByHash(ctx, "h")
		return err
	},
	"ResolveIdentityByEmail": func(ctx context.Context, d *DB) error {
		_, err := d.ResolveIdentityByEmail(ctx, "a@b.example")
		return err
	},
	"OpenIdentitySession": func(ctx context.Context, d *DB) error {
		_, err := d.OpenIdentitySession(ctx, uuid.New(), uuid.Nil, "h", PasswordHash{})
		return err
	},
	"IdentityMemberships": func(ctx context.Context, d *DB) error {
		_, err := d.IdentityMemberships(ctx, "h")
		return err
	},
	"SwitchIdentitySession": func(ctx context.Context, d *DB) error {
		_, err := d.SwitchIdentitySession(ctx, "h", uuid.New(), "h2")
		return err
	},
	"RevokeIdentitySessions": func(ctx context.Context, d *DB) error {
		_, err := d.RevokeIdentitySessions(ctx, "h", true)
		return err
	},
	"LinkLegacySession": func(ctx context.Context, d *DB) error {
		_, err := d.LinkLegacySession(ctx, "h", "h2")
		return err
	},
	"RecordFailedIdentityLogin": func(ctx context.Context, d *DB) error {
		_, err := d.RecordFailedIdentityLogin(ctx, uuid.New(), "e")
		return err
	},
	"IdentitySessionDecoy": func(ctx context.Context, d *DB) error {
		return d.IdentitySessionDecoy(ctx)
	},
	"IdentityPasswordForSession": func(ctx context.Context, d *DB) error {
		_, err := d.IdentityPasswordForSession(ctx, "h")
		return err
	},
	"SetIdentityPassword": func(ctx context.Context, d *DB) error {
		_, err := d.SetIdentityPassword(ctx, "h", "d")
		return err
	},
	"ConsumeIdentityRowReset": func(ctx context.Context, d *DB) error {
		_, err := d.ConsumeIdentityRowReset(ctx, "h", "d")
		return err
	},
	"OpenIdentityReset": func(ctx context.Context, d *DB) error {
		_, err := d.OpenIdentityReset(ctx, uuid.New(), "h", time.Now().Add(time.Hour), "a@b.example", time.Second)
		return err
	},
	"WithdrawIdentityReset": func(ctx context.Context, d *DB) error {
		_, err := d.WithdrawIdentityReset(ctx, "h")
		return err
	},
	"ConsumeIdentityReset": func(ctx context.Context, d *DB) error {
		_, err := d.ConsumeIdentityReset(ctx, "h", "d")
		return err
	},
	"GetIdentityResetByTokenHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetIdentityResetByTokenHash(ctx, "h")
		return err
	},
	// T173 (00102, 00103): the address change's three calls and the identity sweep.
	"RequestEmailChange": func(ctx context.Context, d *DB) error {
		_, err := d.RequestEmailChange(ctx, "h", PasswordHash{}, "h", "a@b.example")
		return err
	},
	"ChangeEmail": func(ctx context.Context, d *DB) error {
		_, err := d.ChangeEmail(ctx, "h", "h", "h")
		return err
	},
	"RevertEmailChange": func(ctx context.Context, d *DB) error {
		_, err := d.RevertEmailChange(ctx, "h")
		return err
	},
	"SweepIdentityEvents": func(ctx context.Context, d *DB) error {
		_, err := d.SweepIdentityEvents(ctx)
		return err
	},
	"OpenSignupClaim": func(ctx context.Context, d *DB) error {
		_, err := d.OpenSignupClaim(ctx, "h", "a@b.example", []byte(`{}`), "d", time.Now().Add(time.Hour))
		return err
	},
	"GetSignupClaimByTokenHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetSignupClaimByTokenHash(ctx, "h")
		return err
	},
	"SweepSignupClaims": func(ctx context.Context, d *DB) error {
		_, err := d.SweepSignupClaims(ctx)
		return err
	},
	"GetAdminInviteByTokenHash": func(ctx context.Context, d *DB) error {
		_, err := d.GetAdminInviteByTokenHash(ctx, "h")
		return err
	},
	"AcceptAdminInvite": func(ctx context.Context, d *DB) error {
		_, err := d.AcceptAdminInvite(ctx, "h", "h2")
		return err
	},
	"AcceptAdminInviteNew": func(ctx context.Context, d *DB) error {
		_, err := d.AcceptAdminInviteNew(ctx, "h", "d")
		return err
	},
	"RequestIdentityVerification": func(ctx context.Context, d *DB) error {
		_, err := d.RequestIdentityVerification(ctx, "h", "h2")
		return err
	},
	"VerifyIdentityEmail": func(ctx context.Context, d *DB) error {
		_, err := d.VerifyIdentityEmail(ctx, "h", "h2")
		return err
	},
	"ConfirmWindow": func(ctx context.Context, d *DB) error {
		_, err := d.ConfirmWindow(ctx, "h")
		return err
	},
	"KeepAll": func(ctx context.Context, d *DB) error {
		return d.KeepAll(ctx, "h")
	},
	"UnlinkMembership": func(ctx context.Context, d *DB) error {
		_, err := d.UnlinkMembership(ctx, "h", uuid.New())
		return err
	},
	"RelinkMembership": func(ctx context.Context, d *DB) error {
		_, err := d.RelinkMembership(ctx, "h", uuid.New())
		return err
	},
	"RequestIdentityLink": func(ctx context.Context, d *DB) error {
		_, err := d.RequestIdentityLink(ctx, "h", "h2")
		return err
	},
	"LinkByEmail": func(ctx context.Context, d *DB) error {
		_, err := d.LinkByEmail(ctx, "h", "h2")
		return err
	},
}

// rawPoolReaders are the functions allowed to read d.pool itself, each with its reason.
var rawPoolReaders = map[string]string{
	"Ping":                "GET /readyz's classifier reads the driver's error itself (TestReadyz_TheProbeHandsTheClassifierTheDriversError)",
	"Close":               "returns no error",
	"quiet":               "the boundary",
	"readRole":            "an opening step: poolStepErr reduces it to a class (T84, TestOpeningThePool_WrapsNoDriverError)",
	"requireFeedTimeouts": "an opening step: poolStepErr reduces it to a class (T84, TestOpeningThePool_WrapsNoDriverError)",
}

// stoppableProxy forwards TCP to target until stop, which closes the listener and every connection it
// carried: a pool opened through it then fails every new connection the way a database that went away
// after the boot does.
type stoppableProxy struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
	// trigger, when set, is a fault injector: the first client-to-server chunk that contains it is not
	// forwarded, and every connection is reset instead -- so a test can fail ONE named statement of a
	// call (its text travels in the Parse or Query message of a connection that has not cached it).
	trigger []byte
}

// resetOn arms the injector; "" disarms it.
func (p *stoppableProxy) resetOn(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trigger = []byte(text)
}

// forward copies the client's bytes to the server until the trigger shows up.
func (p *stoppableProxy) forward(dst, src net.Conn) {
	defer func() { _ = dst.Close() }()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			p.mu.Lock()
			hit := len(p.trigger) > 0 && bytes.Contains(buf[:n], p.trigger)
			if hit {
				p.trigger = nil
			}
			p.mu.Unlock()
			if hit {
				p.reset()
				return
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func startStoppableProxy(t *testing.T, target string) *stoppableProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &stoppableProxy{ln: ln}
	t.Cleanup(p.stop)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", target)
			if err != nil {
				_ = c.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, c, s)
			p.mu.Unlock()
			go p.forward(s, c)
			go func() { _, _ = io.Copy(c, s); _ = c.Close() }()
		}
	}()
	return p
}

// reset aborts every connection the proxy carries with a TCP RST (SO_LINGER 0), the way a failover or
// a NAT timeout ends one, and keeps listening.
func (p *stoppableProxy) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetLinger(0)
		}
		_ = c.Close()
	}
	p.conns = nil
}

func (p *stoppableProxy) stop() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

// TestPoolStatements_AConnectFailureCarriesOnlyItsClass (backlog T208) is the row's measurement made
// permanent: a pool opened through a proxy that then stops, and every statement of the pool after it.
// Each error names its step and the class; the role, the database and the address are in no rendering
// of it; the chain still holds pgx's ConnectError (so the call reached the pool -- the row's control --
// and Transient and errors.As read what they read before).
//
// BEFORE (measured, 2026-11-08, this test's setup on the unchanged tree): `db: begin tx: failed to
// connect to user=tappa_app database=tappa: 127.0.0.1:56588 (127.0.0.1): dial error: dial tcp
// 127.0.0.1:56588: connect: connection refused`, and the same for GetTagByUID, IdentityMemberships
// and ResolveIdentityByEmail. AFTER: `db: begin tx: cannot connect (connection refused)`.
//
// MUTANTS (measured, 2026-11-08, reverted): quietErr returning err as it is -- red on every row;
// classOnlyError.Unwrap returning nil -- red on every row (the ConnectError is gone from the chain).
func TestPoolStatements_AConnectFailureCarriesOnlyItsClass(t *testing.T) {
	raw := os.Getenv("DATABASE_URL")
	if raw == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		t.Fatalf("DATABASE_URL (%d chars) is not a URL with a user", len(raw))
	}
	p := startStoppableProxy(t, u.Host)
	u.Host = p.ln.Addr().String()
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := New(ctx, &config.Config{DatabaseURL: config.NewDSN(u.String())})
	if err != nil {
		t.Fatalf("New through the proxy: %v", err)
	}
	defer d.Close()
	p.stop()
	d.pool.Reset()

	// The port with its colon: bare digits turn up inside a pointer that %d prints in decimal (the
	// third-eye audit measured `{362775551563040}` against port 63040, about 1 run in 100).
	canaries := []string{"user=", "database=", u.User.Username(), strings.TrimPrefix(u.Path, "/") + "`", ":" + port, "dial"}
	conn, rawErr := pgx.Connect(ctx, u.String())
	if rawErr == nil {
		_ = conn.Close(ctx)
		t.Fatal("CONTROL: the stopped proxy still connects; the rows measure nothing")
	}
	for _, c := range canaries {
		if !strings.Contains(rawErr.Error(), c) {
			t.Errorf("CONTROL: pgx's own error no longer carries %q; the search below looks at nothing", c)
		}
	}

	names := make([]string, 0, len(poolStatementCalls))
	for name := range poolStatementCalls {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			err := poolStatementCalls[name](ctx, d)
			if err == nil {
				t.Fatal("the call succeeded through a stopped proxy")
			}
			var connect *pgconn.ConnectError
			if !errors.As(err, &connect) {
				t.Fatalf("no ConnectError on the chain: the call did not reach the pool, or the chain was cut: %v", err)
			}
			if !Transient(err) {
				t.Errorf("Transient no longer sees a refused connection: %v", err)
			}
			if !strings.HasSuffix(err.Error(), ": cannot connect (connection refused)") {
				t.Errorf("error is %q, want the step and \"cannot connect (connection refused)\"", err)
			}
			for i, text := range renderEverywhere(err) {
				for _, c := range canaries {
					if strings.Contains(text, c) {
						t.Fatalf("rendering #%d carries %q: %s", i, c, text)
					}
				}
			}
		})
	}

	expired, stop := context.WithTimeout(ctx, time.Nanosecond)
	defer stop()
	<-expired.Done()
	if err := poolStatementCalls["WithTenant"](expired, d); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("an expired context must stay on the chain for errors.Is: %v", err)
	}
}

// TestPoolStatements_GoThroughQuiet holds the boundary in the source: outside rawPoolReaders no function
// of this package reads a DB's pool field (the operator pool's methods read their own, which go through
// operatorErr), and the functions that call quiet() are exactly poolStatementCalls's keys.
//
// MUTANTS (measured, 2026-11-08, reverted): GetTagByUID back on d.pool.QueryRow -- red (a raw read
// outside the list, and GetTagByUID missing from the callers); the "KeepAll" row deleted from
// poolStatementCalls -- red; a package-level `var zzLeak = func(ctx context.Context, d *DB) error {...
// d.pool.QueryRow ...}` -- red (green before the GenDecl scan, the third-eye audit's mutant); a method
// `func (o *OperatorDB) zz(d *DB) { d.pool.Close() }` -- red (green before the receiver check).
func TestPoolStatements_GoThroughQuiet(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	callers := map[string]bool{}
	rawSeen := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			// A package-level declaration (a func literal in a var) is scanned too, under a name no list
			// allows (the third-eye audit's mutant: `var leak = func(...) { d.pool.QueryRow(...) }` was green).
			name, recv, recvName := "<package level>", "", ""
			var body ast.Node = decl
			if fn, ok := decl.(*ast.FuncDecl); ok {
				if fn.Body == nil {
					continue
				}
				name, body = fn.Name.Name, fn.Body
				if fn.Recv != nil && len(fn.Recv.List) == 1 {
					if names := fn.Recv.List[0].Names; len(names) == 1 {
						recvName = names[0].Name
					}
					if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
						if id, ok := star.X.(*ast.Ident); ok {
							recv = id.Name
						}
					}
				}
			}
			ast.Inspect(body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "pool":
					// The operator pool's methods read their OWN pool (operatorErr classes it); a *DB they
					// were handed is the customer pool and is held to the rule (the orchestrator's mutant:
					// `func (o *OperatorDB) x(d *DB) { d.pool... }` was green).
					if x, ok := sel.X.(*ast.Ident); ok && recv == "OperatorDB" && recvName != "" && x.Name == recvName {
						return true
					}
					if _, ok := rawPoolReaders[name]; ok && recv == "DB" {
						rawSeen[name] = true
						return true
					}
					t.Errorf("%s: %s reads the pool field outside quiet(): a connection failure there renders pgx's "+
						"text, the role, the database and the address (backlog T208)", fset.Position(sel.Pos()), name)
				case "quiet":
					callers[name] = true
				}
				return true
			})
		}
	}
	for name := range rawPoolReaders {
		if !rawSeen[name] {
			t.Errorf("CONTROL: %s is allowed to read the pool but the scan saw no such read; drop it from the list", name)
		}
	}
	for name := range callers {
		if _, ok := poolStatementCalls[name]; !ok {
			t.Errorf("%s calls quiet() and has no row in poolStatementCalls: its connection failure is not measured", name)
		}
	}
	for name := range poolStatementCalls {
		if !callers[name] {
			t.Errorf("poolStatementCalls has a row for %s, which does not call quiet()", name)
		}
	}
}

// TestQuietErr_KeepsTheChainAndDropsTheText drives quietErr with pgx's own failures (a closed port, and
// with a database, a refused credential whose PgError the callers read by SQLSTATE) and with the errors
// that must pass through as the same value.
//
// MUTANT (measured, 2026-11-08, reverted): the *net.OpError case removed -- red on "an address on a
// network error".
func TestQuietErr_KeepsTheChainAndDropsTheText(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	closed := closedAddr(t)
	type row struct {
		name, dsn, want string
		code            string
	}
	rows := []row{{"nothing listens", "postgres://" + t84User + ":" + t84Password + "@" + closed + "/" + t84Database + "?sslmode=disable", "cannot connect (connection refused)", ""}}
	if app := os.Getenv("DATABASE_URL"); app != "" {
		u, err := url.Parse(app)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row{"the server refuses the credential", "postgres://" + t84User + ":" + t84Password + "@" + u.Host + u.Path + "?sslmode=disable",
			"cannot connect (SQLSTATE 28P01)", "28P01"})
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			conn, raw := pgx.Connect(ctx, r.dsn)
			if raw == nil {
				_ = conn.Close(ctx)
				t.Fatal("CONTROL: this DSN connects")
			}
			if !strings.Contains(raw.Error(), t84User) {
				t.Fatalf("CONTROL: pgx's text no longer carries the user: %v", raw)
			}
			got := quietErr(raw)
			if got.Error() != r.want {
				t.Errorf("quietErr = %q, want %q", got, r.want)
			}
			var connect *pgconn.ConnectError
			if !errors.As(got, &connect) || Transient(got) != Transient(raw) {
				t.Errorf("the chain changed: ConnectError found %v, Transient %v (pgx's: %v)", errors.As(got, &connect), Transient(got), Transient(raw))
			}
			var pg *pgconn.PgError
			if r.code != "" && (!errors.As(got, &pg) || pg.Code != r.code) {
				t.Errorf("the server's SQLSTATE is not on the chain any more: %v", got)
			}
			for i, text := range renderEverywhere(got) {
				for _, c := range []string{t84User, t84Password, t84Database, closed} {
					if strings.Contains(text, c) {
						t.Fatalf("rendering #%d carries %q: %s", i, c, text)
					}
				}
			}
		})
	}

	addr := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 6543}
	op := &net.OpError{Op: "read", Net: "tcp", Source: addr, Addr: addr, Err: syscall.ECONNRESET}
	if got := quietErr(op); got.Error() != "the connection failed (connection reset by peer)" || !errors.Is(got, syscall.ECONNRESET) {
		t.Errorf("an address on a network error: quietErr = %q", got)
	}

	for _, same := range []error{
		&pgconn.PgError{Code: "23505", Message: "duplicate key"}, pgx.ErrNoRows, context.Canceled,
		context.DeadlineExceeded, io.ErrUnexpectedEOF, errors.New("conn closed"),
	} {
		if got := quietErr(same); got != same {
			t.Errorf("quietErr(%v) = %v, want the same value", same, got)
		}
	}
	if quietErr(nil) != nil {
		t.Error("quietErr(nil) is not nil")
	}
}

// TestOperatorErr_AConnectFailureCarriesOnlyItsClass: the operator pool's statements reach the same text
// through operatorErr's non-PostgreSQL branch, which wrapped pgx's error as it was.
//
// MUTANT (measured, 2026-11-08, reverted): `fmt.Errorf("db: %s: %w", what, err)` back -- red.
func TestOperatorErr_AConnectFailureCarriesOnlyItsClass(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	closed := closedAddr(t)
	conn, raw := pgx.Connect(ctx, "postgres://"+t84User+"@"+closed+"/"+t84Database+"?sslmode=disable")
	if raw == nil {
		_ = conn.Close(ctx)
		t.Fatal("CONTROL: a closed port connects")
	}
	got := operatorErr("operator by email", raw)
	if got.Error() != "db: operator by email: cannot connect (connection refused)" {
		t.Errorf("operatorErr = %q", got)
	}
	var connect *pgconn.ConnectError
	if !errors.As(got, &connect) {
		t.Error("the ConnectError is not on the chain any more")
	}
	for i, text := range renderEverywhere(got) {
		for _, c := range []string{t84User, t84Database, closed} {
			if strings.Contains(text, c) {
				t.Fatalf("rendering #%d carries %q: %s", i, c, text)
			}
		}
	}
}

// TestWithTenant_AResetConnectionCarriesNoAddress (backlog T208, both auditors' finding): a connection
// RESET inside the transaction -- a failover, a NAT timeout -- fails the next write with pgconn's wrap of
// the socket's *net.OpError, "write failed: write tcp <local>-><remote>: write: broken pipe" (measured by
// the auditors and by this test's control). WithTenant's fn error, its COMMIT and WithTenantIn's fn error
// now carry the class with the chain kept.
//
// MUTANTS (measured, 2026-11-08, reverted): WithTenant returning fn's error as it is -- red on "a statement";
// Commit's quietErr removed -- red on "the commit"; WithTenantIn returning fn's error as it is -- red on
// "a savepoint's statement".
func TestWithTenant_AResetConnectionCarriesNoAddress(t *testing.T) {
	raw := os.Getenv("DATABASE_URL")
	if raw == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("DATABASE_URL (%d chars) is not a URL", len(raw))
	}
	p := startStoppableProxy(t, u.Host)
	u.Host = p.ln.Addr().String()
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := New(ctx, &config.Config{DatabaseURL: config.NewDSN(u.String())})
	if err != nil {
		t.Fatalf("New through the proxy: %v", err)
	}
	defer d.Close()
	cut := func() { p.reset(); time.Sleep(100 * time.Millisecond) }
	statement := func(ctx context.Context, tx pgx.Tx) error {
		cut()
		_, err := tx.Exec(ctx, "SELECT 1")
		return err
	}
	for _, tc := range []struct {
		name, prefix string
		run          func() error
	}{
		{"a statement", "db: tenant transaction: the connection failed (", func() error {
			return d.WithTenant(ctx, uuid.New(), statement)
		}},
		{"the commit", "db: commit tx: the connection failed (", func() error {
			return d.WithTenant(ctx, uuid.New(), func(context.Context, pgx.Tx) error { cut(); return nil })
		}},
		// fn returns nil, so the RESTORE is the write that meets the reset: its own step and class have to
		// come out whole, not reclassed as a multi-attempt join (the orchestrator's measurement:
		// "the connection failed (an error of type *errors.errorString; attempt 2 of 2)").
		// The errno is the OS's: macOS writes "broken pipe", Linux "connection reset by peer" (CI run
		// 42498390078) -- the step and "the connection failed (" are what this row holds.
		{"a savepoint's restore", "db: restore tenant context: the connection failed (", func() error {
			return d.WithTenant(ctx, uuid.New(), func(ctx context.Context, tx pgx.Tx) error {
				return WithTenantIn(ctx, tx, uuid.New(), uuid.New(), func(context.Context, pgx.Tx) error { cut(); return nil })
			})
		}},
		{"a savepoint's statement", "db: tenant transaction: the connection failed (", func() error {
			tx, err := d.pool.Begin(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			return WithTenantIn(ctx, tx, uuid.New(), uuid.New(), statement)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.pool.Reset()
			err := tc.run()
			var op *net.OpError
			if !errors.As(err, &op) {
				t.Fatalf("CONTROL: no *net.OpError on the chain; the reset measured nothing: %v", err)
			}
			if !Transient(err) {
				t.Errorf("Transient no longer sees a reset connection: %v", err)
			}
			t.Logf("after the reset: %s", err)
			if !strings.HasPrefix(err.Error(), tc.prefix) {
				t.Errorf("error is %q, want the prefix %q", err, tc.prefix)
			}
			for i, text := range renderEverywhere(err) {
				for _, c := range []string{":" + port, "127.0.0.1", "write tcp", "->"} {
					if strings.Contains(text, c) {
						t.Fatalf("rendering #%d carries %q: %s", i, c, text)
					}
				}
			}
		})
	}
}

// failingRows is a result set whose failure arrives after Query returned: through Err, as pgx.CollectRows
// reads it last, or through Scan.
type failingRows struct {
	pgx.Rows
	err error
}

func (r failingRows) Err() error                    { return r.err }
func (r failingRows) Scan(...any) error             { return r.err }
func (r failingRows) Next() bool                    { return false }
func (r failingRows) Close()                        {}
func (r failingRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

type failingRow struct{ err error }

func (r failingRow) Scan(...any) error { return r.err }

// TestQuietRows_ALateFailureCarriesOnlyItsClass (the third-eye audit's gap): quietRows' Err and Scan and
// quietRow's Scan, which no stopped proxy reaches (a refused connection fails at Query).
//
// MUTANTS (measured, 2026-11-08, reverted): quietRows.Err returning r.Rows.Err() -- red; quietRows.Scan
// the same -- red.
func TestQuietRows_ALateFailureCarriesOnlyItsClass(t *testing.T) {
	addr := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 6543}
	late := fmt.Errorf("write failed: %w", &net.OpError{Op: "write", Net: "tcp", Source: addr, Addr: addr, Err: syscall.EPIPE})
	rows := quietRows{Rows: failingRows{err: late}}
	for name, got := range map[string]error{
		"rows.Err": rows.Err(), "rows.Scan": rows.Scan(), "row.Scan": quietRow{r: failingRow{err: late}}.Scan(),
	} {
		if got == nil || got.Error() != "the connection failed (broken pipe)" || !errors.Is(got, syscall.EPIPE) {
			t.Errorf("%s = %v, want the class with the chain kept", name, got)
		}
	}
	if err := (quietRows{Rows: failingRows{}}).Err(); err != nil {
		t.Errorf("a clean result set's Err = %v", err)
	}
}

// TestInTransaction_ClassesTheFailedNode (the orchestrator's audit): the class comes from the connection
// node that failed, not from the whole chain read as a DSN's attempts, and a chain already classed keeps
// its words.
//
// MUTANTS (measured, 2026-11-08, reverted): reclassified's *net.OpError case classing connectFailure(err)
// -- red on "a join of a network failure and another error"; rawConnectionNode descending into a
// classOnlyError -- red on "an already classed join".
func TestInTransaction_ClassesTheFailedNode(t *testing.T) {
	addr := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 6543}
	op := func() error {
		return fmt.Errorf("write failed: %w", &net.OpError{Op: "write", Net: "tcp", Source: addr, Addr: addr, Err: syscall.EPIPE})
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"a join of a network failure and another error", errors.Join(fmt.Errorf("step: %w", op()), errors.New("other")),
			"db: tenant transaction: the connection failed (broken pipe)"},
		{"an already classed join", errors.Join(fmt.Errorf("db: restore tenant context: %w", quietErr(op())),
			fmt.Errorf("db: roll back savepoint: %w", quietErr(op()))),
			"db: restore tenant context: the connection failed (broken pipe)\ndb: roll back savepoint: the connection failed (broken pipe)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := inTransaction(tc.err)
			if got.Error() != tc.want {
				t.Errorf("inTransaction = %q, want %q", got, tc.want)
			}
			if !errors.Is(got, syscall.EPIPE) {
				t.Error("the chain lost the socket's errno")
			}
			for i, text := range renderEverywhere(got) {
				if strings.Contains(text, "192.0.2.7") || strings.Contains(text, ":6543") {
					t.Fatalf("rendering #%d carries the address: %s", i, text)
				}
			}
		})
	}
}

// TestTransactionSteps_AResetConnectionCarriesNoAddress pins the wraps no stopped proxy and no timed cut
// reaches (the orchestrator's audit of the m14-identity merge: removing quietErr from OpenIdentityReset's
// Scan left every test green and leaked `db: open identity reset: read tcp 127.0.0.1:59686->
// 127.0.0.1:59685: read: connection reset by peer`). The proxy resets the connection on the one statement
// named: T219's lock budget and its definer call; WithTenant's tenant context; BoundStatements.
// OpenIdentityReset's COMMIT is not a row: a reset that meets the commit's bytes reads back as
// "conn closed" (measured, 2026-11-08, no address), and the write-side failure that carries one needs the
// reset BETWEEN the statement and the commit, where this function has no seam --
// TestTransactionSteps_EveryWrapGoesThroughQuietErr holds that wrap in the source.
// The pool holds ONE connection, opened before the trigger is armed, because the startup message names
// lock_timeout too (the stuck-writer pins).
//
// MUTANTS (measured, 2026-11-08, reverted): quietErr removed from BoundLockWaits' set_config, from
// OpenIdentityReset's Scan, from WithTenant's set_config, from BoundStatements -- each red on its own row.
func TestTransactionSteps_AResetConnectionCarriesNoAddress(t *testing.T) {
	raw := os.Getenv("DATABASE_URL")
	if raw == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	u, err := url.Parse(pinToOneConn(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	p := startStoppableProxy(t, u.Host)
	u.Host = p.ln.Addr().String()
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := New(ctx, &config.Config{DatabaseURL: config.NewDSN(u.String())})
	if err != nil {
		t.Fatalf("New through the proxy: %v", err)
	}
	defer d.Close()
	openReset := func() error {
		_, err := d.OpenIdentityReset(ctx, uuid.New(), "h", time.Now().Add(time.Hour), "a@b.example", time.Second)
		return err
	}
	for _, tc := range []struct {
		name, trigger, prefix string
		run                   func() error
	}{
		{"OpenIdentityReset's lock budget", "lock_timeout", "db: open identity reset: db: bound lock waits: the connection failed (", openReset},
		{"OpenIdentityReset's statement", "identity_open_reset", "db: open identity reset: the connection failed (", openReset},
		{"WithTenant's tenant context", "app.tenant_id", "db: set tenant context: the connection failed (", func() error {
			return d.WithTenant(ctx, uuid.New(), func(context.Context, pgx.Tx) error { return nil })
		}},
		{"BoundStatements", "statement_timeout", "db: bound statements: the connection failed (", func() error {
			return d.WithTenant(ctx, uuid.New(), func(ctx context.Context, tx pgx.Tx) error {
				return BoundStatements(ctx, tx, time.Second)
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.pool.Reset()
			if _, err := d.pool.Exec(ctx, "SELECT 1"); err != nil {
				t.Fatalf("warming the one connection: %v", err)
			}
			p.resetOn(tc.trigger)
			defer p.resetOn("")
			err := tc.run()
			t.Logf("after the reset: %v", err)
			var op *net.OpError
			if !errors.As(err, &op) {
				t.Fatalf("CONTROL: no *net.OpError on the chain; the trigger did not fire on this step: %v", err)
			}
			if LockWaitExpired(err) {
				t.Errorf("a reset reads as an expired lock wait: %v", err)
			}
			if !strings.HasPrefix(err.Error(), tc.prefix) {
				t.Errorf("error is %q, want the prefix %q", err, tc.prefix)
			}
			for i, text := range renderEverywhere(err) {
				for _, c := range []string{":" + port, "127.0.0.1", "write tcp", "read tcp", "->"} {
					if strings.Contains(text, c) {
						t.Fatalf("rendering #%d carries %q: %s", i, c, text)
					}
				}
			}
		})
	}
}

// transactionStepFuncs are the functions that run a transaction's own steps -- begin, the context, the
// statement, the commit, the savepoint's -- rather than handing fn its tx.
var transactionStepFuncs = map[string]string{
	"WithTenant": "tenant.go", "WithTenantIn": "tenant.go", "BoundStatements": "tenant.go",
	"OpenIdentityReset": "identity.go", "BoundLockWaits": "lockwait.go",
}

// TestTransactionSteps_EveryWrapGoesThroughQuietErr (the orchestrator's audit of the m14-identity merge)
// reads the transaction step functions' source. It is the source half of
// TestTransactionSteps_AResetConnectionCarriesNoAddress, for the wraps a reset cannot be timed into
// (OpenIdentityReset's COMMIT). It is NOT a proof that every error leaves through quietErr; it catches
// exactly these shapes:
//   - an fmt.Errorf with %w whose last argument is not a quietErr(...) call;
//   - an err-named identifier (err, ...Err, ...err) given as an argument to any call other than quietErr,
//     inTransaction, errors.Is, errors.As, LockWaitExpired or Transient (a %v, errors.Join, a second %w);
//   - an assignment whose right side is a bare err-named identifier (an alias);
//   - a return of a bare err-named identifier, and a bare `return` in a function with named results.
//
// ONE NAMED EXCEPTION: inside a DEFERRED func literal the named result `err` itself may be handed on
// (WithTenantIn joins its rollback's failure to it). Other err-named identifiers there are checked.
//
// KNOWN LIMITS, DELIBERATE (the third-eye audit of ece4e271, 2026-11-08; backlog T254) -- these pass:
// in WithTenantIn's defer `err = errors.Join(err, sp.Rollback(context.Background()))` and
// `err = fmt.Errorf("...: %v: %v", err, rbErr.Error())`; `return o, tx.Commit(ctx)`; a step's result
// held in a name that is not err-named (`if e := tx.Commit(ctx); e != nil { ... fmt.Errorf("...: %v", e)
// }`, `if cause := tx.Commit(ctx); cause != nil { return ..., cause }`); and
// `fmt.Errorf("db: open identity reset: commit: %s", err.Error())`.
//
// MUTANTS (measured, 2026-11-08, reverted, all red here): quietErr removed from OpenIdentityReset's
// COMMIT (green in every behavioural test); a bare `return OpenedIdentityReset{}, err` after its Scan;
// WithTenant's `return inTransaction(err)` as `return err`; on the COMMIT line
// `fmt.Errorf("db: open identity reset: commit: %v", err)`, `errors.Join(errors.New("db: open identity
// reset: commit"), err)`, `fmt.Errorf("...: %w: %w", err, quietErr(err))`, a bare `return`,
// `cerr := err; return OpenedIdentityReset{}, cerr`; and WithTenantIn's deferred
// `fmt.Errorf("db: roll back savepoint: %w", rbErr)`.
func TestTransactionSteps_EveryWrapGoesThroughQuietErr(t *testing.T) {
	fset := token.NewFileSet()
	seen := map[string]bool{}
	files := map[string]bool{}
	for _, f := range transactionStepFuncs {
		files[f] = true
	}
	errNamed := func(e ast.Expr) (string, bool) {
		id, ok := e.(*ast.Ident)
		if !ok {
			return "", false
		}
		return id.Name, id.Name == "err" || strings.HasSuffix(id.Name, "Err") || strings.HasSuffix(id.Name, "err")
	}
	reads := func(call *ast.CallExpr) bool {
		switch f := call.Fun.(type) {
		case *ast.Ident:
			switch f.Name {
			case "quietErr", "inTransaction", "LockWaitExpired", "Transient":
				return true
			}
		case *ast.SelectorExpr:
			if x, ok := f.X.(*ast.Ident); ok && x.Name == "errors" && (f.Sel.Name == "Is" || f.Sel.Name == "As") {
				return true
			}
		}
		return false
	}
	for file := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || transactionStepFuncs[fn.Name.Name] != file {
				continue
			}
			seen[fn.Name.Name] = true
			named := fn.Type.Results != nil && len(fn.Type.Results.List) > 0 && len(fn.Type.Results.List[0].Names) > 0
			bad := func(n ast.Node, what string) {
				t.Errorf("%s: %s %s: a reset connection's text would leave with it (backlog T208)",
					fset.Position(n.Pos()), fn.Name.Name, what)
			}
			var walk func(body ast.Node, deferred, literal bool)
			walk = func(body ast.Node, deferred, literal bool) {
				ast.Inspect(body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.DeferStmt:
						if lit, ok := x.Call.Fun.(*ast.FuncLit); ok {
							walk(lit.Body, true, true)
							return false
						}
					case *ast.FuncLit:
						walk(x.Body, deferred, true)
						return false
					case *ast.ReturnStmt:
						if len(x.Results) == 0 && named && !literal {
							bad(x, "returns its named results bare")
						}
						for _, r := range x.Results {
							if name, ok := errNamed(r); ok {
								bad(x, "returns a bare "+name)
							}
						}
					case *ast.AssignStmt:
						for _, r := range x.Rhs {
							if name, ok := errNamed(r); ok {
								bad(x, "copies a bare "+name)
							}
						}
					case *ast.CallExpr:
						if !reads(x) {
							for _, a := range x.Args {
								if name, ok := errNamed(a); ok && !(deferred && name == "err") {
									bad(x, "hands a bare "+name+" to a call")
								}
							}
						}
						sel, ok := x.Fun.(*ast.SelectorExpr)
						if !ok || sel.Sel.Name != "Errorf" || len(x.Args) < 2 {
							return true
						}
						lit, ok := x.Args[0].(*ast.BasicLit)
						if !ok || !strings.Contains(lit.Value, "%w") {
							return true
						}
						var wrapper *ast.Ident
						if last, ok := x.Args[len(x.Args)-1].(*ast.CallExpr); ok {
							wrapper, _ = last.Fun.(*ast.Ident)
						}
						if wrapper == nil || wrapper.Name != "quietErr" {
							bad(x, "wraps an error with %w that did not go through quietErr")
						}
					}
					return true
				})
			}
			walk(fn.Body, false, false)
		}
	}
	for name := range transactionStepFuncs {
		if !seen[name] {
			t.Errorf("CONTROL: %s is not in %s any more; the scan reads nothing for it", name, transactionStepFuncs[name])
		}
	}
}
