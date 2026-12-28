package worklock_test

// connected_db_test.go -- M17-47 on real Postgres, through the domain: the connected system's venue lock (SetLocationTx,
// in a transaction marked the way /v1's runner marks it) locks and unlocks every unit of the venue in one transaction,
// idempotently, and stops at a lock made in the panel; the panel's lock is refused in a connected business, its unlock of
// the connected system's lock is refused while connected and allowed once the connection is gone (the escape route),
// whose trail names the lock's source. Each refusal has its CONTROL.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

// failingFreezer is countFreezer that fails on one unit: the venue lock's all-or-nothing probe.
type failingFreezer struct{ on uuid.UUID }

func (f failingFreezer) Freeze(ctx context.Context, q *store.Queries, tenantID uuid.UUID, u tenant.Unit, week workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	if u.DepartmentID != nil && *u.DepartmentID == f.on {
		return worklock.Snapshot{}, errors.New("m17-47 probe: the freezer fails on this unit")
	}
	return countFreezer{}.Freeze(ctx, q, tenantID, u, week, people)
}

// department adds a department of the venue, as the owner.
func (w *wlWorld) department(name string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, $3) RETURNING id`,
		w.tenant, w.venue, name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// venueRef is the ref the tests give the venue (PUT /v1/locations' key).
const venueRef = "M1747-VENUE"

// apiReady gives the venue its ref and moves the business's creation eight weeks back, so the probes' week (the week
// before) is in the venue lock's range.
func (w *wlWorld) apiReady() {
	w.t.Helper()
	w.exec(`UPDATE locations SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, w.venue, venueRef)
	w.exec(`UPDATE tenants SET created_at = now() - interval '56 days' WHERE id = $1`, w.tenant)
}

// connect marks the business connected to its RMS (or takes the mark away), as the owner -- op_set_rms_connected's
// column, written directly (the operator's path is internal/db's test).
func (w *wlWorld) connect(on bool) {
	w.t.Helper()
	if on {
		w.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, w.tenant)
		return
	}
	w.exec(`UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, w.tenant)
}

// apiSet runs one venue-week PUT the way /v1's runner does: a tappa_app transaction in the business's context, marked
// as the API's (a _test.go may set the marker -- redline R5d), with no Actor.Mark.
func (w *wlWorld) apiSet(svc *worklock.Service, credential uuid.UUID, locked bool) (worklock.LocationState, error) {
	w.t.Helper()
	return w.apiSetWeek(svc, credential, locked, venueRef, w.week)
}

func (w *wlWorld) apiSetWeek(svc *worklock.Service, credential uuid.UUID, locked bool, ref string, week workweek.Week) (worklock.LocationState, error) {
	w.t.Helper()
	var st worklock.LocationState
	err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
			return err
		}
		var err error
		st, err = svc.SetLocationTx(ctx, tx, worklock.LocationCommand{
			TenantID: w.tenant, CredentialID: credential, Via: "api", ClientID: "app_" + credential.String(),
			LocationRef: ref, Week: week, Locked: locked, Now: time.Now(),
		})
		return err
	})
	return st, err
}

func (w *wlWorld) events(source, action string) int {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1 AND source = $2 AND action = $3`, w.tenant, source, action)
}

// TestWorklockDB_ConnectedSystem_LocksEveryUnitOfTheVenue: one PUT locks the venue's own unit and both its departments
// -- three 'api' events naming no actor, three trail rows with the source and the credential --; a second PUT writes
// nothing and answers the same state; the unlock writes three unlocks. A freezer failing on one unit writes none of
// them (CONTROL: the same PUT with the counting freezer wrote all three).
func TestWorklockDB_ConnectedSystem_LocksEveryUnitOfTheVenue(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	w.apiReady()
	kitchen, bar := w.department("m17-47 kitchen"), w.department("m17-47 bar")
	w.connect(true)
	credential := uuid.New()

	failing, err := worklock.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, failingFreezer{on: bar}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.apiSet(failing, credential, true); err == nil || !strings.Contains(err.Error(), "m17-47 probe") {
		t.Fatalf("the venue lock with a failing unit: %v, want the freezer's failure", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != 0 {
		t.Fatalf("%d events after a venue lock whose one unit failed, want 0 (one transaction)", n)
	}

	st, err := w.apiSet(w.svc, credential, true)
	if err != nil {
		t.Fatalf("the venue lock: %v", err)
	}
	if !st.Changed || st.State != worklock.LocationLocked || len(st.Units) != 3 || st.LocationID != w.venue {
		t.Fatalf("the venue lock's state %+v, want three units locked and a change", st)
	}
	for _, u := range st.Units {
		if !u.Locked || u.Source != worklock.SourceAPI {
			t.Errorf("unit %s: locked %v source %q, want an 'api' lock", u.Unit.UnitText(), u.Locked, u.Source)
		}
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1 AND source = 'api' AND action = 'lock' AND actor_id IS NULL
	                  AND (department_id IS NULL OR department_id IN ($2, $3))`, w.tenant, kitchen, bar); n != 3 {
		t.Errorf("%d actorless 'api' lock events over the venue's three units, want 3", n)
	}
	rows, err := w.owner.Query(w.ctx, `SELECT actor_id, detail::text FROM audit_log WHERE tenant_id = $1 AND action = 'week.locked'`, w.tenant)
	if err != nil {
		t.Fatal(err)
	}
	trail := 0
	for rows.Next() {
		var actor uuid.UUID
		var detail string
		if err := rows.Scan(&actor, &detail); err != nil {
			t.Fatal(err)
		}
		trail++
		if actor != credential {
			t.Errorf("the trail's actor %s, want the credential %s (K-23)", actor, credential)
		}
		for _, want := range []string{`"source": "api"`, `"via": "api"`, `"credential": "` + credential.String() + `"`, `"client_id": "app_`} {
			if !strings.Contains(detail, want) {
				t.Errorf("the trail's detail %s lacks %s", detail, want)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if trail != 3 {
		t.Errorf("%d week.locked rows, want 3", trail)
	}

	again, err := w.apiSet(w.svc, credential, true)
	if err != nil || again.Changed || again.State != worklock.LocationLocked {
		t.Errorf("the second venue lock: %+v, %v -- want no change and the same state", again, err)
	}
	if n := w.events(worklock.SourceAPI, "lock"); n != 3 {
		t.Errorf("%d 'api' lock events after the idempotent second PUT, want 3", n)
	}

	open, err := w.apiSet(w.svc, credential, false)
	if err != nil || !open.Changed || open.State != worklock.LocationUnlocked {
		t.Fatalf("the venue unlock: %+v, %v", open, err)
	}
	if n := w.events(worklock.SourceAPI, "unlock"); n != 3 {
		t.Errorf("%d 'api' unlock events, want 3", n)
	}
	if again, err := w.apiSet(w.svc, credential, false); err != nil || again.Changed {
		t.Errorf("the second venue unlock: %+v, %v -- want no change", again, err)
	}
	if read, err := w.svc.LocationStateOf(w.ctx, w.tenant, w.venue, w.week); err != nil || read.State != worklock.LocationUnlocked || len(read.Units) != 3 {
		t.Errorf("the replay's read: %+v, %v -- want the three units unlocked", read, err)
	}
}

// TestWorklockDB_ConnectedSystem_UnlockStopsAtAPanelLock: a panel lock made before the connection stays a unit's lock;
// the venue lock leaves it as it is and locks the rest; the venue unlock then unlocks nothing (ErrLockedInTaptime).
// CONTROL: once the panel has unlocked its own lock -- allowed while connected -- the venue unlock unlocks the rest.
func TestWorklockDB_ConnectedSystem_UnlockStopsAtAPanelLock(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	w.apiReady()
	w.department("m17-47 kitchen")
	w.lock()
	w.connect(true)
	credential := uuid.New()

	st, err := w.apiSet(w.svc, credential, true)
	if err != nil || st.State != worklock.LocationLocked {
		t.Fatalf("the venue lock over a panel lock: %+v, %v", st, err)
	}
	for _, u := range st.Units {
		want := worklock.SourceAPI
		if u.Unit.DepartmentID == nil {
			want = worklock.SourcePanel
		}
		if u.Source != want {
			t.Errorf("unit %s: source %q, want %q", u.Unit.UnitText(), u.Source, want)
		}
	}
	before := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant)
	if _, err := w.apiSet(w.svc, credential, false); !errors.Is(err, worklock.ErrLockedInTaptime) {
		t.Fatalf("the venue unlock over a panel lock: %v, want ErrLockedInTaptime", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != before {
		t.Errorf("%d events after the refused unlock, want %d (no change)", n, before)
	}

	if _, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); err != nil {
		t.Fatalf("CONTROL: the panel unlocks its own lock while connected: %v", err)
	}
	open, err := w.apiSet(w.svc, credential, false)
	if err != nil || open.State != worklock.LocationUnlocked {
		t.Errorf("CONTROL: the venue unlock with no panel lock: %+v, %v", open, err)
	}
}

// TestWorklockDB_ConnectedSystem_ThePanelsRules: in a connected business the panel's lock is refused and writes nothing;
// its unlock of the connected system's lock is refused, while a lock made in the panel before the connection still
// unlocks there; once the connection is gone the refused unlock passes and its trail names the lock's source. CONTROL: before the connection the panel locks and unlocks as it does today, and its
// trail says source panel with no locked_by_source.
func TestWorklockDB_ConnectedSystem_ThePanelsRules(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	w.apiReady()
	w.lock()
	if _, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); err != nil {
		t.Fatalf("CONTROL: an unconnected business's panel unlock: %v", err)
	}
	var detail string
	if err := w.owner.QueryRow(w.ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = 'week.unlocked'`, w.tenant).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, `"source": "panel"`) || strings.Contains(detail, "locked_by_source") {
		t.Errorf("CONTROL: the panel unlock's detail %s, want source panel and no locked_by_source", detail)
	}

	// The panel lock's arm (the coordinator's rule, 2026-12-26: the connected system's refusal and words only for its own
	// lock): a lock made in the panel before the connection still unlocks in the panel while connected. The refusal
	// below (ErrLockedByConnectedSystem) is this arm's CONTROL: the same unlock over the connected system's lock.
	w.lock()
	w.connect(true)
	dbenv.RetryLockWait(t, "a panel lock's panel unlock while connected", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		return err
	})
	before := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant)
	if _, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); !errors.Is(err, worklock.ErrConnectedLocks) {
		t.Fatalf("a connected business's panel lock: %v, want ErrConnectedLocks", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != before {
		t.Errorf("%d events after the refused panel lock, want %d", n, before)
	}
	if _, err := w.apiSet(w.svc, uuid.New(), true); err != nil {
		t.Fatalf("the venue lock: %v", err)
	}
	if _, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); !errors.Is(err, worklock.ErrLockedByConnectedSystem) {
		t.Fatalf("the panel unlock of the connected system's lock while connected: %v, want ErrLockedByConnectedSystem", err)
	}
	st, err := w.svc.StateOf(w.ctx, w.tenant, w.unit, w.week)
	if err != nil || !st.Locked || st.Source != worklock.SourceAPI || st.ActorID != uuid.Nil {
		t.Errorf("the state of the connected system's lock: %+v, %v -- want locked, source api, no panel actor", st, err)
	}

	w.connect(false)
	if _, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); err != nil {
		t.Fatalf("the escape route: the panel unlocks the connected system's lock once the connection is gone: %v", err)
	}
	if err := w.owner.QueryRow(w.ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = 'week.unlocked' ORDER BY at DESC, id DESC LIMIT 1`, w.tenant).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, `"locked_by_source": "api"`) {
		t.Errorf("the escape route's trail detail %s, want locked_by_source api", detail)
	}
}

// TestWorklockDB_ConnectedSystem_TheGates: an unconnected business's venue lock is ErrNotConnected and the switch off is
// ErrNotAvailable; a week before the business's first week, a week after its current week and a ref no venue holds are
// ErrWeekOutOfRange, ErrWeekOutOfRange and ErrUnknownVenue; none writes anything. CONTROL: connected and on, the same
// PUT locks -- the current week too.
func TestWorklockDB_ConnectedSystem_TheGates(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	w.apiReady()
	if _, err := w.apiSet(w.svc, uuid.New(), true); !errors.Is(err, worklock.ErrNotConnected) {
		t.Errorf("an unconnected business's venue lock: %v, want ErrNotConnected", err)
	}
	w.connect(true)
	w.on = false
	if _, err := w.apiSet(w.svc, uuid.New(), true); !errors.Is(err, worklock.ErrNotAvailable) {
		t.Errorf("the venue lock with the switch off: %v, want ErrNotAvailable", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != 0 {
		t.Errorf("%d events after two refused PUTs, want 0", n)
	}
	w.on = true
	current := workweek.WeekAt(time.Now(), w.zone)
	for _, c := range []struct {
		name string
		ref  string
		week workweek.Week
		want error
	}{
		{"a week before the business's first", venueRef, workweek.WeekOf(current.Monday().AddDays(-9 * 7)), worklock.ErrWeekOutOfRange},
		{"the week after the current one", venueRef, current.Next(), worklock.ErrWeekOutOfRange},
		{"a ref no venue holds", "M1747-NOBODY", w.week, worklock.ErrUnknownVenue},
	} {
		if _, err := w.apiSetWeek(w.svc, uuid.New(), true, c.ref, c.week); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != 0 {
		t.Errorf("%d events after five refused PUTs, want 0", n)
	}
	if st, err := w.apiSet(w.svc, uuid.New(), true); err != nil || st.State != worklock.LocationLocked {
		t.Errorf("CONTROL: connected and on: %+v, %v", st, err)
	}
	if st, err := w.apiSetWeek(w.svc, uuid.New(), true, venueRef, current); err != nil || st.State != worklock.LocationLocked {
		t.Errorf("CONTROL: the current week: %+v, %v", st, err)
	}
}
