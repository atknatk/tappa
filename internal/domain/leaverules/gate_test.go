package leaverules

import (
	"maps"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// reasons reads the gate's answer as code -> reason, checking that Enabled agrees with the reason and that the
// six codes come in Codes' order.
func reasons(t *testing.T, f Facts) map[Code]Reason {
	t.Helper()
	got := Gate(f)
	if len(got) != len(codes) {
		t.Fatalf("Gate returned %d choices; want %d", len(got), len(codes))
	}
	out := make(map[Code]Reason, len(got))
	for i, c := range got {
		if c.Code != codes[i] {
			t.Fatalf("choice %d is %s; want %s (Codes' order)", i, c.Code, codes[i])
		}
		if c.Enabled != (c.Reason == NoReason) {
			t.Fatalf("%s: Enabled %v with reason %q", c.Code, c.Enabled, c.Reason)
		}
		out[c.Code] = c.Reason
	}
	return out
}

// fullTime is a full-time person's facts with the preset cap and annual 4/14 (10 left), nothing else used.
func fullTime(ctx Context) Facts {
	return Facts{
		Context:      ctx,
		Staffing:     FullTime,
		WeeklyOffCap: 2,
		Annual:       AnnualUsage{Allowance: 14, Used: 4},
		Sick:         Usage{Code: Sick, NextTier: Full},
		Maternity:    Usage{Code: Maternity, NextTier: Full},
	}
}

// TestGate is PAGES §D.9's gate table (LG-01…05). The same rules apply in the shift editor and the day dialog,
// so every row runs on both sides.
func TestGate(t *testing.T) {
	tests := []struct {
		name string
		edit func(f *Facts)
		want map[Code]Reason
	}{
		{
			name: "LG-01 full time with annual left",
			edit: func(f *Facts) {},
			want: map[Code]Reason{
				WeeklyOff: NoReason, DayOff: ReasonNoDayOffForFullTime, Annual: NoReason,
				Unpaid: ReasonUnpaidLocked, Sick: NoReason, Maternity: NoReason,
			},
		},
		{
			name: "LG-02 annual used up and the weekly-off cap reached",
			edit: func(f *Facts) {
				f.Annual = AnnualUsage{Allowance: 14, Used: 14}
				f.WeeklyOffs = 2
			},
			want: map[Code]Reason{
				WeeklyOff: ReasonWeeklyOffCap, DayOff: ReasonNoDayOffForFullTime, Annual: ReasonAnnualUsedUp,
				Unpaid: NoReason, Sick: NoReason, Maternity: NoReason,
			},
		},
		{
			name: "LG-03 not full time: only Day Off",
			edit: func(f *Facts) { f.Staffing = NotFullTime },
			want: map[Code]Reason{
				WeeklyOff: ReasonOnlyDayOff, DayOff: NoReason, Annual: ReasonOnlyDayOff,
				Unpaid: ReasonOnlyDayOff, Sick: ReasonOnlyDayOff, Maternity: ReasonOnlyDayOff,
			},
		},
		{
			name: "LG-04 sick in the half-pay tier is still allowed",
			edit: func(f *Facts) { f.Sick = Usage{Code: Sick, FullUsed: 15, HalfUsed: 3, NextTier: Half} },
			want: map[Code]Reason{
				WeeklyOff: NoReason, DayOff: ReasonNoDayOffForFullTime, Annual: NoReason,
				Unpaid: ReasonUnpaidLocked, Sick: NoReason, Maternity: NoReason,
			},
		},
		{
			name: "LG-05 (a) sick limit reached",
			edit: func(f *Facts) { f.Sick = Usage{Code: Sick, FullUsed: 15, HalfUsed: 36, NextTier: None, Blocked: true} },
			want: map[Code]Reason{
				WeeklyOff: NoReason, DayOff: ReasonNoDayOffForFullTime, Annual: NoReason,
				Unpaid: NoReason, Sick: ReasonSickLimit, Maternity: NoReason,
			},
		},
		{
			name: "LG-05 (b) maternity blocked",
			edit: func(f *Facts) { f.Maternity = Usage{Code: Maternity, FullUsed: 98, NextTier: None, Blocked: true} },
			want: map[Code]Reason{
				WeeklyOff: NoReason, DayOff: ReasonNoDayOffForFullTime, Annual: NoReason,
				Unpaid: NoReason, Sick: NoReason, Maternity: ReasonMaternityLimit,
			},
		},
		{
			name: "LG-05 (c) sick next tier full but blocked (backdated)",
			edit: func(f *Facts) { f.Sick = Usage{Code: Sick, FullUsed: 15, HalfUsed: 36, NextTier: Full, Blocked: true} },
			want: map[Code]Reason{
				WeeklyOff: NoReason, DayOff: ReasonNoDayOffForFullTime, Annual: NoReason,
				Unpaid: NoReason, Sick: ReasonSickLimit, Maternity: NoReason,
			},
		},
	}
	for _, tt := range tests {
		for _, ctx := range []Context{Planning, Actual} {
			t.Run(tt.name+"/"+map[Context]string{Planning: "planning", Actual: "actual"}[ctx], func(t *testing.T) {
				f := fullTime(ctx)
				tt.edit(&f)
				if got := reasons(t, f); !maps.Equal(got, tt.want) {
					t.Errorf("gate = %v; want %v", got, tt.want)
				}
			})
		}
	}
}

// TestGate_EveryEmploymentTypeTimesSixCodes: full time, not full time (part time and probation read the same)
// and an unset type, for each of the six codes.
func TestGate_EveryEmploymentTypeTimesSixCodes(t *testing.T) {
	tests := []struct {
		employment string
		want       map[Code]Reason
	}{
		{"full_time", map[Code]Reason{
			WeeklyOff: NoReason, DayOff: ReasonNoDayOffForFullTime, Annual: NoReason,
			Unpaid: ReasonUnpaidLocked, Sick: NoReason, Maternity: NoReason,
		}},
		{"part_time", map[Code]Reason{
			WeeklyOff: ReasonOnlyDayOff, DayOff: NoReason, Annual: ReasonOnlyDayOff,
			Unpaid: ReasonOnlyDayOff, Sick: ReasonOnlyDayOff, Maternity: ReasonOnlyDayOff,
		}},
		{"probation", map[Code]Reason{
			WeeklyOff: ReasonOnlyDayOff, DayOff: NoReason, Annual: ReasonOnlyDayOff,
			Unpaid: ReasonOnlyDayOff, Sick: ReasonOnlyDayOff, Maternity: ReasonOnlyDayOff,
		}},
		{"", map[Code]Reason{
			WeeklyOff: ReasonNoEmploymentType, DayOff: ReasonNoEmploymentType, Annual: ReasonNoEmploymentType,
			Unpaid: ReasonNoEmploymentType, Sick: ReasonNoEmploymentType, Maternity: ReasonNoEmploymentType,
		}},
	}
	for _, tt := range tests {
		t.Run("employment "+tt.employment, func(t *testing.T) {
			f := fullTime(Actual)
			f.Staffing = StaffingOf(tt.employment)
			if got := reasons(t, f); !maps.Equal(got, tt.want) {
				t.Errorf("gate = %v; want %v", got, tt.want)
			}
		})
	}
}

// TestGate_ReasonPriority: on a day where two reasons hold, only the higher one is returned (HR-REF §3.3.1).
func TestGate_ReasonPriority(t *testing.T) {
	all := func(r Reason) map[Code]Reason {
		m := make(map[Code]Reason, len(codes))
		for _, c := range codes {
			m[c] = r
		}
		return m
	}
	t.Run("a locked week beats a punch, a type turned off and the employment type", func(t *testing.T) {
		f := Facts{Context: Actual, WeekLocked: true, DayPunched: true, Types: offTypes(), Staffing: NotFullTime}
		if got := reasons(t, f); !maps.Equal(got, all(ReasonWeekLocked)) {
			t.Errorf("gate = %v", got)
		}
	})
	t.Run("a punch beats a type turned off", func(t *testing.T) {
		f := Facts{Context: Actual, DayPunched: true, Types: offTypes(), Staffing: FullTime}
		if got := reasons(t, f); !maps.Equal(got, all(ReasonPunched)) {
			t.Errorf("gate = %v", got)
		}
	})
	t.Run("a type turned off beats the employment type", func(t *testing.T) {
		f := Facts{Context: Actual, Types: offTypes()}
		if got := reasons(t, f); !maps.Equal(got, all(ReasonTypeOff)) {
			t.Errorf("gate = %v", got)
		}
	})
	t.Run("the employment type beats the limit", func(t *testing.T) {
		f := fullTime(Actual)
		f.Staffing = NotFullTime
		f.Sick.Blocked = true
		if got := reasons(t, f)[Sick]; got != ReasonOnlyDayOff {
			t.Errorf("sick = %q; want %q", got, ReasonOnlyDayOff)
		}
	})
	t.Run("the planning side has no lock and no punch reason", func(t *testing.T) {
		f := fullTime(Planning)
		f.WeekLocked, f.DayPunched = true, true
		if got := reasons(t, f)[Annual]; got != NoReason {
			t.Errorf("annual = %q; want open", got)
		}
	})
}

// offTypes is the preset with every type turned off.
func offTypes() Types {
	ts := PresetTypes()
	for i := range ts {
		ts[i].Active = false
	}
	return ts
}

// TestGate_TheActiveLabelIsNeverClosed: the day's label stays open so it can be removed (HR-REF §3.3.2), even
// in a locked week, on an unset employment type and past its own limit.
func TestGate_TheActiveLabelIsNeverClosed(t *testing.T) {
	f := Facts{Context: Actual, WeekLocked: true, Active: Sick, Sick: Usage{Code: Sick, Blocked: true}}
	got := reasons(t, f)
	if got[Sick] != NoReason {
		t.Errorf("the active sick label is closed: %q", got[Sick])
	}
	if got[Annual] != ReasonWeekLocked {
		t.Errorf("annual = %q; want %q", got[Annual], ReasonWeekLocked)
	}
	f = Facts{Context: Planning, Active: Annual}
	if got := reasons(t, f); got[Annual] != NoReason || got[Unpaid] != ReasonNoEmploymentType {
		t.Errorf("unset employment: annual %q, unpaid %q; want open, %q", got[Annual], got[Unpaid], ReasonNoEmploymentType)
	}
}

// TestGate_UnpaidOpensOnEachConditionAlone: annual used up; sick blocked; maternity blocked.
func TestGate_UnpaidOpensOnEachConditionAlone(t *testing.T) {
	tests := []struct {
		name string
		edit func(f *Facts)
		want Reason
	}{
		{"none holds", func(f *Facts) {}, ReasonUnpaidLocked},
		{"annual used up", func(f *Facts) { f.Annual = AnnualUsage{Allowance: 14, Used: 14} }, NoReason},
		{"annual allowance zero", func(f *Facts) { f.Annual = AnnualUsage{} }, NoReason},
		{"sick blocked", func(f *Facts) { f.Sick.Blocked = true }, NoReason},
		{"maternity blocked", func(f *Facts) { f.Maternity.Blocked = true }, NoReason},
		{"sick in half pay is not enough", func(f *Facts) { f.Sick.NextTier = Half }, ReasonUnpaidLocked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := fullTime(Actual)
			tt.edit(&f)
			if got := reasons(t, f)[Unpaid]; got != tt.want {
				t.Errorf("unpaid = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestFactsFor derives the facts from records, end to end.
func TestFactsFor(t *testing.T) {
	base := Input{
		Context:  Actual,
		Staffing: FullTime,
		Settings: PresetSettings(),
	}
	t.Run("the weekly-off cap counts another unit's weekly off", func(t *testing.T) {
		in := base
		in.Context = Planning
		in.Day = day("2026-09-17") // Thursday
		in.Records = []Record{
			{Code: WeeklyOff, From: day("2026-09-14"), Through: day("2026-09-14"), Status: Planned, Unit: [16]byte{1}},
			{Code: WeeklyOff, From: day("2026-09-15"), Through: day("2026-09-15"), Status: Planned, Unit: [16]byte{2}},
			{Code: WeeklyOff, From: day("2026-09-13"), Through: day("2026-09-13"), Status: Planned, Unit: [16]byte{1}}, // last week
		}
		f := FactsFor(in)
		if f.WeeklyOffs != 2 {
			t.Fatalf("WeeklyOffs = %d; want 2", f.WeeklyOffs)
		}
		if got := reasons(t, f)[WeeklyOff]; got != ReasonWeeklyOffCap {
			t.Errorf("weekly off = %q; want %q", got, ReasonWeeklyOffCap)
		}
	})
	t.Run("the day's own weekly off is not one of the others", func(t *testing.T) {
		in := base
		in.Context = Planning
		in.Day = day("2026-09-15")
		in.Records = []Record{
			rec(WeeklyOff, Planned, "2026-09-14", "2026-09-14"),
			rec(WeeklyOff, Planned, "2026-09-15", "2026-09-15"),
		}
		f := FactsFor(in)
		if f.WeeklyOffs != 1 || f.Active != WeeklyOff {
			t.Errorf("WeeklyOffs %d, Active %q; want 1, weekly_off", f.WeeklyOffs, f.Active)
		}
	})
	t.Run("LG-05 (c) from records: a backdated sick day", func(t *testing.T) {
		in := base
		in.Day = day("2026-01-05")
		in.Records = []Record{rec(Sick, Approved, "2026-02-01", "2026-03-23")} // 51 days
		f := FactsFor(in)
		if f.Sick.NextTier != Full || !f.Sick.Blocked {
			t.Fatalf("sick = %+v; want Full and blocked", f.Sick)
		}
		got := reasons(t, f)
		if got[Sick] != ReasonSickLimit || got[Unpaid] != NoReason {
			t.Errorf("sick %q, unpaid %q; want %q, open", got[Sick], got[Unpaid], ReasonSickLimit)
		}
	})
	t.Run("the sides: a planned sick label counts in Shifts, not in Work Hours", func(t *testing.T) {
		in := base
		in.Day = day("2026-06-01")
		in.Records = []Record{
			rec(Sick, Approved, "2026-01-01", "2026-02-19"), // 50 days
			rec(Sick, Planned, "2026-02-20", "2026-02-20"),  // the 51st, planned
		}
		in.Context = Actual
		if f := FactsFor(in); f.Sick.Blocked {
			t.Errorf("actual side blocked: %+v", f.Sick)
		}
		in.Context = Planning
		if f := FactsFor(in); !f.Sick.Blocked {
			t.Errorf("planning side not blocked: %+v", f.Sick)
		}
	})
	// Q92 (a), user decision 2026-12-21: a punched leave day passed in Input.Punched leaves every counter, so
	// the gate's answer changes. Each row goes red if FactsFor hands its counter no punched days.
	t.Run("Q92a a punched annual day reopens Annual", func(t *testing.T) {
		in := base
		in.Day = day("2026-06-01")
		in.Settings.AnnualDefaultDays = 2
		in.Records = []Record{rec(Annual, Approved, "2026-05-04", "2026-05-05")}
		if got := reasons(t, FactsFor(in))[Annual]; got != ReasonAnnualUsedUp {
			t.Fatalf("without a punch annual = %q; want %q", got, ReasonAnnualUsedUp)
		}
		in.Punched = dates("2026-05-04")
		got := reasons(t, FactsFor(in))
		if got[Annual] != NoReason || got[Unpaid] != ReasonUnpaidLocked {
			t.Errorf("with a punch on 05-04: annual %q, unpaid %q; want open, %q", got[Annual], got[Unpaid], ReasonUnpaidLocked)
		}
	})
	t.Run("Q92a a punched sick day lifts the sick limit", func(t *testing.T) {
		in := base
		in.Day = day("2026-06-01")
		in.Records = []Record{rec(Sick, Approved, "2026-01-01", "2026-02-20")} // 51 days
		if got := reasons(t, FactsFor(in))[Sick]; got != ReasonSickLimit {
			t.Fatalf("without a punch sick = %q; want %q", got, ReasonSickLimit)
		}
		in.Punched = dates("2026-01-10")
		got := reasons(t, FactsFor(in))
		if got[Sick] != NoReason || got[Unpaid] != ReasonUnpaidLocked {
			t.Errorf("with a punch on 01-10: sick %q, unpaid %q; want open, %q", got[Sick], got[Unpaid], ReasonUnpaidLocked)
		}
	})
	t.Run("Q92a a punch on maternity's first day moves the episode a day; one in the middle does not", func(t *testing.T) {
		in := base
		in.Day = day("2026-06-08") // the day after the 98 paid days from 03-02
		in.Records = []Record{rec(Maternity, Approved, "2026-03-02", "2026-06-07")}
		if got := reasons(t, FactsFor(in))[Maternity]; got != ReasonMaternityLimit {
			t.Fatalf("without a punch maternity = %q; want %q", got, ReasonMaternityLimit)
		}
		in.Punched = dates("2026-03-10")
		if got := reasons(t, FactsFor(in))[Maternity]; got != ReasonMaternityLimit {
			t.Errorf("with a punch on 03-10 maternity = %q; want %q (the span is not extended)", got, ReasonMaternityLimit)
		}
		in.Punched = dates("2026-03-02")
		if got := reasons(t, FactsFor(in))[Maternity]; got != NoReason {
			t.Errorf("with a punch on 03-02 maternity = %q; want open (the episode starts 03-03)", got)
		}
	})
	t.Run("the annual counter and the business's types and allowance", func(t *testing.T) {
		in := base
		in.Day = day("2026-06-01")
		in.Records = []Record{rec(Annual, Planned, "2026-05-04", "2026-05-05")}
		in.Settings.AnnualDefaultDays = 2
		in.Types = Types{{Code: Maternity, Active: false}}
		f := FactsFor(in)
		if f.Annual.Allowance != 2 || f.Annual.Used != 2 {
			t.Fatalf("annual = %+v; want 2/2", f.Annual)
		}
		got := reasons(t, f)
		if got[Annual] != ReasonAnnualUsedUp || got[Unpaid] != NoReason || got[Maternity] != ReasonTypeOff {
			t.Errorf("annual %q, unpaid %q, maternity %q", got[Annual], got[Unpaid], got[Maternity])
		}
		if f.Sick.Code != Sick || f.Sick.PeriodEnd != day("2026-12-31") {
			t.Errorf("sick usage = %+v; want the 2026 period", f.Sick)
		}
	})
}

func TestWeeklyOffsFit(t *testing.T) {
	records := []Record{
		rec(WeeklyOff, Planned, "2026-09-14", "2026-09-14"),
		rec(WeeklyOff, Approved, "2026-09-21", "2026-09-21"),
		rec(WeeklyOff, Planned, "2026-09-22", "2026-09-22"),
	}
	tests := []struct {
		name   string
		side   Context
		adding []workweek.Date
		want   bool
	}{
		{"one more in a week with one", Planning, dates("2026-09-16"), true},
		{"two more in a week with one", Planning, dates("2026-09-16", "2026-09-17"), false},
		{"the same day twice counts once", Planning, dates("2026-09-16", "2026-09-16"), true},
		{"a day already a weekly off is not counted again", Planning, dates("2026-09-14", "2026-09-16"), true},
		{"a full week elsewhere does not matter", Planning, dates("2026-09-28", "2026-09-29"), true},
		{"the week of 09-21 is full on the planning side", Planning, dates("2026-09-23"), false},
		{"but not on the actual side (09-22 is planned)", Actual, dates("2026-09-23"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WeeklyOffsFit(tt.side, records, tt.adding, 2); got != tt.want {
				t.Errorf("WeeklyOffsFit = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestReason_String(t *testing.T) {
	seen := map[string]bool{}
	for r := NoReason; r <= ReasonMaternityLimit; r++ {
		s := r.String()
		if r != NoReason && s == "" {
			t.Errorf("reason %d has no key", r)
		}
		if seen[s] {
			t.Errorf("key %q is used twice", s)
		}
		seen[s] = true
	}
	if got := Reason(200).String(); got != "unknown" {
		t.Errorf("Reason(200) = %q; want unknown", got)
	}
}
