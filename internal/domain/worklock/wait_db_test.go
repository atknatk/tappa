package worklock_test

// wait_db_test.go -- M17-31's "beklemez" (ADR 0053 §2.4; docs/plan/m17-ik.md M17-31, the acceptance line "Beklemez"):
// while a locker holds a unit's EXCLUSIVE key, the tap path commits without a 55P03 and without waiting on the key, and
// a stopped writer that waits on the same key really waits (its NOT granted ShareLock row in pg_locks) and writes once
// the key is let go. "Without waiting" is proven by mechanism, not by a shared runner's clock: the tap returns while
// the locker's key is still granted (pg_locks, read right after the tap -- a tap that waited on the key could only have
// returned after the key was let go), and no NOT granted lock behind the locker or the waiter is seen while it runs.
// The card's four cases:
//
//	(1) nfc, qr and qr_live taps through checkin.Service.Record -- TestWorklockDB_ATapWaitsOnNoUnitKeyOnAnyChannel;
//	(2) a person's tap while a manual correction of that person waits on the unit key -- already measured by
//	    internal/domain/manual's TestManualRecord_RetriesACorrectionThatWaitedOnTheUnitKey (race_db_test.go), not
//	    repeated here;
//	(3) a tap and an activation of the person a Staff.Move waits for -- TestWorklockDB_ATapAndAnActivationGoThroughWhileAMoveWaits;
//	(4) an ok tap (the feed counter) and a holding peer's tap at this site (the holding gate and the site's counter)
//	    while an approval waits -- TestWorklockDB_AFeedTapAndAHoldingTapGoThroughWhileAnApprovalWaits.
//
// Hold bounds a writer's wait at 5 s (ErrUnitBusy after it), so each waiting case lets the key go well inside it; a
// waiter that answers ErrUnitBusy here means the taps between its wait and the release took too long. NAMED RESIDUAL
// (cases (3) and (4)): that 5 s is the product's bound, not the test's, so a runner slow enough to spend it on the
// taps in between can still fail them -- stillWaiting may report it first ("the waiters on the unit key are []"),
// before settle's ErrUnitBusy. The taps' own proof does not lean on the clock. Two more clocks remain, both named:
// awaitWaiter gives a writer 4 s to start waiting on the key (a very slow runner fails there, "never waited"), and the
// qr_live request's token lives 20 s (tapper.live) -- past it a tap is still recorded and only its verdict turns flag
// (sys:live-qr-expired); case (1) reads no qr_live verdict, so that changes no outcome here.
//
// Real Postgres, own tenants; the holding and its memberships (owner-written, ADR 0027 §1) are removed at the end.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/checkin"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/test/fixtures"
)

// tapHold is the locker's hold, armed afresh for each measured tap: the locker lets the unit key go on its own tapHold
// after it was armed, so a tap that waited on the key would return only then -- with the key no longer held -- instead
// of hanging the test. A tap's time bound is derived from the hold (tapHold/2): it says only that the tap did not ride
// the release. The proof is the key still held when the tap returns (holds) and the pg_locks watcher (measure). Cases
// (3) and (4) keep one more bound, the product's: their waiting writer gives up after Hold's 5 s (settle's ErrUnitBusy).
const tapHold = 20 * time.Second

// waitCfg is the tap path's configuration (the switches the checkin and invite services read). The business-day switch
// stays off: a tap's direction is not what these tests measure.
func waitCfg() *config.Config {
	return &config.Config{
		Env: config.EnvDev, BaseURL: "http://localhost:8080", DatabaseURL: config.NewDSN(os.Getenv("DATABASE_URL")),
		SessionHMACKey: config.NewKey([]byte("SSSSSSSSSSSSSSSSSSSSSSSSSSSSSSSS")), InviteHMACKey: config.NewKey([]byte("IIIIIIIIIIIIIIIIIIIIIIIIIIIIIIII")),
		TagKEK: config.NewKey(make([]byte, 32)), RetentionYears: 2, GPSRadiusMeters: 150, Debounce: 60 * time.Second, Freshness: 180 * time.Second,
	}
}

// tapper is the real tap path on the world's pool (tappa_app): checkin.Service.Record, the venue on 203.0.113.0/24.
type tapper struct {
	w   *wlWorld
	svc *checkin.Service
	ip  netip.Addr
}

func newTapper(w *wlWorld) *tapper {
	w.t.Helper()
	svc, err := checkin.New(w.data, w.trail, waitCfg(), slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	w.exec(`UPDATE locations SET static_ips = '{203.0.113.0/24}' WHERE tenant_id = $1 AND id = $2`, w.tenant, w.venue)
	return &tapper{w: w, svc: svc, ip: netip.MustParseAddr("203.0.113.7")}
}

// plaque mounts an active plaque of tenantID on wall, its counter at 100 (through the product's statements).
func (p *tapper) plaque(tenantID, wall uuid.UUID) string {
	p.w.t.Helper()
	b, key := make([]byte, 7), make([]byte, 44)
	if _, err := rand.Read(b); err != nil {
		p.w.t.Fatal(err)
	}
	if _, err := rand.Read(key); err != nil {
		p.w.t.Fatal(err)
	}
	uid := strings.ToUpper(hex.EncodeToString(b))
	if err := fixtures.LoadPlaque(p.w.ctx, p.w.owner, fixtures.Plaque{UID: uid, TenantID: tenantID, Wall: wall, Key: key, LastCtr: 100}); err != nil {
		p.w.t.Fatalf("plaque: %v", err)
	}
	return uid
}

// screen stands a live QR screen at the venue (born waiting for its pairing code; a tap reads only its revocation and
// its venue's state).
func (p *tapper) screen() uuid.UUID {
	p.w.t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		p.w.t.Fatal(err)
	}
	var id uuid.UUID
	if err := p.w.owner.QueryRow(p.w.ctx, `INSERT INTO live_qr_displays (tenant_id, location_id, pairing_code_hash, pairing_expires_at)
	                                      VALUES ($1, $2, $3, now() + interval '5 minutes') RETURNING id`, p.w.tenant, p.w.venue, hex.EncodeToString(b)).Scan(&id); err != nil {
		p.w.t.Fatalf("screen: %v", err)
	}
	return id
}

func (p *tapper) nfc(session, person uuid.UUID, uid string, plaqueTenant uuid.UUID) checkin.Request {
	return checkin.Request{SessionTenantID: session, EmployeeID: person, TagUID: uid, Ctr: 101, Channel: tap.ChannelNFC,
		CMACVerified: true, TagTenantID: plaqueTenant, SourceIP: p.ip, Client: tap.ClientBrowser}
}

func (p *tapper) qr(person uuid.UUID, uid string) checkin.Request {
	return checkin.Request{SessionTenantID: p.w.tenant, EmployeeID: person, TagUID: uid, Channel: tap.ChannelQR,
		TagTenantID: p.w.tenant, SourceIP: p.ip, Client: tap.ClientBrowser}
}

func (p *tapper) live(person, screen uuid.UUID) checkin.Request {
	return checkin.Request{SessionTenantID: p.w.tenant, EmployeeID: person, Channel: tap.ChannelQRLive, DisplayID: screen,
		TokenVerified: true, TokenExpiresAt: time.Now().Add(20 * time.Second), TagTenantID: p.w.tenant, SourceIP: p.ip,
		Client: tap.ClientBrowser}
}

// unitLocker is the locker's transaction on its own owner connection: the unit's key EXCLUSIVE, as worklock.Lock
// takes it, held until release (or, after releaseAfter, until its timer lets it go).
type unitLocker struct {
	tx    pgx.Tx
	pid   int32
	key   string
	mu    sync.Mutex // release may run on releaseAfter's timer goroutine
	done  bool
	timer *time.Timer
	gen   int // the armed hold's generation: a timer of an earlier arm that already fired lets nothing go
}

func (w *wlWorld) holdUnitKey(key string) *unitLocker {
	w.t.Helper()
	conn, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = conn.Close(context.Background()) })
	tx, err := conn.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	l := &unitLocker{tx: tx, key: key}
	w.t.Cleanup(func() { l.release(w) })
	if err := tx.QueryRow(w.ctx, `SELECT pg_backend_pid()`).Scan(&l.pid); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		w.t.Fatal(err)
	}
	return l
}

func (l *unitLocker) release(w *wlWorld) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.releaseLocked(w)
}

// releaseLocked is release with mu held.
func (l *unitLocker) releaseLocked(w *wlWorld) {
	if l.timer != nil {
		l.timer.Stop()
	}
	if l.done {
		return
	}
	l.done = true
	if err := l.tx.Rollback(context.Background()); err != nil {
		w.t.Errorf("the locker's release: %v", err)
	}
}

// releaseAfter (re-)arms the locker to let the key go on its own d from now; each measured tap arms it afresh, so a
// slow runner's earlier taps do not eat into a later tap's hold. The cleanup's release stops the timer, so it never
// fires after the test.
func (l *unitLocker) releaseAfter(w *wlWorld, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.timer != nil {
		l.timer.Stop()
	}
	if l.done {
		return
	}
	// Stop does not stop a timer whose func has already started and waits on mu; the generation makes that func a
	// no-op, so only the newest arm can let the key go.
	l.gen++
	gen := l.gen
	l.timer = time.AfterFunc(d, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.gen == gen {
			l.releaseLocked(w)
		}
	})
}

// armed re-arms the locker's hold for the next tap and asserts its key is still granted: a key an earlier tap's hold
// already let go is that tap's failure, not this one's.
func (w *wlWorld) armed(t *testing.T, l *unitLocker) {
	t.Helper()
	l.releaseAfter(w, tapHold)
	if !w.holds(t, l) {
		t.Fatal("the locker's key was let go before this tap: an earlier tap ran past tapHold")
	}
}

// holds reports whether the locker's EXCLUSIVE key is still granted to it. Read right after a tap returns, true says
// the tap finished while the key was held: a tap that waited on the key cannot (it is granted only after the release).
func (w *wlWorld) holds(t *testing.T, l *unitLocker) bool {
	t.Helper()
	var held bool
	if err := w.owner.QueryRow(w.ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND granted
	                                   AND mode = 'ExclusiveLock' AND pid = $1
	                                   AND ((classid::bigint << 32) | objid::bigint) = hashtextextended($2, 0))`,
		l.pid, l.key).Scan(&held); err != nil {
		t.Fatalf("read the locker's key: %v", err)
	}
	return held
}

// shareWaiters lists the backends whose SHARED request of the key is not granted (Hold's wait).
func (w *wlWorld) shareWaiters(key string) []int32 {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND mode = 'ShareLock'
	                                   AND ((classid::bigint << 32) | objid::bigint) = hashtextextended($1, 0)`, key)
	if err != nil {
		w.t.Fatal(err)
	}
	pids, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		w.t.Fatal(err)
	}
	return pids
}

// awaitWaiter polls pg_locks until exactly one backend waits on the key shared and returns its pid; a writer that
// finishes first (done) or never waits fails the test.
func (w *wlWorld) awaitWaiter(key string, done <-chan error, what string) int32 {
	w.t.Helper()
	for deadline := time.Now().Add(4 * time.Second); ; {
		if pids := w.shareWaiters(key); len(pids) == 1 {
			return pids[0]
		} else if len(pids) > 1 {
			w.t.Fatalf("%d backends wait on the unit key, want the one %s", len(pids), what)
		}
		select {
		case err := <-done:
			w.t.Fatalf("%s finished without waiting on the unit key: %v", what, err)
		default:
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("%s never waited on the unit key", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// measure runs fn (one tap path call) while a watcher -- its own owner connection -- samples pg_locks: any NOT granted
// lock of a backend other than the waiter that the locker or the waiter blocks is a wait the tap must not have. It
// returns fn's duration and the most such rows seen in one sample. waiter is 0 when no writer waits.
func (w *wlWorld) measure(t *testing.T, locker, waiter int32, fn func() error) (time.Duration, int, error) {
	t.Helper()
	watch, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watch.Close(context.Background()) }()
	stop := make(chan struct{})
	var (
		wg       sync.WaitGroup
		most     int
		watchErr error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			var n int
			if err := watch.QueryRow(w.ctx, `SELECT count(*) FROM pg_locks l
			                                 WHERE NOT l.granted AND l.pid <> pg_backend_pid() AND l.pid <> $2
			                                   AND ($1 = ANY(pg_blocking_pids(l.pid)) OR $2 = ANY(pg_blocking_pids(l.pid)))`,
				locker, waiter).Scan(&n); err != nil {
				watchErr = err
				return
			}
			if n > most {
				most = n
			}
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	start := time.Now()
	err = fn()
	took := time.Since(start)
	close(stop)
	wg.Wait()
	if watchErr != nil {
		t.Fatalf("the pg_locks watcher: %v", watchErr)
	}
	return took, most, err
}

// noWait asserts one measured tap path call: committed, no 55P03, returned while the locker still held the key (held,
// read by holds right after it), blocked by neither the locker nor the waiter, and within bound.
func noWait(t *testing.T, what string, took, bound time.Duration, held bool, blocked int, err error) {
	t.Helper()
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "55P03" {
		t.Fatalf("%s: 55P03 behind the held unit key: %v", what, err)
	}
	if err != nil {
		t.Fatalf("%s while the unit key is held: %v", what, err)
	}
	if !held {
		t.Errorf("%s returned only after the locker's key was let go: it waited on the unit key", what)
	}
	if took > bound {
		t.Errorf("%s took %v while the unit key was held, want <= %v", what, took, bound)
	}
	if blocked != 0 {
		t.Errorf("%s: %d NOT granted lock rows blocked by the locker or the waiter while it ran, want 0", what, blocked)
	}
}

// recorded asserts a tap result wrote its row (the channel it was asked for, in tenantID) and returns its verdict.
func (w *wlWorld) recorded(t *testing.T, what string, res checkin.Result, tenantID uuid.UUID, channel tap.Channel) string {
	t.Helper()
	if res.TransactionID == uuid.Nil {
		t.Fatalf("%s wrote no row (outcome %s, verdict %s via %s)", what, res.Outcome, res.Decision.Verdict, res.Decision.MatchedSid)
	}
	var verdict string
	if err := w.owner.QueryRow(w.ctx, `SELECT verdict FROM transactions WHERE tenant_id = $1 AND id = $2 AND channel = $3`,
		tenantID, res.TransactionID, string(channel)).Scan(&verdict); err != nil {
		t.Fatalf("%s: its %s row in the tenant: %v", what, channel, err)
	}
	return verdict
}

// stillWaiting asserts the waiter is the one backend still waiting on the key -- it waited through the taps.
func (w *wlWorld) stillWaiting(key string, waiter int32, what string) {
	w.t.Helper()
	if pids := w.shareWaiters(key); len(pids) != 1 || pids[0] != waiter {
		w.t.Fatalf("after the taps the waiters on the unit key are %v, want %s (%d) still waiting", pids, what, waiter)
	}
}

// settle lets the key go and returns the waiting writer's answer.
func (w *wlWorld) settle(l *unitLocker, done <-chan error, what string) error {
	w.t.Helper()
	l.release(w)
	select {
	case err := <-done:
		if errors.Is(err, tenant.ErrUnitBusy) {
			w.t.Fatalf("%s gave up on the unit key (ErrUnitBusy): the taps took longer than Hold's 5 s bound", what)
		}
		return err
	case <-time.After(30 * time.Second):
		w.t.Fatalf("%s did not finish after the key was let go", what)
		return nil
	}
}

// TestWorklockDB_ATapWaitsOnNoUnitKeyOnAnyChannel is the card's case (1): with the locker's exclusive key on the unit
// held (it lets the key go on its own only after tapHold), a tap through checkin.Service.Record (tappa_app, the world's
// pool) on each channel -- nfc, qr, qr_live -- commits its row while the key is still granted to the locker, without a
// 55P03 and without one NOT granted lock behind the locker; then the three at once, as the card says them (eşzamanlı).
// A tap that waited on the key would return only after tapHold, with the key gone: red on holds, and on tapHold/2. The
// tap path takes no unit key (lockorder_test.go reads that from the source; this measures it).
func TestWorklockDB_ATapWaitsOnNoUnitKeyOnAnyChannel(t *testing.T) {
	w := newWLWorld(t)
	p := newTapper(w)
	plaque, screen := p.plaque(w.tenant, w.venue), p.screen()
	// Each tap is its own person (the person debounce would answer a second tap of one person 'ignored') and the NFC
	// taps each their own plaque (one counter value each). Built here, on the test's goroutine: the fixtures fail the
	// parent test.
	channels := []tap.Channel{tap.ChannelNFC, tap.ChannelQR, tap.ChannelQRLive}
	build := func(ch tap.Channel) checkin.Request {
		switch ch {
		case tap.ChannelNFC:
			return p.nfc(w.tenant, w.employee(), p.plaque(w.tenant, w.venue), w.tenant)
		case tap.ChannelQR:
			return p.qr(w.employee(), plaque)
		default:
			return p.live(w.employee(), screen)
		}
	}
	alone, together := make([]checkin.Request, len(channels)), make([]checkin.Request, len(channels))
	for i, ch := range channels {
		alone[i], together[i] = build(ch), build(ch)
	}
	l := w.holdUnitKey(w.unitKey())
	for i, ch := range channels {
		t.Run(string(ch), func(t *testing.T) {
			w.armed(t, l)
			var res checkin.Result
			took, blocked, err := w.measure(t, l.pid, 0, func() error {
				var e error
				res, e = p.svc.Record(w.ctx, alone[i])
				return e
			})
			noWait(t, "the "+string(ch)+" tap", took, tapHold/2, w.holds(t, l), blocked, err)
			w.recorded(t, "the "+string(ch)+" tap", res, w.tenant, ch)
		})
	}
	t.Run("all three at once", func(t *testing.T) {
		w.armed(t, l)
		results := make([]checkin.Result, len(channels))
		errs := make([]error, len(channels))
		tooks := make([]time.Duration, len(channels))
		_, blocked, _ := w.measure(t, l.pid, 0, func() error {
			var wg sync.WaitGroup
			for i := range together {
				wg.Add(1)
				go func() {
					defer wg.Done()
					start := time.Now()
					results[i], errs[i] = p.svc.Record(w.ctx, together[i])
					tooks[i] = time.Since(start)
				}()
			}
			wg.Wait()
			return nil
		})
		held := w.holds(t, l) // after all three returned
		for i, ch := range channels {
			noWait(t, "the concurrent "+string(ch)+" tap", tooks[i], tapHold/2, held, blocked, errs[i])
			w.recorded(t, "the concurrent "+string(ch)+" tap", results[i], w.tenant, ch)
		}
	})
	if pids := w.shareWaiters(w.unitKey()); len(pids) != 0 {
		t.Errorf("backends %v wait on the unit key after the taps, want none", pids)
	}
}

// captureLink is an invite.Channel that keeps the activation link (the seam a delivery uses; no accessor of the code).
type captureLink struct{ url string }

func (c *captureLink) DeliverInvite(_ context.Context, d invite.Delivery) error {
	c.url = d.ActivationURL
	return nil
}

// consented issues an invitation for the person and records the browser's consent, returning the code and the binding
// the activation presents (ADR 0026: consent binds, the first real tap consumes).
func (w *wlWorld) consented(m *invite.Manager, person uuid.UUID) (invite.Code, invite.Binding) {
	w.t.Helper()
	link := &captureLink{}
	if _, err := m.IssueAndDeliver(w.ctx, invite.IssueParams{TenantID: w.tenant, EmployeeID: person}, link); err != nil {
		w.t.Fatalf("issue the invitation: %v", err)
	}
	i := strings.Index(link.url, "code=")
	if i < 0 {
		w.t.Fatal("the activation link has no code")
	}
	raw := link.url[i+len("code="):]
	if j := strings.IndexAny(raw, "&#"); j >= 0 {
		raw = raw[:j]
	}
	code := invite.ParseCode(raw)
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		w.t.Fatal(err)
	}
	binding := invite.ParseBinding(base64.RawURLEncoding.EncodeToString(b))
	if _, err := m.RecordConsent(w.ctx, code, binding); err != nil {
		w.t.Fatalf("record the consent: %v", err)
	}
	return code, binding
}

// TestWorklockDB_ATapAndAnActivationGoThroughWhileAMoveWaits is the card's case (3): Staff.Move (the panel's writer,
// worklock.Holder wired) of the person to another venue waits on the old unit's key, which the locker holds exclusive
// (pg_locks: its ShareLock not granted). Meanwhile the SAME person's NFC tap through checkin.Service.Record commits
// while the key is still held, and the person's activation -- invite.Manager.Activate, the activation tap's
// consuming transaction (ConsumeInviteAndActivate: the invitation and the employees row's FOR NO KEY UPDATE, then
// the app devices' revocation) -- commits while the key is still held; neither is blocked. The move still waits;
// once the key is let go it writes, exactly once: the profile's venue and one new unit row.
func TestWorklockDB_ATapAndAnActivationGoThroughWhileAMoveWaits(t *testing.T) {
	w := newWLWorld(t)
	p := newTapper(w)
	plaque := p.plaque(w.tenant, w.venue)
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 other venue') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	staff.HoldWeeks(worklock.Holder{})
	invites, err := invite.New(w.data, waitCfg())
	if err != nil {
		t.Fatal(err)
	}
	code, binding := w.consented(invites, w.person)

	l := w.holdUnitKey(w.unitKey())
	done := make(chan error, 1)
	go func() {
		_, err := staff.Move(w.ctx, tenant.MoveCommand{TenantID: w.tenant, EmployeeID: w.person, ActorID: w.own,
			Actor: testActor{w.tenant, w.own}, LocationID: other})
		done <- err
	}()
	waiter := w.awaitWaiter(w.unitKey(), done, "the move")

	var res checkin.Result
	w.armed(t, l)
	took, blocked, err := w.measure(t, l.pid, waiter, func() error {
		var e error
		res, e = p.svc.Record(w.ctx, p.nfc(w.tenant, w.person, plaque, w.tenant))
		return e
	})
	noWait(t, "the moved person's tap", took, tapHold/2, w.holds(t, l), blocked, err)
	w.recorded(t, "the moved person's tap", res, w.tenant, tap.ChannelNFC)

	var act invite.Activation
	w.armed(t, l)
	took, blocked, err = w.measure(t, l.pid, waiter, func() error {
		var e error
		act, e = invites.Activate(w.ctx, code, binding)
		return e
	})
	noWait(t, "the moved person's activation", took, tapHold/2, w.holds(t, l), blocked, err)
	if act.EmployeeID != w.person {
		t.Errorf("the activation names %s, want the moved person", act.EmployeeID)
	}
	if n := w.count(`SELECT count(*) FROM employee_invites WHERE tenant_id = $1 AND employee_id = $2 AND used_at IS NOT NULL`, w.tenant, w.person); n != 1 {
		t.Errorf("%d consumed invitations of the person, want 1", n)
	}

	w.stillWaiting(w.unitKey(), waiter, "the move")
	if err := w.settle(l, done, "the move"); err != nil {
		t.Fatalf("the move after the key was let go: %v", err)
	}
	// CONTROL: holds can read false. With the key let go (settle's release) it must, or every "the key was still held"
	// above proved nothing.
	if w.holds(t, l) {
		t.Fatal("control: holds still reads the locker's key after the release; it cannot tell a held key from a let-go one")
	}
	if n := w.count(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND location_id = $3`, w.tenant, w.person, other); n != 1 {
		t.Error("the move did not place the person at the other venue")
	}
	if n := w.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, w.tenant, w.person); n != 2 {
		t.Errorf("%d unit rows of the person after the move, want the backfill row and the move's one", n)
	}
	if n := w.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND location_id = $3`, w.tenant, w.person, other); n != 1 {
		t.Errorf("%d unit rows at the other venue, want exactly the move's one", n)
	}
}

// TestWorklockDB_AFeedTapAndAHoldingTapGoThroughWhileAnApprovalWaits is the card's case (4): review.Reviewer.Record
// approving a pending flag of the unit's person waits on the unit key, which the locker holds exclusive (pg_locks: its
// ShareLock not granted; the approval takes the key before the feed counters its review row locks). Meanwhile, through
// checkin.Service.Record, an ok NFC tap of another person of the business commits while the key is held and writes
// its punch_events row (punch_feed: the business's feed counter), and a holding peer's ok NFC tap on this business's
// plaque -- the business is the site -- commits while the key is held at the employer with the site's projection
// (site_punches) and both tenants' events (holding_feed: the holding gate's membership rows and both counters);
// neither is blocked.
// The approval still waits; once the key is let go it writes its review row exactly once, and its approval event.
func TestWorklockDB_AFeedTapAndAHoldingTapGoThroughWhileAnApprovalWaits(t *testing.T) {
	w := newWLWorld(t)
	p := newTapper(w)
	own, site := p.plaque(w.tenant, w.venue), p.plaque(w.tenant, w.venue)
	colleague := w.employee()

	// The holding: this business (the site) and a peer employer, members since ten minutes ago.
	peer := uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'm17-31 peer', $2, 'restaurant', 'multi')`,
		peer, "VAT-M1731P-"+peer.String())
	var holding uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO holdings (name) VALUES ($1) RETURNING id`, "m17-31 "+uuid.NewString()[:8]).Scan(&holding); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		if _, err := w.owner.Exec(bg, `DELETE FROM holding_members WHERE holding_id = $1`, holding); err != nil {
			t.Errorf("cleanup memberships: %v", err)
		}
		if _, err := w.owner.Exec(bg, `DELETE FROM holdings WHERE id = $1`, holding); err != nil {
			t.Errorf("cleanup holding: %v", err)
		}
	})
	for _, member := range []uuid.UUID{w.tenant, peer} {
		w.exec(`INSERT INTO holding_members (holding_id, member_tenant_id, joined_at) VALUES ($1, $2, clock_timestamp() - interval '10 minutes')`, holding, member)
	}
	peerPerson := uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, external_ref, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-31 Peer Person', 'active', now())`,
		peerPerson, peer, "ext-"+peerPerson.String()[:8])

	// The pending flag: a tap row of the unit's person in this week, as the owner (the review tests' shape).
	var flag uuid.UUID
	if err := w.ownerTx(func(tx pgx.Tx) error {
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                           VALUES ($1, $2, $3, $4, 'flag', 'qr', 'in') RETURNING id`, w.tenant, w.person, w.venue, w.at).Scan(&flag)
	}); err != nil {
		t.Fatalf("the pending flag: %v", err)
	}
	reviewer, err := review.NewReviewer(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	l := w.holdUnitKey(w.unitKey())
	done := make(chan error, 1)
	go func() {
		done <- reviewer.Record(w.ctx, review.Decision{TenantID: w.tenant, TransactionID: flag, ReviewerID: w.head,
			Outcome: review.Approved, MayDecideManual: true})
	}()
	waiter := w.awaitWaiter(w.unitKey(), done, "the approval")

	var res checkin.Result
	w.armed(t, l)
	took, blocked, err := w.measure(t, l.pid, waiter, func() error {
		var e error
		res, e = p.svc.Record(w.ctx, p.nfc(w.tenant, colleague, own, w.tenant))
		return e
	})
	noWait(t, "the business's ok tap", took, tapHold/2, w.holds(t, l), blocked, err)
	if v := w.recorded(t, "the business's ok tap", res, w.tenant, tap.ChannelNFC); v != string(tap.VerdictOK) {
		t.Fatalf("PREMISE: the business's tap is %s via %s, want ok (the feed path)", v, res.Decision.MatchedSid)
	}
	if n := w.count(`SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND punch_id = $2`, w.tenant, res.TransactionID); n != 1 {
		t.Errorf("%d punch_events rows of the ok tap, want 1 (punch_feed)", n)
	}

	w.armed(t, l)
	took, blocked, err = w.measure(t, l.pid, waiter, func() error {
		var e error
		res, e = p.svc.Record(w.ctx, p.nfc(peer, peerPerson, site, w.tenant))
		return e
	})
	noWait(t, "the holding peer's tap at this site", took, tapHold/2, w.holds(t, l), blocked, err)
	if v := w.recorded(t, "the holding peer's tap at this site", res, peer, tap.ChannelNFC); v != string(tap.VerdictOK) {
		t.Fatalf("PREMISE: the holding tap is %s via %s, want ok (the holding feed path)", v, res.Decision.MatchedSid)
	}
	if n := w.count(`SELECT count(*) FROM transactions WHERE id = $1 AND tenant_id = $2 AND site_tenant_id = $3`, res.TransactionID, peer, w.tenant); n != 1 {
		t.Fatal("PREMISE: the holding tap is not the employer's row naming this business as its site")
	}
	if n := w.count(`SELECT count(*) FROM site_punches WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, res.TransactionID); n != 1 {
		t.Errorf("%d site_punches rows of the holding tap at the site, want 1 (holding_feed)", n)
	}
	if n := w.count(`SELECT count(*) FROM punch_events WHERE punch_id = $1 AND tenant_id IN ($2, $3)`, res.TransactionID, peer, w.tenant); n != 2 {
		t.Errorf("%d punch_events rows of the holding tap, want 2 (the employer's and the site's, K-31)", n)
	}

	w.stillWaiting(w.unitKey(), waiter, "the approval")
	if err := w.settle(l, done, "the approval"); err != nil {
		t.Fatalf("the approval after the key was let go: %v", err)
	}
	if n := w.count(`SELECT count(*) FROM transaction_reviews WHERE tenant_id = $1 AND transaction_id = $2 AND outcome = 'approved'`, w.tenant, flag); n != 1 {
		t.Errorf("%d approvals of the flag, want exactly 1", n)
	}
	if n := w.count(`SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND punch_id = $2`, w.tenant, flag); n != 1 {
		t.Errorf("%d punch_events rows of the approved flag, want 1 (the review's punch_feed)", n)
	}
}
