package leave

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestBirthStatus (choice 7, Q90 (b)): role x mode x type x operation.
func TestBirthStatus(t *testing.T) {
	branch := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{uuid.New()}}}
	head := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeAll}}
	owner := permission.Actor{Role: permission.RoleOwner, Scope: permission.Scope{Mode: permission.ModeAll}}
	unknown := permission.Actor{Role: "auditor", Scope: permission.Scope{Mode: permission.ModeAll}}
	crediting := []leaverules.Code{leaverules.Annual, leaverules.Sick, leaverules.Maternity, leaverules.Unpaid}
	rest := []leaverules.Code{leaverules.WeeklyOff, leaverules.DayOff}
	type actorCase struct {
		name string
		a    permission.Actor
	}
	actors := []actorCase{{"branch", branch}, {"head office", head}, {"owner", owner}, {"an unknown role", unknown}}
	for _, ac := range actors {
		for _, op := range []Op{OpMark, OpConfirm, OpPlan} {
			for _, approval := range []bool{false, true} {
				for _, code := range append(append([]leaverules.Code{}, crediting...), rest...) {
					tc := leaverules.TypeConfig{Code: code, Active: true, RequiresApproval: approval}
					got := BirthStatus(ac.a, tc, op)
					var want leaverules.Status
					isCrediting := code != leaverules.WeeklyOff && code != leaverules.DayOff
					isHead := ac.name == "head office" || ac.name == "owner"
					switch {
					case op == OpPlan:
						want = leaverules.Planned
					case isCrediting && !isHead:
						want = leaverules.Pending
					case approval:
						want = leaverules.Pending
					default:
						want = leaverules.Approved
					}
					if got != want {
						t.Errorf("%s x op %d x approval %v x %s: %v, want %v", ac.name, op, approval, code, got, want)
					}
				}
			}
		}
	}
	// The card's named rows.
	if BirthStatus(branch, leaverules.PresetTypes().Config(leaverules.WeeklyOff), OpMark) != leaverules.Approved {
		t.Error("a branch's weekly off on the preset is not approved")
	}
	if BirthStatus(branch, leaverules.PresetTypes().Config(leaverules.Annual), OpConfirm) != leaverules.Pending {
		t.Error("a branch's annual confirmation is not pending")
	}
}

// TestHomeUnit (M17-20's definition, step 2): the Monday's row; before the first row the earliest; no row Nil.
func TestHomeUnit(t *testing.T) {
	person := uuid.New()
	x, y := uuid.New(), uuid.New()
	monday := workweek.Date{Year: 2027, Month: time.March, Day: 1}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	row := func(loc uuid.UUID, from workweek.Date, created time.Time, id uuid.UUID) tenant.UnitAssignment {
		return tenant.UnitAssignment{ID: id, EmployeeID: person, Unit: tenant.Unit{LocationID: loc}, EffectiveFrom: from, CreatedAt: created}
	}
	rows := []tenant.UnitAssignment{row(x, monday, at, uuid.New()), row(y, monday.AddDays(14), at, uuid.New())}
	if got := homeUnit(rows, monday.AddDays(7)); got != x {
		t.Errorf("the row in force: %v, want X", got)
	}
	if got := homeUnit(rows, monday.AddDays(21)); got != y {
		t.Errorf("after the move: %v, want Y", got)
	}
	if got := homeUnit(rows, monday.AddDays(-7)); got != x {
		t.Errorf("before the first row: %v, want the earliest row (X), never the latest", got)
	}
	if got := homeUnit(nil, monday); got != uuid.Nil {
		t.Errorf("no row: %v, want uuid.Nil", got)
	}
	// The earliest row's tie-breaks: on the same start, the newest created_at; then the largest id.
	older, newer := row(x, monday, at, uuid.New()), row(y, monday, at.Add(time.Second), uuid.New())
	if got := earliest([]tenant.UnitAssignment{older, newer}).LocationID; got != y {
		t.Errorf("the same start: %v, want the newest row", got)
	}
	small := row(x, monday, at, uuid.UUID{0x01})
	large := row(y, monday, at, uuid.UUID{0xff})
	if got := earliest([]tenant.UnitAssignment{large, small}).LocationID; got != y {
		t.Errorf("the same start and stamp: %v, want the largest id", got)
	}
}

// TestInView: every Monday the days touch is asked; a row-less person is out of a branch's view, in head office's.
func TestInView(t *testing.T) {
	s := &Service{home: homeUnit, matrix: permission.Decide}
	person := uuid.New()
	a, b := uuid.New(), uuid.New()
	monday := workweek.Date{Year: 2027, Month: time.March, Day: 1}
	rows := []tenant.UnitAssignment{
		{ID: uuid.New(), EmployeeID: person, Unit: tenant.Unit{LocationID: a}, EffectiveFrom: monday.AddDays(-70)},
		{ID: uuid.New(), EmployeeID: person, Unit: tenant.Unit{LocationID: b}, EffectiveFrom: monday.AddDays(7)},
	}
	branchA := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{a}}}
	head := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeAll}}
	if !s.inView(branchA, permission.ActLeaveRead, rows, monday, monday.AddDays(6)) {
		t.Error("A's week is out of A's view")
	}
	if s.inView(branchA, permission.ActLeaveRead, rows, monday.AddDays(6), monday.AddDays(7)) {
		t.Error("a range reaching B's week is in A's view")
	}
	if s.inView(branchA, permission.ActLeaveRead, nil, monday, monday) {
		t.Error("a row-less person is in a branch's view")
	}
	if !s.inView(head, permission.ActLeaveRead, nil, monday, monday) {
		t.Error("a row-less person is out of head office's view")
	}
	if s.inView(head, permission.ActLeaveRead, rows, monday.AddDays(1), monday) {
		t.Error("a reversed range is in view")
	}
}

// TestGateRefusal (M17-22 round 2, security): a limit's refusal that counted a live record out of the reader's view is
// ErrGateWithheld -- sick, maternity and unpaid's lock; annual's counter is the named cost and stays typed, and so does
// every reason when every counted record is in view (and always for head office). A record of a code the reason does
// not count (a weekly off at B) withholds nothing.
func TestGateRefusal(t *testing.T) {
	s := &Service{home: homeUnit, matrix: permission.Decide}
	a, b := uuid.New(), uuid.New()
	monday := workweek.Date{Year: 2027, Month: time.March, Day: 1}
	rows := []tenant.UnitAssignment{
		{ID: uuid.New(), Unit: tenant.Unit{LocationID: a}, EffectiveFrom: monday},
		{ID: uuid.New(), Unit: tenant.Unit{LocationID: b}, EffectiveFrom: monday.AddDays(7)},
	}
	branchA := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{a}}}
	head := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeAll}}
	at := func(code leaverules.Code, d workweek.Date) liveRecord {
		return liveRecord{id: uuid.New(), rule: leaverules.Record{Code: code, From: d, Through: d, Status: leaverules.Approved}}
	}
	inA, inB := monday.AddDays(1), monday.AddDays(8)
	for _, c := range []struct {
		name     string
		who      permission.Actor
		reason   leaverules.Reason
		records  []liveRecord
		withheld bool
	}{
		{"sick, B's sick day", branchA, leaverules.ReasonSickLimit, []liveRecord{at(leaverules.Sick, inB)}, true},
		{"sick, A's sick day", branchA, leaverules.ReasonSickLimit, []liveRecord{at(leaverules.Sick, inA)}, false},
		{"sick, B's sick day, head office", head, leaverules.ReasonSickLimit, []liveRecord{at(leaverules.Sick, inB)}, false},
		{"maternity, B's maternity", branchA, leaverules.ReasonMaternityLimit, []liveRecord{at(leaverules.Maternity, inB)}, true},
		{"maternity, B's sick day only", branchA, leaverules.ReasonMaternityLimit, []liveRecord{at(leaverules.Sick, inB)}, false},
		{"unpaid, B's sick day", branchA, leaverules.ReasonUnpaidLocked, []liveRecord{at(leaverules.Sick, inB)}, true},
		{"unpaid, B's maternity", branchA, leaverules.ReasonUnpaidLocked, []liveRecord{at(leaverules.Maternity, inB)}, true},
		{"unpaid, B's weekly off", branchA, leaverules.ReasonUnpaidLocked, []liveRecord{at(leaverules.WeeklyOff, inB)}, false},
		{"annual, B's annual (the named cost)", branchA, leaverules.ReasonAnnualUsedUp, []liveRecord{at(leaverules.Annual, inB)}, false},
		{"weekly cap, B's weekly off", branchA, leaverules.ReasonWeeklyOffCap, []liveRecord{at(leaverules.WeeklyOff, inB)}, false},
	} {
		err := s.gateRefusal(c.who, c.reason, c.records, rows)
		if c.withheld {
			if !errors.Is(err, ErrGateWithheld) || errors.Is(err, ErrGate) {
				t.Errorf("%s: %v, want the neutral refusal", c.name, err)
			}
			continue
		}
		var g *GateError
		if !errors.As(err, &g) || g.Reason != c.reason {
			t.Errorf("%s: %v, want the typed %s", c.name, err, c.reason)
		}
	}
}

// TestParse: the boundary's refusals (400) echo no input.
func TestParse(t *testing.T) {
	id := uuid.New().String()
	for _, c := range []struct {
		name                  string
		emp, code, from, thru string
		ok                    bool
	}{
		{"one day", id, "annual", "2027-03-01", "", true},
		{"a range of 366 days", id, "sick", "2027-01-01", "2028-01-01", true},
		{"367 days", id, "sick", "2027-01-01", "2028-01-02", false},
		{"reversed", id, "sick", "2027-03-02", "2027-03-01", false},
		{"an unknown code", id, "holiday", "2027-03-01", "", false},
		{"a bad date", id, "annual", "2027-02-30", "", false},
		{"a bad id", "nope", "annual", "2027-03-01", "", false},
		{"the nil id", uuid.Nil.String(), "annual", "2027-03-01", "", false},
	} {
		_, err := ParseMark(c.emp, c.code, c.from, c.thru)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want ok=%v", c.name, err, c.ok)
		}
		if err != nil && (!errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), c.code) && c.code != "") {
			t.Errorf("%s: %q is not the bare ErrInvalid", c.name, err)
		}
	}

	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = uuid.New().String()
		}
		return out
	}
	one := ids(1)
	for _, c := range []struct {
		name     string
		ids      []string
		decision string
		reason   string
		ok       bool
	}{
		{"one approval", one, "approve", "", true},
		{"a hundred", ids(100), "approve", "", true},
		{"a hundred and one", ids(101), "approve", "", false},
		{"none", nil, "approve", "", false},
		{"a repeated id", []string{one[0], one[0]}, "approve", "", false},
		{"an approval with a reason", one, "approve", "because", false},
		{"a rejection with its reason", one, "reject", "  Too many at once  ", true},
		{"a rejection without a reason", one, "reject", "   ", false},
		{"a rejection of 1000 characters", one, "reject", strings.Repeat("é", 1000), true},
		{"a rejection of 1001 characters", one, "reject", strings.Repeat("é", 1001), false},
		{"a NUL in the reason", one, "reject", "a\x00b", false},
		{"an unknown decision", one, "maybe", "", false},
	} {
		got, err := ParseDecide(c.ids, c.decision, c.reason)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want ok=%v", c.name, err, c.ok)
		}
		if err == nil && !got.Approve && got.Reason != strings.TrimSpace(c.reason) {
			t.Errorf("%s: the reason %q is not trimmed", c.name, got.Reason)
		}
	}
}

// TestLeaveRefusal maps 00144's belts by constraint name and SQLSTATE.
func TestLeaveRefusal(t *testing.T) {
	for _, c := range []struct {
		pg   pgconn.PgError
		want error
	}{
		{pgconn.PgError{Code: "TL001", ConstraintName: "leave_one_live_record_a_day"}, ErrOverlap},
		{pgconn.PgError{Code: "TL002", ConstraintName: "leave_steps_follow_the_lifecycle"}, ErrNotPending},
		{pgconn.PgError{Code: "23505", ConstraintName: "leave_steps_one_per_record_key"}, ErrNotPending},
		{pgconn.PgError{Code: "42501", ConstraintName: "leave_not_on_own_row"}, ErrOwnRow},
		{pgconn.PgError{Code: "23514", ConstraintName: "leave_approval_needs_head_office"}, ErrNeedsHeadOffice},
		{pgconn.PgError{Code: "23514", ConstraintName: "leave_decision_needs_head_office"}, ErrHeadOfficeOnly},
		{pgconn.PgError{Code: "23514", ConstraintName: "leave_decision_needs_active_decider"}, ErrInactiveDecider},
		{pgconn.PgError{Code: "23514", ConstraintName: "leave_decision_four_eyes"}, ErrWrittenByYou},
	} {
		pg := c.pg
		if got := leaveRefusal(&pg); !errors.Is(got, c.want) {
			t.Errorf("%s / %s: %v, want %v", c.pg.Code, c.pg.ConstraintName, got, c.want)
		}
	}
	other := &pgconn.PgError{Code: "23514", ConstraintName: "leave_steps_reason_length"}
	if got := leaveRefusal(other); got != error(other) {
		t.Errorf("an unmapped CHECK is mapped: %v", got)
	}
}

// TestTrailDetail_CarriesNoTypeAndNoReason (M17-20's log rule, choice 11): the audit detail's fields are the closed
// set; none is the type or a reason. The CONTROL: a detail that names the type is caught by the same scan.
func TestTrailDetail_CarriesNoTypeAndNoReason(t *testing.T) {
	want := []string{"employee_id", "origin", "record_id", "self_decided", "self_reviewed_own_entry", "transition"}
	var got []string
	ty := reflect.TypeOf(trailDetail{})
	for i := range ty.NumField() {
		got = append(got, strings.Split(ty.Field(i).Tag.Get("json"), ",")[0])
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the detail's fields are %v, want %v", got, want)
	}
	b, err := json.Marshal(trailDetail{RecordID: uuid.NewString(), EmployeeID: uuid.NewString(), Transition: "born_approved", Origin: originWorkHours, SelfDecided: true})
	if err != nil {
		t.Fatal(err)
	}
	if bad := leakedLeave(string(b)); bad != "" {
		t.Errorf("the detail %s carries %q", b, bad)
	}
	// CONTROL: a fake writer that puts the type in the detail is caught.
	type leaky struct {
		RecordID string `json:"record_id"`
		Type     string `json:"type"`
	}
	b, _ = json.Marshal(leaky{RecordID: uuid.NewString(), Type: string(leaverules.Sick)})
	if leakedLeave(string(b)) == "" {
		t.Error("CONTROL: a detail naming the type is not caught")
	}
}

// leakedLeave is the first leave type code, or the word "reason", a detail carries; "" for none.
func leakedLeave(detail string) string {
	for _, c := range leaverules.Codes() {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(string(c)) + `\b`).MatchString(detail) {
			return string(c)
		}
	}
	if strings.Contains(detail, "reason") {
		return "reason"
	}
	return ""
}

// TestLeave_NoCodeReadsAPgErrorsDetail (M17-20 audit, §7): a CHECK violation's PgError.Detail carries the failing row
// -- the type and a rejection's reason. No non-test file of this package or of the panel's leave handler reads a
// .Detail field. The CONTROL: the scan catches a source that does.
func TestLeave_NoCodeReadsAPgErrorsDetail(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join("..", "..", "handler", "leave.go"))
	scanned := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		scanned++
		if n := detailReads(t, f, string(src)); n > 0 {
			t.Errorf("%s reads a .Detail field %d time(s): PgError.Detail carries the failing row", f, n)
		}
	}
	if scanned < 6 {
		t.Errorf("PREMISE: %d files scanned", scanned)
	}
	if detailReads(t, "control.go", "package x\nfunc f(pg *P) string { return pg.Detail }\n") != 1 {
		t.Error("CONTROL: a .Detail read is not caught")
	}
	if detailReads(t, "control.go", "package x\n// pg.Detail is never read\nfunc f() {}\n") != 0 {
		t.Error("CONTROL: a comment is read as code")
	}
}

func detailReads(t *testing.T, name, src string) int {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	n := 0
	ast.Inspect(file, func(node ast.Node) bool {
		if sel, ok := node.(*ast.SelectorExpr); ok && sel.Sel.Name == "Detail" {
			n++
		}
		return true
	})
	return n
}
