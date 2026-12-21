package shifts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	shiftQueryHeader  = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z0-9_]+)`)
	shiftLineComment  = regexp.MustCompile(`--[^\n]*`)
	shiftTenantFilter = regexp.MustCompile(`(?i)\btenant_id\s*=\s*@tenant_id\b`)
	shiftWriteVerb    = regexp.MustCompile(`(?i)\b(update|delete|truncate)\b`)
	// shiftTemplateDeleteShape is the soft deletion's whole SET: deleted_by alone (00142 grants UPDATE on that column
	// only; its trigger stamps deleted_at).
	shiftTemplateDeleteShape = regexp.MustCompile(`(?is)^\s*(?::[a-z]+\s+)?UPDATE\s+shift_templates\s+SET\s+deleted_by\s*=\s*@deleted_by\s+WHERE\s`)
)

// shiftTemplateSoftDelete is the one statement of shifts.sql that updates (M17-15).
const shiftTemplateSoftDelete = "DeleteShiftTemplate"

// TestShiftQueries_CarryTheirOwnTenantPredicate (CLAUDE.md §4.5, belt and braces): every statement of
// db/queries/shifts.sql that reads names the business itself (`tenant_id = @tenant_id`), and every INSERT writes the
// tenant column; none updates, deletes or truncates (00142: the plan and its log are append-only -- a removal is an
// INSERT). The CONTROL: the file holds the statements this package calls.
func TestShiftQueries_CarryTheirOwnTenantPredicate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "shifts.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	heads := shiftQueryHeader.FindAllStringSubmatchIndex(src, -1)
	seen := map[string]bool{}
	for i, h := range heads {
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		name := src[h[2]:h[3]]
		stmt := shiftLineComment.ReplaceAllString(src[h[1]:end], "")
		seen[name] = true
		if name == shiftTemplateSoftDelete {
			// The one named exception (M17-15): a template's soft deletion, 00142's one UPDATE grant -- shift_templates'
			// deleted_by and nothing else; the plan and its log stay append-only.
			if !shiftTemplateDeleteShape.MatchString(stmt) || strings.Count(strings.ToUpper(stmt), "UPDATE") != 1 ||
				!shiftTenantFilter.MatchString(stmt) {
				t.Errorf("%s is not `UPDATE shift_templates SET deleted_by = @deleted_by WHERE tenant_id = @tenant_id ...`", name)
			}
			continue
		}
		if shiftWriteVerb.MatchString(stmt) {
			t.Errorf("%s updates, deletes or truncates", name)
		}
		if strings.Contains(strings.ToUpper(stmt), "INSERT INTO") {
			if !strings.Contains(stmt, "tenant_id") || !strings.Contains(stmt, "@tenant_id") {
				t.Errorf("%s does not write the tenant column from @tenant_id", name)
			}
			continue
		}
		if !shiftTenantFilter.MatchString(stmt) {
			t.Errorf("%s carries no `tenant_id = @tenant_id` of its own", name)
		}
	}
	for _, want := range []string{"LockPlanPerson", "GetShiftUnit", "ListLivePersonShiftsOnDays", "ListLiveUnitShiftsInWeek",
		"InsertReplaceDaysEntry", "InsertShiftLogChild", "InsertPlannedShift",
		// M17-16: the Shifts page's reads.
		"ListShiftUnitsInView", "ListShiftGridPeople", "ListLivePeopleShiftsInWeek", "ListShiftLogEntries",
		"ListShiftLogChildren", "ListShiftLogWriters",
		// M17-15: copying a week and the templates.
		"InsertCopyWeekEntry", "InsertApplyTemplateEntry", "ListLiveUnitShiftsOnDays", "GetLiveShiftTemplate",
		"LockLiveShiftTemplate", "ListShiftTemplateSlots", "ListLiveShiftTemplates", "InsertShiftTemplate",
		"InsertShiftTemplateSlot", shiftTemplateSoftDelete,
		// M17-17: the cover search.
		"SearchCoverPeople"} {
		if !seen[want] {
			t.Errorf("CONTROL: shifts.sql has no %s", want)
		}
	}
}
