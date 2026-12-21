package leave

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	leaveQueryHeader  = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z0-9_]+)`)
	leaveLineComment  = regexp.MustCompile(`--[^\n]*`)
	leaveTenantFilter = regexp.MustCompile(`(?i)\btenant_id\s*=\s*@tenant_id\b`)
	leaveWriteVerb    = regexp.MustCompile(`(?i)\b(update|delete|truncate)\b`)
	leaveLimitWord    = regexp.MustCompile(`(?i)\blimit\b`)
)

// TestLeaveQueries_CarryTheirOwnTenantPredicate (CLAUDE.md §4.5, belt and braces): every statement of
// db/queries/leave.sql that reads names the business itself (`tenant_id = @tenant_id`), every INSERT writes the tenant
// column; none updates, deletes or truncates (00144: leave is append-only), and none carries a LIMIT (M17-20's Bedel:
// the view is Go's). The CONTROL: the file holds the statements this package calls.
func TestLeaveQueries_CarryTheirOwnTenantPredicate(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "leave.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	heads := leaveQueryHeader.FindAllStringSubmatchIndex(src, -1)
	seen := map[string]bool{}
	for i, h := range heads {
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		name := src[h[2]:h[3]]
		stmt := leaveLineComment.ReplaceAllString(src[h[1]:end], "")
		seen[name] = true
		if leaveWriteVerb.MatchString(stmt) {
			t.Errorf("%s updates, deletes or truncates", name)
		}
		if leaveLimitWord.MatchString(stmt) {
			t.Errorf("%s carries a LIMIT", name)
		}
		if strings.Contains(strings.ToUpper(stmt), "INSERT INTO") {
			if !strings.Contains(stmt, "tenant_id") || !strings.Contains(stmt, "@tenant_id") {
				t.Errorf("%s does not write the tenant column from @tenant_id", name)
			}
			continue
		}
		if !leaveTenantFilter.MatchString(stmt) {
			t.Errorf("%s carries no `tenant_id = @tenant_id` of its own", name)
		}
	}
	for _, want := range []string{"LockLeavePerson", "GetLeaveRecord", "ListLivePersonLeave", "ListLivePeopleLeave",
		"ListLeavePunches", "ListLiveAnnualEntitlements", "ListLeaveTypes", "GetHRSettings", "InsertLeaveTypePreset",
		"InsertHRSettingsPreset", "InsertLeaveRecord", "InsertLeaveStep"} {
		if !seen[want] {
			t.Errorf("CONTROL: leave.sql has no %s", want)
		}
	}
	// The lock's key is the namespaced one 00144's belts take again ('leave:'), never the tap's unprefixed key.
	if !strings.Contains(src, `hashtextextended('leave:' || e.tenant_id::text || ':' || e.id::text, 0)`) {
		t.Error("LockLeavePerson's key is not 'leave:' || tenant || ':' || person")
	}
}

// leavePunchesNarrowing is a predicate that would narrow ListLeavePunches by place: a venue, a partner's site, a
// holding, a scope list.
var leavePunchesNarrowing = regexp.MustCompile(`(?i)\b(location_id|location_ids|site_[a-z_]+|holding[a-z_]*|scope_[a-z_]+)\b`)

// TestListLeavePunches_ReadsEveryVenue (step 7, third eye O2 -- replaces the handler's byte comparison of three
// wrapped sentinels): the punch 409 is one answer for a punch in the reader's scope, out of it and at a holding
// partner's venue because the statement cannot tell them apart -- it names no venue, site, holding or scope column at
// all. The CONTROL: the same scan catches a statement that narrows by venue or by site.
func TestListLeavePunches_ReadsEveryVenue(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "leave.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	const head = "-- name: ListLeavePunches"
	start := strings.Index(src, head)
	if start < 0 {
		t.Fatal("PREMISE: leave.sql has no ListLeavePunches")
	}
	stmt := src[start+len(head):]
	if next := leaveQueryHeader.FindStringIndex(stmt); next != nil {
		stmt = stmt[:next[0]]
	}
	stmt = leaveLineComment.ReplaceAllString(stmt, "")
	if !strings.Contains(stmt, "FROM transactions t") || !strings.Contains(stmt, "t.employee_id = @employee_id") {
		t.Fatalf("PREMISE: the statement is not the person's transactions read: %s", stmt)
	}
	if m := leavePunchesNarrowing.FindString(stmt); m != "" {
		t.Errorf("ListLeavePunches narrows by %q: a punch elsewhere would answer differently", m)
	}
	for _, narrowed := range []string{
		stmt + " AND t.location_id = ANY(@scope_locations::uuid[])",
		strings.Replace(stmt, "AND t.practice = false", "AND t.practice = false AND t.site_tenant_id IS NULL", 1),
	} {
		if leavePunchesNarrowing.FindString(narrowed) == "" {
			t.Errorf("CONTROL: a narrowed statement is not caught: %s", narrowed)
		}
	}
}
