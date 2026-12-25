package worklock_test

// employmentapi_db_test.go -- M17-43's domain write (tenant.PutEmploymentTx, PUT /v1/employees/{ref}/employment) on real
// Postgres, wired as production wires Staff (HoldWeeks(worklock.Holder{})) and run in a transaction marked as the /v1
// runner marks it (tappa.admin_actor_source = 'api'): a PUT replaces with its two named exceptions (choice 10 (i), EK 2
// (C)), the same body changes nothing, a move counts from next Monday as an 'api' row with no writer and clears the
// department, a move into a locked week is ErrWeekLocked and writes nothing, a person's FIRST row is clamped past the
// unit's locked weeks (choice 5 (i)), an archived person is refused and still read, and a venue ref of another business
// is no venue at all. The HTTP surface's tests (internal/handler/api) drive the same code through the chain.

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

type empWorld struct {
	*wlWorld
	staff        *tenant.Staff
	key          uuid.UUID
	refA, refB   string
	venueB       uuid.UUID
	foreignVenue string // a venue ref another business holds -- and this one does not
}

func newEmpWorld(t *testing.T) *empWorld {
	t.Helper()
	w := newWLWorld(t)
	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	staff.HoldWeeks(worklock.Holder{})
	e := &empWorld{wlWorld: w, staff: staff, key: uuid.New(), refA: empRef("loc-a"), refB: empRef("loc-b"), foreignVenue: empRef("loc-f")}
	w.exec(`UPDATE locations SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, w.venue, e.refA)
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'm17-43 venue b', $2) RETURNING id`,
		w.tenant, e.refB).Scan(&e.venueB); err != nil {
		t.Fatal(err)
	}
	other := uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-43 other', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		other, "VAT-M1743-"+other.String())
	w.exec(`INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'm17-43 foreign venue', $2)`, other, e.foreignVenue)
	return e
}

func empRef(prefix string) string {
	return prefix + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

// staffer adds an active employee at venue a under a ref; homed says whether they have an eight-weeks-old unit row
// (not homed: no unit row yet -- the first-row case).
func (e *empWorld) staffer(homed bool) (uuid.UUID, string) {
	e.t.Helper()
	id, ref := uuid.New(), empRef("emp")
	if homed {
		e.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, external_ref) VALUES ($1, $2, $3, 'M17-43 Person', 'active', now(), $4)`,
			id, e.tenant, e.venue, ref)
		e.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
			e.tenant, id, e.venue, e.week.Monday().AddDays(-56).String())
		return id, ref
	}
	e.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, external_ref) VALUES ($1, $2, $3, 'M17-43 New', 'active', now(), $4)`,
		id, e.tenant, e.venue, ref)
	return id, ref
}

// put runs PutEmploymentTx as the /v1 runner does: the business's transaction, the 'api' marker first.
func (e *empWorld) put(c tenant.EmploymentPut) (tenant.EmploymentPutResult, error) {
	c.TenantID, c.ActorID, c.Via = e.tenant, e.key, "api"
	var out tenant.EmploymentPutResult
	err := e.data.WithTenant(e.ctx, e.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
			return err
		}
		var err error
		out, err = e.staff.PutEmploymentTx(ctx, tx, c, func(context.Context) error { return nil })
		return err
	})
	return out, err
}

func (e *empWorld) trailRows(id uuid.UUID) int {
	e.t.Helper()
	// The key's rows only: a fixture's or a racer's owner write is not the PUT's.
	return e.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND target = $2 AND actor_id = $3`, e.tenant, id.String(), e.key)
}

func (e *empWorld) unitRows(id uuid.UUID) int {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, e.tenant, id)
}

func sp(s string) *string { return &s }

func day(t *testing.T, s string) workweek.Date {
	t.Helper()
	d, err := workweek.ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func strOf(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// TestEmploymentAPIDB_APutReplacesWithTwoExceptions (choice 10 (i), EK 2 (C)): a full body is written field by field;
// a body with no field clears every employment field to its default (null, "0", "8") but keeps the venue and the pay
// type -- the two named exceptions -- and the same body again changes nothing and trails nothing.
func TestEmploymentAPIDB_APutReplacesWithTwoExceptions(t *testing.T) {
	e := newEmpWorld(t)
	id, ref := e.staffer(true)
	hire := day(t, "2026-03-02")
	full := tenant.EmploymentPut{
		ExternalRef: ref, EmploymentType: sp("full_time"), RegistrationStatus: sp("registered"),
		ContractHours: sp("37.5"), StandardHoursPerDay: sp("7.5"), HireDate: &hire,
		PayType: sp("hourly"), PayTypeFrom: day(t, "2026-03-02"),
	}
	res, err := e.put(full)
	if err != nil {
		t.Fatalf("a full PUT: %v", err)
	}
	got := res.Employment
	if !res.Changed || got.EmployeeID != id || strOf(got.EmploymentType) != "full_time" || strOf(got.RegistrationStatus) != "registered" ||
		got.ContractHours != "37.5" || got.StandardHoursPerDay != "7.5" || got.HireDate == nil || *got.HireDate != hire ||
		strOf(got.PayType) != "hourly" || got.PayTypeFrom == nil || got.PayTypeFrom.String() != "2026-03-02" || strOf(got.LocationRef) != e.refA {
		t.Fatalf("the full PUT answered %+v (changed %v)", got, res.Changed)
	}

	res, err = e.put(tenant.EmploymentPut{ExternalRef: ref})
	if err != nil {
		t.Fatalf("an empty PUT: %v", err)
	}
	got = res.Employment
	if got.EmploymentType != nil || got.RegistrationStatus != nil || got.HireDate != nil || got.ContractHours != "0" || got.StandardHoursPerDay != "8" {
		t.Errorf("an empty PUT left %+v, want every employment field cleared to null, \"0\", \"8\"", got)
	}
	if strOf(got.LocationRef) != e.refA || strOf(got.PayType) != "hourly" {
		t.Errorf("an empty PUT answered venue %s, pay type %s: the two exceptions keep %s and hourly", strOf(got.LocationRef), strOf(got.PayType), e.refA)
	}
	if n := e.count(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND location_id = $3`, e.tenant, id, e.venue); n != 1 {
		t.Error("an empty PUT moved the person")
	}

	trail := e.trailRows(id)
	res, err = e.put(tenant.EmploymentPut{ExternalRef: ref})
	if err != nil {
		t.Fatalf("the same PUT again: %v", err)
	}
	if res.Changed || e.trailRows(id) != trail {
		t.Errorf("the same PUT again: changed %v, trail %d -> %d; want nothing", res.Changed, trail, e.trailRows(id))
	}
	if _, err := e.put(full); err != nil {
		t.Fatal(err)
	}
	trail = e.trailRows(id)
	if res, err := e.put(full); err != nil || res.Changed || e.trailRows(id) != trail {
		t.Errorf("the full body again: %v, changed %v, trail %d -> %d; want nothing", err, res.Changed, trail, e.trailRows(id))
	}
}

// TestEmploymentAPIDB_AMoveCountsFromNextMondayAsAnAPIRow (choice 10, 00167): a new venue moves the profile now and
// clears the department; the unit row counts from next Monday (TransferWeek), source 'api', created_by NULL -- the
// marker's DEFAULT, no column the application writes. The answer's unitFrom is that Monday.
func TestEmploymentAPIDB_AMoveCountsFromNextMondayAsAnAPIRow(t *testing.T) {
	e := newEmpWorld(t)
	id, ref := e.staffer(true)
	var dep uuid.UUID
	if err := e.owner.QueryRow(e.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'm17-43 kitchen') RETURNING id`,
		e.tenant, e.venue).Scan(&dep); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE employees SET department_id = $3 WHERE tenant_id = $1 AND id = $2`, e.tenant, id, dep)
	from := workweek.TransferWeek(workweek.DateIn(time.Now(), e.zone)).Monday()

	res, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB)})
	if err != nil {
		t.Fatalf("a move: %v", err)
	}
	if strOf(res.Employment.LocationRef) != e.refB || res.Employment.UnitFrom == nil || *res.Employment.UnitFrom != from {
		t.Errorf("the move answered venue %s from %v, want %s from %s", strOf(res.Employment.LocationRef), res.Employment.UnitFrom, e.refB, from)
	}
	if n := e.count(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND location_id = $3 AND department_id IS NULL`, e.tenant, id, e.venueB); n != 1 {
		t.Error("the profile is not at venue b with no department")
	}
	if n := e.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND location_id = $3
	                 AND department_id IS NULL AND effective_from = $4::date AND source = 'api' AND created_by IS NULL`,
		e.tenant, id, e.venueB, from.String()); n != 1 {
		t.Errorf("%d unit rows at venue b from %s as source api with no writer, want 1", n, from)
	}
	rows := e.unitRows(id)
	if res, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB)}); err != nil || e.unitRows(id) != rows {
		t.Errorf("the same venue again: %v, unit rows %d -> %d (changed %v); want none", err, rows, e.unitRows(id), res.Changed)
	}
}

// TestEmploymentAPIDB_AMoveIntoALockedWeekIsRefusedAndWritesNothing (the new code week_locked): with venue b's week of
// the move locked, the move is ErrWeekLocked and the profile, the unit rows and the trail are as they were. CONTROL:
// the same move with no lock is written (the test above).
func TestEmploymentAPIDB_AMoveIntoALockedWeekIsRefusedAndWritesNothing(t *testing.T) {
	e := newEmpWorld(t)
	id, ref := e.staffer(true)
	e.lockAs(tenant.Unit{LocationID: e.venueB}, workweek.TransferWeek(workweek.DateIn(time.Now(), e.zone)))
	rows, trail := e.unitRows(id), e.trailRows(id)

	_, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB), EmploymentType: sp("part_time")})
	if !errors.Is(err, tenant.ErrWeekLocked) {
		t.Fatalf("a move into a locked week: %v, want ErrWeekLocked", err)
	}
	if n := e.count(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND location_id = $3 AND employment_type IS NULL`, e.tenant, id, e.venue); n != 1 {
		t.Error("the refused move changed the profile")
	}
	if e.unitRows(id) != rows || e.trailRows(id) != trail {
		t.Errorf("the refused move: unit rows %d -> %d, trail %d -> %d; want none", rows, e.unitRows(id), trail, e.trailRows(id))
	}
}

// TestEmploymentAPIDB_AFirstRowStartsPastTheUnitsLockedWeeks (choice 5 (i), 00161's p_onward): a person with no unit row
// hired on the Monday of W1 (three weeks back), with W1 and W3 of the unit locked, gets their first row from W4 (this
// week) -- never inside a locked week -- and the write is not refused. CONTROL: with no lock the row is from W1.
func TestEmploymentAPIDB_AFirstRowStartsPastTheUnitsLockedWeeks(t *testing.T) {
	e := newEmpWorld(t)
	w1 := e.week.Prev().Prev().Prev()
	hire := w1.Monday()
	unitB := tenant.Unit{LocationID: e.venueB}

	ctl, ctlRef := e.staffer(false)
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ctlRef, LocationRef: sp(e.refB), HireDate: &hire}); err != nil {
		t.Fatalf("CONTROL: a first row with no lock: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND effective_from = $3::date AND source = 'api'`,
		e.tenant, ctl, w1.Monday().String()); n != 1 {
		t.Fatalf("CONTROL: %d first rows from the hire week's Monday %s, want 1", n, w1.Monday())
	}

	id, ref := e.staffer(false)
	e.lockAs(unitB, w1)
	e.lockAs(unitB, e.week.Prev())
	res, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB), HireDate: &hire})
	if err != nil {
		t.Fatalf("a first row behind locked weeks: %v, want it written past them", err)
	}
	if n := e.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND effective_from = $3::date AND source = 'api'`,
		e.tenant, id, e.week.Monday().String()); n != 1 || e.unitRows(id) != 1 {
		t.Errorf("%d first rows from %s (of %d), want the one row from this week's Monday", n, e.week.Monday(), e.unitRows(id))
	}
	if res.Employment.UnitFrom == nil || *res.Employment.UnitFrom != e.week.Monday() {
		t.Errorf("unitFrom %v, want %s", res.Employment.UnitFrom, e.week.Monday())
	}
}

// TestEmploymentAPIDB_ArchivedAndForeignRefs: an archived person's PUT is ErrEmployeeArchived and writes nothing, but
// APIEmploymentByRef reads them; a ref the business never held is ErrUnknownEmployee; a venue ref only ANOTHER business
// holds is ErrUnknownVenueRef, the same as one no business holds.
func TestEmploymentAPIDB_ArchivedAndForeignRefs(t *testing.T) {
	e := newEmpWorld(t)
	id, ref := e.staffer(true)
	e.exec(`UPDATE employees SET status = 'deactivated' WHERE tenant_id = $1 AND id = $2`, e.tenant, id)
	trail := e.trailRows(id)
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ref, EmploymentType: sp("full_time")}); !errors.Is(err, tenant.ErrEmployeeArchived) {
		t.Errorf("an archived person's PUT: %v, want ErrEmployeeArchived", err)
	}
	if e.trailRows(id) != trail {
		t.Error("the refused PUT trailed")
	}
	got, err := e.staff.APIEmploymentByRef(e.ctx, e.tenant, ref)
	if err != nil || got.EmployeeID != id {
		t.Errorf("GET of an archived person: %+v, %v; want them read", got, err)
	}
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: empRef("never")}); !errors.Is(err, tenant.ErrUnknownEmployee) {
		t.Errorf("a ref never held: %v, want ErrUnknownEmployee", err)
	}

	_, live := e.staffer(true)
	for _, venue := range []string{e.foreignVenue, empRef("loc-none")} {
		if _, err := e.put(tenant.EmploymentPut{ExternalRef: live, LocationRef: sp(venue)}); !errors.Is(err, tenant.ErrUnknownVenueRef) {
			t.Errorf("venue ref %s: %v, want ErrUnknownVenueRef", venue, err)
		}
	}
}

// TestEmploymentAPIDB_ABusyUnitIsUnitBusyWithinTheBound (Kabul 16): with venue b's unit key held EXCLUSIVE by a locker
// (a head-office lock in progress), a move into venue b is ErrUnitBusy (503 unavailable) after the injected bound --
// not after the product's 5 s -- and writes nothing. CONTROL: with the key let go the same move is written.
func TestEmploymentAPIDB_ABusyUnitIsUnitBusyWithinTheBound(t *testing.T) {
	e := newEmpWorld(t)
	e.staff.HoldWeeks(worklock.HolderBoundedAt("200ms"))
	id, ref := e.staffer(true)
	l := e.holdUnitKey("hr-unit:" + e.tenant.String() + ":" + tenant.Unit{LocationID: e.venueB}.UnitText())
	rows, trail := e.unitRows(id), e.trailRows(id)
	start := time.Now()
	_, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB)})
	took := time.Since(start)
	if !errors.Is(err, tenant.ErrUnitBusy) {
		t.Fatalf("a move into a busy unit: %v, want ErrUnitBusy", err)
	}
	if took >= 3*time.Second {
		t.Errorf("the busy move answered after %s: the injected 200ms bound did not hold", took)
	}
	if e.unitRows(id) != rows || e.trailRows(id) != trail {
		t.Errorf("the busy move wrote: unit rows %d -> %d, trail %d -> %d", rows, e.unitRows(id), trail, e.trailRows(id))
	}
	l.release(e.wlWorld)
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB)}); err != nil {
		t.Fatalf("CONTROL: the same move with the key let go: %v", err)
	}
}

// TestHolder_TheBoundHookIsTestsOnly (Kabul 16): the hook that shortens Hold's wait cannot be set on a product path --
// HolderBoundedAt is named only in _test.go files, no product file builds a Holder with a field, worklock's own
// product files set the field nowhere -- and the product bound is still worklock.sql's 5s.
func TestHolder_TheBoundHookIsTestsOnly(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	// CONTROL (planted): the finder catches the two ways a product file could set the bound.
	for _, planted := range []struct{ path, src string }{
		{"cmd/tappa/main.go", "staff.HoldWeeks(worklock.Holder{bound: \"1ms\"})"},
		{"internal/domain/worklock/worklock.go", "func (h *Holder) shorten() { h.bound = \"1ms\" }"},
		{"internal/domain/worklock/worklock.go", "var quick = HolderBoundedAt(\"1ms\")"},
	} {
		if len(hookFindings(planted.path, planted.src)) == 0 {
			t.Errorf("CONTROL: the scan does not catch %q in %s", planted.src, planted.path)
		}
	}
	if got := hookFindings("cmd/tappa/main.go", "staff.HoldWeeks(worklock.Holder{})"); len(got) != 0 {
		t.Errorf("CONTROL: the production wiring is a finding: %v", got)
	}
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".tools", "mobile", "android", "node_modules":
				return filepath.SkipDir
			}
			// A nested checkout (a worktree under the tree) is another tree's product, not this one's.
			if _, e := os.Lstat(filepath.Join(path, ".git")); e == nil && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		for _, f := range hookFindings(filepath.ToSlash(path), string(b)) {
			t.Error(f)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 100 {
		t.Fatalf("anti-vacuity: %d product files scanned", scanned)
	}
	sql, err := os.ReadFile(filepath.Join(root, "db", "queries", "worklock.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sql), "set_config('lock_timeout', '5s', true)") {
		t.Error("worklock.sql's BoundLockTimeout no longer sets 5s: the product bound moved")
	}
}

// racingHolder is the production Holder that, once the keys are had, lets another writer commit before the write goes
// on -- the window between the first plan and the re-plan under the employee's row lock.
type racingHolder struct{ between func() }

func (h racingHolder) Hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []tenant.UnitWeek) ([]tenant.UnitWeek, error) {
	got, err := worklock.Holder{}.Hold(ctx, tx, tenantID, weeks)
	if err == nil {
		h.between()
	}
	return got, err
}

// TestEmploymentAPIDB_AUnitChangedWhileSavingIsUnitChanged (Kabul 16's second 503): another writer moves the person to
// venue b after the PUT's first plan and before its row lock; the re-plan under the lock differs (the move is no move
// any more), so the PUT is ErrUnitChanged (503 unavailable, the client repeats) and writes no unit row and no trail.
// CONTROL: the same PUT for a person nobody races is written.
func TestEmploymentAPIDB_AUnitChangedWhileSavingIsUnitChanged(t *testing.T) {
	e := newEmpWorld(t)
	id, ref := e.staffer(true)
	raced := false
	e.staff.HoldWeeks(racingHolder{between: func() {
		if !raced {
			raced = true
			e.exec(`UPDATE employees SET location_id = $3 WHERE tenant_id = $1 AND id = $2`, e.tenant, id, e.venueB)
		}
	}})
	rows, trail := e.unitRows(id), e.trailRows(id)
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB)}); !errors.Is(err, tenant.ErrUnitChanged) {
		t.Fatalf("a move raced by another writer: %v, want ErrUnitChanged", err)
	}
	if !raced {
		t.Fatal("PREMISE: the race did not run")
	}
	if e.unitRows(id) != rows || e.trailRows(id) != trail {
		t.Errorf("the raced move wrote: unit rows %d -> %d, trail %d -> %d", rows, e.unitRows(id), trail, e.trailRows(id))
	}

	e.staff.HoldWeeks(worklock.Holder{})
	ctl, ctlRef := e.staffer(true)
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ctlRef, LocationRef: sp(e.refB)}); err != nil {
		t.Fatalf("CONTROL: the same move unraced: %v", err)
	}
	if e.unitRows(ctl) != 2 {
		t.Errorf("CONTROL: %d unit rows, want the backfill row and the move's", e.unitRows(ctl))
	}
}

var (
	holderLiteral = regexp.MustCompile(`Holder\{\s*[a-zA-Z]`)
	boundAssign   = regexp.MustCompile(`\.bound\s*=`)
)

// hookFindings is what one product file does to Hold's test-only bound: names HolderBoundedAt, builds a Holder with a
// field, or -- in worklock's own files -- sets bound.
func hookFindings(path, src string) []string {
	var out []string
	if strings.Contains(src, "HolderBoundedAt") {
		out = append(out, path+": a product file names HolderBoundedAt")
	}
	if holderLiteral.MatchString(src) {
		out = append(out, path+": a product file builds a Holder with a field")
	}
	if strings.Contains(path, "/worklock/") && (strings.Contains(src, "bound:") || boundAssign.MatchString(src)) {
		out = append(out, path+": a worklock product file sets Holder.bound")
	}
	return out
}

// recordingHolder is the production Holder that keeps what Hold answered.
type recordingHolder struct{ got *[]tenant.UnitWeek }

func (h recordingHolder) Hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []tenant.UnitWeek) ([]tenant.UnitWeek, error) {
	got, err := worklock.Holder{}.Hold(ctx, tx, tenantID, weeks)
	*h.got = got
	return got, err
}

// TestEmploymentAPIDB_AFirstRowStartsPastAFutureLock (Kabul 8, case 4): with the unit's NEXT week locked (the latest
// locked week in the future), a person's first row from this week's hire is clamped to the Monday after that week, the
// belt passes (00161's p_onward finds no locked week from there on) and Hold named the future week. CONTROL: with no
// lock the first row is from the hire week's Monday and Hold names nothing.
func TestEmploymentAPIDB_AFirstRowStartsPastAFutureLock(t *testing.T) {
	e := newEmpWorld(t)
	var held []tenant.UnitWeek
	e.staff.HoldWeeks(recordingHolder{&held})
	unitB := tenant.Unit{LocationID: e.venueB}
	hire := e.week.Monday()

	ctl, ctlRef := e.staffer(false)
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ctlRef, LocationRef: sp(e.refB), HireDate: &hire}); err != nil {
		t.Fatalf("CONTROL: a first row with no lock: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND effective_from = $3::date AND source = 'api'`,
		e.tenant, ctl, hire.String()); n != 1 || len(held) != 0 {
		t.Fatalf("CONTROL: %d first rows from the hire week's Monday %s (want 1), Hold named %v (want nothing)", n, hire, held)
	}

	future := e.week.Next()
	e.lockAs(unitB, future)
	id, ref := e.staffer(false)
	res, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refB), HireDate: &hire})
	if err != nil {
		t.Fatalf("a first row behind a future lock: %v, want it written past it", err)
	}
	after := future.Next().Monday()
	if n := e.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND effective_from = $3::date AND source = 'api'`,
		e.tenant, id, after.String()); n != 1 || e.unitRows(id) != 1 {
		t.Errorf("%d first rows from %s (of %d), want the one row from the Monday after the future lock", n, after, e.unitRows(id))
	}
	if res.Employment.UnitFrom == nil || *res.Employment.UnitFrom != after {
		t.Errorf("unitFrom %v, want %s", res.Employment.UnitFrom, after)
	}
	named := false
	for _, w := range held {
		named = named || (w.Unit.UnitText() == unitB.UnitText() && w.Week == future)
	}
	if !named {
		t.Errorf("Hold answered %v, want it to name venue b's locked week %s", held, future)
	}
}

// TestEmploymentAPIDB_TheGateIsTheRMSMark (the M17-43 card's choice 2): EmploymentOpen is false for a business the
// operator has not marked connected and true once rms_connected_at is set (00166); a business with no row -- one that
// does not exist, or one RLS hides -- is an error, never "open". CONTROL: clearing the mark closes it again.
func TestEmploymentAPIDB_TheGateIsTheRMSMark(t *testing.T) {
	e := newEmpWorld(t)
	t.Cleanup(func() { e.exec(`UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, e.tenant) })
	if open, err := e.staff.EmploymentOpen(e.ctx, e.tenant); err != nil || open {
		t.Fatalf("an unmarked business: open %v, %v; want closed", open, err)
	}
	e.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, e.tenant)
	if open, err := e.staff.EmploymentOpen(e.ctx, e.tenant); err != nil || !open {
		t.Fatalf("a business marked connected: open %v, %v; want open", open, err)
	}
	if open, err := e.staff.EmploymentOpen(e.ctx, uuid.New()); err == nil || open {
		t.Errorf("a business with no row: open %v, %v; want an error and closed", open, err)
	}
	e.exec(`UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, e.tenant)
	if open, err := e.staff.EmploymentOpen(e.ctx, e.tenant); err != nil || open {
		t.Errorf("CONTROL: the mark cleared: open %v, %v; want closed", open, err)
	}
}
