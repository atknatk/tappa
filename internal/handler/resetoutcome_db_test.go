package handler

// resetoutcome_db_test.go -- T197 against real Postgres: a recovery link's withdrawal and its
// outcome row, each on its own clock, tried once more on a transient failure, with a stalled
// database produced by row locks taken in another session and by a TCP proxy that goes down or loses
// an answer. Row locks stay on this test's own rows, so nothing else in the database waits.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/test/dbenv"
)

// outcomeWorld is n businesses with one active administrator each behind ONE address, the real
// adminauth.Resets, the real audit recorder and a logger over a buffer: a request mints n real links.
type outcomeWorld struct {
	data    *db.DB
	owner   *pgx.Conn
	tenants []uuid.UUID
	email   string
	emails  []string
	real    *adminauth.Resets
	flow    *AdminReset
	router  *chi.Mux
	logged  *outcomeLog
	mu      sync.Mutex
	minted  []adminauth.ResetGrant
	// stalled counts the accounts IssueForEmail answered as stalls (T310): with minted, every account a
	// request resolved is one or the other in these worlds -- none has a live link to keep.
	stalled int
	// afterMint runs between the mint and the fallback writes, on the request's goroutine.
	afterMint func([]adminauth.ResetGrant)
	// issued is when each IssueForEmail returned, for the lock recorder's timeline.
	issued []time.Time
}

type outcomeWorldOptions struct {
	n int
	// addresses is how many addresses each business has one administrator for (default 1), so
	// that many requests can each mint n links.
	addresses int
	channel   ResetChannel
	proxy     *faultProxy
}

func newOutcomeWorld(t *testing.T, o outcomeWorldOptions) *outcomeWorld {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are required (real Postgres; the stalling locks are taken as the owner)")
	}
	ctx := context.Background()
	if o.proxy != nil {
		dsn = o.proxy.dsn(t, dsn)
	}
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(withSmallPool(dsn))})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	// The owner connection takes the stalling locks; it carries the test's name so the lock recorder's dump
	// tells this test's own holds from anybody else's.
	ownerCfg, err := pgx.ParseConfig(ownerDSN)
	if err != nil {
		t.Fatalf("parse the owner connection string: %v", err)
	}
	ownerCfg.RuntimeParams["application_name"] = lockRecorderAppName(t)
	owner, err := pgx.ConnectConfig(ctx, ownerCfg)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() {
		if err := owner.Close(context.Background()); err != nil {
			t.Errorf("close the owner connection: %v", err)
		}
	})
	w := &outcomeWorld{data: data, owner: owner, logged: &outcomeLog{}}
	if o.addresses == 0 {
		o.addresses = 1
	}
	for i := 0; i < o.addresses; i++ {
		w.emails = append(w.emails, "t197-"+uuid.NewString()+"@outcome.example")
	}
	w.email = w.emails[0]
	// THE OPERATOR-TABLES LOCK, SHARED, FOR THE WHOLE TEST (T329's rule, as internal/adminauth's reset tests hold it):
	// internal/db's Down walks run under opTx's session lock held EXCLUSIVE -- taken on the connection before BEGIN,
	// so before any table lock -- and hold ACCESS EXCLUSIVE on tenants and admin_users; the timed phase below gives a
	// request 1 s, each write 500 ms and the mint 150 ms. Released after the fixtures (as it was until here), a walk
	// could start mid-request: its lockInTurn queues for those tables, and every read and write of them queues
	// behind it. Held, a walk waits on the advisory lock instead, holding no table, so no lock queue forms while a
	// request is timed. The lock recorder below prints what does if a run still goes red. Cleanup releases it.
	holdPanelTablesLock(t)
	for i := 0; i < o.n; i++ {
		id := uuid.New()
		w.tenants = append(w.tenants, id)
		if err := data.WithTenant(ctx, id, func(ctx context.Context, tx pgx.Tx) error {
			if _, e := tx.Exec(ctx, `INSERT INTO tenants (id, name, vat_number, business_type, structure)
				VALUES ($1, 'Outcome Ltd', $2, 'bar', 'single')`, id, "VAT-"+id.String()); e != nil {
				return e
			}
			for _, email := range w.emails {
				if _, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
					VALUES ($1, $2, 'Outcome Owner', $3, $4, 'owner', 'active')`, uuid.New(), id, email, ownerDigest); e != nil {
					return e
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("insert the business: %v", err)
		}
	}
	startLockRecorder(t, w, ownerDSN)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatalf("audit.New: %v", err)
	}
	real, err := adminauth.NewResets(data, adminTestConfig())
	if err != nil {
		t.Fatalf("adminauth.NewResets: %v", err)
	}
	w.real = real
	w.flow, err = NewAdminReset(&mintHook{Resets: real, w: w}, o.channel, trail, adminTestConfig(),
		slog.New(slog.NewTextHandler(w.logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatalf("NewAdminReset: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := w.flow.Drain(ctx); err != nil {
			t.Errorf("the outbox did not drain at cleanup: %v", err)
		}
	})
	w.router = chi.NewRouter()
	w.flow.Mount(w.router)
	return w
}

// mintHook is the real Resets with a pause between the mint and everything after it: the only moment
// a lock on a row this very request creates can be taken.
type mintHook struct {
	*adminauth.Resets
	w *outcomeWorld
}

func (m *mintHook) IssueForEmail(ctx context.Context, email string) ([]adminauth.ResetGrant, []adminauth.Reset, []adminauth.StalledReset, error) {
	g, k, st, err := m.Resets.IssueForEmail(ctx, email)
	m.w.mu.Lock()
	m.w.issued = append(m.w.issued, time.Now())
	m.w.mu.Unlock()
	if err == nil {
		m.w.mu.Lock()
		m.w.stalled += len(st)
		m.w.mu.Unlock()
	}
	if err == nil && len(g) > 0 {
		m.w.mu.Lock()
		m.w.minted = append(m.w.minted, g...)
		m.w.mu.Unlock()
		if m.w.afterMint != nil {
			m.w.afterMint(g)
		}
	}
	return g, k, st, err
}

// mintedCount is how many links the requests minted (mintHook).
func (w *outcomeWorld) mintedCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.minted)
}

// issuedTimes is when each IssueForEmail returned (UTC, the recorder's clock format), the first 20.
func (w *outcomeWorld) issuedTimes() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for i, at := range w.issued {
		if i == 20 {
			out = append(out, fmt.Sprintf("+%d more", len(w.issued)-i))
			break
		}
		out = append(out, at.UTC().Format("15:04:05.000"))
	}
	if len(out) == 0 {
		return "never"
	}
	return strings.Join(out, " ")
}

// stalledCount is how many accounts the flow's IssueForEmail answered as stalls so far.
func (w *outcomeWorld) stalledCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stalled
}

// mintAccounting is T310's exact form of the retry-queue tests' floor: every account the requests resolved
// either minted a link or was answered as a stall -- none is silently missing -- and, where the flow's log is
// read (logged >= 0), each stall wrote its one lineStalledMint. The floor (at least half minted) stays the
// premise that the queue was filled; this is what makes the count exact.
func mintAccounting(want, minted, stalled, logged int) []string {
	var out []string
	if minted+stalled != want {
		out = append(out, fmt.Sprintf("%d minted + %d stalled = %d, want every one of the %d accounts: %d went missing without a stall",
			minted, stalled, minted+stalled, want, want-minted-stalled))
	}
	if logged >= 0 && logged != stalled {
		out = append(out, fmt.Sprintf("%d stall line(s) logged, want one per stalled account (%d)", logged, stalled))
	}
	return out
}

// outcomeLog is a buffer two goroutines can log into, counted by sentence.
type outcomeLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *outcomeLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *outcomeLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *outcomeLog) count(sub string) int { return strings.Count(l.String(), sub) }

// holdLastAccount holds FOR UPDATE, on the owner's connection, the row of the last administrator email
// resolves to (the resolver's own order, resolve_admin_by_email's ORDER BY created_at, tenant_id): a
// mint for it waits on its key-share lock and stalls. It returns the row's id and the release.
func (w *outcomeWorld) holdLastAccount(t *testing.T, email string) (uuid.UUID, func()) {
	t.Helper()
	ctx := context.Background()
	cands, err := w.data.GetAdminByEmail(ctx, email)
	if err != nil || len(cands) != adminauth.ResetWindow {
		t.Fatalf("PREMISE: %s resolves to %d account(s) (%v), want a full window", "the forced address", len(cands), err)
	}
	last := cands[len(cands)-1].ID
	tx, err := w.owner.Begin(ctx)
	if err != nil {
		t.Fatalf("begin the forcing transaction: %v", err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM admin_users WHERE id = $1 FOR UPDATE`, last); err != nil {
		t.Fatalf("lock the forced account: %v", err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			if err := tx.Rollback(context.Background()); err != nil {
				t.Errorf("release the forced account: %v", err)
			}
		})
	}
	t.Cleanup(release)
	return last, release
}

// stall starts a transaction on the owner's connection holding FOR UPDATE on what blocks the chosen
// write: a link's row blocks its withdrawal's UPDATE, a tenant's row blocks audit_log's foreign-key
// check (00005). It returns the release.
func (w *outcomeWorld) stall(t *testing.T, links, rows bool) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := w.owner.Begin(ctx)
	if err != nil {
		t.Fatalf("begin the stalling transaction: %v", err)
	}
	if links {
		w.mu.Lock()
		ids := make([]uuid.UUID, 0, len(w.minted))
		for _, g := range w.minted {
			ids = append(ids, g.Issued.Reset.ID)
		}
		w.mu.Unlock()
		if _, err := tx.Exec(ctx, `SELECT 1 FROM password_resets WHERE id = ANY($1) FOR UPDATE`, ids); err != nil {
			t.Fatalf("lock the links: %v", err)
		}
	}
	if rows {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id = ANY($1) FOR UPDATE`, w.tenants); err != nil {
			t.Fatalf("lock the businesses: %v", err)
		}
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			if err := tx.Rollback(context.Background()); err != nil {
				t.Errorf("release the stalling locks: %v", err)
			}
		})
	}
	t.Cleanup(release)
	return release
}

func (w *outcomeWorld) rows(t *testing.T) int {
	t.Helper()
	var n int
	if err := w.owner.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_log WHERE tenant_id = ANY($1) AND action = $2`, w.tenants, ActionAdminResetUndelivered).Scan(&n); err != nil {
		t.Fatalf("count the rows: %v", err)
	}
	return n
}

func (w *outcomeWorld) liveLinks(t *testing.T) int {
	t.Helper()
	var n int
	if err := w.owner.QueryRow(context.Background(),
		`SELECT count(*) FROM password_resets WHERE tenant_id = ANY($1) AND cancelled_at IS NULL AND used_at IS NULL`, w.tenants).Scan(&n); err != nil {
		t.Fatalf("count the live links: %v", err)
	}
	return n
}

func (w *outcomeWorld) request(t *testing.T) {
	t.Helper()
	requestReset(t, newBrowser(t, w.router), w.email)
}

func (w *outcomeWorld) finish(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := w.flow.Drain(ctx); err != nil {
		t.Fatalf("the outbox did not drain: %v", err)
	}
}

// The two ERROR lines of a write that is lost, and the WARN of one that is tried again.
const (
	lineWithdrawalLost = "withdrawing an undelivered link failed"
	lineIdentityLost   = "withdrawing an undelivered identity link failed"
	lineRowLost        = "audit write failed"
	lineWillRetry      = "is tried once more"
)

// TestResetOutcomeDB_AStalledWithdrawalLeavesTheRowItsOwnClock is the fallback half of T197's finding,
// with the shipped clocks: the link's row is locked, so the withdrawal cannot finish, and the outcome
// row, which that lock does not touch, is there WHEN THE RESPONSE RETURNS. Then the lock goes and the
// worker's second try withdraws the link. Before T197 the same setup gave 0 rows and a live link.
//
// MUTATION: the row on the withdrawal's context -> the row is not there at the response -> red.
func TestResetOutcomeDB_AStalledWithdrawalLeavesTheRowItsOwnClock(t *testing.T) {
	w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: refusingChannel{&recordingChannel{}}})
	var release func()
	w.afterMint = func([]adminauth.ResetGrant) { release = w.stall(t, true, false) }

	w.request(t)
	if n := w.rows(t); n != 1 {
		t.Errorf("%d row(s) when the response returned, want 1: the withdrawal's stall took the row's time", n)
	}
	if n := w.liveLinks(t); n != 1 {
		t.Fatalf("CONTROL: %d live link(s) while the lock is held, want 1: the withdrawal was not stalled", n)
	}
	release()
	w.finish(t)
	if n := w.liveLinks(t); n != 0 {
		t.Errorf("%d live link(s) after the second try, want 0: the owner cannot ask again for ResetTTL", n)
	}
	if n := w.rows(t); n != 1 {
		t.Errorf("%d row(s) at the end, want exactly 1", n)
	}
	if n := w.logged.count(lineWithdrawalLost) + w.logged.count(lineRowLost); n != 0 {
		t.Errorf("%d lost-write line(s), want none:\n%s", n, w.logged)
	}
}

// TestResetOutcomeDB_AStalledRowIsWrittenOnTheSecondTry is the other write: the audit INSERT is what
// waits, the link is withdrawn by the time the response returns, and the worker writes the one row.
//
// MUTATION: no second try (resetOutcomeTries 1) -> the row is lost -> red.
func TestResetOutcomeDB_AStalledRowIsWrittenOnTheSecondTry(t *testing.T) {
	w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: refusingChannel{&recordingChannel{}}})
	var release func()
	w.afterMint = func([]adminauth.ResetGrant) { release = w.stall(t, false, true) }

	w.request(t)
	if n := w.liveLinks(t); n != 0 {
		t.Errorf("%d live link(s) when the response returned, want 0: only the row was stalled", n)
	}
	if n := w.rows(t); n != 0 {
		t.Fatalf("CONTROL: %d row(s) while the lock is held, want 0: the row was not stalled", n)
	}
	release()
	w.finish(t)
	if n := w.rows(t); n != 1 {
		t.Errorf("%d row(s) after the second try, want exactly 1", n)
	}
}

// TestResetOutcomeDB_AFullWindowStalledAnswersInsideTheBudget is what the timing has to stay: a full
// adminauth.ResetWindow, both writes stalled, the shipped clocks. The response leaves about one
// resetFallbackBudget after the mint (before T197, with only the withdrawals stalled: 40.5 s for the
// whole request, 0 rows, 8 live links), and no write is lost for it: the worker finishes all eight once
// the database answers.
//
// The bound is on the time from the mint to the response and is 3 x the budget, far under what a
// clock per grant costs (8 s), because the test is about the shape, and the shared machine's load is
// not its subject. MUTATION: the budget per grant, or the second try on the request -> over it -> red.
func TestResetOutcomeDB_AFullWindowStalledAnswersInsideTheBudget(t *testing.T) {
	w := newOutcomeWorld(t, outcomeWorldOptions{n: adminauth.ResetWindow, channel: refusingChannel{&recordingChannel{}}})
	var release func()
	var mintedAt time.Time
	w.afterMint = func([]adminauth.ResetGrant) {
		release = w.stall(t, true, true)
		mintedAt = time.Now()
	}

	w.request(t)
	took := time.Since(mintedAt)
	t.Logf("a full window, every write stalled: answered %v after the mint (budget %v)", took, resetFallbackBudget)
	if ceiling := 3 * resetFallbackBudget; took > ceiling {
		t.Errorf("the response took %v after the mint, over %v: the stall is readable from the clock", took, ceiling)
	}
	release()
	w.finish(t)
	if n := w.rows(t); n != adminauth.ResetWindow {
		t.Errorf("%d row(s), want %d: the budget cost a record (§4.6)", n, adminauth.ResetWindow)
	}
	if n := w.liveLinks(t); n != 0 {
		t.Errorf("%d live link(s), want 0", n)
	}
	if n := w.logged.count(lineWithdrawalLost) + w.logged.count(lineRowLost); n != 0 {
		t.Errorf("%d lost-write line(s), want none:\n%s", n, w.logged)
	}
}

// TestResetOutcomeDB_TheWorkerGivesEachWriteItsOwnClock is recordWorkerOutcome's half: a failed send,
// the link's row locked. The row appears while the lock is held, and the lock is released only after
// that, so a row sharing the withdrawal's clock can never appear.
//
// MUTATION: the worker's row on the withdrawal's context -> no row while the lock is held -> red.
func TestResetOutcomeDB_TheWorkerGivesEachWriteItsOwnClock(t *testing.T) {
	w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: &recordingChannel{err: errSendFailed}})
	w.flow.clocks.grace = 300 * time.Millisecond
	var release func()
	w.afterMint = func([]adminauth.ResetGrant) { release = w.stall(t, true, false) }

	w.request(t)
	waitUntil(t, 20*time.Second, "the row while the withdrawal is stalled", func() bool { return w.rows(t) == 1 })
	release()
	w.finish(t)
	if n := w.rows(t); n != 1 {
		t.Errorf("%d row(s), want exactly 1", n)
	}
}

// TestResetOutcomeDB_BothTriesFailingStillFailClosed is the outcome that remains, on both paths: the
// lock never goes while the writes try. Each lost write says so at ERROR, with ids and no address, no
// row exists, the link stays live, and the owner's next request mints nothing -- the availability
// cost EM-7C's limit 8 counts, now only until the list of withdrawals owed makes it (T212; the later
// try is held off here, resetrecovery_db_test.go measures it). It also pins that a lost outcome costs
// two tries of each write and not more.
func TestResetOutcomeDB_BothTriesFailingStillFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		channel ResetChannel
	}{
		{"the request's fallback", refusingChannel{&recordingChannel{}}},
		{"the worker's outcome", &recordingChannel{err: errSendFailed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: tc.channel})
			w.flow.clocks = resetOutcomeClocks{fallbackBudget: 200 * time.Millisecond, fallbackStep: 100 * time.Millisecond, grace: 100 * time.Millisecond, retryPause: 50 * time.Millisecond,
				// The state before the list's later try (T212, resetrecovery_db_test.go).
				recoveryFirst: time.Hour, recoveryMaxPause: time.Hour, recoveryPass: time.Second}
			var release func()
			w.afterMint = func([]adminauth.ResetGrant) { release = w.stall(t, true, true) }

			w.request(t)
			waitUntil(t, 20*time.Second, "both lost-write lines", func() bool {
				return w.logged.count(lineWithdrawalLost) == 1 && w.logged.count(lineRowLost) == 1
			})
			release()
			if n := w.rows(t); n != 0 {
				t.Errorf("%d row(s), want 0", n)
			}
			if n := w.liveLinks(t); n != 1 {
				t.Errorf("%d live link(s), want 1: this is the case the limit counts", n)
			}
			if n := w.logged.count(lineWillRetry); n != 2 {
				t.Errorf("%d retry line(s), want one per write:\n%s", n, w.logged)
			}
			if strings.Contains(w.logged.String(), w.email) {
				t.Error("a line carries the address")
			}
			w.minted = nil
			w.afterMint = nil
			w.request(t)
			if w.minted != nil {
				t.Error("a new link while the undelivered one lives: the one-live-link rule moved")
			}
		})
	}
}

// TestResetOutcomeDB_ADroppedConnectionIsTriedOnceMore is the other way a database goes away: not slow
// but gone, every connection cut and refused. The first tries fail at once; the proxy comes back on
// the row's retry line, before the worker's pause has even begun; both writes then succeed.
//
// MUTATION: the dropped connection classified permanent -> no second try -> red.
func TestResetOutcomeDB_ADroppedConnectionIsTriedOnceMore(t *testing.T) {
	proxy := newFaultProxy(t)
	w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: refusingChannel{&recordingChannel{}}, proxy: proxy})
	w.afterMint = func([]adminauth.ResetGrant) { proxy.down() }
	w.flow.log = slog.New(hookedHandler{
		Handler: slog.NewTextHandler(w.logged, &slog.HandlerOptions{Level: slog.LevelDebug}),
		on: func(r slog.Record) {
			if strings.Contains(r.Message, lineWillRetry) && recordHas(r, "write", "row") {
				proxy.up()
			}
		},
	})

	w.request(t)
	w.finish(t)
	if n := w.rows(t); n != 1 {
		t.Errorf("%d row(s), want exactly 1:\n%s", n, w.logged)
	}
	if n := w.liveLinks(t); n != 0 {
		t.Errorf("%d live link(s), want 0:\n%s", n, w.logged)
	}
	if n := w.logged.count(lineWillRetry); n != 2 {
		t.Errorf("%d retry line(s), want 2, or the proxy never took the writes down:\n%s", n, w.logged)
	}
}

// TestResetOutcomeDB_ALostAnswerDoesNotDoubleAWrite is why the second try is safe. The proxy forwards
// a write's COMMIT, reads the server's answer, and cuts the connection instead of relaying it: the
// write HAPPENED and the caller sees an error, the one case where a retry could double. Measured for
// both writes: one row, one withdrawal, a success on the second try.
//
// MUTATION: the outcome row without its own id (audit.Event.ID) -> two rows -> red.
func TestResetOutcomeDB_ALostAnswerDoesNotDoubleAWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		skip int // COMMITs let through first: the withdrawal's comes before the row's
	}{
		{"the withdrawal's commit", 0},
		{"the row's commit", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxy := newFaultProxy(t)
			w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: refusingChannel{&recordingChannel{}}, proxy: proxy})
			w.flow.clocks.retryPause = 100 * time.Millisecond
			w.afterMint = func([]adminauth.ResetGrant) { proxy.loseCommitAnswer(tc.skip) }

			w.request(t)
			w.finish(t)
			if !proxy.lostAnswer() {
				t.Fatal("CONTROL: no answer was lost, so nothing was retried")
			}
			if n := w.rows(t); n != 1 {
				t.Errorf("%d row(s), want exactly 1: audit_log cannot take one back", n)
			}
			if n := w.liveLinks(t); n != 0 {
				t.Errorf("%d live link(s), want 0", n)
			}
			if n := w.logged.count(lineWillRetry); n != 1 {
				t.Errorf("%d retry line(s), want the one write's:\n%s", n, w.logged)
			}
			if n := w.logged.count(lineWithdrawalLost) + w.logged.count(lineRowLost); n != 0 {
				t.Errorf("%d lost-write line(s), want none:\n%s", n, w.logged)
			}
		})
	}
}

// awaitMint waits for request i to have minted (its afterMint) before the next one starts. The requests
// reach the stall together either way -- each waits in afterMint -- but they MINT one at a time: fired
// at once, sixteen full windows wait for this world's four connections, and since T236 (a) a mint that
// waits for a connection longer than adminauth.ResetMintLockWait stalls instead of minting (backlog
// T309), so a request with nothing minted would never arrive.
func awaitMint(t *testing.T, arrived <-chan struct{}, i int) {
	t.Helper()
	select {
	case <-arrived:
	case <-time.After(30 * time.Second):
		t.Fatalf("request %d minted nothing in 30 s", i)
	}
}

// TestResetOutcomeDB_AShortStallDoesNotOverflowTheRetryQueue is the regression an audit measured at a
// queue of 32: a short stall right after the mint, 16 requests of a full window each. Every budget
// runs out and sends its writes to the queue untried. All of them fit: not one write is lost, and once
// the database answers there are 128 rows and no live link.
//
// ONE STALL IS FORCED (T310's lens): the first request's last account -- last in the resolver's order, so
// no account of that request mints after it on a spent budget -- has its row held FOR UPDATE from before
// that request until it has returned from IssueForEmail, so that mint's key-share wait runs out and it
// stalls; every other account mints. The count is then exact: 127 links, one counted stall, one line
// naming it. Without the force no ordinary run stalls (T329), and a stall counter that counted nothing
// would stay green.
//
// MUTATION: resetRetryQueueSize 32 -> 33 rows, 95 live links -> red. The hook's stall count removed ->
// 0 stalls -> red. logStalledMint not called -> 0 lines -> red.
func TestResetOutcomeDB_AShortStallDoesNotOverflowTheRetryQueue(t *testing.T) {
	const requests = 16
	w := newOutcomeWorld(t, outcomeWorldOptions{n: adminauth.ResetWindow, addresses: requests, channel: refusingChannel{&recordingChannel{}}})
	// THE OPERATOR-TABLES LOCK, SHARED, FOR THE WHOLE TEST (T329, as the kept-rows test does): a Down walk's
	// ACCESS EXCLUSIVE on admin_users or tenants during the mints would stall a second account and make the
	// forced count read two.
	holdPanelTablesLock(t)
	forcedID, releaseForced := w.holdLastAccount(t, w.emails[0])
	arrived, stalled := make(chan struct{}), make(chan struct{})
	w.afterMint = func([]adminauth.ResetGrant) {
		arrived <- struct{}{}
		<-stalled
	}
	type form struct {
		b    *browser
		csrf string
	}
	forms := make([]form, requests)
	for i := range forms {
		b := newBrowser(t, w.router)
		forms[i] = form{b, csrfFrom(t, htmlOf(t, b.do(http.MethodGet, adminResetPath, nil)))}
	}
	var answered sync.WaitGroup
	took := make([]time.Duration, requests)
	var start time.Time
	begin := make(chan struct{})
	for i := range forms {
		answered.Add(1)
		go func(i int) {
			defer answered.Done()
			rec := forms[i].b.do(http.MethodPost, adminResetPath, url.Values{"csrf": {forms[i].csrf}, "email": {w.emails[i]}})
			<-begin
			took[i] = time.Since(start)
			if rec.Code != http.StatusOK {
				t.Errorf("request %d answered %d", i, rec.Code)
			}
		}(i)
		awaitMint(t, arrived, i)
		if i == 0 {
			// The forced request has returned from IssueForEmail (its afterMint ran): the stall is counted, the
			// row can go, and the owner connection is free for the stall below.
			releaseForced()
		}
	}
	release := w.stall(t, true, true)
	start = time.Now()
	close(begin)
	close(stalled)
	answered.Wait()
	slowest := slices.Max(took)
	t.Logf("%d requests of %d links, every write stalled: the slowest answered %v after the stall began", requests, adminauth.ResetWindow, slowest)
	if ceiling := 3 * resetFallbackBudget; slowest > ceiling {
		t.Errorf("the slowest request took %v, over %v", slowest, ceiling)
	}
	if n := w.logged.count(lineWithdrawalLost) + w.logged.count(lineRowLost); n != 0 {
		t.Errorf("%d write(s) lost when the requests answered, want none: the retry queue overflowed", n)
	}
	release()
	w.finish(t)
	// Every link that was minted, not requests x window: past its ResetMintLockWait a mint step stalls
	// if the pool is exhausted (T236 (a), backlog T309). Until T329 one that had to OPEN a connection, or
	// was merely slow to reach an idle one, stalled too (CI measured 125 of 128). A stall is not this
	// test's subject.
	total := w.mintedCount()
	t.Logf("%d of %d links minted", total, requests*adminauth.ResetWindow)
	if total < requests*adminauth.ResetWindow/2 {
		t.Fatalf("only %d of %d links minted: the queue under test was barely filled", total, requests*adminauth.ResetWindow)
	}
	// T310: the floor above is a premise, not the count. Every link not minted is a counted, logged stall.
	for _, p := range mintAccounting(requests*adminauth.ResetWindow, total, w.stalledCount(), w.logged.count(lineStalledMint)) {
		t.Error(p)
	}
	// The forced stall, and only it.
	if n := w.stalledCount(); n != 1 {
		t.Errorf("%d stalled account(s), want the one forced", n)
	}
	if n := w.logged.count(lineStalledMint); n != 1 || !strings.Contains(w.logged.String(), forcedID.String()) {
		t.Errorf("%d stall line(s), want one naming the forced account %s:\n%s", n, forcedID, w.logged)
	}
	if n := w.rows(t); n != total {
		t.Errorf("%d row(s), want %d", n, total)
	}
	if n := w.liveLinks(t); n != 0 {
		t.Errorf("%d live link(s), want 0", n)
	}
}

// TestResetOutcomeDB_AnUncertainSendCanLeaveASpendableLinkInTheOwnersBox measures what a lost outcome
// can leave. The channel took the link and answered an error, which is what a lost 250 looks like, and
// both writes then fail on both tries: one copy in the owner's box, one live link, no row, and the link
// SPENDS. It reaches only the owner's own inbox; what is missing is the trail. This is the limit counted
// in ADR 0022's T197 note, not a behaviour wanted: since T212 the list's later withdrawal closes it, so
// the window is until that try (held off here), or ResetTTL when the list is lost.
//
// ⚠️ It pays one shipped-cost bcrypt (the Consume), like TestPanelRecoveryDB_EndToEnd.
func TestResetOutcomeDB_AnUncertainSendCanLeaveASpendableLinkInTheOwnersBox(t *testing.T) {
	mail := &recordingChannel{err: errSendFailed}
	w := newOutcomeWorld(t, outcomeWorldOptions{n: 1, channel: mail})
	w.flow.clocks.grace = 100 * time.Millisecond
	w.flow.clocks.retryPause = 50 * time.Millisecond
	w.flow.clocks.recoveryFirst = time.Hour // the window before the list's later try (T212)
	var release func()
	w.afterMint = func([]adminauth.ResetGrant) { release = w.stall(t, true, true) }

	w.request(t)
	waitUntil(t, 20*time.Second, "both lost-write lines", func() bool {
		return w.logged.count(lineWithdrawalLost) == 1 && w.logged.count(lineRowLost) == 1
	})
	release()
	box := mail.all()
	if len(box) != 1 {
		t.Fatalf("%d copies handed to the channel, want 1", len(box))
	}
	if n := w.liveLinks(t); n != 1 {
		t.Errorf("%d live link(s), want 1", n)
	}
	if n := w.rows(t); n != 0 {
		t.Errorf("%d row(s), want 0", n)
	}
	u, err := url.Parse(box[0].Link)
	if err != nil {
		t.Fatal("the link does not parse")
	}
	if _, _, err := w.real.Consume(context.Background(), adminauth.ParseResetToken(u.Query().Get("t")), "the-owners-new-password"); err != nil {
		t.Errorf("Consume of the copy in the box: %v; the limit's sentence says it spends", err)
	}
}

// TestResetOutboxDB_AFullRetryQueueIsAccountedForAtTheDrain measures what the drain's budget does with
// a retry queue far larger than ResetDrainWriteReserve was sized for: the real ResetDrainGrace, the real
// Withdraw and the real recorder on a healthy database. The queue does not have to fit, and the log line
// is the measurement. What must hold is that nothing goes quiet: each write is done or has its ERROR,
// and a drain out of budget says how many it left.
func TestResetOutboxDB_AFullRetryQueueIsAccountedForAtTheDrain(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping (real Postgres required). Run `make test`.")
	}
	ctx := context.Background()
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(withSmallPool(dsn))})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatalf("audit.New: %v", err)
	}
	tenantID := uuid.New()
	if err := data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO tenants (id, name, vat_number, business_type, structure)
			VALUES ($1, 'Retry Queue Drain Ltd', $2, 'bar', 'single')`, tenantID, "VAT-"+tenantID.String())
		return e
	}); err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	real, err := adminauth.NewResets(data, adminTestConfig())
	if err != nil {
		t.Fatalf("adminauth.NewResets: %v", err)
	}
	logged := &outcomeLog{}
	resets := &realWithdrawals{fakeResets: &fakeResets{}, real: real}
	h, err := NewAdminReset(resets, refusingChannel{&recordingChannel{}}, trail, adminTestConfig(),
		slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatalf("NewAdminReset: %v", err)
	}
	total := resetRetryQueueSize
	gone := time.Now().Add(-time.Second)
	grants := grantsFor("queued@drain.example.test", total)
	for i := range grants {
		grants[i].Issued.Reset.TenantID = tenantID
		h.recordFallback(ctx, gone, grants[i], resetReasonBreaker)
	}
	if n := logged.count(lineWithdrawalLost) + logged.count(lineRowLost); n != 0 {
		t.Fatalf("CONTROL: %d write(s) lost before the drain, so the queue did not take them all", n)
	}
	dctx, cancel := context.WithTimeout(ctx, ResetDrainGrace)
	defer cancel()
	start := time.Now()
	drainErr := h.Drain(dctx)
	took := time.Since(start)
	select {
	case <-h.outbox.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the worker did not finish after the budget was spent")
	}
	var rows int
	if err := data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`,
			tenantID, ActionAdminResetUndelivered).Scan(&rows)
	}); err != nil {
		t.Fatalf("count: %v", err)
	}
	lostRows, lostWithdrawals := logged.count(lineRowLost), logged.count(lineWithdrawalLost)
	withdrawn := len(resets.withdrawals())
	t.Logf("a retry queue of %d, budget %v (write reserve %v): drain took %v (err %v); %d rows and %d withdrawals written, %d and %d lost with an ERROR",
		total, ResetDrainGrace, ResetDrainWriteReserve, took, drainErr, rows, withdrawn, lostRows, lostWithdrawals)
	// At least, not exactly: a write cut mid-COMMIT can both have happened and be logged as lost.
	if rows+lostRows < total {
		t.Errorf("%d rows + %d lost lines is under %d: a row went quiet", rows, lostRows, total)
	}
	if withdrawn+lostWithdrawals < total {
		t.Errorf("%d withdrawals + %d lost lines is under %d: a withdrawal went quiet", withdrawn, lostWithdrawals, total)
	}
	if rows > total {
		t.Errorf("%d rows, over %d", rows, total)
	}
	if said := logged.count("the drain ended with outcomes still waiting"); (drainErr != nil) != (said == 1) {
		t.Errorf("drain error %v, %d summary line(s): a drain out of budget says so, once, and only then", drainErr, said)
	}
}

// --- the per-identity link: a lock, and no row -------------------------------------------------

// identityStallHook is the real flag-on Resets, with the same pause between mint and writes.
type identityStallHook struct {
	panelResets
	afterMint func(adminauth.PersonResets)
	// down makes WithdrawIdentity answer what a database out of reach answers. applied does the real
	// withdrawal and THEN answers the same (T197's audit: a one-statement autocommit that took effect
	// though the client saw an error). Atomic: the worker reads them while a test flips them.
	down, applied atomic.Bool
}

func (h *identityStallHook) WithdrawIdentity(ctx context.Context, t adminauth.ResetToken) error {
	if h.down.Load() {
		return fmt.Errorf("adminauth: withdraw identity reset: %w", context.DeadlineExceeded)
	}
	if h.applied.Load() {
		if err := h.panelResets.WithdrawIdentity(ctx, t); err != nil {
			return err
		}
		return fmt.Errorf("adminauth: withdraw identity reset: %w", context.DeadlineExceeded)
	}
	return h.panelResets.WithdrawIdentity(ctx, t)
}

func (h *identityStallHook) IssueForPerson(ctx context.Context, email string) (adminauth.PersonResets, error) {
	p, err := h.panelResets.IssueForPerson(ctx, email)
	if err == nil && h.afterMint != nil && len(p.Grants) > 0 {
		h.afterMint(p)
	}
	return p, err
}

// identityStall locks the identity's live link row on a connection of its own.
func identityStall(t *testing.T, ident uuid.UUID) (release func()) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	tx, err := c.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM admin_identity_resets WHERE identity_id = $1 AND cancelled_at IS NULL FOR UPDATE`, ident); err != nil {
		t.Fatalf("lock the identity's link: %v", err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			if err := tx.Rollback(context.Background()); err != nil {
				t.Errorf("rollback: %v", err)
			}
			if err := c.Close(context.Background()); err != nil {
				t.Errorf("close: %v", err)
			}
		})
	}
	t.Cleanup(release)
	return release
}

// identityOutcomeHarness is identityResetHarness with this flow's channel swapped and a logger over a
// buffer, before the first request.
func identityOutcomeHarness(t *testing.T, ch ResetChannel) (*panelHarness, *pgx.Conn, uuid.UUID, *identityStallHook, *outcomeLog) {
	t.Helper()
	p, owner, ident, _ := identityResetHarness(t)
	logged := &outcomeLog{}
	hook := &identityStallHook{panelResets: p.reset.resets}
	p.reset.resets = hook
	p.reset.mail = ch
	p.reset.log = slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return p, owner, ident, hook, logged
}

func (p *panelHarness) askReset(t *testing.T, email string) {
	t.Helper()
	_, page := p.get(t, adminResetPath)
	if res, _ := p.post(t, adminResetPath, url.Values{"csrf": {csrfFrom(t, page)}, "email": {email}}); res.StatusCode != 200 {
		t.Fatalf("the request answered %d", res.StatusCode)
	}
}

func liveIdentityLinks(t *testing.T, owner *pgx.Conn, ident uuid.UUID) int {
	t.Helper()
	var n int
	if err := owner.QueryRow(context.Background(), `SELECT count(*) FROM admin_identity_resets WHERE identity_id = $1 AND cancelled_at IS NULL AND used_at IS NULL`, ident).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestPanelIdentityReset_AStalledWithdrawalIsTriedOnceMore: flag on, the deployed state
// (deploy/k8s/05-config.yaml). The fallback's one write stalls, the answer leaves inside the budget,
// the worker's second try withdraws the link, the person can ask again at once. No audit row on any
// path: the identity has no tenant (ADR 0031 §5.2), so the trail is the one log line.
//
// MUTATION: no second try (resetOutcomeTries 1) -> the link stays -> red.
func TestPanelIdentityReset_AStalledWithdrawalIsTriedOnceMore(t *testing.T) {
	mail := &recordingChannel{}
	p, owner, ident, hook, logged := identityOutcomeHarness(t, refusingChannel{mail})
	var release func()
	var mintedAt time.Time
	hook.afterMint = func(adminauth.PersonResets) {
		release = identityStall(t, ident)
		mintedAt = time.Now()
	}

	p.askReset(t, p.email)
	took := time.Since(mintedAt)
	t.Logf("one identity link, its withdrawal stalled: answered %v after the mint (step %v)", took, resetFallbackStep)
	if ceiling := 3 * resetFallbackBudget; took > ceiling {
		t.Errorf("the response took %v after the mint, over %v", took, ceiling)
	}
	if n := liveIdentityLinks(t, owner, ident); n != 1 {
		t.Fatalf("CONTROL: %d live link(s) while the lock is held, want 1", n)
	}
	release()
	waitUntil(t, 20*time.Second, "the second try's withdrawal", func() bool { return liveIdentityLinks(t, owner, ident) == 0 })

	hook.afterMint = nil
	p.reset.mail = mail
	p.askReset(t, p.email)
	waitUntil(t, 20*time.Second, "a fresh link delivered", func() bool { return len(mail.all()) == 1 })
	for _, a := range []string{ActionAdminResetUndelivered, ActionAdminResetRequested, ActionAdminResetLimited} {
		if n := p.auditCount(t, a); n != 0 {
			t.Errorf("%d %s row(s) for a per-identity link, want 0", n, a)
		}
	}
	if n := logged.count(lineIdentityLost); n != 0 {
		t.Errorf("%d lost-withdrawal line(s), want none:\n%s", n, logged)
	}
	if n := logged.count("panel recovery: identity link outcome"); n != 2 {
		t.Errorf("%d outcome line(s), want one per link, however many tries:\n%s", n, logged)
	}
}

// TestPanelIdentityReset_BothTriesFailingLockThePersonOut is T197's sharpest case, measured: both tries
// fail, the one ERROR line is written with ids only, and the person's next request is "kept" -- no
// link in ANY of their businesses until ResetTTL (M14-14's audit). The link is usually in no inbox;
// after an uncertain send it can be live and spendable in the owner's inbox
// (TestResetOutcomeDB_AnUncertainSendCanLeaveASpendableLinkInTheOwnersBox). Since T212 this is the
// state until the list of withdrawals owed makes the withdrawal (held off here;
// TestPanelIdentityReset_ALateWithdrawalUnlocksThePerson measures the end of it), and until ResetTTL
// only when the list is lost (full, closing, the process dead).
//
// THE FAILURE IS THE HOOK'S, NOT A LOCK'S: a lock made this test flaky. identity_withdraw_reset is one
// autocommitted statement, and with the lock released right after the ERROR line the link was found
// dead in 1 run of 34 (the other 33 stayed live; the likely cause, read and not measured, is the lock
// going before pgconn's asyncClose delivers its cancel). That is the safe direction, and the person is
// locked out when the statement never takes effect, which is what the hook answers.
func TestPanelIdentityReset_BothTriesFailingLockThePersonOut(t *testing.T) {
	mail := &recordingChannel{err: errSendFailed}
	p, owner, ident, hook, logged := identityOutcomeHarness(t, mail)
	p.reset.clocks.retryPause = 50 * time.Millisecond
	p.reset.clocks.recoveryFirst = time.Hour // the state before the list's later try (resetrecovery_db_test.go)
	hook.down.Store(true)

	p.askReset(t, p.email)
	waitUntil(t, 20*time.Second, "the lost-withdrawal line", func() bool { return logged.count(lineIdentityLost) == 1 })
	if n := liveIdentityLinks(t, owner, ident); n != 1 {
		t.Errorf("%d live link(s), want 1", n)
	}
	if strings.Contains(strings.ToLower(logged.String()), strings.ToLower(p.email)) {
		t.Error("a line carries the address")
	}
	mail.mu.Lock()
	mail.err = nil
	mail.mu.Unlock()
	before := len(mail.all())
	p.askReset(t, p.email)
	if logged.count("panel recovery: identity link kept") != 1 {
		t.Errorf("the next request was not kept:\n%s", logged)
	}
	p.drainReset(t)
	if n := len(mail.all()); n != before {
		t.Errorf("%d delivery attempt(s) after the lost withdrawal, want still %d", n, before)
	}
	if n := p.auditCount(t, ActionAdminResetUndelivered); n != 0 {
		t.Errorf("%d undelivered row(s) for a per-identity link, want 0", n)
	}
}

// --- the proxy ---------------------------------------------------------------------------------

// faultProxy sits between the pool and Postgres: down() cuts every connection and answers new ones by
// closing them, loseCommitAnswer lets a COMMIT reach the server and drops its answer.
type faultProxy struct {
	t      *testing.T
	ln     net.Listener
	target string

	mu     sync.Mutex
	isDown bool
	conns  map[net.Conn]struct{}
	armed  bool
	skip   int
	lost   bool
}

func newFaultProxy(t *testing.T) *faultProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &faultProxy{t: t, ln: ln, conns: map[net.Conn]struct{}{}}
	t.Cleanup(func() {
		if err := ln.Close(); err != nil {
			t.Errorf("close the proxy: %v", err)
		}
		p.closeAll()
	})
	return p
}

func (p *faultProxy) dsn(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the dsn: %v", err)
	}
	p.target = u.Host
	u.Host = p.ln.Addr().String()
	go p.serve()
	return u.String()
}

func (p *faultProxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		down := p.isDown
		p.mu.Unlock()
		if down {
			_ = c.Close()
			continue
		}
		s, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = c.Close()
			continue
		}
		p.mu.Lock()
		p.conns[c], p.conns[s] = struct{}{}, struct{}{}
		p.mu.Unlock()
		swallow := make(chan struct{})
		go p.toServer(c, s, swallow)
		go p.toClient(s, c, swallow)
	}
}

// toServer forwards the client's bytes, and marks the answer to an armed COMMIT as one to drop.
func (p *faultProxy) toServer(c, s net.Conn, swallow chan struct{}) {
	buf := make([]byte, 32*1024)
	for {
		n, err := c.Read(buf)
		if n > 0 {
			if p.commitToLose(buf[:n]) {
				close(swallow)
			}
			if _, werr := s.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			_ = s.Close()
			return
		}
	}
}

// toClient forwards the server's bytes until an answer is to be dropped: it reads that answer, so the
// COMMIT has certainly happened, and closes both ends without relaying it.
func (p *faultProxy) toClient(s, c net.Conn, swallow chan struct{}) {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.Read(buf)
		select {
		case <-swallow:
			_ = c.Close()
			_ = s.Close()
			return
		default:
		}
		if n > 0 {
			if _, werr := c.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if err != io.EOF {
				_ = s.Close()
			}
			_ = c.Close()
			return
		}
	}
}

func (p *faultProxy) commitToLose(b []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.armed || !bytes.Contains(bytes.ToLower(b), []byte("commit\x00")) {
		return false
	}
	if p.skip > 0 {
		p.skip--
		return false
	}
	p.armed, p.lost = false, true
	return true
}

func (p *faultProxy) down() {
	p.mu.Lock()
	p.isDown = true
	p.mu.Unlock()
	p.closeAll()
}

func (p *faultProxy) up() {
	p.mu.Lock()
	p.isDown = false
	p.mu.Unlock()
}

func (p *faultProxy) loseCommitAnswer(skip int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.armed, p.skip = true, skip
}

func (p *faultProxy) lostAnswer() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lost
}

func (p *faultProxy) closeAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		_ = c.Close()
		delete(p.conns, c)
	}
}

// hookedHandler is a slog.Handler that calls on for every record before handling it.
type hookedHandler struct {
	slog.Handler
	on func(slog.Record)
}

func (h hookedHandler) Handle(ctx context.Context, r slog.Record) error {
	h.on(r)
	return h.Handler.Handle(ctx, r)
}

func recordHas(r slog.Record, key, value string) bool {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == key && a.Value.String() == value {
			found = true
			return false
		}
		return true
	})
	return found
}

// TestMintAccounting_CatchesAMissingAccountTheFloorPasses is T310's CONTROL: the shapes a run can take,
// against the exact form and against the floor it tightens. A run where one account neither minted nor
// stalled (a silent skip) passed the floor (at least half minted) and is a finding now; so is a stall
// without its line. The shapes CI measured -- every link minted, or a few stalled and logged -- pass.
func TestMintAccounting_CatchesAMissingAccountTheFloorPasses(t *testing.T) {
	const want = 128
	floor := func(minted int) bool { return minted >= want/2 }
	for _, tc := range []struct {
		name                    string
		minted, stalled, logged int
		findings                int
	}{
		{"every link minted", 128, 0, 0, 0},
		{"three stalled, each logged (125 of 128 minted, as CI measured before T329)", 125, 3, 3, 0},
		{"the flood test's form: the lines are not read", 125, 3, -1, 0},
		{"one account silently missing", 125, 2, 2, 1},
		{"a stall without its line", 125, 3, 2, 1},
		{"half the window gone without a word", 64, 0, 0, 1},
		{"a stall counted twice", 125, 4, 4, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mintAccounting(want, tc.minted, tc.stalled, tc.logged)
			if len(got) != tc.findings {
				t.Errorf("mintAccounting(%d, %d, %d, %d) = %q, want %d finding(s)", want, tc.minted, tc.stalled, tc.logged, got, tc.findings)
			}
			if tc.findings > 0 && tc.minted+tc.stalled != want && !floor(tc.minted) {
				t.Errorf("PREMISE: %q is a case the old floor already refused; the CONTROL is for what it passed", tc.name)
			}
		})
	}
}

// lockRecorderTables are the tables a reset request's timed writes touch: the resolver and the mint read
// tenants and admin_users, the link is password_resets, the outcome row is audit_log (keyed to tenants).
var lockRecorderTables = []string{"tenants", "admin_users", "audit_log", "password_resets"}

// lockRecorderAppName is a test's name as an application_name (dbenv.AppName: printable ASCII, at most 63
// bytes), the one spelling internal/db's opAppName also gives its owner connections.
func lockRecorderAppName(t *testing.T) string {
	return dbenv.AppName(t.Name())
}

// lockRecorderKeep is how many rows the recorder keeps, the newest.
const lockRecorderKeep = 400

// lockRecorder samples, every 25 ms on its own owner connection, (1) every lock of this database that is
// WAITED FOR, of any type (relation, tuple, transactionid, advisory, ...), (2) the relation locks on
// lockRecorderTables held in a mode a reset write can queue behind (Share and stronger), and (3) for every
// pid a waiter is blocked by (pg_blocking_pids), that blocker's session -- whatever its own lock is. It is
// diagnosis only: the three CI reds of the reset family were read as a Down walk's ACCESS EXCLUSIVE on
// tenants and admin_users landing inside the request's 150 ms / 500 ms / 1 s budgets, but the lock's owner
// was never measured. The ring keeps CHANGES, not samples. Every row of a sample has a key: all it says but
// the transaction's age (pid, application name, lock and object, mode, granted, the sorted blocked_by,
// wait event, statement shape). A key that was not in the previous sample is written "+" with its age at
// that moment; a key of the previous sample that is not in this one is written "-" (key only). So a lock
// that stays unchanged is one "+" and, when it goes, one "-"; a waiter whose blockers, wait event or
// statement change is a "-" of the old key and a "+" of the new one in the same sample. That way 400 rows
// span the test, not its last seconds (dropped rows are counted). A prepared transaction's blocker shows
// as pid 0 in blocked_by (pg_blocking_pids' convention) and has no session to resolve. On a failed test
// the cleanup prints the ring.
type lockRecorder struct {
	conn    *pgx.Conn
	cancel  context.CancelFunc
	done    chan struct{}
	started time.Time
	// Written only by the sampling goroutine until done is closed.
	rows    []string
	next    int
	dropped int
	samples int
	errs    []string
	seen    map[string]bool
}

// startLockRecorder starts the recorder for w and registers its stop; ownerDSN is the owner's, so
// pg_stat_activity shows the other sessions' statements. A recorder that cannot connect is no reason to
// fail the test it would only describe: it says so and records nothing.
func startLockRecorder(t *testing.T, w *outcomeWorld, ownerDSN string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	conn, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		cancel()
		t.Logf("the lock recorder could not connect, nothing is recorded: %v", err)
		return
	}
	r := &lockRecorder{conn: conn, cancel: cancel, done: make(chan struct{}), started: time.Now(), seen: map[string]bool{}}
	go r.run(ctx)
	t.Cleanup(func() {
		r.cancel()
		<-r.done
		if err := r.conn.Close(context.Background()); err != nil {
			t.Logf("close the lock recorder: %v", err)
		}
		if !t.Failed() {
			return
		}
		t.Logf("LOCK RECORDER (%d sample(s) from %s to %s, %d minted, %d stalled; issued at %s):\n%s",
			r.samples, r.started.UTC().Format("15:04:05.000"), time.Now().UTC().Format("15:04:05.000"),
			w.mintedCount(), w.stalledCount(), w.issuedTimes(), r.dump())
	})
}

// lockRecorderLocks is (1) and (2) of lockRecorder: one row per lock, its object named by type.
const lockRecorderLocks = `
	SELECT coalesce(l.pid, 0), l.locktype,
	       CASE l.locktype
	            WHEN 'relation' THEN coalesce(c.relname::text, l.relation::text)
	            WHEN 'tuple' THEN coalesce(c.relname::text, l.relation::text) || ' (' || l.page || ',' || l.tuple || ')'
	            WHEN 'transactionid' THEN 'xid ' || l.transactionid::text
	            WHEN 'virtualxid' THEN 'vxid ' || l.virtualxid
	            WHEN 'advisory' THEN 'key ' || l.classid || '/' || l.objid || '/' || l.objsubid
	            WHEN 'object' THEN 'object ' || l.classid || '/' || l.objid || '/' || l.objsubid
	            ELSE coalesce(c.relname::text, '') END,
	       l.mode, l.granted, coalesce(pg_catalog.pg_blocking_pids(l.pid), '{}'),
	       coalesce(a.application_name, ''),
	       coalesce((extract(epoch FROM clock_timestamp() - a.xact_start) * 1000)::bigint, -1),
	       coalesce(a.wait_event_type, '') || '/' || coalesce(a.wait_event, ''), left(coalesce(a.query, ''), 200)
	  FROM pg_catalog.pg_locks l
	  LEFT JOIN pg_catalog.pg_class c ON c.oid = l.relation
	  LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid = l.pid
	 WHERE l.pid IS DISTINCT FROM pg_catalog.pg_backend_pid()
	   AND (l.database IS NULL OR l.database = 0
	        OR l.database = (SELECT oid FROM pg_catalog.pg_database WHERE datname = current_database()))
	   AND (l.locktype NOT IN ('transactionid', 'virtualxid') OR a.datname = current_database())
	   AND (NOT l.granted
	        OR (l.locktype = 'relation' AND c.relnamespace = 'public'::regnamespace AND c.relname::text = ANY ($1::text[])
	            AND l.mode IN ('AccessExclusiveLock', 'ExclusiveLock', 'ShareRowExclusiveLock', 'ShareLock')))
	 ORDER BY l.granted, l.pid`

// lockRecorderBlockers is (3) of lockRecorder: the sessions of the given pids.
const lockRecorderBlockers = `
	SELECT a.pid, coalesce(a.application_name, ''),
	       coalesce((extract(epoch FROM clock_timestamp() - a.xact_start) * 1000)::bigint, -1),
	       coalesce(a.state, ''), coalesce(a.wait_event_type, '') || '/' || coalesce(a.wait_event, ''),
	       left(coalesce(a.query, ''), 200)
	  FROM pg_catalog.pg_stat_activity a
	 WHERE a.pid = ANY ($1::int[])
	 ORDER BY a.pid`

func (r *lockRecorder) run(ctx context.Context) {
	defer close(r.done)
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		r.sample(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// sample reads one snapshot and keeps what changed since the last one: each row is keyed by what it says
// without its clock (the transaction's age), so a lock that stays is written once, when it appears.
func (r *lockRecorder) sample(ctx context.Context) {
	at := time.Now().UTC().Format("15:04:05.000")
	now := map[string]string{}
	blockers := map[int32]bool{}
	rows, err := r.conn.Query(ctx, lockRecorderLocks, lockRecorderTables)
	if err != nil {
		r.fail(ctx, err)
		return
	}
	for rows.Next() {
		var pid int32
		var locktype, object, mode, app, wait, query string
		var granted bool
		var blocking []int32
		var ageMs int64
		if err := rows.Scan(&pid, &locktype, &object, &mode, &granted, &blocking, &app, &ageMs, &wait, &query); err != nil {
			rows.Close()
			r.fail(ctx, err)
			return
		}
		slices.Sort(blocking)
		for _, b := range blocking {
			if b != 0 {
				blockers[b] = true
			}
		}
		key := fmt.Sprintf("lock pid=%d app=%q %s %s %s granted=%t blocked_by=%v wait=%s stmt=%s",
			pid, app, locktype, object, mode, granted, blocking, wait, lockRecorderStatement(query))
		now[key] = fmt.Sprintf("%s xact_age=%dms", key, ageMs)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		r.fail(ctx, err)
		return
	}
	if len(blockers) > 0 {
		pids := make([]int32, 0, len(blockers))
		for p := range blockers {
			pids = append(pids, p)
		}
		slices.Sort(pids)
		rows, err := r.conn.Query(ctx, lockRecorderBlockers, pids)
		if err != nil {
			r.fail(ctx, err)
			return
		}
		for rows.Next() {
			var pid int32
			var app, state, wait, query string
			var ageMs int64
			if err := rows.Scan(&pid, &app, &ageMs, &state, &wait, &query); err != nil {
				rows.Close()
				r.fail(ctx, err)
				return
			}
			key := fmt.Sprintf("blocker pid=%d app=%q state=%s wait=%s stmt=%s", pid, app, state, wait, lockRecorderStatement(query))
			now[key] = fmt.Sprintf("%s xact_age=%dms", key, ageMs)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			r.fail(ctx, err)
			return
		}
	}
	r.samples++
	var added, gone []string
	for key, line := range now {
		if !r.seen[key] {
			added = append(added, line)
		}
	}
	for key := range r.seen {
		if _, ok := now[key]; !ok {
			gone = append(gone, key)
		}
	}
	slices.Sort(added)
	slices.Sort(gone)
	for _, k := range gone {
		r.keep(at + " - " + k)
		delete(r.seen, k)
	}
	for _, line := range added {
		r.keep(at + " + " + line)
	}
	for key := range now {
		r.seen[key] = true
	}
}

// fail keeps the first few sampling errors; the one the stop itself causes is not one.
func (r *lockRecorder) fail(ctx context.Context, err error) {
	if ctx.Err() != nil || len(r.errs) >= 5 {
		return
	}
	r.errs = append(r.errs, err.Error())
}

func (r *lockRecorder) keep(line string) {
	if len(r.rows) < lockRecorderKeep {
		r.rows = append(r.rows, line)
		return
	}
	r.rows[r.next] = line
	r.next = (r.next + 1) % lockRecorderKeep
	r.dropped++
}

// dump is the ring oldest first, then the sampling errors. Called after done is closed.
func (r *lockRecorder) dump() string {
	var b strings.Builder
	if r.dropped > 0 {
		fmt.Fprintf(&b, "  (%d older row(s) dropped from the ring)\n", r.dropped)
	}
	if len(r.rows) == 0 {
		b.WriteString("  (no waited-for lock, and no strong lock on " + strings.Join(lockRecorderTables, ", ") + ", was seen)\n")
	}
	for i := range r.rows {
		b.WriteString("  " + r.rows[(r.next+i)%len(r.rows)] + "\n")
	}
	for _, e := range r.errs {
		b.WriteString("  sampling error: " + e + "\n")
	}
	return b.String()
}

// lockRecorderShapes are the statements whose text the recorder prints: the ones that take a strong table
// lock or a row lock. The text is masked first (lockRecorderMasked) and the shape is read on the masked
// text, so a comment cannot make a statement look like one. Any other statement is printed by its first
// keyword only: another session's text can carry values, and CLAUDE.md §7 keeps tokens, addresses,
// digests and passwords out of every log. A leading sqlc name comment is printed as the query's name.
var (
	lockRecorderShapes  = regexp.MustCompile(`(?is)^(LOCK|ALTER|DROP|CREATE)\b|^SELECT\b.*\bFOR\s+(NO\s+KEY\s+UPDATE|UPDATE|KEY\s+SHARE|SHARE)\b`)
	lockRecorderKeyword = regexp.MustCompile(`^[A-Za-z]+`)
	lockRecorderSqlc    = regexp.MustCompile(`^\s*--\s*name:\s*([A-Za-z0-9_]+)`)
)

// lockRecorderIdent reports whether c continues an identifier (or a $n parameter): a digit after it is
// part of a name, not a number.
func lockRecorderIdent(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// lockRecorderMasked is query with every value and comment replaced by a placeholder, read left to right
// so that a marker inside one (a quote in a comment, "--" in a literal) is not taken for another:
//   - a literal, plain or E-string (its backslash escapes read), to '?' -- an unterminated one to the end;
//   - a dollar-quoted body, from its opening tag (empty, or any letters, digits, _ and non-ASCII, not
//     starting with a digit) to the END of the text, $…$ -- over-masking is fine, a body is never printed.
//     A tag right after an identifier character is not one ($1$tag$ is read as $1 and plain text): in
//     PostgreSQL 16/17 that text is a syntax error, so a statement spelled so never ran and holds or
//     waits on no lock of its own;
//   - a "quoted identifier" passes through (a name, not a value; "" is its escaped quote), so a ' inside
//     it opens no literal -- an unterminated one masks to the end. The named cost: a name that is itself
//     a personal value prints as it is (CREATE ROLE "a@b.example" would show the address); none here does
//     (git grep, 2026-12-28: no ROLE, TABLE, COLUMN or USER before a quoted name holding '@', .sql or .go);
//   - a -- comment to the end of its line, --…;
//   - a /* */ comment with its nested ones counted, /*…*/ -- an unterminated one to the end;
//   - a number not inside a name (123, 1.5e10, 0x1F), ? -- a $1 parameter stays.
func lockRecorderMasked(q string) string {
	var b strings.Builder
	for i := 0; i < len(q); {
		c := q[i]
		prevIdent := i > 0 && lockRecorderIdent(q[i-1])
		switch {
		case c == '\'' || ((c == 'E' || c == 'e') && !prevIdent && i+1 < len(q) && q[i+1] == '\''):
			escapes := c != '\''
			if escapes {
				i++
			}
			for i++; i < len(q); i++ {
				if escapes && q[i] == '\\' {
					i++
					continue
				}
				if q[i] == '\'' {
					if i+1 < len(q) && q[i+1] == '\'' {
						i++
						continue
					}
					i++
					break
				}
			}
			b.WriteString("'?'")
		case c == '"':
			// A quoted identifier (U&"..." too: its U& is plain text before it) is a name, not a value: it
			// passes through, "" read as an escaped quote, so a ' inside it opens no literal. An unterminated
			// one is masked to the end.
			j := i + 1
			for j < len(q) {
				if q[j] == '"' {
					if j+1 < len(q) && q[j+1] == '"' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= len(q) {
				b.WriteString(`"?"`)
				return b.String()
			}
			b.WriteString(q[i : j+1])
			i = j + 1
		case c == '$' && !prevIdent && lockRecorderDollarTag(q[i+1:]):
			b.WriteString("$…$")
			return b.String()
		case c == '-' && i+1 < len(q) && q[i+1] == '-':
			for i < len(q) && q[i] != '\n' {
				i++
			}
			b.WriteString("--…")
		case c == '/' && i+1 < len(q) && q[i+1] == '*':
			depth := 0
			for i < len(q) {
				if i+1 < len(q) && q[i] == '/' && q[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if i+1 < len(q) && q[i] == '*' && q[i+1] == '/' {
					depth--
					i += 2
					if depth == 0 {
						break
					}
					continue
				}
				i++
			}
			b.WriteString("/*…*/")
		case '0' <= c && c <= '9' && !prevIdent:
			for i < len(q) && (lockRecorderIdent(q[i]) || q[i] == '.') {
				i++
			}
			b.WriteString("?")
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// lockRecorderDollarTag reports whether rest (what follows a $) completes a dollar-quote's opening tag.
func lockRecorderDollarTag(rest string) bool {
	for j := 0; j < len(rest); j++ {
		c := rest[j]
		switch {
		case c == '$':
			return true
		case c == '_' || c >= 0x80 || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z'):
		case '0' <= c && c <= '9' && j > 0:
		default:
			return false
		}
	}
	return false
}

// lockRecorderStatement is what the recorder prints of a statement's text (lockRecorderShapes).
func lockRecorderStatement(query string) string {
	name := ""
	if n := lockRecorderSqlc.FindStringSubmatch(query); n != nil {
		name = "[" + n[1] + "] "
	}
	q := lockRecorderMasked(strings.TrimSpace(query))
	for {
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(q, "--…"), "/*…*/"))
		if rest == q {
			break
		}
		q = rest
	}
	switch {
	case q == "":
		return name + "-"
	case lockRecorderShapes.MatchString(q):
		return name + strconv.Quote(q)
	}
	if kw := lockRecorderKeyword.FindString(q); kw != "" {
		return name + strings.ToUpper(kw) + " ..."
	}
	return name + "(other)"
}

// TestLockRecorderStatement_PrintsOnlyTheLockShapes keeps the recorder's text rule: a lock-taking
// statement is printed with its literals and comments masked, any other only by its first keyword.
func TestLockRecorderStatement_PrintsOnlyTheLockShapes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"LOCK TABLE public.zz_t IN ACCESS EXCLUSIVE MODE NOWAIT", `"LOCK TABLE public.zz_t IN ACCESS EXCLUSIVE MODE NOWAIT"`},
		{"  alter table zz_t drop constraint x", `"alter table zz_t drop constraint x"`},
		{"SELECT 1 FROM zz_t WHERE email = 'a@b.example' FOR UPDATE", `"SELECT ? FROM zz_t WHERE email = '?' FOR UPDATE"`},
		{"CREATE FUNCTION f() RETURNS int AS $f$ SELECT 'x' $f$ LANGUAGE sql", `"CREATE FUNCTION f() RETURNS int AS $…$"`},
		{"-- name: GetAdminByEmail :many\nSELECT id FROM zz_t WHERE email = $1", `[GetAdminByEmail] SELECT ...`},
		{"/* x */ LOCK TABLE zz_t IN SHARE MODE", `"LOCK TABLE zz_t IN SHARE MODE"`},
		// E'' escapes: a backslash-escaped quote does not end the literal.
		{`SELECT 1 FROM zz_t WHERE a = E'it\'s a@b.example' FOR UPDATE`, `"SELECT ? FROM zz_t WHERE a = '?' FOR UPDATE"`},
		{`LOCK TABLE zz_t IN SHARE MODE; SELECT e'a\\' , 'a@b.example'`, `"LOCK TABLE zz_t IN SHARE MODE; SELECT '?' , '?'"`},
		// Comments in the middle and at the end, terminated or not.
		{"LOCK TABLE zz_t IN SHARE MODE -- a@b.example\n", `"LOCK TABLE zz_t IN SHARE MODE --…"`},
		{"ALTER TABLE zz_t /* a@b.example */ DROP CONSTRAINT x", `"ALTER TABLE zz_t /*…*/ DROP CONSTRAINT x"`},
		{"ALTER TABLE zz_t -- a@b.example\nDROP CONSTRAINT x", "\"ALTER TABLE zz_t --…\\nDROP CONSTRAINT x\""},
		{"LOCK TABLE zz_t /* a@b.example", `"LOCK TABLE zz_t /*…*/"`},
		{"/* a@b.example */ -- b@c.example\n LOCK TABLE zz_t", `"LOCK TABLE zz_t"`},
		// A quote inside a comment, and a comment marker inside a literal.
		{"LOCK TABLE zz_t /* it's a@b.example */ IN SHARE MODE", `"LOCK TABLE zz_t /*…*/ IN SHARE MODE"`},
		{"SELECT 1 FROM zz_t WHERE a = 'x -- a@b.example' FOR UPDATE", `"SELECT ? FROM zz_t WHERE a = '?' FOR UPDATE"`},
		// Dollar tags with digits and non-ASCII letters mask to the end of the text.
		{"CREATE FUNCTION f() RETURNS int AS $f1$ SELECT 'a@b.example' $f1$ LANGUAGE sql", `"CREATE FUNCTION f() RETURNS int AS $…$"`},
		{"CREATE FUNCTION f() RETURNS int AS $é$ SELECT 'a@b.example' $é$ LANGUAGE sql", `"CREATE FUNCTION f() RETURNS int AS $…$"`},
		{"CREATE FUNCTION f() RETURNS int AS $$ a@b.example $$", `"CREATE FUNCTION f() RETURNS int AS $…$"`},
		// Nested block comments: the inner */ does not end the outer one.
		{"ALTER TABLE zz_t /* a /* b */ a@b.example */ DROP CONSTRAINT x", `"ALTER TABLE zz_t /*…*/ DROP CONSTRAINT x"`},
		{"LOCK TABLE zz_t /* a /* b */ a@b.example", `"LOCK TABLE zz_t /*…*/"`},
		// Numbers are values; digits inside a name and $n parameters are not.
		{"SELECT id FROM zz_t1 WHERE pin = 739104 AND f = 1.5e10 AND h = 0x1F AND p = $2 FOR SHARE", `"SELECT id FROM zz_t1 WHERE pin = ? AND f = ? AND h = ? AND p = $2 FOR SHARE"`},
		// A ' inside a quoted identifier opens no literal, so the real literal after it is masked.
		{`LOCK TABLE "we'ird" IN SHARE MODE; SELECT 's@x'`, `"LOCK TABLE \"we'ird\" IN SHARE MODE; SELECT '?'"`},
		{`SELECT 1 FROM t WHERE "a'" = 'secret@x' AND "b'" = 1 FOR UPDATE`, `"SELECT ? FROM t WHERE \"a'\" = '?' AND \"b'\" = ? FOR UPDATE"`},
		{`LOCK TABLE U&"d\0061t""a'" IN SHARE MODE; SELECT 's@x'`, `"LOCK TABLE U&\"d\\0061t\"\"a'\" IN SHARE MODE; SELECT '?'"`},
		{`LOCK TABLE "unterminated 's@x'`, `"LOCK TABLE \"?\""`},
		// A comment cannot make a statement a lock shape.
		{"SELECT a FROM zz_t -- FOR UPDATE a@b.example", `SELECT ...`},
		{"INSERT INTO zz_t (email) VALUES ('a@b.example')", `INSERT ...`},
		{"UPDATE zz_t SET cancelled_at = now() WHERE token_hash = 'abc'", `UPDATE ...`},
		{"SELECT email FROM zz_t WHERE email = 'a@b.example'", `SELECT ...`},
		{"<insufficient privilege>", `(other)`},
		{"", `-`},
	} {
		got := lockRecorderStatement(tc.in)
		if got != tc.want {
			t.Errorf("lockRecorderStatement(%q) = %s, want %s", tc.in, got, tc.want)
		}
		if strings.Contains(got, "@") || strings.Contains(got, "abc") || strings.Contains(got, "secret") ||
			strings.Contains(got, "739104") || strings.Contains(got, "1.5e10") {
			t.Errorf("lockRecorderStatement(%q) prints a value: %s", tc.in, got)
		}
	}
}
