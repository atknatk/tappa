package leave

// editor_test.go -- the shift editor's day types (M17-17), pure: the gate table by employment type, the day's active
// code, what a branch is drawn (a withheld reason open, no sick or maternity badge), the badges' one count, the
// conditional cells and a hidden record asked over the badges' facts. The person not the reader's to mark
// (closedTypes) is EditorLeave's branch and is proved against Postgres (TestEditorDB_ACoverFromAnotherBranch).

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

// tightConfig is the preset with limits one record fills: a weekly-off cap of one, an annual allowance of two, one
// full-pay sick day and one maternity day, no half-pay days.
func tightConfig() Config {
	types := leaverules.PresetTypes()
	for i := range types {
		switch types[i].Code {
		case leaverules.Sick, leaverules.Maternity:
			types[i].FullPayDays, types[i].HalfPayDays = 1, 0
		}
	}
	set := leaverules.PresetSettings()
	set.WeeklyOffCap, set.AnnualDefaultDays = 1, 2
	return Config{Types: types, Settings: set}
}

// TestDayTypes_TheConditionalCells: the gate table's conditional cells through dayTypesOf (HR-REF §3.3.2) -- the
// weekly-off cap full, annual used up (which opens Unpaid), the sick and the maternity limit full -- each with its
// reason for head office, a withheld limit drawn open for a branch, and the day's own label of the closed type open
// in every state (Gate's active rule).
func TestDayTypes_TheConditionalCells(t *testing.T) {
	june := func(d int) workweek.Date { return workweek.Date{Year: 2026, Month: time.June, Day: d} }
	tests := []struct {
		name       string
		code       leaverules.Code
		earlier    []liveRecord
		reason     leaverules.Reason
		unpaidOpen bool
		withheld   bool
	}{
		{"the weekly-off cap is full", leaverules.WeeklyOff, []liveRecord{plannedRecord(leaverules.WeeklyOff, june(15))},
			leaverules.ReasonWeeklyOffCap, false, false},
		{"annual is used up", leaverules.Annual,
			[]liveRecord{plannedRecord(leaverules.Annual, june(1)), plannedRecord(leaverules.Annual, june(2))},
			leaverules.ReasonAnnualUsedUp, true, false},
		{"the sick limit is full", leaverules.Sick, []liveRecord{plannedRecord(leaverules.Sick, june(1))},
			leaverules.ReasonSickLimit, true, true},
		{"the maternity limit is full", leaverules.Maternity, []liveRecord{plannedRecord(leaverules.Maternity, june(1))},
			leaverules.ReasonMaternityLimit, true, true},
	}
	cfg := tightConfig()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// CONTROL: without the earlier records the code is open.
			if c := typesByCode(dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, facts{}, cfg, everyRecord))[tt.code]; !c.Open {
				t.Fatalf("CONTROL: %s %+v with nothing marked, want open", tt.code, c)
			}
			f := facts{records: tt.earlier}
			head := typesByCode(dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, f, cfg, everyRecord))
			if c := head[tt.code]; c.Open || c.Reason != tt.reason {
				t.Errorf("head office: %s %+v, want closed with %v", tt.code, c, tt.reason)
			}
			if u := head[leaverules.Unpaid]; u.Open != tt.unpaidOpen {
				t.Errorf("head office: unpaid %+v, want open %v", u, tt.unpaidOpen)
			}
			branch := typesByCode(dayTypesOf(editorBranch, leaverules.Planning, editorDay, leaverules.FullTime, f, cfg, everyRecord))
			if c := branch[tt.code]; c.Open != tt.withheld || (c.Open && c.Reason != leaverules.NoReason) {
				t.Errorf("branch: %s %+v, want open %v (a withheld reason is drawn open)", tt.code, c, tt.withheld)
			}
			// The day's own label of the closed type stays open.
			g := facts{records: append(append([]liveRecord{}, tt.earlier...), plannedRecord(tt.code, editorDay))}
			own := dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, g, cfg, everyRecord)
			if c := typesByCode(own)[tt.code]; own.Active != tt.code || !c.Open || c.Reason != leaverules.NoReason {
				t.Errorf("the day's own %s label: active %q, %+v; want active and open", tt.code, own.Active, c)
			}
		})
	}
}

// TestDayTypes_AHiddenRecordIsAskedOverTheBadgesFacts (round 2's security finding): a full annual allowance taken by
// a multi-week annual record outside the branch's view. Annual is closed -- the badge says 14/14, and an open button
// beside it would name the hidden record. CONTROL: head office, who sees the record, keeps its active code open.
func TestDayTypes_AHiddenRecordIsAskedOverTheBadgesFacts(t *testing.T) {
	from := workweek.Date{Year: 2026, Month: time.June, Day: 8}
	long := liveRecord{id: uuid.New(), origin: originShiftPlan,
		rule: leaverules.Record{Code: leaverules.Annual, From: from, Through: from.AddDays(13), Status: leaverules.Planned}}
	f := facts{records: []liveRecord{long}}

	branch := dayTypesOf(editorBranch, leaverules.Planning, editorDay, leaverules.FullTime, f, editorConfig, noRecord)
	if branch.Active != "" {
		t.Errorf("branch: active %q, want none", branch.Active)
	}
	if a := typesByCode(branch)[leaverules.Annual]; a.Open || a.Reason != leaverules.ReasonAnnualUsedUp {
		t.Errorf("branch: annual %+v, want closed as used up", a)
	}
	if b := branch.Annual; !b.Shown || b.Used != 14 || b.Of != 14 || b.Tone != leaverules.Red {
		t.Errorf("branch: annual badge %+v, want 14/14 red", b)
	}

	head := dayTypesOf(editorOwner, leaverules.Planning, editorDay, leaverules.FullTime, f, editorConfig, everyRecord)
	if a := typesByCode(head)[leaverules.Annual]; head.Active != leaverules.Annual || !a.Open {
		t.Errorf("CONTROL: head office: active %q, annual %+v; want active and open", head.Active, a)
	}
}
