package worklock_test

// lockorder_test.go -- M17-31's lock-order inventory ("Kilit sırası taraması", choice 9) and the tap's "beklemez"
// (§4.6), read from the source; and the pure words (the declaration, the belt's DETAIL, a punch's unit, the late
// counter).

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

const repoRoot = "../../.."

func readSource(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// funcBody is the source of the function whose declaration line starts with decl, up to the next top-level "\n}\n".
func funcBody(t *testing.T, src, decl string) string {
	t.Helper()
	i := strings.Index(src, decl)
	if i < 0 {
		t.Fatalf("no %q in the source", decl)
	}
	j := strings.Index(src[i:], "\n}\n")
	if j < 0 {
		t.Fatalf("%q has no end", decl)
	}
	return src[i : i+j]
}

// TestLockOrder_EveryStoppedWriterTakesTheUnitKeysFirst is the lock-order inventory (choice 9): every writer the week
// lock stops opens its transaction through the unit keys -- tenant.HeldWrite, or manual's WithinWeeks -- and the
// keys come before its actor mark and every key of its own ('punch-decision:', the person's leave and tap locks).
// The business-day writers are the one named exception (worklock/cutoff.go): their check reads under the person's
// lock and takes no key; 00161's belt takes each unit's key itself, without waiting.
func TestLockOrder_EveryStoppedWriterTakesTheUnitKeysFirst(t *testing.T) {
	for _, c := range []struct {
		file, decl, keys string
		after            []string
	}{
		// Record is decide(…, false) since M17-30's Decidable (decide(…, true), its question): the keys are decide's.
		{"internal/domain/review/review.go", "func (r *Reviewer) decide(", "tenant.HeldWrite(", []string{"LockPunchDecision(", "gate("}},
		{"internal/domain/void/void.go", "func (s *Service) run(", "tenant.HeldWrite(", []string{"actor.Mark(", "LockPunchDecision("}},
		{"internal/domain/leave/leave.go", "func (s *Service) Mark(", "tenant.HeldWrite(", []string{"actor.Mark(", "lockPerson("}},
		{"internal/domain/leave/leave.go", "func (s *Service) Confirm(", "tenant.HeldWrite(", []string{"actor.Mark(", "lockPerson("}},
		{"internal/domain/leave/leave.go", "func (s *Service) Cancel(", "tenant.HeldWrite(", []string{"actor.Mark(", "lockPerson("}},
		{"internal/domain/leave/decide.go", "func (s *Service) Decide(", "tenant.HeldWrite(", []string{"actor.Mark(", "lockPerson("}},
		{"internal/domain/tenant/staff.go", "func (s *Staff) Move(", "HeldWrite(", []string{"c.Actor.Mark(", "MoveEmployee("}},
		{"internal/domain/manual/manual.go", "func (r *Recorder) Record(", "r.WithinWeeks(", []string{"write(e)"}},
		// The keyed call (the nil-weeks path above it is WithinFirst's: no keys, by design).
		{"internal/domain/manual/manual.go", "func (r *Recorder) WithinWeeks(", "worklock.Hold(", []string{"r.within(ctx, tenantID, employeeID, hold,"}},
		{"internal/domain/manual/manual.go", "func (r *Recorder) within(", "hold(ctx, tx)", []string{"first(ctx, tx)", "r.lock(ctx, tx"}},
		{"internal/domain/claim/decide.go", "func (s *Service) Decide(", "s.rec.WithinWeeks(", []string{"deciderInScope(", "InsertPunchClaimDecision("}},
		// M17-43, /v1's employment PUT -- a NAMED EXCEPTION (the card's choice 5): its transaction is the /v1 runner's,
		// whose marker, lazy delete and idempotency claim come first (ADR 0028 §8: the claim is the work's
		// transaction's). Their rows are the business's, the key's and the Idempotency-Key's, and no writer holding a
		// unit key touches api_idempotency, so there is no cycle. Within the work the keys come before its own locks.
		{"internal/domain/tenant/employmentapi.go", "func (s *Staff) putEmployment(", "s.weeks.Hold(", []string{"LockEmployeeForAPI(", "LockEmployeePayPeriods("}},
	} {
		body := funcBody(t, readSource(t, c.file), c.decl)
		k := strings.Index(body, c.keys)
		if k < 0 {
			t.Errorf("%s %s takes no unit keys (%s)", c.file, c.decl, c.keys)
			continue
		}
		for _, a := range c.after {
			if i := strings.Index(body, a); i >= 0 && i < k {
				t.Errorf("%s %s: %s comes before the unit keys (%s)", c.file, c.decl, a, c.keys)
			} else if i < 0 {
				t.Errorf("%s %s: no %s after the unit keys -- the inventory is stale", c.file, c.decl, a)
			}
		}
	}
	// THE SCOPE BEFORE THE KEYS (M17-31 security LOW 1): every writer that hands the keys a unit-week read wraps that
	// read in tenant.InScope, so a branch manager's out-of-scope target takes no key and its answer is the writer's own
	// 404. The claim's decision is wrapped too (its approval is head office's alone, 00134, so the wrapper keeps every
	// unit-week; a rejection takes no key). Named exceptions: Staff.Move (head office alone at the route -- the M17-31
	// card's named choice; its domain check is M17-37's open LOW) and manual's two keyed internals (WithinWeeks,
	// within), which hold what their callers' already-wrapped reads hand them.
	for _, c := range []struct{ file, decl, keys string }{
		{"internal/domain/review/review.go", "func (r *Reviewer) decide(", "tenant.HeldWrite("},
		{"internal/domain/void/void.go", "func (s *Service) run(", "tenant.HeldWrite("},
		{"internal/domain/leave/leave.go", "func (s *Service) Mark(", "tenant.HeldWrite("},
		{"internal/domain/leave/leave.go", "func (s *Service) Confirm(", "tenant.HeldWrite("},
		{"internal/domain/leave/leave.go", "func (s *Service) Cancel(", "tenant.HeldWrite("},
		{"internal/domain/leave/decide.go", "func (s *Service) Decide(", "tenant.HeldWrite("},
		{"internal/domain/manual/manual.go", "func (r *Recorder) Record(", "r.WithinWeeks("},
		{"internal/domain/claim/decide.go", "func (s *Service) Decide(", "s.rec.WithinWeeks("},
	} {
		body := funcBody(t, readSource(t, c.file), c.decl)
		if n, k := strings.Count(body, "tenant.InScope("), strings.Count(body, c.keys); k == 0 || n < k {
			t.Errorf("%s %s: %d unit-week reads wrapped in tenant.InScope for %d keyed calls (%s)", c.file, c.decl, n, k, c.keys)
		}
	}
	// The claim's approval keeps WithinFirst nowhere: its keys are WithinWeeks's.
	if strings.Contains(readSource(t, "internal/domain/claim/decide.go"), ".WithinFirst(") {
		t.Error("claim's Decide calls WithinFirst: its unit keys would not be taken")
	}
	// Hold's statement is the transaction's: the declaration and the keys in ONE statement, the bound before it and the
	// restore after. Hold is hold with no test bound (M17-43, Kabul 16: a test's shorter bound is set between the bound
	// and the keys, so the restore is the LAST RestoreLockTimeout).
	src := readSource(t, "internal/domain/worklock/worklock.go")
	if pub := funcBody(t, src, "func Hold("); !strings.Contains(pub, `hold(ctx, tx, tenantID, weeks, "")`) {
		t.Errorf("Hold does not run hold with no test bound:\n%s", pub)
	}
	hold := funcBody(t, src, "func hold(")
	b, h, r := strings.Index(hold, "BoundLockTimeout("), strings.Index(hold, "HoldUnitWeeks("), strings.LastIndex(hold, "RestoreLockTimeout(")
	if b < 0 || h < 0 || r < 0 || !(b < h && h < r) {
		t.Errorf("Hold is not bound → keys and declaration → restore (%d, %d, %d)", b, h, r)
	}
	q := readSource(t, "db/queries/worklock.sql")
	hq := q[strings.Index(q, "-- name: HoldUnitWeeks"):]
	hq = hq[:strings.Index(hq[1:], "-- name:")+1]
	if !strings.Contains(hq, "pg_advisory_xact_lock_shared") || !strings.Contains(hq, "set_config('tappa.hr_unit_weeks'") ||
		!strings.Contains(hq, "ORDER BY") {
		t.Errorf("HoldUnitWeeks is not one ordered statement of shared keys and the declaration:\n%s", hq)
	}
}

// TestLockOrder_TheTapWaitsOnNoUnitKey ("beklemez", §4.6): the tap path names no unit key -- no file of checkin, tap,
// sun or the sandbox mentions worklock, the unit keys or the week's belt -- and 00162 binds manual records only.
func TestLockOrder_TheTapWaitsOnNoUnitKey(t *testing.T) {
	for _, dir := range []string{"internal/domain/checkin", "internal/domain/tap", "internal/sun", "internal/sandbox"} {
		entries, err := os.ReadDir(filepath.Join(repoRoot, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			src := readSource(t, filepath.Join(dir, e.Name()))
			for _, word := range []string{"worklock", "HeldWrite", "WithinWeeks", "hr-unit:", "HoldUnitWeeks", "hr_unit_weeks"} {
				if strings.Contains(src, word) {
					t.Errorf("%s/%s names %q: the tap must wait on no unit key", dir, e.Name(), word)
				}
			}
		}
	}
	m := readSource(t, "db/migrations/00162_hold_a_manual_record_to_its_week.sql")
	if !strings.Contains(m, "WHEN (NEW.channel = 'manual')") {
		t.Error("00162's belt is not WHEN (NEW.channel = 'manual')")
	}
}

// TestLockOrder_PeekIsOnlyAQuestionsHolder (M17-35 final gate, security LOW): worklock.Peek takes no unit key, so a
// write behind it would not serialize with a lock. Product code names it only in a question's own branch -- the closed
// list below, each file with the one guarded line that picks it. A new user is a decision: add it here with its guard.
func TestLockOrder_PeekIsOnlyAQuestionsHolder(t *testing.T) {
	allowed := map[string]string{
		"internal/domain/void/void.go":     "if mode == voidAsk {\n\t\tholder = worklock.Peek{}",
		"internal/domain/review/review.go": "if ask {\n\t\tholder = worklock.Peek{}",
	}
	err := filepath.WalkDir(filepath.Join(repoRoot, "internal"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		if rel == "internal/domain/worklock/worklock.go" {
			return nil
		}
		src := readSource(t, rel)
		n := strings.Count(src, "worklock.Peek{}")
		guard, ok := allowed[rel]
		switch {
		case n == 0 && ok:
			t.Errorf("%s is on Peek's list but uses no worklock.Peek{}", rel)
		case n > 0 && !ok:
			t.Errorf("%s uses worklock.Peek{}: a writer's holder is worklock.Holder (Peek is a question's)", rel)
		case n > 0 && (n != 1 || !strings.Contains(src, guard)):
			t.Errorf("%s uses worklock.Peek{} %d time(s) outside its guard %q", rel, n, guard)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUnitWeek_TheDeclarationAndItsOrder(t *testing.T) {
	loc := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	dep := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	mon := workweek.WeekOf(workweek.Date{Year: 2026, Month: 11, Day: 4})
	venue := tenant.UnitWeek{Unit: tenant.Unit{LocationID: loc}, Week: mon}
	dept := tenant.UnitWeek{Unit: tenant.Unit{LocationID: loc, DepartmentID: &dep}, Week: mon, Onward: true}
	if got := venue.Declared(); got != loc.String()+":-:2026-11-02" {
		t.Errorf("a venue unit's entry %q", got)
	}
	if got := dept.Declared(); got != loc.String()+":"+dep.String()+":2026-11-02+" {
		t.Errorf("an onward department entry %q", got)
	}
	if !dept.Covers(dept.Unit, mon.Next()) || venue.Covers(venue.Unit, mon.Next()) || venue.Covers(dept.Unit, mon) {
		t.Error("Covers: an onward entry covers later weeks of its own unit only; a plain one its own week only")
	}
	got := tenant.NormalUnitWeeks([]tenant.UnitWeek{venue, dept, venue})
	if len(got) != 2 || !tenant.SameUnitWeeks(got, []tenant.UnitWeek{dept, venue}) {
		t.Errorf("NormalUnitWeeks %v: want the two, without the repeat", got)
	}
}

func TestWeekBelt_MapsTheDetailsState(t *testing.T) {
	loc := uuid.New()
	pg := func(detail string) error {
		return &pgconn.PgError{Code: "55000", ConstraintName: "week_locked", Message: "week is locked", Detail: detail}
	}
	err, ok := tenant.WeekBelt(pg("state=locked week_start=2026-11-02 location_id=" + loc.String() + " department_id=-"))
	var wl *tenant.WeekLockedError
	if !ok || !errors.As(err, &wl) || !errors.Is(err, tenant.ErrWeekLocked) || wl.At.Unit.LocationID != loc ||
		wl.At.Unit.DepartmentID != nil || wl.At.Week.Monday().String() != "2026-11-02" {
		t.Errorf("state=locked: %v, %v", err, ok)
	}
	if err, ok := tenant.WeekBelt(pg("state=busy week_start=2026-11-02")); !ok || !errors.Is(err, tenant.ErrUnitBusy) {
		t.Errorf("state=busy: %v, %v", err, ok)
	}
	if err, ok := tenant.WeekBelt(pg("state=undeclared")); !ok || !errors.Is(err, tenant.ErrUnitChanged) {
		t.Errorf("state=undeclared: %v, %v", err, ok)
	}
	other := &pgconn.PgError{Code: "23514", ConstraintName: "void_not_own_record"}
	if err, ok := tenant.WeekBelt(other); ok || err != other {
		t.Errorf("another refusal: %v, %v; want it as it came", err, ok)
	}
}

func TestUnitOf_AVisitorFallsToTheVenuesUnit(t *testing.T) {
	a, b, dep := uuid.New(), uuid.New(), uuid.New()
	home := tenant.Unit{LocationID: a, DepartmentID: &dep}
	if got := workhours.UnitOf(home, true, a); got.UnitText() != home.UnitText() {
		t.Errorf("a punch at the home venue is the home unit's, got %s", got.UnitText())
	}
	if got := workhours.UnitOf(home, true, b); got.UnitText() != b.String()+":-" {
		t.Errorf("a punch elsewhere is the venue unit's, got %s", got.UnitText())
	}
	if got := workhours.UnitOf(tenant.Unit{}, false, b); got.UnitText() != b.String()+":-" {
		t.Errorf("a unit-less person's punch is the venue unit's, got %s", got.UnitText())
	}
}

func TestLateCount_RowsBeyondTheSnapshot(t *testing.T) {
	p, q, r := uuid.New(), uuid.New(), uuid.New()
	snap := []store.ListWeekLockPeopleRow{{EmployeeID: p, RowsSeen: 2}, {EmployeeID: q, RowsSeen: 3}}
	punches := func(n int) []workhours.Punch { return make([]workhours.Punch, n) }
	live := []workhours.Person{
		{EmployeeID: p, Punches: punches(3)}, // one late
		{EmployeeID: q, Punches: punches(1)}, // fewer (a void): never below zero
		{EmployeeID: r, Punches: punches(2)}, // not in the snapshot: every row
	}
	if got := worklock.LateCount(snap, live); got != 3 {
		t.Errorf("LateCount %d, want 3", got)
	}
}

// TestOpen_NothingIsEveryCountZero (M17-31 Kabul: "sıfır sayılar 'Nothing is open.'"): the zero list is Nothing; each of
// the eight counts alone at 1 is not.
func TestOpen_NothingIsEveryCountZero(t *testing.T) {
	if !(worklock.Open{}).Nothing() {
		t.Error("the zero list is not Nothing")
	}
	for name, set := range map[string]func(*worklock.Open){
		"(1) PendingPunches": func(o *worklock.Open) { o.PendingPunches = 1 },
		"(2) PendingClaims":  func(o *worklock.Open) { o.PendingClaims = 1 },
		"(3) PendingLeave":   func(o *worklock.Open) { o.PendingLeave = 1 },
		"(4) PlannedLabels":  func(o *worklock.Open) { o.PlannedLabels = 1 },
		"(5) LeaveOnPunched": func(o *worklock.Open) { o.LeaveOnPunched = 1 },
		"(6) ReviewDays":     func(o *worklock.Open) { o.ReviewDays = 1 },
		"(7) OddRawDays":     func(o *worklock.Open) { o.OddRawDays = 1 },
		"(8) NoPunch":        func(o *worklock.Open) { o.NoPunch = 1 },
	} {
		var o worklock.Open
		set(&o)
		if o.Nothing() {
			t.Errorf("%s at 1 is Nothing", name)
		}
	}
}
