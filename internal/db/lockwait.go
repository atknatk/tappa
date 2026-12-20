package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// BoundLockWaits gives every later lock wait of tx a lock_timeout of d, rounded up to a whole
// millisecond -- LOCAL, so it ends with the transaction and never reaches the pooled connection's
// next user (set_config's third argument, BoundStatements' rule). A wait past it is SQLSTATE 55P03
// and the transaction is aborted: nothing it wrote commits (LockWaitExpired).
//
// IT BOUNDS EACH WAIT, NOT THE STATEMENT OR THE TRANSACTION: a statement that waits for two locks may
// wait d for each, and the bound stays until it is set again. A caller with one budget therefore sets
// it again before every statement that can wait, with the time left divided by how many waits that
// statement can make (internal/adminauth's lockWaitFor; a security review measured the first version,
// set once per transaction, spending a 150 ms budget twice).
//
// d must be at least a millisecond: lock_timeout 0 is not "do not wait", it is "wait forever".
func BoundLockWaits(ctx context.Context, tx pgx.Tx, d time.Duration) error {
	if d < time.Millisecond {
		return fmt.Errorf("db: a lock wait bound must be at least 1ms, not %v", d)
	}
	ms := (d + time.Millisecond - 1) / time.Millisecond
	if _, err := tx.Exec(ctx, "SELECT set_config('lock_timeout', $1, true)", strconv.FormatInt(int64(ms), 10)); err != nil {
		return fmt.Errorf("db: bound lock waits: %w", quietErr(err))
	}
	return nil
}

// LockWaitExpired reports whether err is a lock wait that ran out of its lock_timeout (SQLSTATE
// 55P03, lock_not_available): the statement waited for a lock another session held and gave up. The
// transaction it ran in is aborted, so nothing it wrote commits. Transient counts it too (a later try
// can succeed); this names the one case where the caller already knows nothing was written.
func LockWaitExpired(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "55P03"
}

// BoundAcquireWait bounds the wait for a pool connection of what runs under the returned context to d
// -- BoundLockWaits' rule for the other wait a request cannot see the end of (internal/adminauth's mint
// steps, backlog T236 (a)) -- and nothing else: once a connection is handed over (the pool's
// PrepareConn, connectionHandedOver) the bound is disarmed, and BEGIN, every statement and the COMMIT
// run under ctx's own deadline exactly as they would without it. So a cut transaction never began:
// nothing it would have written exists, there is no COMMIT whose answer could be lost (backlog T169),
// and the caller knows it from cut without reading the error. d is at least a millisecond, as for
// BoundLockWaits, so a free connection is still taken.
//
// 🔴 WHY ONLY THE ACQUIRE AND NOT THE WHOLE TRANSACTION: a deadline over the statements cuts healthy
// work on a slow machine, not just waits -- measured on this repository's tests (load average ~258):
// one uncontended mint took longer than the mint's deadline and was refused, four existing tests went
// red. A wait for a connection is never progress; a slow statement may be.
//
// 🔴 AND A BOUND THAT RAN OUT CUTS ONLY WHILE THE POOL IS EXHAUSTED (backlog T329): every one of its
// connections handed out to somebody (exhausted). Until then the acquire is not waiting for a
// connection -- it is getting to the pool on a busy CPU, dialling the connection the pool has room for,
// or pinging an idle one -- which is progress, like a slow statement; the guard looks again every
// acquireRecheck and cuts the first time the pool is full. The first version cut on the clock alone:
// past the reset budget a step had a millisecond for all of that, and under CI's load (-race, many
// packages on one Postgres) healthy mints on an idle four-connection pool stalled -- a full window
// minted 6 or 7 of 8 links with no lock and no wait anywhere, and the request said nothing (runs
// 50552842550, 50557059732, 50540622840). A starved pool still cuts as before.
//
// cut reports, after the work, whether the bound ran out first, and releases the context: call it
// once, after the last use of the context.
func BoundAcquireWait(ctx context.Context, d time.Duration) (context.Context, func() (cut bool)) {
	if d < time.Millisecond {
		d = time.Millisecond
	}
	ctx, cancel := context.WithCancelCause(ctx)
	g := &acquireGuard{ctx: ctx, cancel: cancel}
	g.mu.Lock()
	g.timer = time.AfterFunc(d, g.ranOut)
	g.mu.Unlock()
	return context.WithValue(ctx, acquireGuardKey{}, g), func() bool {
		g.mu.Lock()
		g.state.CompareAndSwap(acquireWaiting, acquireReleased)
		g.timer.Stop()
		g.mu.Unlock()
		cut := g.state.Load() == acquireCut
		cancel(nil)
		return cut
	}
}

// acquireRecheck is how often a bound that ran out looks at the pool again while it is not exhausted.
// A millisecond, the bound's own floor: a pool that fills is cut within about that, so a starved pool
// costs a stalled step what it cost before (internal/handler's floor holds a stalled full window).
const acquireRecheck = time.Millisecond

var errAcquireWait = errors.New("db: waited too long for a pool connection")

type acquireGuardKey struct{}

// acquireGuard is BoundAcquireWait's state: waiting until the bound runs out with the pool exhausted, or
// a connection is handed over, or the caller releases it -- only the first of the three counts.
type acquireGuard struct {
	// ctx is the guarded context (before the guard's value is added): once it is done -- the caller's
	// deadline, its cancellation, or this guard's own cut -- no acquire under it can still be waiting,
	// so ranOut stops looking.
	ctx    context.Context
	cancel context.CancelCauseFunc
	// watched is the pool the guarded context acquires from, set by quietPool before each call; nil
	// until the work reaches the pool, and then nothing can be waiting for one of its connections. (Not
	// named pool: TestPoolStatements_GoThroughQuiet reads every `.pool` as the customer pool's field.)
	watched atomic.Pointer[pgxpool.Pool]
	mu      sync.Mutex // guards timer: ranOut re-arms it, the release stops it
	timer   *time.Timer
	state   atomic.Int32
}

const (
	acquireWaiting int32 = iota
	acquireCut
	acquireDone
	acquireReleased
)

// ranOut is the bound's timer: it cuts if the pool is exhausted, and otherwise looks again after
// acquireRecheck (BoundAcquireWait's T329 paragraph). A done context ends the loop: the acquire under it
// has already failed or will, and reading the pool's Stat every millisecond until the caller releases
// the guard would be work for nothing.
func (g *acquireGuard) ranOut() {
	if g.state.Load() != acquireWaiting || g.ctx.Err() != nil {
		return
	}
	if p := g.watched.Load(); p == nil || !exhausted(p) {
		g.mu.Lock()
		if g.state.Load() == acquireWaiting {
			g.timer.Reset(acquireRecheck)
		}
		g.mu.Unlock()
		return
	}
	if g.state.CompareAndSwap(acquireWaiting, acquireCut) {
		g.cancel(errAcquireWait)
	}
}

// exhausted reports whether every connection p may have is handed out. Only then can an acquire be
// waiting for one: puddle's semaphore, which an acquire blocks on, is held by handed-out connections
// and by connections being opened, never by idle ones -- and a connection being opened for THIS acquire
// leaves the count one short, so a dial is never cut. One being opened for another acquire may hide a
// real wait until it is handed over; the next look sees it. One shape is cut that is not a wait (stated,
// not fixed): from the moment the pool hands THIS acquire its connection until PrepareConn -- pgxpool's
// expiry check and, for a connection idle over a second, its liveness ping -- that connection counts as
// handed out, so in a pool whose every other connection is handed out a look landing then cuts. That
// pool is one connection short of the wait the bound is for.
func exhausted(p *pgxpool.Pool) bool {
	s := p.Stat()
	return s.AcquiredConns() >= s.MaxConns()
}

// watchAcquire names the pool a guarded context is about to acquire from (quietPool's calls).
func watchAcquire(ctx context.Context, p *pgxpool.Pool) {
	if g, ok := ctx.Value(acquireGuardKey{}).(*acquireGuard); ok {
		g.watched.Store(p)
	}
}

// connectionHandedOver is the pool's PrepareConn: the last step of an acquire, after the pool's own
// liveness ping. It disarms a BoundAcquireWait bound on ctx, or refuses the connection if the bound
// ran out first (the connection goes back, it is not destroyed). A context without a bound passes.
//
// THE REFUSAL IS A FIXED ERROR, NOT context.Cause(ctx): the timer marks the guard cut BEFORE it cancels
// the context, and an acquire that lands between the two would read a nil cause and pass -- a
// transaction begun under a bound that cut later reports as run out (third-eye review, measured).
// Whatever the context's state, a guard marked cut refuses.
func connectionHandedOver(ctx context.Context, _ *pgx.Conn) (bool, error) {
	g, ok := ctx.Value(acquireGuardKey{}).(*acquireGuard)
	if !ok {
		return true, nil
	}
	g.state.CompareAndSwap(acquireWaiting, acquireDone)
	if g.state.Load() == acquireCut {
		return true, errAcquireWait
	}
	return true, nil
}
