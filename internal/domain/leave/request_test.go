package leave

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// requesterCalls is every call of NewRequester in src (a Go file): leave.NewRequester from another package, or a bare
// NewRequester inside this one.
func requesterCalls(t *testing.T, name string, src []byte) int {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	n := 0
	ast.Inspect(f, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.SelectorExpr:
			if fn.Sel.Name == "NewRequester" {
				n++
			}
		case *ast.Ident:
			if fn.Name == "NewRequester" {
				n++
			}
		}
		return true
	})
	return n
}

// TestNewRequester_IsCalledByTheStaffPageAlone (the coordinator's GO, 2026-12-26): a Requester names the person a
// request is written for, so it is built from a verified session only -- internal/handler/myleave is the one product
// caller (adminauth.Actor's rule: only Verify makes one). Every other non-test Go file of the repository calls
// NewRequester nowhere. The CONTROLs: the staff page does call it, and the scan counts a call in a twin.
func TestNewRequester_IsCalledByTheStaffPageAlone(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	staff := 0
	scanned := 0
	walk := func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		n := requesterCalls(t, path, src)
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		switch {
		case strings.HasPrefix(rel, "internal/handler/myleave/"):
			staff += n
		case n > 0:
			t.Errorf("%s builds a leave.Requester (%d calls); only internal/handler/myleave may, from the session", rel, n)
		}
		return nil
	}
	// The product's Go lives in four subtrees (no nested checkout is walked: TestScanScope_EveryTreeWalkIsWiredOrListed).
	for _, sub := range []string{"cmd", "internal", "test", "web"} {
		if err := filepath.WalkDir(filepath.Join(root, sub), walk); err != nil {
			t.Fatal(err)
		}
	}
	if scanned < 100 || staff == 0 {
		t.Errorf("CONTROL: %d files scanned, %d staff page calls", scanned, staff)
	}
	if requesterCalls(t, "twin.go", []byte("package x\nfunc f() { _ = leave.NewRequester(a, b) }\n")) != 1 {
		t.Error("CONTROL: the scan misses a call in a twin")
	}
}

// TestParseRequest_TakesTheThreeKindsAndNoPerson (U5-b): annual, unpaid and day off are taken; sick, maternity, weekly
// off and anything else are ErrInvalid; reversed and over-long ranges are ErrInvalid; an empty last day is the first.
func TestParseRequest_TakesTheThreeKindsAndNoPerson(t *testing.T) {
	for _, c := range RequestCodes() {
		got, err := ParseRequest(string(c), "2027-03-01", "")
		if err != nil || got.Code != c || got.Through != got.From {
			t.Errorf("%s: %+v, %v", c, got, err)
		}
	}
	if len(RequestCodes()) != 3 {
		t.Errorf("the request takes %d kinds, want 3", len(RequestCodes()))
	}
	for _, c := range []struct{ code, from, through string }{
		{"sick", "2027-03-01", ""}, {"maternity", "2027-03-01", ""}, {"weekly_off", "2027-03-01", ""}, {"Annual", "2027-03-01", ""},
		{"annual", "", ""}, {"annual", "2027-03-02", "2027-03-01"}, {"annual", "2027-03-01", "2028-03-02"}, {"annual", "1 March", ""},
	} {
		if _, err := ParseRequest(c.code, c.from, c.through); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", c, err)
		}
	}
}

// TestRequester_TheZeroValueCarriesNoOne: the zero Requester is not valid (Mark and Request refuse it).
func TestRequester_TheZeroValueCarriesNoOne(t *testing.T) {
	if (Requester{}).Valid() || NewRequester(uuid.Nil, uuid.New()).Valid() || NewRequester(uuid.New(), uuid.Nil).Valid() {
		t.Error("a requester without a business or a person is valid")
	}
	if !NewRequester(uuid.New(), uuid.New()).Valid() {
		t.Error("CONTROL: a full requester is not valid")
	}
}

// TestRequestHorizon_IsEighteenMonthsToTheDay (the coordinator's choice, 2026-12-26): the last day a request may reach
// is the same day of the month RequestHorizonMonths later, or that month's last day when it is shorter; a leap February
// keeps its 29th. ErrBeyondHorizon is an ErrInvalid (the page tells it apart by its own sentence).
func TestRequestHorizon_IsEighteenMonthsToTheDay(t *testing.T) {
	d := func(y int, m time.Month, day int) workweek.Date { return workweek.Date{Year: y, Month: m, Day: day} }
	tests := []struct {
		name        string
		today, want workweek.Date
	}{
		{"a plain day", d(2026, time.December, 26), d(2028, time.June, 26)},
		{"into a leap February", d(2026, time.August, 31), d(2028, time.February, 29)},
		{"into a common February", d(2027, time.August, 31), d(2029, time.February, 28)},
		{"a 31st into a 31-day month", d(2026, time.January, 31), d(2027, time.July, 31)},
		{"a leap day", d(2028, time.February, 29), d(2029, time.August, 29)},
		{"the year's last day", d(2026, time.December, 31), d(2028, time.June, 30)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestHorizon(tt.today); got != tt.want {
				t.Errorf("requestHorizon(%s) = %s, want %s", tt.today, got, tt.want)
			}
		})
	}
	if RequestHorizonMonths != 18 {
		t.Errorf("RequestHorizonMonths = %d, want the coordinator's 18", RequestHorizonMonths)
	}
	if !errors.Is(ErrBeyondHorizon, ErrInvalid) {
		t.Error("ErrBeyondHorizon is not an ErrInvalid")
	}
}

// TestRequestState_IsTheOutcomeOnly (U5-a): a rejection is NotApproved, whatever else the record carries; a cancellation
// outranks an approval (stateFrom's order); no decision is Waiting.
func TestRequestState_IsTheOutcomeOnly(t *testing.T) {
	for _, c := range []struct {
		approved, rejected, cancelled bool
		want                          RequestState
	}{
		{false, false, false, RequestWaiting}, {true, false, false, RequestApproved}, {false, true, false, RequestNotApproved},
		{true, false, true, RequestCancelled}, {false, true, true, RequestNotApproved},
	} {
		if got := requestState(c.approved, c.rejected, c.cancelled); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// TestTrailDetail_TheRequestCarriesNoTypeAndNoReason (M17-20's log rule, the card's widening of
// TestTrailDetail_CarriesNoTypeAndNoReason): the request's detail is the closed set's ids, its transition and its
// origin -- no type.
func TestTrailDetail_TheRequestCarriesNoTypeAndNoReason(t *testing.T) {
	b, err := json.Marshal(trailDetail{RecordID: uuid.NewString(), EmployeeID: uuid.NewString(), Transition: "born_" + statePending, Origin: originEmployee})
	if err != nil {
		t.Fatal(err)
	}
	if bad := leakedLeave(string(b)); bad != "" {
		t.Errorf("the request's detail %s carries %q", b, bad)
	}
	for _, c := range RequestCodes() {
		if strings.Contains(string(b), string(c)) {
			t.Errorf("the request's detail names %s", c)
		}
	}
	if leaverules.Code(originEmployee).Valid() {
		t.Error("PREMISE: the origin word is a leave code")
	}
}
