package leave

// editor_test.go -- the shift editor's day types (M17-17), pure: the gate table by employment type, the day's active
// code, what a branch is drawn (a withheld reason open, no sick or maternity badge) and the badges' one count.

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

var (
	editorDay    = workweek.Date{Year: 2026, Month: time.June, Day: 17}
	editorOwner  = permission.Actor{Role: permission.RoleOwner, Scope: permission.Scope{Mode: permission.ModeAll}}
	editorBranch = permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{uuid.New()}}}
	editorConfig = Config{Types: leaverules.PresetTypes(), Settings: leaverules.PresetSettings()}
	everyRecord  = func(liveRecord) bool { return true }
	noRecord     = func(liveRecord) bool { return false }
)

func typesByCode(d DayTypes) map[leaverules.Code]DayType {
	out := map[leaverules.Code]DayType{}
	for _, t := range d.Types {
		out[t.Code] = t
	}
	return out
}

// TestDayTypes_TheGateTable: the six buttons by employment type, as the gate answers them (HR-REF §3.3.2).
func TestDayTypes_TheGateTable(t *testing.T) {
	closed := func(r leaverules.Reason) DayType { return DayType{Reason: r} }
	open := DayType{Open: true}
	tests := []struct {
		name     string
		staffing leaverules.Staffing
		want     map[leaverules.Code]DayType
	}{
		{"full time", leaverules.FullTime, map[leaverules.Code]DayType{
			leaverules.WeeklyOff: open, leaverules.Annual: open, leaverules.Sick: open, leaverules.Maternity: open,
			leaverules.DayOff: closed(leaverules.ReasonNoDayOffForFullTime),
			leaverules.Unpaid: closed(leaverules.ReasonUnpaidLocked),
		}},
		{"not full time", leaverules.NotFullTime, map[leaverules.Code]DayType{
			leaverules.DayOff:    open,
			leaverules.WeeklyOff: closed(leaverules.ReasonOnlyDayOff), leaverules.Annual: closed(leaverules.ReasonOnlyDayOff),
			leaverules.Unpaid: closed(leaverules.ReasonOnlyDayOff), leaverules.Sick: closed(leaverules.ReasonOnlyDayOff),
			leaverules.Maternity: closed(leaverules.ReasonOnlyDayOff),
		}},
		{"employment type unset", leaverules.StaffingUnset, map[leaverules.Code]DayType{
			leaverules.WeeklyOff: closed(leaverules.ReasonNoEmploymentType), leaverules.DayOff: closed(leaverules.ReasonNoEmploymentType),
			leaverules.Annual: closed(leaverules.ReasonNoEmploymentType), leaverules.Unpaid: closed(leaverules.ReasonNoEmploymentType),
			leaverules.Sick: closed(leaverules.ReasonNoEmploymentType), leaverules.Maternity: closed(leaverules.ReasonNoEmploymentType),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := dayTypesOf(editorOwner, leaverules.Planning, editorDay, tt.staffing, facts{}, editorConfig, everyRecord)
			if !got.Markable || len(got.Types) != len(leaverules.Codes()) {
				t.Fatalf("markable %v, %d types; want markable and six", got.Markable, len(got.Types))
			}
			by := typesByCode(got)
			for code, want := range tt.want {
				g := by[code]
				if g.Open != want.Open || g.Reason != want.Reason {
					t.Errorf("%s: open %v reason %v, want open %v reason %v", code, g.Open, g.Reason, want.Open, want.Reason)
				}
			}
		})
	}
}

func plannedRecord(code leaverules.Code, d workweek.Date) liveRecord {
	return liveRecord{id: uuid.New(), origin: originShiftPlan,
		rule: leaverules.Record{Code: code, From: d, Through: d, Status: leaverules.Planned}}
}

// TestDayTypes_TheActiveCodeStaysOpen: the day's label in view is open whatever the employment gate says; a label
// outside the view is asked as a fresh mark, so its button does not name its type.
func TestDayTypes_TheActiveCodeStaysOpen(t *testing.T) {
	f := facts{records: []liveRecord{plannedRecord(leaverules.Sick, editorDay)}}
	got := dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.NotFullTime, f, editorConfig, everyRecord)
	if got.Active != leaverules.Sick || !typesByCode(got)[leaverules.Sick].Open {
		t.Errorf("in view: active %q, sick %+v; want sick active and open", got.Active, typesByCode(got)[leaverules.Sick])
	}
	hidden := dayTypesOf(editorBranch, leaverules.Planning, editorDay, leaverules.NotFullTime, f, editorConfig, noRecord)
	if hidden.Active != "" {
		t.Errorf("out of view: active %q, want none", hidden.Active)
	}
	if s := typesByCode(hidden)[leaverules.Sick]; s.Open || s.Reason != leaverules.ReasonOnlyDayOff {
		t.Errorf("out of view: sick %+v, want closed as for any not-full-time person", s)
	}
}

// TestDayTypes_ABranchIsDrawnNoWithheldLimit: a reason RefusalFor withholds from a branch is drawn open (the write
// refuses neutrally), and the sick and maternity badges are head office's alone; the annual badge is both's.
func TestDayTypes_ABranchIsDrawnNoWithheldLimit(t *testing.T) {
	head := dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, facts{}, editorConfig, everyRecord)
	branch := dayTypesOf(editorBranch, leaverules.Planning, editorDay, leaverules.FullTime, facts{}, editorConfig, everyRecord)
	if u := typesByCode(head)[leaverules.Unpaid]; u.Open {
		t.Fatalf("head office: unpaid %+v, want closed (the control)", u)
	}
	if u := typesByCode(branch)[leaverules.Unpaid]; !u.Open || u.Reason != leaverules.NoReason {
		t.Errorf("branch: unpaid %+v, want open with no reason", u)
	}
	if !head.Sick.Shown || !head.Annual.Shown || head.SickLimit == (leaverules.Limit{}) {
		t.Errorf("head office: sick %+v annual %+v limit %+v, want both badges and the limit", head.Sick, head.Annual, head.SickLimit)
	}
	if branch.Sick.Shown || branch.Maternity.Shown || branch.SickLimit != (leaverules.Limit{}) {
		t.Errorf("branch: sick %+v maternity %+v limit %+v, want none", branch.Sick, branch.Maternity, branch.SickLimit)
	}
	if !branch.Annual.Shown {
		t.Errorf("branch: annual %+v, want shown (the card's named cost)", branch.Annual)
	}
}

// TestDayTypes_TheBadgeIsTheCounter: the annual badge is leaverules' AnnualBadge over the same FactsFor the gate
// reads, with the Punched set (Q92 (a)) -- one count for the badge, the gate and M17-25's card.
func TestDayTypes_TheBadgeIsTheCounter(t *testing.T) {
	monday := workweek.Date{Year: 2026, Month: time.June, Day: 8}
	f := facts{
		records: []liveRecord{
			{id: uuid.New(), origin: originShiftPlan, rule: leaverules.Record{Code: leaverules.Annual, From: monday, Through: monday.AddDays(2), Status: leaverules.Planned}},
			plannedRecord(leaverules.Sick, monday.AddDays(3)),
		},
		punched: []workweek.Date{monday.AddDays(1)},
	}
	got := dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, f, editorConfig, everyRecord)
	in := leaverules.FactsFor(leaverules.Input{
		Context: leaverules.Planning, Day: editorDay, Staffing: leaverules.FullTime, Records: f.rules(), Punched: f.punched,
		Types: editorConfig.Types, Settings: editorConfig.Settings,
	})
	if want := leaverules.AnnualBadge(leaverules.FullTime, in.Annual, editorConfig.Settings.BadgeAmberDays); got.Annual != want {
		t.Errorf("annual badge %+v, want the counter's %+v", got.Annual, want)
	}
	limit := editorConfig.Types.Config(leaverules.Sick).Limit()
	if want := leaverules.SickBadge(leaverules.FullTime, in.Sick, limit); got.Sick != want {
		t.Errorf("sick badge %+v, want the counter's %+v", got.Sick, want)
	}
	if got.Annual.Of != editorConfig.Settings.AnnualDefaultDays {
		t.Errorf("annual allowance %d, want the preset's %d", got.Annual.Of, editorConfig.Settings.AnnualDefaultDays)
	}
}

// TestDayTypes_TheWeeklyOffsAreTheViewsOwn: the client's cap check reads the week's weekly offs in view only.
func TestDayTypes_TheWeeklyOffsAreTheViewsOwn(t *testing.T) {
	monday := workweek.Date{Year: 2026, Month: time.June, Day: 15}
	seen, unseen := plannedRecord(leaverules.WeeklyOff, monday), plannedRecord(leaverules.WeeklyOff, monday.AddDays(1))
	outside := plannedRecord(leaverules.WeeklyOff, monday.AddDays(-1))
	f := facts{records: []liveRecord{seen, unseen, outside}}
	got := dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, f, editorConfig,
		func(r liveRecord) bool { return r.id != unseen.id })
	if len(got.WeeklyOffs) != 1 || got.WeeklyOffs[0] != monday {
		t.Errorf("weekly offs %v, want only %v (in view, in the week)", got.WeeklyOffs, monday)
	}
	if got.WeeklyOffCap != editorConfig.Settings.WeeklyOffCap {
		t.Errorf("cap %d, want %d", got.WeeklyOffCap, editorConfig.Settings.WeeklyOffCap)
	}
}

// TestDayTypes_NoneIsTheReadersToMark: a person whose day is outside the reader's view gets six closed buttons and
// no reason of the rules (closedTypes), and no badge.
func TestDayTypes_NoneIsTheReadersToMark(t *testing.T) {
	got := DayTypes{Types: closedTypes()}
	if got.Markable || len(got.Types) != len(leaverules.Codes()) {
		t.Fatalf("markable %v, %d types", got.Markable, len(got.Types))
	}
	for _, c := range got.Types {
		if c.Open || c.Reason != leaverules.NoReason {
			t.Errorf("%s: %+v, want closed with no reason", c.Code, c)
		}
	}
	if got.Annual.Shown || got.Sick.Shown || got.Maternity.Shown {
		t.Error("a badge is shown for a person who is not the reader's to mark")
	}
}
