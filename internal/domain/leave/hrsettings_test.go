package leave

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestParseSettings_TheBounds (choice 5; 00144's CHECKs): the divisor 1-7, the weekly off cap 0-7, the day counts
// 0-366; only digits.
func TestParseSettings_TheBounds(t *testing.T) {
	ok, err := ParseSettings(" 6 ", "2", "14", "3", true)
	if err != nil || ok != (leaverules.Settings{LeaveDivisor: 6, WeeklyOffCap: 2, AnnualDefaultDays: 14, BadgeAmberDays: 3, HolidayCredit: true}) {
		t.Fatalf("a good form: %+v, %v", ok, err)
	}
	for _, c := range []struct{ name, d, w, a, b string }{
		{"divisor 0", "0", "2", "14", "3"},
		{"divisor 8", "8", "2", "14", "3"},
		{"weekly offs 8", "6", "8", "14", "3"},
		{"annual 367", "6", "2", "367", "3"},
		{"amber 367", "6", "2", "14", "367"},
		{"a sign", "+6", "2", "14", "3"},
		{"negative", "6", "-1", "14", "3"},
		{"empty", "", "2", "14", "3"},
		{"a fraction", "6", "2", "14.5", "3"},
		{"four digits", "6", "2", "0014", "3"},
	} {
		if _, err := ParseSettings(c.d, c.w, c.a, c.b, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", c.name, err)
		}
	}
	for _, edge := range [][4]string{{"1", "0", "0", "0"}, {"7", "7", "366", "366"}} {
		if _, err := ParseSettings(edge[0], edge[1], edge[2], edge[3], false); err != nil {
			t.Errorf("the edge %v: %v", edge, err)
		}
	}
}

// TestParseTypeChange_CountsOnTheLimitedTypesAlone (choice 4): sick and maternity carry 0-366; another type sent a
// count is refused; a code outside the six is refused.
func TestParseTypeChange_CountsOnTheLimitedTypesAlone(t *testing.T) {
	v, err := ParseTypeChange("sick", true, false, "15", "36")
	if err != nil || v != (leaverules.TypeConfig{Code: leaverules.Sick, Active: true, FullPayDays: 15, HalfPayDays: 36}) {
		t.Fatalf("sick: %+v, %v", v, err)
	}
	if v, err := ParseTypeChange("annual", false, true, "", ""); err != nil || v.FullPayDays != 0 || !v.RequiresApproval || v.Active {
		t.Errorf("annual: %+v, %v", v, err)
	}
	for _, c := range []struct{ code, full, half string }{
		{"sick", "367", "0"}, {"maternity", "0", "367"}, {"sick", "", "3"}, {"annual", "1", ""}, {"weekly_off", "", "1"},
		{"holiday", "", ""}, {"", "", ""},
	} {
		if _, err := ParseTypeChange(c.code, true, true, c.full, c.half); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", c, err)
		}
	}
}

// TestParseHoliday_TheBoundary (choice 3): an ISO day in 2000-2100, a trimmed name of 1-100 characters with no control
// character, a kind of the four. The edit has no date at all.
func TestParseHoliday_TheBoundary(t *testing.T) {
	h, err := ParseHoliday("2026-04-03", "  Good Friday ", "religious", true)
	if err != nil || h != (HolidayCmd{Date: workweek.Date{Year: 2026, Month: time.April, Day: 3}, Name: "Good Friday", Kind: leaverules.HolidayReligious, Paid: true}) {
		t.Fatalf("a good holiday: %+v, %v", h, err)
	}
	if _, err := ParseHoliday("2026-04-03", strings.Repeat("ż", 100), "public", false); err != nil {
		t.Errorf("100 characters (200 bytes): %v", err)
	}
	for _, c := range []struct{ name, date, hname, kind string }{
		{"no date", "", "X", "public"},
		{"not a date", "2026-02-30", "X", "public"},
		{"1999", "1999-12-31", "X", "public"},
		{"2101", "2101-01-01", "X", "public"},
		{"empty name", "2026-01-01", "   ", "public"},
		{"101 characters", "2026-01-01", strings.Repeat("a", 101), "public"},
		{"a control character", "2026-01-01", "New\x00Year", "public"},
		{"a new line", "2026-01-01", "New\nYear", "public"},
		{"an unknown kind", "2026-01-01", "X", "bank"},
	} {
		if _, err := ParseHoliday(c.date, c.hname, c.kind, true); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", c.name, err)
		}
	}
	if reflect.TypeFor[HolidayEdit]().NumField() != 4 {
		t.Error("HolidayEdit grew a field")
	}
	if _, ok := reflect.TypeFor[HolidayEdit]().FieldByName("Date"); ok {
		t.Error("the edit carries a date: a holiday keeps its day (M17-20 choice 10)")
	}
}

// TestParseHolidayYear_TwoThousandToTwentyOneHundred (choice 2): 1999 and 2101 are refused.
func TestParseHolidayYear_TwoThousandToTwentyOneHundred(t *testing.T) {
	for _, ok := range []string{"2000", "2026", "2100"} {
		if _, err := ParseHolidayYear(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"1999", "2101", "", "26", "+202", "2026.0", "02026"} {
		if _, err := ParseHolidayYear(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v, want ErrInvalid", bad, err)
		}
	}
}

// TestSettingsTrail_CarriesNamesNotValues (choice 7): the detail's fields are names, a date, a year and a count --
// the struct holds no other field, so no value and no holiday name can reach audit_log.
func TestSettingsTrail_CarriesNamesNotValues(t *testing.T) {
	var tags []string
	typ := reflect.TypeFor[settingsTrail]()
	for i := range typ.NumField() {
		tags = append(tags, strings.Split(typ.Field(i).Tag.Get("json"), ",")[0])
	}
	if want := []string{"fields", "date", "year", "added"}; !slices.Equal(tags, want) {
		t.Errorf("settingsTrail's fields are %v, want %v", tags, want)
	}
	// The change lists are field names, in the form's order.
	was := leaverules.PresetSettings()
	next := was
	next.LeaveDivisor, next.BadgeAmberDays, next.HolidayCredit = 7, 9, false
	if got := settingsChanged(was, next); !slices.Equal(got, []string{"leave_divisor", "badge_amber_days", "holiday_credit"}) {
		t.Errorf("settingsChanged: %v", got)
	}
	a := leaverules.TypeConfig{Code: leaverules.Sick, Active: true, FullPayDays: 15, HalfPayDays: 36}
	b := a
	b.Active, b.HalfPayDays = false, 10
	if got := typeChanged(a, b); !slices.Equal(got, []string{"active", "half_pay_days"}) {
		t.Errorf("typeChanged: %v", got)
	}
}

var hrQueryHeader = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z0-9_]+)`)

// TestHRSettingsQueries_TheirShape: every statement of db/queries/hrsettings.sql names the business itself (or, an
// INSERT, writes the tenant column); no SET names holiday_date (a holiday keeps its day); both holiday inserts infer the
// PARTIAL unique index, predicate included (choice 2's pitfall); nothing updates or deletes a leave record or step.
func TestHRSettingsQueries_TheirShape(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "hrsettings.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	heads := hrQueryHeader.FindAllStringSubmatchIndex(src, -1)
	stmts := map[string]string{}
	for i, h := range heads {
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		stmts[src[h[2]:h[3]]] = leaveLineComment.ReplaceAllString(src[h[1]:end], "")
	}
	if len(stmts) != 11 {
		t.Fatalf("CONTROL: %d statements, want 11", len(stmts))
	}
	setDate := regexp.MustCompile(`(?is)\bSET\b[^;]*\bholiday_date\b[^;]*\bWHERE\b`)
	for name, stmt := range stmts {
		if strings.Contains(strings.ToUpper(stmt), "INSERT INTO") {
			if !strings.Contains(stmt, "@tenant_id") {
				t.Errorf("%s does not write the tenant column from @tenant_id", name)
			}
		} else if !leaveTenantFilter.MatchString(stmt) {
			t.Errorf("%s carries no `tenant_id = @tenant_id` of its own", name)
		}
		if setDate.MatchString(stmt) {
			t.Errorf("%s sets holiday_date", name)
		}
		if regexp.MustCompile(`(?i)\b(update|delete\s+from)\s+leave_(records|steps)\b`).MatchString(stmt) {
			t.Errorf("%s writes a leave record or step", name)
		}
	}
	for _, name := range []string{"InsertPublicHoliday", "SeedPublicHoliday"} {
		if !strings.Contains(stmts[name], "ON CONFLICT (tenant_id, holiday_date) WHERE deleted_at IS NULL DO NOTHING") {
			t.Errorf("%s does not infer the partial unique index", name)
		}
	}
	// CONTROL: the date scan catches a statement that moves a day.
	if !setDate.MatchString("UPDATE public_holidays SET name = @name, holiday_date = @d WHERE tenant_id = @tenant_id") {
		t.Error("CONTROL: a SET of holiday_date is not caught")
	}
}
